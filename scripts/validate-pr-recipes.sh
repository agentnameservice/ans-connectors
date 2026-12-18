#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Automatically discovers, validates, and (when ANS_CLI_BINARY is available)
# scores every contributed recipe manifest (ans.json or ans.yaml) under recipes/.
#
# - Rejects ambiguous recipe directories containing both ans.json and ans.yaml.
# - Allows reserved RFC 2606 fixture domains ONLY for explicitly allowlisted
#   maintainer-controlled local fixtures.
# - Renders a contributor-friendly Markdown report (summary table, collapsible
#   per-check breakdown, evidence scope, and 1-click repo CI + local ans-cli
#   setup) to $GITHUB_STEP_SUMMARY and ${SUMMARY_OUT_DIR}/comment.md.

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

urlencode() {
  jq -nr --arg v "$1" '$v|@uri'
}

VALIDATOR_BIN="$(mktemp "${TMPDIR:-/tmp}/ans-recipe-import-XXXXXX")"
ARTIFACTS_DIR="$(mktemp -d "${TMPDIR:-/tmp}/ans-readiness-artifacts-XXXXXX")"
trap 'rm -f "${VALIDATOR_BIN}"; rm -rf "${ARTIFACTS_DIR}"' EXIT
go build -o "${VALIDATOR_BIN}" ./cmd/ans-recipe-import

RECIPE_DIRS=()
while IFS= read -r dir; do
  [[ -n "${dir}" ]] && RECIPE_DIRS+=("${dir}")
done < <(find recipes -type f \( -name 'ans.json' -o -name 'ans.yaml' \) -exec dirname {} \; | sort -u)

if [[ "${#RECIPE_DIRS[@]}" -eq 0 ]]; then
  echo "No recipe manifests found under recipes/."
  exit 0
fi

TABLE_ROWS=()
DETAILS_BLOCKS=()
FIRST_GH_REPO=""
FAILED=0
HAS_SCORES=0

for dir in "${RECIPE_DIRS[@]}"; do
  has_json=0
  has_yaml=0
  [[ -f "${dir}/ans.json" ]] && has_json=1
  [[ -f "${dir}/ans.yaml" ]] && has_yaml=1

  if [[ "${has_json}" -eq 1 && "${has_yaml}" -eq 1 ]]; then
    echo "ERROR: ambiguous recipe directory '${dir}' contains both ans.json and ans.yaml" >&2
    TABLE_ROWS+=("| \`${dir}\` | - | - | - | 75 | Fail (ambiguous: both ans.json and ans.yaml) |")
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

  src_url=""
  src_ref=""
  if [[ "${manifest}" == *.json ]] && command -v jq >/dev/null 2>&1; then
    src_url="$(jq -r '.source.url // ""' "${manifest}" 2>/dev/null || true)"
    src_ref="$(jq -r '.source.ref // ""' "${manifest}" 2>/dev/null || true)"
  fi

  repo_cell="-"
  commit_cell="-"
  gh_slug=""
  if [[ "${src_url}" =~ ^https://github\.com/([A-Za-z0-9._-]+/[A-Za-z0-9._-]+) ]]; then
    gh_slug="${BASH_REMATCH[1]%.git}"
    repo_cell="[${gh_slug}](https://github.com/${gh_slug})"
    if [[ -z "${FIRST_GH_REPO}" && "${fixture_flag}" == "false" ]]; then
      FIRST_GH_REPO="${gh_slug}"
    fi
    if [[ -n "${src_ref}" ]]; then
      short_sha="${src_ref:0:7}"
      commit_cell="[\`${short_sha}\`](https://github.com/${gh_slug}/tree/${src_ref})"
    fi
  elif [[ -n "${src_url}" ]]; then
    repo_cell="\`${src_url}\`"
    [[ -n "${src_ref}" ]] && commit_cell="\`${src_ref:0:7}\`"
  fi

  if "${VALIDATOR_BIN}" --validate "${manifest}" "${extra_flags[@]}"; then
    if [[ -n "${ANS_CLI_BINARY:-}" && -x "${ANS_CLI_BINARY}" ]]; then
      HAS_SCORES=1
      slug="$(printf '%s' "${manifest}" | tr '/.' '__')"
      art_file="${ARTIFACTS_DIR}/${slug}.json"
      set +e
      "${ANS_CLI_BINARY}" readiness check \
        --recipe "${manifest}" \
        --profile pr \
        --format json \
        --output "${art_file}" \
        --artifact "${art_file}" \
        --min-score 75 \
        --fail-on-severity critical \
        $([[ "${fixture_flag}" == "true" ]] && echo "--allow-fixture-origins") \
        >/dev/null 2>&1
      rc=$?
      set -e

      if [[ -f "${art_file}" ]] && command -v jq >/dev/null 2>&1; then
        score="$(jq -r '.policy.score // 0' "${art_file}")"
        grade="$(jq -r '.policy.grade // "F"' "${art_file}")"
        min_score="$(jq -r '.policy.min_score // 75' "${art_file}")"
        readiness_pass="$(jq -r '.policy.readiness_pass // false' "${art_file}")"
        recipe_tested="$(jq -r '.evidence_scope.recipe_tested // false' "${art_file}")"
        client_tested="$(jq -r '.evidence_scope.client_tested // false' "${art_file}")"
        live_verified="$(jq -r '.evidence_scope.live_identity_verified // false' "${art_file}")"
        exercised_net="$(jq -r '.evidence_scope.exercised_network // "offline"' "${art_file}")"
        total_checks="$(jq -r '.checks | length' "${art_file}")"
        pass_checks="$(jq -r '[.checks[] | select(.status == "PASS")] | length' "${art_file}")"
        fail_checks="$(jq -r '[.checks[] | select(.status == "FAIL")] | length' "${art_file}")"

        result_label="✅ Passes"
        if [[ "${readiness_pass}" != "true" || "${rc}" -ne 0 ]]; then
          result_label="❌ Fails"
          FAILED=1
        fi

        TABLE_ROWS+=("| \`${manifest}\` | ${repo_cell} | ${commit_cell} | **${score}** (${grade}) | ${min_score} | ${result_label} |")

        check_rows="$(jq -r '.checks[] | "| `" + .check_id + "` | " + (if .status == "PASS" then "✅ `PASS`" elif .status == "FAIL" then "❌ `FAIL`" elif .status == "WARN" then "⚠️ `WARN`" else "⏭️ `" + .status + "`" end) + " | `" + .severity + "` | `" + (.points|tostring) + "/" + (.max_points|tostring) + "` | " + (.message | gsub("\\|"; "\\\\|")) + (if .status == "FAIL" and (.remediation // "") != "" then "<br>_Fix: " + (.remediation | gsub("\\|"; "\\\\|")) + "_" else "" end) + " |"' "${art_file}")"

        block="<details>
<summary>📍 ${manifest}: ${pass_checks}/${total_checks} checks passed (${fail_checks} failed) · scope: <code>${exercised_net}</code></summary>

| Check | Status | Severity | Points | Details |
| --- | --- | --- | ---: | --- |
${check_rows}

<sub>Evidence scope: <code>recipe_tested=${recipe_tested}</code> · <code>client_tested=${client_tested}</code> · <code>live_identity_verified=${live_verified}</code></sub>
</details>"
        DETAILS_BLOCKS+=("${block}")
      else
        TABLE_ROWS+=("| \`${manifest}\` | ${repo_cell} | ${commit_cell} | - | 75 | ❌ Fail (exit ${rc}) |")
        FAILED=1
      fi
    else
      TABLE_ROWS+=("| \`${manifest}\` | ${repo_cell} | ${commit_cell} | Pending CLI release | 75 | ⏳ Metadata valid |")
    fi
  else
    TABLE_ROWS+=("| \`${manifest}\` | ${repo_cell} | ${commit_cell} | 0 (F) | 75 | ❌ Fail (schema/validation) |")
    FAILED=1
  fi
done

if [[ -z "${FIRST_GH_REPO}" ]]; then
  FIRST_GH_REPO="agentnameservice/ans-gateway-auth"
fi

WORKFLOW_TEMPLATE='# ANS Readiness Check: validates and scores ans.json / ans.yaml on every PR and push.
# - Read-only token (contents: read), no secrets, checkout credentials not persisted.
# - Pins the official ans-cli release and verifies SHA-256 against checksums.txt.
name: ANS Readiness Check

on:
  push:
    branches: [main]
  pull_request:
  workflow_dispatch:

permissions:
  contents: read

concurrency:
  group: ans-readiness-${{ github.ref }}
  cancel-in-progress: true

jobs:
  readiness:
    name: ANS Readiness Check
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: agentnameservice/ans-connectors@main
        with:
          recipe: auto
          profile: pr
          min-score: "75"
          fail-on-severity: critical'

render_summary_markdown() {
  echo "<!-- ans-readiness-check -->"
  if [[ "${FAILED}" -eq 0 && "${HAS_SCORES}" -eq 1 ]]; then
    echo "## ✅ ANS readiness check passed"
    echo ""
    echo "All discovered connector recipes cleared the 75-point offline readiness threshold and hard policy gates. No readiness changes are needed before maintainer review."
  elif [[ "${FAILED}" -eq 0 ]]; then
    echo "## ✅ ANS recipe validation passed"
    echo ""
    echo "All discovered connector recipes passed schema and metadata validation. Automated readiness scoring activates once a tagged \`ans-sdk-go\` release ships \`ans-cli readiness\`."
  else
    echo "## ❌ ANS readiness check failed"
    echo ""
    echo "One or more connector recipes failed validation, a hard policy gate, or the 75-point threshold. Expand the check breakdown below for field-level fixes."
  fi
  echo ""
  echo "| Recipe | Source repository | Pinned commit | Score | Needed | Result |"
  echo "| --- | --- | --- | ---: | ---: | --- |"
  for row in "${TABLE_ROWS[@]}"; do
    echo "${row}"
  done

  if [[ "${#DETAILS_BLOCKS[@]}" -gt 0 ]]; then
    echo ""
    for block in "${DETAILS_BLOCKS[@]}"; do
      echo "${block}"
      echo ""
    done
  fi

  local encoded_wf add_url
  if command -v jq >/dev/null 2>&1; then
    encoded_wf="$(urlencode "${WORKFLOW_TEMPLATE}")"
    add_url="https://github.com/${FIRST_GH_REPO}/new/main?filename=.github/workflows/ans-readiness.yml&value=${encoded_wf}"
  fi

  echo "### 🛡️ Add ANS Readiness Check to your repository (recommended)"
  echo ""
  echo "Keep this score from slipping: run the same pinned \`ans-cli readiness\` check on every pull request in your own repository."
  echo ""
  echo "- 📈 **Catch regressions early.** Schema, provenance, secret hygiene, and local SDK verification run automatically on every push."
  echo "- ⚡ **Faster review.** Fixes are verified in your CI before submitting to \`ans-connectors\`."
  echo "- 🔒 **Locked down.** \`contents: read\` only, no secrets, credentials not persisted, SHA-256 verified \`ans-cli\` releases."
  if [[ -n "${add_url:-}" ]]; then
    echo ""
    echo "**[➕ Add readiness workflow to ${FIRST_GH_REPO}](${add_url})**"
    echo ""
    echo "Opens GitHub's editor with \`.github/workflows/ans-readiness.yml\` pre-filled. Nothing changes until you review and commit."
  fi
  echo ""
  echo "<details>"
  echo "<summary>Copy the workflow or run ans-cli locally</summary>"
  echo ""
  echo "Save as \`.github/workflows/ans-readiness.yml\`:"
  echo ""
  echo '```yaml'
  echo "${WORKFLOW_TEMPLATE}"
  echo '```'
  echo ""
  echo "Or run locally with the official \`ans-cli\` once \`readiness\` ships in a tagged \`ans-sdk-go\` release (the current v0.2.0 release does not include it yet):"
  echo ""
  echo '```sh'
  echo "brew install agentnameservice/ans/ans-cli"
  echo "ans-cli readiness check --recipe ans.json"
  echo "ans-cli readiness doctor --recipe ans.json"
  echo '```'
  echo ""
  echo "</details>"
  echo ""
  echo "---"
  echo "<sub>Offline readiness verifies recipe structure, provenance, secret hygiene, and local SDK badge-binding fixtures; it does not attest live public DNS or ANS registration. · [Schema](https://github.com/agentnameservice/ans-connectors/blob/main/schemas/ans-readiness.v1.schema.json) · [Contributing](https://github.com/agentnameservice/ans-connectors/blob/main/CONTRIBUTING.md)</sub>"
}

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  render_summary_markdown >> "${GITHUB_STEP_SUMMARY}"
fi

if [[ -n "${SUMMARY_OUT_DIR:-}" ]]; then
  mkdir -p "${SUMMARY_OUT_DIR}"
  render_summary_markdown > "${SUMMARY_OUT_DIR}/comment.md"
  if [[ "${HAS_SCORES}" -eq 1 ]]; then
    cp -f "${ARTIFACTS_DIR}"/*.json "${SUMMARY_OUT_DIR}/" 2>/dev/null || true
  fi
fi

exit "${FAILED}"
