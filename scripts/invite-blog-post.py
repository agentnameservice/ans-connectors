#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Post-merge ANS community blog invitation classifier and publisher for ans-connectors.

Default-off and dry-run safe: live writes happen ONLY when --send is passed AND
ANS_BLOG_INVITE_ENABLED=true. Uses trusted GitHub API metadata only; never
executes contributor code or interpolates untrusted PR titles/bodies/diffs.
"""

import argparse
import json
import os
import re
import sys
import urllib.error
import urllib.request

EXPECTED_REPO = "agentnameservice/ans-connectors"
SHORT_REPO = "ans-connectors"
CONTRIBUTION_LABEL = "connector recipe"
RECIPE_PATH_RE = re.compile(r"^recipes/.+/(?:ans\.json|ans\.yaml)$")
BOT_LOGIN_RE = re.compile(r"\[bot\]$", re.IGNORECASE)
REVERT_TITLE_RE = re.compile(r"^revert\b", re.IGNORECASE)
SAFE_LOGIN_RE = re.compile(r"^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$")
INVITE_MARKER_PREFIX = f"<!-- ans-blog-invite:"


def build_marker(pr_number: int) -> str:
    return f"<!-- ans-blog-invite:v1:{EXPECTED_REPO}#{pr_number} -->"


def render_invitation(login: str, pr_number: int) -> str:
    if not SAFE_LOGIN_RE.match(login):
        raise ValueError(f"Unsafe GitHub login: {login!r}")
    if not isinstance(pr_number, int) or pr_number <= 0:
        raise ValueError(f"Invalid PR number: {pr_number!r}")

    guide_url = f"https://ansinfo.ai/blog/submit/?repo={SHORT_REPO}&pr={pr_number}"
    pr_url = f"https://github.com/{EXPECTED_REPO}/pull/{pr_number}"
    return (
        f"{build_marker(pr_number)}\n"
        f"Thanks for contributing to ANS, @{login}! Your {CONTRIBUTION_LABEL} has been merged. "
        f"You can now submit a community blog post about it.\n\n"
        "What did you build, and what would you do differently if you were starting today? "
        "Walk readers through one example they can run.\n\n"
        f"**[Start your article]({guide_url})** · [Submission guidelines](https://ansinfo.ai/blog/submit/)\n\n"
        f"Include [this pull request]({pr_url}) as your contribution and link to the code you tested. "
        "ANS maintainers review each article before publication.\n"
    )


def has_existing_bot_invite(comments: list[dict], pr_number: int) -> bool:
    needle = f"{EXPECTED_REPO}#{pr_number}"
    for comment in comments:
        user = comment.get("user") or {}
        if user.get("login") != "github-actions[bot]" or user.get("type") != "Bot":
            continue
        body = str(comment.get("body") or "")
        if INVITE_MARKER_PREFIX in body and needle in body:
            return True
    return False


def classify_pr(
    pr: dict,
    files: list[dict],
    *,
    default_branch: str = "main",
    confirm_ambiguous: bool = False,
) -> tuple[str, str]:
    base_repo = ((pr.get("base") or {}).get("repo") or {}).get("full_name", "")
    if base_repo.lower() != EXPECTED_REPO.lower():
        return "SKIP", f"base repo {base_repo!r} does not match {EXPECTED_REPO}"
    if (pr.get("base") or {}).get("ref") != default_branch:
        return "SKIP", f"target branch is not {default_branch}"
    if not pr.get("merged") or not pr.get("merged_at"):
        return "SKIP", "pull request was closed without merging"

    user = pr.get("user") or {}
    login = str(user.get("login") or "")
    if not login or user.get("type") == "Bot" or BOT_LOGIN_RE.search(login):
        return "SKIP", f"bot or missing author ({login!r})"
    if not SAFE_LOGIN_RE.match(login):
        return "SKIP", f"invalid author login ({login!r})"

    title = str(pr.get("title") or "")
    if REVERT_TITLE_RE.match(title):
        return "SKIP", "revert pull request"

    if not files:
        return "SKIP", "no changed files in pull request"

    added_recipes: list[str] = []
    modified_recipes: list[str] = []
    for f in files:
        filename = str(f.get("filename") or "")
        status = str(f.get("status") or "")
        if not RECIPE_PATH_RE.match(filename):
            continue
        if status == "added":
            added_recipes.append(filename)
        elif status in ("modified", "renamed"):
            modified_recipes.append(filename)

    if added_recipes:
        return "INVITE", f"added qualifying connector recipe(s): {', '.join(added_recipes[:3])}"
    if modified_recipes:
        if confirm_ambiguous:
            return "INVITE", f"maintainer-confirmed material update to recipe(s): {', '.join(modified_recipes[:3])}"
        return "AMBIGUOUS", f"modified existing recipe(s) ({', '.join(modified_recipes[:3])}); requires maintainer confirmation via replay"
    return "SKIP", "no qualifying recipe manifests under recipes/ were added or updated"


class GitHubApiClient:
    def __init__(self, token: str, timeout: int = 10):
        self.token = token
        self.timeout = timeout

    def _request(self, method: str, path: str, payload: dict | None = None):
        url = f"https://api.github.com{path}"
        headers = {
            "Accept": "application/vnd.github+json",
            "X-GitHub-Api-Version": "2022-11-28",
            "User-Agent": "ans-connectors-blog-invite",
        }
        if self.token:
            headers["Authorization"] = f"Bearer {self.token}"
        data = json.dumps(payload).encode("utf-8") if payload is not None else None
        if data is not None:
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        with urllib.request.urlopen(req, timeout=self.timeout) as resp:
            return json.loads(resp.read().decode("utf-8"))

    def get_pull(self, pr_number: int) -> dict:
        return self._request("GET", f"/repos/{EXPECTED_REPO}/pulls/{pr_number}")

    def get_pull_files(self, pr_number: int, max_pages: int = 10) -> list[dict]:
        all_files: list[dict] = []
        for page in range(1, max_pages + 1):
            batch = self._request("GET", f"/repos/{EXPECTED_REPO}/pulls/{pr_number}/files?per_page=100&page={page}")
            all_files.extend(batch)
            if len(batch) < 100:
                return all_files
        raise RuntimeError("PR file list exceeded 1000 files; refusing incomplete classification")

    def get_issue_comments(self, pr_number: int, max_pages: int = 10) -> list[dict]:
        all_comments: list[dict] = []
        for page in range(1, max_pages + 1):
            batch = self._request("GET", f"/repos/{EXPECTED_REPO}/issues/{pr_number}/comments?per_page=100&page={page}")
            all_comments.extend(batch)
            if len(batch) < 100:
                return all_comments
        raise RuntimeError("PR comment list exceeded 1000 comments; refusing duplicate risk")

    def create_issue_comment(self, pr_number: int, body: str) -> dict:
        return self._request("POST", f"/repos/{EXPECTED_REPO}/issues/{pr_number}/comments", {"body": body})


def process_pr(
    client,
    pr_number: int,
    *,
    send: bool = False,
    enabled: bool = False,
    confirm_ambiguous: bool = False,
    default_branch: str = "main",
) -> dict:
    pr = client.get_pull(pr_number)
    files = client.get_pull_files(pr_number)
    decision, reason = classify_pr(
        pr,
        files,
        default_branch=default_branch,
        confirm_ambiguous=confirm_ambiguous,
    )
    if decision != "INVITE":
        return {"status": decision.lower(), "reason": reason, "comment": None}

    comments = client.get_issue_comments(pr_number)
    if has_existing_bot_invite(comments, pr_number):
        return {"status": "skipped", "reason": "bot invitation already posted", "comment": None}

    login = pr["user"]["login"]
    body = render_invitation(login, pr_number)

    if not enabled or not send:
        return {
            "status": "dry-run",
            "reason": f"eligible ({reason}); live posting disabled or dry-run active",
            "comment": body,
        }

    client.create_issue_comment(pr_number, body)
    return {"status": "sent", "reason": reason, "comment": body}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pr", type=int, required=True, help="Merged pull request number")
    parser.add_argument("--send", action="store_true", help="Post comment if ANS_BLOG_INVITE_ENABLED=true")
    parser.add_argument("--confirm-ambiguous", action="store_true", help="Maintainer confirmation for material updates")
    args = parser.parse_args()

    enabled = os.environ.get("ANS_BLOG_INVITE_ENABLED", "false").lower() == "true"
    token = os.environ.get("GITHUB_TOKEN", "")
    client = GitHubApiClient(token)

    try:
        result = process_pr(
            client,
            args.pr,
            send=args.send,
            enabled=enabled,
            confirm_ambiguous=args.confirm_ambiguous,
        )
    except Exception as exc:
        print(f"invite-blog-post failed safely: {exc}", file=sys.stderr)
        return 0

    print(f"status={result['status']} reason={result['reason']}")
    if result["comment"] and result["status"] == "dry-run":
        print("--- DRY-RUN COMMENT PREVIEW ---")
        print(result["comment"])
    return 0


if __name__ == "__main__":
    sys.exit(main())
