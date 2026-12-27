#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Deterministic regression tests for scripts/run-readiness-action.sh and
# scripts/validate-pr-recipes.sh (archive naming, checksum verification,
# prerelease tags, missing readiness subcommand, Action outputs, SARIF,
# State A vs State B, JSON/YAML parity, and multi-recipe discovery).

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP_BASE="$(mktemp -d "${TMPDIR:-/tmp}/ans-action-tests-XXXXXX")"
trap 'rm -rf "${TMP_BASE}"' EXIT

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

assert_eq() {
  local got="$1" want="$2" label="$3"
  if [[ "${got}" != "${want}" ]]; then
    echo "FAIL [${label}]: got '${got}', want '${want}'" >&2
    exit 1
  fi
}

# 1. Archive naming & SemVer validation tests
ANS_READINESS_LIB_ONLY=1 source "${ROOT_DIR}/scripts/run-readiness-action.sh"

assert_eq "$(resolve_archive_name v0.2.0 Linux x86_64)" "ans-cli_0.2.0_linux_amd64.tar.gz" "linux amd64 archive name"
assert_eq "$(resolve_archive_name v0.2.0 Linux aarch64)" "ans-cli_0.2.0_linux_arm64.tar.gz" "linux arm64 archive name"
assert_eq "$(resolve_archive_name v0.2.0 Darwin x86_64)" "ans-cli_0.2.0_darwin_amd64.tar.gz" "darwin amd64 archive name"
assert_eq "$(resolve_archive_name v0.2.0 Darwin arm64)" "ans-cli_0.2.0_darwin_arm64.tar.gz" "darwin arm64 archive name"
assert_eq "$(resolve_archive_name v0.3.0-alpha.1 Linux x86_64)" "ans-cli_0.3.0-alpha.1_linux_amd64.tar.gz" "prerelease archive name"

for bad_ver in "" "latest" "main" "0.2.0" "v0.2" "v0.2.0+bad"; do
  if (validate_cli_version "${bad_ver}" 2>/dev/null); then
    echo "FAIL [version rejection]: expected '${bad_ver}' to be rejected" >&2
    exit 1
  fi
done
echo "PASS: archive naming and SemVer validation"

# 2. Local file:// release archive installer & checksum verification tests
RELEASE_DIR="${TMP_BASE}/releases"
VER="v0.3.0-alpha.1"
mkdir -p "${RELEASE_DIR}/${VER}" "${TMP_BASE}/pkg"

cat > "${TMP_BASE}/pkg/ans-cli" << 'EOF'
#!/usr/bin/env bash
if [[ "${1:-}" == "readiness" && "${2:-}" == "--help" ]]; then
  echo "ans-cli readiness stub"
  exit 0
fi
if [[ "${1:-}" == "readiness" && "${2:-}" == "check" ]]; then
  fmt="json"
  out=""
  art=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --format) fmt="$2"; shift 2 ;;
      --output) out="$2"; shift 2 ;;
      --artifact) art="$2"; shift 2 ;;
      *) shift ;;
    esac
  done
  if [[ "${STUB_MODE:-pass}" == "malformed" ]]; then
    [[ -n "${art}" ]] && printf '{not-json' > "${art}"
    exit 0
  fi
  if [[ "${fmt}" == "sarif" ]]; then
    if [[ "${STUB_SARIF_FAIL:-0}" == "1" ]]; then
      exit 2
    fi
    printf '{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"ans-cli"}},"results":[]}]}' > "${out}"
    exit 0
  fi
  score=92; grade="A"; ppass="true"; rpass="true"; rc=0; st="PASS"
  if [[ "${STUB_MODE:-pass}" == "fail" ]]; then
    score=40; grade="F"; ppass="false"; rpass="false"; rc=1; st="FAIL"
  fi
  payload="$(cat <<JSON
{"policy":{"score":${score},"grade":"${grade}","min_score":75,"policy_pass":${ppass},"readiness_pass":${rpass}},"evidence_scope":{"recipe_tested":true,"client_tested":false,"live_identity_verified":false,"exercised_network":"offline"},"checks":[{"check_id":"RCP-001","status":"${st}","severity":"critical","points":10,"max_points":10,"message":"stub check","remediation":"fix stub"}]}
JSON
)"
  [[ -n "${art}" ]] && printf '%s' "${payload}" > "${art}"
  [[ -n "${out}" ]] && printf '%s' "${payload}" > "${out}"
  exit "${rc}"
fi
exit 2
EOF
chmod +x "${TMP_BASE}/pkg/ans-cli"

ARCHIVE_NAME="$(resolve_archive_name "${VER}")"
tar -czf "${RELEASE_DIR}/${VER}/${ARCHIVE_NAME}" -C "${TMP_BASE}/pkg" ans-cli
GOOD_SHA="$(sha256_of "${RELEASE_DIR}/${VER}/${ARCHIVE_NAME}")"
printf '%s  %s\n' "${GOOD_SHA}" "${ARCHIVE_NAME}" > "${RELEASE_DIR}/${VER}/checksums.txt"

# 2a. Valid checksum + prerelease tag + SARIF enabled -> exit 0 & all outputs accurate
OUT_KV="${TMP_BASE}/out-pass.txt"
RUNNER_TEMP="${TMP_BASE}/run-pass" \
GITHUB_OUTPUT="${OUT_KV}" \
ANS_CLI_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
INPUT_CLI_VERSION="${VER}" \
INPUT_RECIPE="${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.json" \
INPUT_UPLOAD_SARIF="true" \
bash "${ROOT_DIR}/scripts/run-readiness-action.sh"

assert_eq "$(awk -F= '$1=="action_exit_code"{print $2}' "${OUT_KV}")" "0" "pass exit code"
assert_eq "$(awk -F= '$1=="score"{print $2}' "${OUT_KV}")" "92" "pass score"
assert_eq "$(awk -F= '$1=="grade"{print $2}' "${OUT_KV}")" "A" "pass grade"
assert_eq "$(awk -F= '$1=="policy_pass"{print $2}' "${OUT_KV}")" "true" "policy_pass"
assert_eq "$(awk -F= '$1=="readiness_pass"{print $2}' "${OUT_KV}")" "true" "readiness_pass"
assert_eq "$(awk -F= '$1=="findings_total"{print $2}' "${OUT_KV}")" "0" "findings_total"
SARIF_OUT="$(awk -F= '$1=="sarif_path"{print $2}' "${OUT_KV}")"
[[ -f "${SARIF_OUT}" ]] || { echo "FAIL: expected sarif_path to exist" >&2; exit 1; }

# 2b. Optional SARIF failure -> sarif_path must be empty (never point to nonexistent file)
OUT_KV="${TMP_BASE}/out-sarif-fail.txt"
RUNNER_TEMP="${TMP_BASE}/run-sarif-fail" \
GITHUB_OUTPUT="${OUT_KV}" \
ANS_CLI_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
STUB_SARIF_FAIL=1 \
INPUT_CLI_VERSION="${VER}" \
INPUT_RECIPE="${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.json" \
INPUT_UPLOAD_SARIF="true" \
bash "${ROOT_DIR}/scripts/run-readiness-action.sh" 2>/dev/null
assert_eq "$(awk -F= '$1=="sarif_path"{print $2}' "${OUT_KV}")" "" "sarif_path empty on SARIF error"

# 2c. Hard gate / policy failure -> exit 1
OUT_KV="${TMP_BASE}/out-fail.txt"
set +e
RUNNER_TEMP="${TMP_BASE}/run-fail" \
GITHUB_OUTPUT="${OUT_KV}" \
ANS_CLI_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
STUB_MODE="fail" \
INPUT_CLI_VERSION="${VER}" \
INPUT_RECIPE="${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.json" \
bash "${ROOT_DIR}/scripts/run-readiness-action.sh"
RC=$?
set -e
assert_eq "${RC}" "1" "policy failure exit code"
assert_eq "$(awk -F= '$1=="policy_pass"{print $2}' "${OUT_KV}")" "false" "policy_pass false"
assert_eq "$(awk -F= '$1=="findings_total"{print $2}' "${OUT_KV}")" "1" "findings_total 1"

# 2d. Malformed artifact -> exit 2
set +e
RUNNER_TEMP="${TMP_BASE}/run-malformed" \
ANS_CLI_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
STUB_MODE="malformed" \
INPUT_CLI_VERSION="${VER}" \
INPUT_RECIPE="${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.json" \
bash "${ROOT_DIR}/scripts/run-readiness-action.sh" 2>/dev/null
RC=$?
set -e
assert_eq "${RC}" "2" "malformed artifact exit code 2"

# 2e. Checksum mismatch -> exit 2
printf '%064d  %s\n' 0 "${ARCHIVE_NAME}" > "${RELEASE_DIR}/${VER}/checksums.txt"
set +e
RUNNER_TEMP="${TMP_BASE}/run-badsha" \
ANS_CLI_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
INPUT_CLI_VERSION="${VER}" \
INPUT_RECIPE="${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.json" \
bash "${ROOT_DIR}/scripts/run-readiness-action.sh" 2>/dev/null
RC=$?
set -e
assert_eq "${RC}" "2" "checksum mismatch exit code 2"

# 2f. Missing checksum entry -> exit 2
printf '%s  other.tar.gz\n' "${GOOD_SHA}" > "${RELEASE_DIR}/${VER}/checksums.txt"
set +e
RUNNER_TEMP="${TMP_BASE}/run-missing-entry" \
ANS_CLI_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
INPUT_CLI_VERSION="${VER}" \
INPUT_RECIPE="${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.json" \
bash "${ROOT_DIR}/scripts/run-readiness-action.sh" 2>/dev/null
RC=$?
set -e
assert_eq "${RC}" "2" "missing checksum entry exit code 2"

# 2g. Binary without readiness subcommand -> exit 2
cat > "${TMP_BASE}/no-readiness-cli" << 'EOF'
#!/usr/bin/env bash
exit 1
EOF
chmod +x "${TMP_BASE}/no-readiness-cli"
set +e
RUNNER_TEMP="${TMP_BASE}/run-noreadiness" \
INPUT_CLI_BINARY="${TMP_BASE}/no-readiness-cli" \
INPUT_RECIPE="${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.json" \
bash "${ROOT_DIR}/scripts/run-readiness-action.sh" 2>/dev/null
RC=$?
set -e
assert_eq "${RC}" "2" "missing readiness subcommand exit code 2"
echo "PASS: installer, checksums, SARIF, exit codes, and outputs"

# 3. validate-pr-recipes.sh State A + JSON/YAML parity + multi-recipe + ambiguity
MULTI_DIR="${TMP_BASE}/multi-recipes"
mkdir -p "${MULTI_DIR}/remote-mcp/json-one" "${MULTI_DIR}/remote-mcp/yaml-one"
cp "${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.json" "${MULTI_DIR}/remote-mcp/json-one/ans.json"
cp "${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.yaml" "${MULTI_DIR}/remote-mcp/yaml-one/ans.yaml"

SUM_A="${TMP_BASE}/summary-state-a"
(cd "${ROOT_DIR}" && ANS_RECIPES_DIR="${MULTI_DIR}" SUMMARY_OUT_DIR="${SUM_A}" bash scripts/validate-pr-recipes.sh >/dev/null)
assert_eq "$(jq -r '.mode' "${SUM_A}/summary.json")" "metadata-only" "state A mode"
assert_eq "$(jq -r '.overall_pass' "${SUM_A}/summary.json")" "true" "state A pass"
assert_eq "$(jq -r '.recipes | length' "${SUM_A}/summary.json")" "2" "two recipes discovered"
assert_eq "$(jq -r '.recipes[0].github_repo' "${SUM_A}/summary.json")" "$(jq -r '.recipes[1].github_repo' "${SUM_A}/summary.json")" "JSON/YAML github_repo parity"
assert_eq "$(jq -r '.recipes[0].source_ref' "${SUM_A}/summary.json")" "$(jq -r '.recipes[1].source_ref' "${SUM_A}/summary.json")" "JSON/YAML source_ref parity"

# Ambiguous directory containing both ans.json and ans.yaml must fail
mkdir -p "${MULTI_DIR}/remote-mcp/both"
cp "${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.json" "${MULTI_DIR}/remote-mcp/both/ans.json"
cp "${ROOT_DIR}/fixtures/recipes/passing/remote-mcp.yaml" "${MULTI_DIR}/remote-mcp/both/ans.yaml"
SUM_AMB="${TMP_BASE}/summary-amb"
set +e
(cd "${ROOT_DIR}" && ANS_RECIPES_DIR="${MULTI_DIR}" SUMMARY_OUT_DIR="${SUM_AMB}" bash scripts/validate-pr-recipes.sh >/dev/null 2>&1)
RC=$?
set -e
assert_eq "${RC}" "1" "ambiguous dir fails"
assert_eq "$(jq -r '.recipes[] | select(.ambiguous == true) | .ambiguous' "${SUM_AMB}/summary.json")" "true" "ambiguous flag recorded"
echo "PASS: State A, JSON/YAML parity, multi-recipe, and ambiguity"
