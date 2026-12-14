#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Automatically discovers and validates every contributed recipe manifest
# (ans.json or ans.yaml) under recipes/.
#
# - Rejects ambiguous recipe directories containing both ans.json and ans.yaml.
# - Allows reserved RFC 2606 fixture domains ONLY for explicitly allowlisted
#   maintainer-controlled local fixtures.
# - Writes a Markdown summary table to $GITHUB_STEP_SUMMARY when set.
# - When ANS_CLI_BINARY is provided (e.g. testing against a pinned ans-sdk-go
#   build with `ans-cli readiness`), also invokes scripts/run-readiness-action.sh
#   to record each recipe's readiness score and grade without fabricating scores
#   when the released CLI lacks `readiness`.

set -euo pipefail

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

# Build once so validating many recipes is fast.
VALIDATOR_BIN="$(mktemp "${TMPDIR:-/tmp}/ans-recipe-import-XXXXXX")"
trap 'rm -f "${VALIDATOR_BIN}"' EXIT
go build -o "${VALIDATOR_BIN}" ./cmd/ans-recipe-import

RECIPE_DIRS=()
while IFS= read -r dir; do
  [[ -n "${dir}" ]] && RECIPE_DIRS+=("${dir}")
done < <(find recipes -type f \( -name 'ans.json' -o -name 'ans.yaml' \) -exec dirname {} \; | sort -u)

if [[ "${#RECIPE_DIRS[@]}" -eq 0 ]]; then
  echo "No recipe manifests found under recipes/."
  exit 0
fi

SUMMARY_ROWS=()
FAILED=0

for dir in "${RECIPE_DIRS[@]}"; do
  has_json=0
  has_yaml=0
  [[ -f "${dir}/ans.json" ]] && has_json=1
  [[ -f "${dir}/ans.yaml" ]] && has_yaml=1

  if [[ "${has_json}" -eq 1 && "${has_yaml}" -eq 1 ]]; then
    echo "ERROR: ambiguous recipe directory '${dir}' contains both ans.json and ans.yaml" >&2
    SUMMARY_ROWS+=("| \`${dir}\` | FAIL (ambiguous: both ans.json and ans.yaml) | - |")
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

  if "${VALIDATOR_BIN}" --validate "${manifest}" "${extra_flags[@]}"; then
    score_col="pending official ans-cli readiness release"
    if [[ -n "${ANS_CLI_BINARY:-}" && -x "${ANS_CLI_BINARY}" ]]; then
      out_file="$(mktemp "${TMPDIR:-/tmp}/ans-action-out-XXXXXX")"
      set +e
      GITHUB_OUTPUT="${out_file}" \
        INPUT_CLI_BINARY="${ANS_CLI_BINARY}" \
        INPUT_RECIPE="${manifest}" \
        INPUT_ALLOW_FIXTURE_ORIGINS="${fixture_flag}" \
        bash scripts/run-readiness-action.sh >/dev/null
      rc=$?
      set -e
      score="$(awk -F= '$1=="score"{print $2}' "${out_file}" | tail -n 1)"
      grade="$(awk -F= '$1=="grade"{print $2}' "${out_file}" | tail -n 1)"
      rm -f "${out_file}"
      score_col="${score:-0}/100 (Grade ${grade:-F}, exit ${rc})"
      if [[ "${rc}" -ne 0 ]]; then
        FAILED=1
      fi
    fi
    SUMMARY_ROWS+=("| \`${manifest}\` | PASS | ${score_col} |")
  else
    SUMMARY_ROWS+=("| \`${manifest}\` | FAIL | - |")
    FAILED=1
  fi
done

render_summary_markdown() {
  echo "<!-- ans-readiness-check -->"
  echo "### ANS Connector Recipe Validation"
  echo ""
  echo "| Recipe | Metadata Validation | Readiness Score |"
  echo "| --- | --- | --- |"
  for row in "${SUMMARY_ROWS[@]}"; do
    echo "${row}"
  done
}

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  render_summary_markdown >> "${GITHUB_STEP_SUMMARY}"
fi

if [[ -n "${SUMMARY_OUT_DIR:-}" ]]; then
  mkdir -p "${SUMMARY_OUT_DIR}"
  render_summary_markdown > "${SUMMARY_OUT_DIR}/comment.md"
fi

exit "${FAILED}"
