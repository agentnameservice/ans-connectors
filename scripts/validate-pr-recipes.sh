#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Automatically discovers, validates, and (when an approved compatible readiness
# CLI is explicitly configured) scores every recipe manifest (ans.json or
# ans.yaml) under recipes/.
#
# Two explicit operating states:
#   State A (metadata-only): default when neither ANS_CLI_BINARY nor
#     ANS_READINESS_CLI_VERSION is set. Runs strict schema/metadata validation
#     with full JSON/YAML parity via cmd/ans-recipe-import.
#   State B (full-readiness): when ANS_CLI_BINARY or ANS_READINESS_CLI_VERSION
#     is explicitly set. Invokes scripts/run-readiness-action.sh per valid
#     recipe and never silently downgrades to State A on CLI failure.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RECIPES_ROOT="${ANS_RECIPES_DIR:-recipes}"

ALLOWLISTED_FIXTURES=(
  "recipes/remote-mcp/ans-gateway-auth-mcpecho/ans.json"
)

is_allowlisted_fixture() {
  local target="$1"
  for allowed in "${ALLOWLISTED_FIXTURES[@]}"; do
    if [[ "${target}" == "${allowed}" ]]; then
      return 0
    fi
  done
  return 1
}

if ! command -v jq >/dev/null 2>&1; then
  echo "validate-pr-recipes error: jq is required" >&2
  exit 2
fi

VALIDATOR_BIN="$(mktemp "${TMPDIR:-/tmp}/ans-recipe-import-XXXXXX")"
WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/ans-readiness-work-XXXXXX")"
trap 'rm -f "${VALIDATOR_BIN}"; rm -rf "${WORK_DIR}"' EXIT

go build -o "${VALIDATOR_BIN}" ./cmd/ans-recipe-import

MODE="metadata-only"
if [[ -n "${ANS_CLI_BINARY:-}" || -n "${ANS_READINESS_CLI_VERSION:-}" ]]; then
  MODE="full-readiness"
fi

RECIPE_DIRS=()
if [[ -d "${RECIPES_ROOT}" ]]; then
  while IFS= read -r dir; do
    [[ -n "${dir}" ]] && RECIPE_DIRS+=("${dir}")
  done < <(find "${RECIPES_ROOT}" -type f \( -name 'ans.json' -o -name 'ans.yaml' \) -exec dirname {} \; | sort -u)
fi

RECIPE_JSON_ENTRIES=()
FAILED=0

for dir in "${RECIPE_DIRS[@]}"; do
  has_json=0
  has_yaml=0
  [[ -f "${dir}/ans.json" ]] && has_json=1
  [[ -f "${dir}/ans.yaml" ]] && has_yaml=1

  if [[ "${has_json}" -eq 1 && "${has_yaml}" -eq 1 ]]; then
    echo "ERROR: ambiguous recipe directory '${dir}' contains both ans.json and ans.yaml" >&2
    entry="$(jq -n --arg path "${dir}" '{
      path: $path,
      ambiguous: true,
      metadata_valid: false,
      metadata_error: "directory contains both ans.json and ans.yaml",
      allowlisted_fixture: false
    }')"
    RECIPE_JSON_ENTRIES+=("${entry}")
    FAILED=1
    continue
  fi

  manifest="${dir}/ans.json"
  [[ "${has_yaml}" -eq 1 ]] && manifest="${dir}/ans.yaml"

  extra_flags=()
  fixture_flag="false"
  if is_allowlisted_fixture "${manifest}"; then
    extra_flags+=(--allow-fixture-origins)
    fixture_flag="true"
  fi

  set +e
  inspect_out="$("${VALIDATOR_BIN}" --validate "${manifest}" --inspect-json ${extra_flags[@]+"${extra_flags[@]}"})"
  inspect_rc=$?
  set -e

  if ! printf '%s' "${inspect_out}" | jq -e '.' >/dev/null 2>&1; then
    inspect_out="$(jq -n --arg path "${manifest}" --arg err "validator returned unexpected output" '{
      path: $path, valid: false, error: $err
    }')"
    inspect_rc=1
  fi

  source_url="$(printf '%s' "${inspect_out}" | jq -r '.source_url // ""')"
  source_ref="$(printf '%s' "${inspect_out}" | jq -r '.source_ref // ""')"
  github_repo="$(printf '%s' "${inspect_out}" | jq -r '.github_repo // ""')"
  meta_err="$(printf '%s' "${inspect_out}" | jq -r '.error // ""')"

  if [[ "${inspect_rc}" -ne 0 ]]; then
    echo "FAIL ${manifest}: ${meta_err}" >&2
    entry="$(jq -n \
      --arg path "${manifest}" \
      --arg source_url "${source_url}" \
      --arg source_ref "${source_ref}" \
      --arg github_repo "${github_repo}" \
      --arg meta_err "${meta_err}" \
      --argjson fixture "${fixture_flag}" \
      '{
        path: $path,
        ambiguous: false,
        metadata_valid: false,
        metadata_error: $meta_err,
        source_url: $source_url,
        source_ref: $source_ref,
        github_repo: $github_repo,
        allowlisted_fixture: $fixture
      }')"
    RECIPE_JSON_ENTRIES+=("${entry}")
    FAILED=1
    continue
  fi

  echo "OK ${manifest} (ans-readiness.v1)"

  if [[ "${MODE}" == "metadata-only" ]]; then
    entry="$(jq -n \
      --arg path "${manifest}" \
      --arg source_url "${source_url}" \
      --arg source_ref "${source_ref}" \
      --arg github_repo "${github_repo}" \
      --argjson fixture "${fixture_flag}" \
      '{
        path: $path,
        ambiguous: false,
        metadata_valid: true,
        source_url: $source_url,
        source_ref: $source_ref,
        github_repo: $github_repo,
        allowlisted_fixture: $fixture
      }')"
    RECIPE_JSON_ENTRIES+=("${entry}")
    continue
  fi

  # State B: Full readiness evaluation via scripts/run-readiness-action.sh
  slug="$(printf '%s' "${manifest}" | tr '/.' '__')"
  recipe_tmp="${WORK_DIR}/${slug}"
  mkdir -p "${recipe_tmp}"
  out_kv="${recipe_tmp}/github_output.txt"
  err_log="${recipe_tmp}/stderr.log"

  set +e
  RUNNER_TEMP="${recipe_tmp}" \
  GITHUB_OUTPUT="${out_kv}" \
  INPUT_RECIPE="${manifest}" \
  INPUT_PROFILE="pr" \
  INPUT_FORMAT="json" \
  INPUT_MIN_SCORE="${ANS_READINESS_MIN_SCORE:-75}" \
  INPUT_FAIL_ON_SEVERITY="${ANS_READINESS_FAIL_ON_SEVERITY:-critical}" \
  INPUT_ALLOW_FIXTURE_ORIGINS="${fixture_flag}" \
  INPUT_CLI_BINARY="${ANS_CLI_BINARY:-}" \
  INPUT_CLI_VERSION="${ANS_READINESS_CLI_VERSION:-}" \
  bash "${SCRIPT_DIR}/run-readiness-action.sh" >/dev/null 2>"${err_log}"
  rc=$?
  set -e

  art_file="${recipe_tmp}/ans-readiness-out/readiness-artifact.json"

  if [[ "${rc}" -eq 2 || ! -f "${art_file}" ]] || ! jq -e '.policy and (.checks | type == "array")' "${art_file}" >/dev/null 2>&1; then
    err_msg="$(tr '\n' ' ' < "${err_log}" | sed 's/[[:space:]]\+/ /g' | cut -c1-400)"
    [[ -z "${err_msg}" ]] && err_msg="readiness runner exited with code ${rc} without a valid artifact"
    echo "ERROR ${manifest}: ${err_msg}" >&2
    entry="$(jq -n \
      --arg path "${manifest}" \
      --arg source_url "${source_url}" \
      --arg source_ref "${source_ref}" \
      --arg github_repo "${github_repo}" \
      --arg err_msg "${err_msg}" \
      --argjson rc "${rc}" \
      --argjson fixture "${fixture_flag}" \
      '{
        path: $path,
        ambiguous: false,
        metadata_valid: true,
        source_url: $source_url,
        source_ref: $source_ref,
        github_repo: $github_repo,
        allowlisted_fixture: $fixture,
        readiness_error: $err_msg,
        readiness_exit_code: $rc
      }')"
    RECIPE_JSON_ENTRIES+=("${entry}")
    FAILED=1
    continue
  fi

  if [[ -n "${SUMMARY_OUT_DIR:-}" ]]; then
    mkdir -p "${SUMMARY_OUT_DIR}/artifacts"
    cp -f "${art_file}" "${SUMMARY_OUT_DIR}/artifacts/${slug}.readiness-artifact.json"
  fi

  readiness_obj="$(jq '{
    score: (.policy.score // 0),
    grade: (.policy.grade // "F"),
    min_score: (.policy.min_score // 75),
    policy_pass: (.policy.policy_pass == true),
    readiness_pass: (.policy.readiness_pass == true),
    evidence_scope: {
      recipe_tested: (.evidence_scope.recipe_tested == true),
      client_tested: (.evidence_scope.client_tested == true),
      live_identity_verified: (.evidence_scope.live_identity_verified == true),
      exercised_network: (.evidence_scope.exercised_network // "offline")
    },
    checks: [
      .checks[] | {
        check_id: (.check_id // ""),
        status: (.status // ""),
        severity: (.severity // ""),
        points: (.points // 0),
        max_points: (.max_points // 0),
        message: (.message // ""),
        remediation: (.remediation // "")
      }
    ]
  }' "${art_file}")"

  readiness_ok="$(printf '%s' "${readiness_obj}" | jq -r '(.policy_pass and .readiness_pass)')"
  if [[ "${rc}" -ne 0 || "${readiness_ok}" != "true" ]]; then
    FAILED=1
  fi

  entry="$(jq -n \
    --arg path "${manifest}" \
    --arg source_url "${source_url}" \
    --arg source_ref "${source_ref}" \
    --arg github_repo "${github_repo}" \
    --argjson fixture "${fixture_flag}" \
    --argjson rc "${rc}" \
    --argjson readiness "${readiness_obj}" \
    '{
      path: $path,
      ambiguous: false,
      metadata_valid: true,
      source_url: $source_url,
      source_ref: $source_ref,
      github_repo: $github_repo,
      allowlisted_fixture: $fixture,
      readiness_exit_code: $rc,
      readiness: $readiness
    }')"
  RECIPE_JSON_ENTRIES+=("${entry}")
done

OVERALL_PASS="true"
[[ "${FAILED}" -ne 0 ]] && OVERALL_PASS="false"

RECIPES_ARRAY="[]"
if [[ "${#RECIPE_JSON_ENTRIES[@]}" -gt 0 ]]; then
  RECIPES_ARRAY="$(printf '%s\n' "${RECIPE_JSON_ENTRIES[@]}" | jq -s '.')"
fi

SUMMARY_JSON="${WORK_DIR}/summary.json"
jq -n \
  --arg mode "${MODE}" \
  --argjson overall_pass "${OVERALL_PASS}" \
  --arg cli_version "${ANS_READINESS_CLI_VERSION:-}" \
  --arg public_action_ref "${ANS_READINESS_PUBLIC_ACTION_REF:-}" \
  --argjson recipes "${RECIPES_ARRAY}" \
  '{
    schema: "ans-connectors-pr-summary.v1",
    mode: $mode,
    overall_pass: $overall_pass,
    cli_version: $cli_version,
    public_action_ref: $public_action_ref,
    recipes: $recipes
  }' > "${SUMMARY_JSON}"

if [[ -n "${SUMMARY_OUT_DIR:-}" ]]; then
  mkdir -p "${SUMMARY_OUT_DIR}"
  cp -f "${SUMMARY_JSON}" "${SUMMARY_OUT_DIR}/summary.json"
fi

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]] && command -v python3 >/dev/null 2>&1; then
  python3 "${SCRIPT_DIR}/render-pr-comment.py" --summary "${SUMMARY_JSON}" >> "${GITHUB_STEP_SUMMARY}"
fi

exit "${FAILED}"
