#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Thin reusable Action runner for `ans-cli readiness`.
# Downloads a pinned official release archive (`ans-cli_<ver>_<os>_<arch>.tar.gz`)
# from agentnameservice/ans-sdk-go, verifies its SHA-256 digest against published
# checksums.txt, verifies the binary supports `readiness`, executes
# `ans-cli readiness check`, emits GitHub Actions outputs, and preserves
# exit codes (0 pass, 1 policy/readiness failure, 2 invocation/prerequisite/unavailable).

set -euo pipefail

RECIPE="${INPUT_RECIPE:-auto}"
PROFILE="${INPUT_PROFILE:-pr}"
ONLINE="${INPUT_ONLINE:-false}"
FORMAT="${INPUT_FORMAT:-json}"
MIN_SCORE="${INPUT_MIN_SCORE:-75}"
FAIL_ON_SEVERITY="${INPUT_FAIL_ON_SEVERITY:-critical}"
UPLOAD_SARIF="${INPUT_UPLOAD_SARIF:-false}"
ALLOW_FIXTURE_ORIGINS="${INPUT_ALLOW_FIXTURE_ORIGINS:-false}"
CLI_VERSION="${INPUT_CLI_VERSION:-}"
CLI_BINARY="${INPUT_CLI_BINARY:-}"
RELEASE_BASE_URL="${ANS_CLI_RELEASE_BASE_URL:-https://github.com/agentnameservice/ans-sdk-go/releases/download}"
OUT_DIR="${RUNNER_TEMP:-${TMPDIR:-/tmp}}/ans-readiness-out"

mkdir -p "${OUT_DIR}"

write_output() {
  local key="$1"
  local val="$2"
  if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
    printf '%s=%s\n' "${key}" "${val}" >> "${GITHUB_OUTPUT}"
  fi
}

fail_runner() {
  local msg="$1"
  echo "ans-readiness action error: ${msg}" >&2
  write_output "action_exit_code" "2"
  write_output "policy_pass" "false"
  write_output "readiness_pass" "false"
  write_output "report_path" ""
  write_output "artifact_path" ""
  write_output "sarif_path" ""
  write_output "comment_status" "skipped"
  exit 2
}

sha256_file() {
  local path="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${path}" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "${path}" | awk '{print $1}'
  else
    fail_runner "neither sha256sum nor shasum is installed"
  fi
}

validate_cli_version() {
  local version="$1"
  if [[ -z "${version}" ]]; then
    fail_runner "cli-version is required when cli-binary is not set; pin an exact ans-sdk-go release tag that includes 'ans-cli readiness' (v0.2.0 does not include readiness)"
  fi
  if [[ ! "${version}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?$ ]]; then
    fail_runner "cli-version '${version}' must be an exact SemVer tag (e.g. v0.3.0 or v0.3.0-alpha.1); floating or malformed versions are forbidden"
  fi
}

resolve_archive_name() {
  local version="$1"
  local raw_os="${2:-$(uname -s)}"
  local raw_arch="${3:-$(uname -m)}"
  local os arch ext

  case "${raw_os}" in
    Linux|linux)   os="linux";  ext="tar.gz" ;;
    Darwin|darwin) os="darwin"; ext="tar.gz" ;;
    *) fail_runner "unsupported runner OS: ${raw_os}" ;;
  esac
  case "${raw_arch}" in
    x86_64|amd64)  arch="amd64" ;;
    arm64|aarch64) arch="arm64" ;;
    *) fail_runner "unsupported runner architecture: ${raw_arch}" ;;
  esac

  local stripped="${version#v}"
  printf 'ans-cli_%s_%s_%s.%s' "${stripped}" "${os}" "${arch}" "${ext}"
}

download_release_file() {
  local url="$1"
  local dest="$2"
  if [[ "${url}" == file://* ]]; then
    local src="${url#file://}"
    [[ -f "${src}" ]] || return 1
    cp "${src}" "${dest}"
  else
    curl -fsSL --proto '=https' --tlsv1.2 -o "${dest}" "${url}"
  fi
}

verify_checksum_entry() {
  local checksums_file="$1"
  local archive_name="$2"
  local archive_path="$3"

  local expected actual
  expected="$(awk -v name="${archive_name}" '$2 == name || $2 == ("*" name) {print $1; exit}' "${checksums_file}")"
  if [[ -z "${expected}" ]]; then
    fail_runner "checksum entry for ${archive_name} not found in checksums.txt"
  fi
  if [[ ! "${expected}" =~ ^[0-9a-fA-F]{64}$ ]]; then
    fail_runner "invalid SHA-256 digest format for ${archive_name} in checksums.txt"
  fi
  actual="$(sha256_file "${archive_path}")"
  if [[ "${actual}" != "${expected}" ]]; then
    fail_runner "checksum mismatch for ${archive_name}: got ${actual}, want ${expected}"
  fi
}

install_pinned_cli() {
  local version="$1"
  validate_cli_version "${version}"

  local archive_name base_url workdir
  archive_name="$(resolve_archive_name "${version}" "${ANS_CLI_OVERRIDE_OS:-$(uname -s)}" "${ANS_CLI_OVERRIDE_ARCH:-$(uname -m)}")"
  base_url="${RELEASE_BASE_URL%/}/${version}"
  workdir="$(mktemp -d "${OUT_DIR}/cli-XXXXXX")"

  download_release_file "${base_url}/checksums.txt" "${workdir}/checksums.txt" \
    || fail_runner "failed to download checksums.txt for ${version} from ${base_url}/checksums.txt (verify the release exists)"
  download_release_file "${base_url}/${archive_name}" "${workdir}/${archive_name}" \
    || fail_runner "failed to download ${archive_name} for ${version} from ${base_url}/${archive_name}"

  verify_checksum_entry "${workdir}/checksums.txt" "${archive_name}" "${workdir}/${archive_name}"

  tar -xzf "${workdir}/${archive_name}" -C "${workdir}" \
    || fail_runner "failed to extract ${archive_name}"
  if [[ ! -x "${workdir}/ans-cli" ]]; then
    fail_runner "extracted archive ${archive_name} did not contain executable ans-cli"
  fi
  printf '%s' "${workdir}/ans-cli"
}

# Allow unit tests to source helper functions without executing the runner.
if [[ "${ANS_READINESS_LIB_ONLY:-0}" == "1" ]]; then
  return 0 2>/dev/null || exit 0
fi

if [[ -n "${CLI_BINARY}" ]]; then
  if [[ ! -f "${CLI_BINARY}" ]]; then
    fail_runner "cli-binary '${CLI_BINARY}' does not exist"
  fi
  if [[ ! -x "${CLI_BINARY}" ]]; then
    fail_runner "cli-binary '${CLI_BINARY}' is not executable"
  fi
  BIN="${CLI_BINARY}"
else
  BIN="$(install_pinned_cli "${CLI_VERSION}")"
fi

# Verify the pinned binary actually supports `readiness` before invoking it.
if ! "${BIN}" readiness --help >/dev/null 2>&1; then
  fail_runner "ans-cli binary (${BIN}${CLI_VERSION:+, version ${CLI_VERSION}}) does not support the 'readiness' subcommand; upgrade cli-version once an official ans-sdk-go release ships ans-cli readiness"
fi

ARTIFACT_PATH="${OUT_DIR}/readiness-artifact.json"
case "${FORMAT}" in
  json)     REPORT_PATH="${OUT_DIR}/readiness-report.json" ;;
  markdown) REPORT_PATH="${OUT_DIR}/readiness-report.md" ;;
  sarif)    REPORT_PATH="${OUT_DIR}/readiness-report.sarif" ;;
  text)     REPORT_PATH="${OUT_DIR}/readiness-report.txt" ;;
  *) fail_runner "unsupported format '${FORMAT}' (expected text, json, markdown, or sarif)" ;;
esac

rm -f "${ARTIFACT_PATH}" "${REPORT_PATH}"

CMD=(
  "${BIN}" readiness check
  --recipe "${RECIPE}"
  --profile "${PROFILE}"
  --format "${FORMAT}"
  --output "${REPORT_PATH}"
  --artifact "${ARTIFACT_PATH}"
  --min-score "${MIN_SCORE}"
  --fail-on-severity "${FAIL_ON_SEVERITY}"
)
if [[ "${ONLINE}" == "true" ]]; then
  CMD+=(--online)
fi
if [[ "${ALLOW_FIXTURE_ORIGINS}" == "true" ]]; then
  CMD+=(--allow-fixture-origins)
fi

set +e
"${CMD[@]}"
RC=$?
set -e

if [[ "${RC}" -ne 0 && "${RC}" -ne 1 ]]; then
  fail_runner "ans-cli readiness check failed with exit code ${RC}"
fi

if [[ ! -f "${ARTIFACT_PATH}" ]]; then
  fail_runner "ans-cli readiness check exited ${RC} without producing readiness-artifact.json"
fi
if ! command -v jq >/dev/null 2>&1; then
  fail_runner "jq is required to parse readiness-artifact.json"
fi
if ! jq -e '.policy and (.checks | type == "array")' "${ARTIFACT_PATH}" >/dev/null 2>&1; then
  fail_runner "readiness-artifact.json is missing required 'policy' or 'checks' fields or is malformed JSON"
fi

EMITTED_REPORT_PATH=""
if [[ -f "${REPORT_PATH}" ]]; then
  EMITTED_REPORT_PATH="${REPORT_PATH}"
fi

SARIF_PATH=""
if [[ "${UPLOAD_SARIF}" == "true" ]]; then
  CANDIDATE_SARIF="${OUT_DIR}/readiness.sarif"
  rm -f "${CANDIDATE_SARIF}"
  SARIF_CMD=(
    "${BIN}" readiness check
    --recipe "${RECIPE}"
    --profile "${PROFILE}"
    --format sarif
    --output "${CANDIDATE_SARIF}"
    --min-score "${MIN_SCORE}"
    --fail-on-severity "${FAIL_ON_SEVERITY}"
  )
  if [[ "${ONLINE}" == "true" ]]; then
    SARIF_CMD+=(--online)
  fi
  if [[ "${ALLOW_FIXTURE_ORIGINS}" == "true" ]]; then
    SARIF_CMD+=(--allow-fixture-origins)
  fi

  set +e
  "${SARIF_CMD[@]}" >/dev/null 2>&1
  SARIF_RC=$?
  set -e

  if [[ "${SARIF_RC}" -ne 0 && "${SARIF_RC}" -ne 1 ]]; then
    echo "ans-readiness action warning: optional SARIF generation failed with exit code ${SARIF_RC}" >&2
  elif [[ -f "${CANDIDATE_SARIF}" ]] && jq -e '.runs | type == "array"' "${CANDIDATE_SARIF}" >/dev/null 2>&1; then
    SARIF_PATH="${CANDIDATE_SARIF}"
  else
    echo "ans-readiness action warning: optional SARIF file was not created or is malformed" >&2
  fi
fi

SCORE="$(jq -r '.policy.score // empty' "${ARTIFACT_PATH}")"
GRADE="$(jq -r '.policy.grade // empty' "${ARTIFACT_PATH}")"
POLICY_PASS="$(jq -r 'if .policy.policy_pass == true then "true" else "false" end' "${ARTIFACT_PATH}")"
READINESS_PASS="$(jq -r 'if .policy.readiness_pass == true then "true" else "false" end' "${ARTIFACT_PATH}")"
FINDINGS_TOTAL="$(jq -r '[.checks[] | select(.status == "FAIL" or .status == "WARN")] | length' "${ARTIFACT_PATH}")"

if [[ -z "${SCORE}" || -z "${GRADE}" ]]; then
  fail_runner "readiness-artifact.json is missing policy.score or policy.grade"
fi

write_output "action_exit_code" "${RC}"
write_output "report_path" "${EMITTED_REPORT_PATH}"
write_output "artifact_path" "${ARTIFACT_PATH}"
write_output "sarif_path" "${SARIF_PATH}"
write_output "comment_status" "skipped"
write_output "score" "${SCORE}"
write_output "grade" "${GRADE}"
write_output "policy_pass" "${POLICY_PASS}"
write_output "readiness_pass" "${READINESS_PASS}"
write_output "findings_total" "${FINDINGS_TOTAL}"

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  {
    echo "### ANS Readiness Check"
    echo "- **Score:** \`${SCORE}/100\` (Grade \`${GRADE}\`)"
    echo "- **Policy pass:** \`${POLICY_PASS}\` | **Readiness pass:** \`${READINESS_PASS}\`"
    echo "- **Findings:** \`${FINDINGS_TOTAL}\`"
  } >> "${GITHUB_STEP_SUMMARY}"
fi

exit "${RC}"
