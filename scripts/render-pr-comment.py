#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Trusted renderer for ANS Connector PR validation & readiness comments.

Reads a structured summary.json artifact produced by scripts/validate-pr-recipes.sh,
validates and sanitizes all untrusted fields, and renders a concise, neutral
GitHub-flavored Markdown comment or step summary.

Supports two explicit operating states:
  - State A ("metadata-only"): schema/metadata validation only; never renders
    fabricated scores, readiness badges, or unusable workflow install links.
  - State B ("full-readiness"): official ans-cli readiness score, policy gates,
    per-check breakdown, evidence scope, and (only when an immutable Action ref
    and pinned compatible CLI release are configured) installation instructions.
"""

import argparse
import json
import re
import sys
import urllib.parse
from pathlib import Path

MARKER = "<!-- ans-readiness-check -->"
GITHUB_SLUG_RE = re.compile(r"^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$")
HEX_SHA_RE = re.compile(r"^[0-9a-fA-F]{40}$")
SEMVER_TAG_RE = re.compile(r"^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?$")
IMMUTABLE_REF_RE = re.compile(
    r"^([0-9a-fA-F]{40}|v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?)$"
)
SAFE_PATH_RE = re.compile(r"^[A-Za-z0-9._/-]+$")
MAX_COMMENT_CHARS = 24000


def md_escape(value: str, limit: int = 300) -> str:
    text = str(value or "").replace("\r", " ").replace("\n", " ").strip()
    if len(text) > limit:
        text = text[: limit - 3] + "..."
    for ch, rep in (("\\", "\\\\"), ("|", "\\|"), ("<", "&lt;"), (">", "&gt;"), ("`", "'")):
        text = text.replace(ch, rep)
    return text


def safe_path(value: str) -> str:
    raw = str(value or "").strip()
    if SAFE_PATH_RE.match(raw) and ".." not in raw.split("/"):
        return raw
    return md_escape(raw, 120)


def format_repo_and_commit(recipe: dict) -> tuple[str, str, str]:
    slug = str(recipe.get("github_repo") or "").strip()
    src_url = str(recipe.get("source_url") or "").strip()
    src_ref = str(recipe.get("source_ref") or "").strip()

    if slug and GITHUB_SLUG_RE.match(slug):
        repo_cell = f"[{slug}](https://github.com/{slug})"
        if HEX_SHA_RE.match(src_ref):
            commit_cell = f"[`{src_ref[:7]}`](https://github.com/{slug}/tree/{src_ref})"
        elif src_ref:
            commit_cell = f"`{md_escape(src_ref, 24)}`"
        else:
            commit_cell = "-"
        return repo_cell, commit_cell, slug

    repo_cell = f"`{md_escape(src_url, 80)}`" if src_url else "-"
    commit_cell = f"`{md_escape(src_ref[:7] if HEX_SHA_RE.match(src_ref) else src_ref, 24)}`" if src_ref else "-"
    return repo_cell, commit_cell, ""


def build_pinned_workflow_yaml(action_ref: str, cli_version: str) -> str:
    return (
        "# ANS Readiness Check: validates and scores ans.json / ans.yaml on pull requests.\n"
        "# - Read-only token (contents: read), no secrets, credentials not persisted.\n"
        "# - Downloads the pinned ans-cli release and verifies SHA-256 against checksums.txt.\n"
        "name: ANS Readiness Check\n\n"
        "on:\n"
        "  push:\n"
        "    branches: [main]\n"
        "  pull_request:\n"
        "  workflow_dispatch:\n\n"
        "permissions:\n"
        "  contents: read\n\n"
        "concurrency:\n"
        "  group: ans-readiness-${{ github.ref }}\n"
        "  cancel-in-progress: true\n\n"
        "jobs:\n"
        "  readiness:\n"
        "    name: ANS Readiness Check\n"
        "    runs-on: ubuntu-latest\n"
        "    timeout-minutes: 10\n"
        "    steps:\n"
        "      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1\n"
        "        with:\n"
        "          persist-credentials: false\n"
        f"      - uses: agentnameservice/ans-connectors@{action_ref}\n"
        "        with:\n"
        "          recipe: auto\n"
        "          profile: pr\n"
        '          min-score: "75"\n'
        "          fail-on-severity: critical\n"
        f'          cli-version: "{cli_version}"'
    )


def validate_summary(data: object) -> dict:
    if not isinstance(data, dict):
        raise ValueError("summary payload must be a JSON object")
    mode = data.get("mode")
    if mode not in ("metadata-only", "full-readiness"):
        raise ValueError(f"unsupported summary mode: {mode!r}")
    recipes = data.get("recipes")
    if not isinstance(recipes, list):
        raise ValueError("summary 'recipes' must be a list")
    return data


def render_comment(
    summary: dict,
    *,
    head_sha: str = "",
    run_id: str = "",
    run_url: str = "",
    conclusion: str = "",
) -> str:
    summary = validate_summary(summary)
    mode = summary["mode"]
    recipes = summary["recipes"]
    overall_pass = bool(summary.get("overall_pass", False))

    action_ref = str(summary.get("public_action_ref") or "").strip()
    cli_version = str(summary.get("cli_version") or "").strip()
    can_recommend_public_ci = (
        mode == "full-readiness"
        and bool(IMMUTABLE_REF_RE.match(action_ref))
        and bool(SEMVER_TAG_RE.match(cli_version))
    )

    lines: list[str] = [MARKER]
    if head_sha or run_id:
        safe_sha = head_sha if HEX_SHA_RE.match(head_sha) else ""
        safe_run = run_id if run_id.isdigit() else ""
        lines.append(f"<!-- ans-readiness-meta:head={safe_sha}:run={safe_run} -->")

    # 1. Did my recipe pass?
    if mode == "metadata-only":
        if overall_pass:
            lines.append("## ANS Connector Recipe Validation Passed")
            lines.append("")
            lines.append(
                "All discovered recipe manifests passed `ans-readiness.v1` schema and metadata validation. "
                "Semantic readiness scoring is not active yet because no published `ans-sdk-go` release includes `ans-cli readiness`."
            )
        else:
            lines.append("## ANS Connector Recipe Validation Failed")
            lines.append("")
            lines.append(
                "One or more recipe manifests failed `ans-readiness.v1` schema or metadata validation. "
                "Review the required fixes below and push an update."
            )
    else:
        has_exec_error = any(r.get("readiness_error") for r in recipes)
        if overall_pass:
            lines.append("## ANS Connector Readiness Check Passed")
            lines.append("")
            lines.append(
                "All discovered recipe manifests passed metadata validation, hard policy gates, and the offline readiness threshold."
            )
        elif has_exec_error:
            lines.append("## ANS Connector Readiness Check Error")
            lines.append("")
            lines.append(
                "Configured readiness execution failed for one or more recipes. "
                "This run did not downgrade to metadata-only validation; inspect the diagnostics below."
            )
        else:
            lines.append("## ANS Connector Readiness Check Failed")
            lines.append("")
            lines.append(
                "One or more recipe manifests failed metadata validation, a hard policy gate, or the minimum readiness score. "
                "Expand the check details below for specific fixes."
            )

    lines.append("")

    # Concise summary table
    if not recipes:
        lines.append("No `ans.json` or `ans.yaml` recipe manifests were found under `recipes/`.")
    elif mode == "metadata-only":
        lines.append("| Recipe | Source repository | Pinned commit | Metadata validation |")
        lines.append("| --- | --- | --- | --- |")
        for rec in recipes:
            path = safe_path(rec.get("path", ""))
            repo_cell, commit_cell, _ = format_repo_and_commit(rec)
            if rec.get("ambiguous"):
                status = "FAIL (ambiguous: both ans.json and ans.yaml)"
            elif rec.get("metadata_valid"):
                status = "PASS"
            else:
                status = "FAIL"
            lines.append(f"| `{path}` | {repo_cell} | {commit_cell} | {status} |")
    else:
        lines.append("| Recipe | Source repository | Pinned commit | Metadata | Readiness score | Result |")
        lines.append("| --- | --- | --- | --- | ---: | --- |")
        for rec in recipes:
            path = safe_path(rec.get("path", ""))
            repo_cell, commit_cell, _ = format_repo_and_commit(rec)
            if rec.get("ambiguous"):
                lines.append(f"| `{path}` | - | - | FAIL (ambiguous) | - | FAIL |")
                continue
            if not rec.get("metadata_valid"):
                lines.append(f"| `{path}` | {repo_cell} | {commit_cell} | FAIL | - | FAIL |")
                continue
            if rec.get("readiness_error"):
                rc = rec.get("readiness_exit_code", 2)
                lines.append(f"| `{path}` | {repo_cell} | {commit_cell} | PASS | Error (exit {rc}) | ERROR |")
                continue
            rd = rec.get("readiness") or {}
            score = rd.get("score", 0)
            grade = md_escape(str(rd.get("grade", "F")), 4)
            min_score = rd.get("min_score", 75)
            passed = bool(rd.get("readiness_pass")) and bool(rd.get("policy_pass"))
            result = "PASS" if passed else "FAIL"
            lines.append(
                f"| `{path}` | {repo_cell} | {commit_cell} | PASS | **{score}/100** ({grade}, min {min_score}) | {result} |"
            )

    # 2. What was actually tested?
    lines.append("")
    lines.append("### What was tested")
    if mode == "metadata-only":
        lines.append(
            "- **Scope:** Offline `ans-readiness.v1` JSON Schema and strict JSON/YAML metadata validation "
            "(source provenance, 40-character commit pin, secret/credential hygiene, HTTPS endpoint, `STREAMABLE-HTTP` transport, and allowlisted test identifiers)."
        )
        lines.append(
            "- **Not tested in this mode:** Semantic readiness scoring (`ans-cli readiness`), live DNS/RA lookup, and live client connections."
        )
    else:
        lines.append(
            "- **Scope:** Offline `ans-readiness.v1` metadata validation plus official `ans-cli readiness check` "
            "(policy gates, scoring, and local SDK badge-binding fixture verification where applicable)."
        )
        lines.append(
            "- **Not tested in PR checks:** Live public DNS ownership, active ANS registration, or production endpoint probes."
        )

    # 3. What must I fix? + expandable details
    fixes: list[str] = []
    details_blocks: list[str] = []
    contributor_repos: list[str] = []
    passed_contributor_repos: list[str] = []

    for rec in recipes:
        path = safe_path(rec.get("path", ""))
        _, _, slug = format_repo_and_commit(rec)
        is_fixture = bool(rec.get("allowlisted_fixture", False))
        if slug and not is_fixture and slug not in contributor_repos:
            contributor_repos.append(slug)

        if rec.get("ambiguous"):
            fixes.append(f"- `{path}`: directory contains both `ans.json` and `ans.yaml`; keep only one manifest file.")
            continue
        if not rec.get("metadata_valid"):
            err = md_escape(str(rec.get("metadata_error") or "metadata validation failed"), 400)
            fixes.append(f"- `{path}`: {err}")
            continue
        if mode == "full-readiness":
            if rec.get("readiness_error"):
                err = md_escape(str(rec.get("readiness_error")), 400)
                fixes.append(f"- `{path}`: readiness execution failed ({err}).")
                continue
            rd = rec.get("readiness") or {}
            passed = bool(rd.get("readiness_pass")) and bool(rd.get("policy_pass"))
            if passed and slug and not is_fixture and slug not in passed_contributor_repos:
                passed_contributor_repos.append(slug)

            checks = rd.get("checks") or []
            pass_count = sum(1 for c in checks if c.get("status") == "PASS")
            fail_count = sum(1 for c in checks if c.get("status") == "FAIL")
            scope = rd.get("evidence_scope") or {}
            exercised = md_escape(str(scope.get("exercised_network") or "offline"), 40)
            recipe_tested = str(bool(scope.get("recipe_tested"))).lower()
            client_tested = str(bool(scope.get("client_tested"))).lower()
            live_verified = str(bool(scope.get("live_identity_verified"))).lower()

            for chk in checks:
                if chk.get("status") == "FAIL":
                    cid = md_escape(str(chk.get("check_id") or "CHECK"), 20)
                    msg = md_escape(str(chk.get("message") or ""), 220)
                    rem = md_escape(str(chk.get("remediation") or ""), 220)
                    fix_line = f"- `{path}` (`{cid}`): {msg}"
                    if rem:
                        fix_line += f" — Fix: {rem}"
                    fixes.append(fix_line)

            check_rows = []
            for chk in checks:
                cid = md_escape(str(chk.get("check_id") or ""), 20)
                st = md_escape(str(chk.get("status") or ""), 20)
                sev = md_escape(str(chk.get("severity") or ""), 20)
                pts = f"{chk.get('points', 0)}/{chk.get('max_points', 0)}"
                msg = md_escape(str(chk.get("message") or ""), 240)
                rem = md_escape(str(chk.get("remediation") or ""), 240)
                detail = msg + (f"<br>_Fix: {rem}_" if st == "FAIL" and rem else "")
                check_rows.append(f"| `{cid}` | `{st}` | `{sev}` | `{pts}` | {detail} |")

            if check_rows:
                block = [
                    "<details>",
                    f"<summary>{path}: {pass_count}/{len(checks)} checks passed ({fail_count} failed) · scope: <code>{exercised}</code></summary>",
                    "",
                    "| Check | Status | Severity | Points | Details |",
                    "| --- | --- | --- | ---: | --- |",
                    *check_rows,
                    "",
                    f"<sub>Evidence scope: <code>recipe_tested={recipe_tested}</code> · <code>client_tested={client_tested}</code> · <code>live_identity_verified={live_verified}</code></sub>",
                    "</details>",
                ]
                details_blocks.append("\n".join(block))

    if fixes:
        lines.append("")
        lines.append("### Required fixes")
        lines.extend(fixes)

    if details_blocks:
        lines.append("")
        lines.extend(details_blocks)

    # 4. How do I reproduce locally?
    lines.append("")
    lines.append("### Reproduce locally")
    first_path = safe_path(recipes[0].get("path", "recipes/remote-mcp/<name>/ans.json")) if recipes else "recipes/remote-mcp/<name>/ans.json"
    if mode == "metadata-only":
        lines.append("```sh")
        lines.append("make validate")
        lines.append(f"go run ./cmd/ans-recipe-import --validate {first_path}")
        lines.append("```")
    else:
        lines.append("```sh")
        lines.append("make validate")
        lines.append(f"ans-cli readiness check --recipe {first_path} --profile pr")
        lines.append(f"ans-cli readiness doctor --recipe {first_path}")
        lines.append("```")

    # 5. Next steps (strictly gated on actual release availability)
    lines.append("")
    lines.append("### Next steps")
    if not overall_pass:
        lines.append("- Address the items under **Required fixes** and push a new commit to re-run validation.")
    elif mode == "metadata-only":
        lines.append("- Metadata validation passed. No further automated checks are required before maintainer review.")
        lines.append(
            "- Full readiness scoring and reusable repository CI installation instructions will activate once an official "
            "`ans-sdk-go` release includes `ans-cli readiness`."
        )
    else:
        lines.append("- Readiness validation passed. A maintainer will review provenance, setup instructions, and evidence scope.")
        if can_recommend_public_ci:
            wf_yaml = build_pinned_workflow_yaml(action_ref, cli_version)
            encoded = urllib.parse.quote(wf_yaml, safe="")
            if contributor_repos:
                lines.append("- Optionally run this same pinned check in your own repository CI:")
                for slug in contributor_repos:
                    add_url = f"https://github.com/{slug}/new/main?filename=.github/workflows/ans-readiness.yml&value={encoded}"
                    lines.append(f"  - [Add pinned readiness workflow to `{slug}`]({add_url})")
            lines.append("")
            lines.append("<details>")
            lines.append("<summary>Pinned GitHub Actions workflow template</summary>")
            lines.append("")
            lines.append("```yaml")
            lines.append(wf_yaml)
            lines.append("```")
            lines.append("</details>")
        if passed_contributor_repos:
            lines.append("")
            lines.append("<details>")
            lines.append("<summary>Optional README badge (after merge)</summary>")
            lines.append("")
            lines.append("```markdown")
            lines.append("[![ANS Readiness](https://ansinfo.ai/badges/ans-ready.svg)](https://github.com/agentnameservice/ans-connectors)")
            lines.append("```")
            lines.append("</details>")

    lines.append("")
    lines.append("---")
    footer_parts = [
        "[Schema](https://github.com/agentnameservice/ans-connectors/blob/main/schemas/ans-readiness.v1.schema.json)",
        "[Contributing](https://github.com/agentnameservice/ans-connectors/blob/main/CONTRIBUTING.md)",
    ]
    if conclusion and run_url and run_url.startswith("https://github.com/"):
        footer_parts.insert(0, f"Workflow status: `{md_escape(conclusion, 32)}` ([run details]({run_url}))")
    lines.append("<sub>" + " · ".join(footer_parts) + "</sub>")

    rendered = "\n".join(lines) + "\n"
    if len(rendered) > MAX_COMMENT_CHARS:
        rendered = rendered[: MAX_COMMENT_CHARS - 80] + "\n\n_(Output truncated; see workflow run artifacts for full details.)_\n"
    return rendered


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--summary", required=True, help="Path to structured summary.json")
    parser.add_argument("--output", default="", help="Write rendered Markdown to this file instead of stdout")
    parser.add_argument("--head-sha", default="", help="Trusted PR head commit SHA")
    parser.add_argument("--run-id", default="", help="Trusted workflow run ID")
    parser.add_argument("--run-url", default="", help="Trusted workflow run HTML URL")
    parser.add_argument("--conclusion", default="", help="Trusted workflow run conclusion")
    args = parser.parse_args()

    try:
        raw = json.loads(Path(args.summary).read_text(encoding="utf-8"))
        rendered = render_comment(
            raw,
            head_sha=args.head_sha,
            run_id=args.run_id,
            run_url=args.run_url,
            conclusion=args.conclusion,
        )
    except Exception as exc:
        print(f"render-pr-comment error: {exc}", file=sys.stderr)
        return 1

    if args.output:
        Path(args.output).write_text(rendered, encoding="utf-8")
    else:
        sys.stdout.write(rendered)
    return 0


if __name__ == "__main__":
    sys.exit(main())
