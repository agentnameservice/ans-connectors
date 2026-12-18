#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Thin reusable Action runner for `ans-cli readiness`.
# Downloads a pinned official release archive from agentnameservice/ans-sdk-go,
# verifies its SHA-256 digest against published checksums.txt, runs
# `ans-cli readiness check`, emits GitHub Actions outputs, and preserves
# exit codes (0 pass, 1 policy failure, 2 invalid invocation or unavailable CLI).

set -euo pipefail

RECIPE="${INPUT_RECIPE:-auto}"
PROFILE="${INPUT_PROFILE:-pr}"
ONLINE="${INPUT_ONLINE:-false}"
FORMAT="${INPUT_FORMAT:-json}"
MIN_SCORE="${INPUT_MIN_SCORE:-75}"
FAIL_ON_SEVERITY="${INPUT_FAIL_ON_SEVERITY:-critical}"
UPLOAD_SARIF="${INPUT_UPLOAD_SARIF:-false}"
ALLOW_FIXTURE_ORIGINS="${INPUT_ALLOW_FIXTURE_ORIGINS:-false}"
CLI_VERSION="${INPUT_CLI_VERSION:-v0.2.0}"
CLI_BINARY="${INPUT_CLI_BINARY:-}"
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

install_pinned_cli() {
  local version="$1"
  if [[ ! "${version}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
    fail_runner "cli-version '${version}' must be an exact semver tag (e.g. v0.3.0); floating tags are forbidden"
  fi

  local os arch ext archive_name base_url workdir
  case "$(uname -s)" in
    Linux)  os="linux" ; ext="tar.gz" ;;
    Darwin) os="darwin"; ext="tar.gz" ;;
    *) fail_runner "unsupported runner OS: $(uname -s)" ;;
  esac
  case "$(uname -m)" in
    x86_64|amd64)  arch="amd64" ;;
    arm64|aarch64) arch="arm64" ;;
    *) fail_runner "unsupported runner architecture: $(uname -m)" ;;
  esac

  local stripped="${version#v}"
  archive_name="ans-sdk-go_${stripped}_${os}_${arch}.${ext}"
  base_url="https://github.com/agentnameservice/ans-sdk-go/releases/download/${version}"
  workdir="$(mktemp -d "${OUT_DIR}/cli-XXXXXX")"

  curl -fsSL --proto '=https' --tlsv1.2 -o "${workdir}/checksums.txt" "${base_url}/checksums.txt" \
    || fail_runner "failed to download checksums.txt for ${version}"
  curl -fsSL --proto '=https' --tlsv1.2 -o "${workdir}/${archive_name}" "${base_url}/${archive_name}" \
    || fail_runner "failed to download ${archive_name} for ${version}"

  local expected actual
  expected="$(awk -v name="${archive_name}" '$2 == name {print $1}' "${workdir}/checksums.txt")"
  if [[ -z "${expected}" ]]; then
    fail_runner "checksum entry for ${archive_name} not found in checksums.txt"
  fi
  actual="$(sha256_file "${workdir}/${archive_name}")"
  if [[ "${actual}" != "${expected}" ]]; then
    fail_runner "checksum mismatch for ${archive_name}: got ${actual}, want ${expected}"
  fi

  tar -xzf "${workdir}/${archive_name}" -C "${workdir}"
  if [[ ! -x "${workdir}/ans-cli" ]]; then
    fail_runner "extracted archive did not contain executable ans-cli"
  fi
  printf '%s' "${workdir}/ans-cli"
}

if [[ -n "${CLI_BINARY}" ]]; then
  if [[ ! -x "${CLI_BINARY}" ]]; then
    fail_runner "cli-binary '${CLI_BINARY}' does not exist or is not executable"
  fi
  BIN="${CLI_BINARY}"
else
  BIN="$(install_pinned_cli "${CLI_VERSION}")"
fi

# Verify the pinned binary actually supports `readiness` before invoking it.
if ! "${BIN}" readiness --help >/dev/null 2>&1; then
  fail_runner "ans-cli binary (${BIN}) does not support the 'readiness' subcommand yet; upgrade cli-version once a release ships ans-cli readiness"
fi

ARTIFACT_PATH="${OUT_DIR}/readiness-artifact.json"
case "${FORMAT}" in
  json)     REPORT_PATH="${OUT_DIR}/readiness-report.json" ;;
  markdown) REPORT_PATH="${OUT_DIR}/readiness-report.md" ;;
  sarif)    REPORT_PATH="${OUT_DIR}/readiness-report.sarif" ;;
  text)     REPORT_PATH="${OUT_DIR}/readiness-report.txt" ;;
  *) fail_runner "unsupported format '${FORMAT}'" ;;
esac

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

SARIF_PATH=""
if [[ "${UPLOAD_SARIF}" == "true" && -f "${ARTIFACT_PATH}" ]]; then
  SARIF_PATH="${OUT_DIR}/readiness.sarif"
  set +e
  "${BIN}" readiness check \
    --recipe "${RECIPE}" \
    --profile "${PROFILE}" \
    --format sarif \
    --output "${SARIF_PATH}" \
    --min-score "${MIN_SCORE}" \
    --fail-on-severity "${FAIL_ON_SEVERITY}" \
    $([[ "${ONLINE}" == "true" ]] && echo "--online") \
    $([[ "${ALLOW_FIXTURE_ORIGINS}" == "true" ]] && echo "--allow-fixture-origins") \
    >/dev/null 2>&1
  set -e
fi

write_output "action_exit_code" "${RC}"
write_output "report_path" "${REPORT_PATH}"
write_output "artifact_path" "${ARTIFACT_PATH}"
write_output "sarif_path" "${SARIF_PATH}"
write_output "comment_status" "skipped"

if [[ -f "${ARTIFACT_PATH}" ]] && command -v jq >/dev/null 2>&1; then
  SCORE="$(jq -r '.policy.score // 0' "${ARTIFACT_PATH}")"
  GRADE="$(jq -r '.policy.grade // "F"' "${ARTIFACT_PATH}")"
  POLICY_PASS="$(jq -r '.policy.policy_pass // false' "${ARTIFACT_PATH}")"
  READINESS_PASS="$(jq -r '.policy.readiness_pass // false' "${ARTIFACT_PATH}")"
  FINDINGS_TOTAL="$(jq -r '[.checks[] | select(.status == "FAIL" or .status == "WARN")] | length' "${ARTIFACT_PATH}")"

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
fi

exit "${RC}"
