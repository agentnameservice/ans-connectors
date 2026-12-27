# SPDX-License-Identifier: Apache-2.0
"""Mocked unit tests for scripts/invite-blog-post.py in ans-connectors."""

import importlib.util
import unittest
from pathlib import Path

MODULE_PATH = Path(__file__).resolve().parent / "invite-blog-post.py"
SPEC = importlib.util.spec_from_file_location("invite_blog_post", MODULE_PATH)
mod = importlib.util.module_from_spec(SPEC)
assert SPEC and SPEC.loader
SPEC.loader.exec_module(mod)


class MockClient:
    def __init__(self, pr, files, comments=None):
        self.pr = pr
        self.files = files
        self.comments = comments or []
        self.posted = []

    def get_pull(self, _n):
        return self.pr

    def get_pull_files(self, _n):
        return self.files

    def get_issue_comments(self, _n):
        return self.comments

    def create_issue_comment(self, n, body):
        self.posted.append((n, body))
        return {"id": 999}


def make_pr(**overrides):
    base = {
        "number": 42,
        "merged": True,
        "merged_at": "2027-01-10T12:00:00Z",
        "title": "feat(recipes): add acme remote mcp recipe",
        "user": {"login": "alice-dev", "type": "User"},
        "base": {"ref": "main", "repo": {"full_name": "agentnameservice/ans-connectors"}},
    }
    base.update(overrides)
    return base


class InviteBlogPostTest(unittest.TestCase):
    def test_eligible_fork_pr_posts_once_with_exact_prd_copy(self):
        client = MockClient(
            make_pr(),
            [
                {"filename": "recipes/remote-mcp/acme/ans.json", "status": "added"},
                {"filename": "recipes/remote-mcp/acme-two/ans.yaml", "status": "added"},
            ],
        )
        res = mod.process_pr(client, 42, send=True, enabled=True)
        self.assertEqual(res["status"], "sent")
        self.assertEqual(len(client.posted), 1)
        body = client.posted[0][1]
        self.assertIn("<!-- ans-blog-invite:v1:agentnameservice/ans-connectors#42 -->", body)
        self.assertIn("Thanks for contributing to ANS, @alice-dev! Your connector recipe has been merged.", body)
        self.assertIn("https://ansinfo.ai/blog/submit/?repo=ans-connectors&pr=42", body)
        self.assertEqual(body.count("@alice-dev"), 1)

    def test_default_off_dry_run_never_posts(self):
        client = MockClient(make_pr(), [{"filename": "recipes/remote-mcp/acme/ans.json", "status": "added"}])
        res = mod.process_pr(client, 42, send=True, enabled=False)
        self.assertEqual(res["status"], "dry-run")
        self.assertEqual(len(client.posted), 0)

    def test_skips_unmerged_bot_revert_non_default_and_unrelated(self):
        for pr, files in [
            (make_pr(merged=False, merged_at=None), [{"filename": "recipes/a/ans.json", "status": "added"}]),
            (make_pr(user={"login": "dependabot[bot]", "type": "Bot"}), [{"filename": "recipes/a/ans.json", "status": "added"}]),
            (make_pr(title="Revert \"feat: add recipe\""), [{"filename": "recipes/a/ans.json", "status": "added"}]),
            (make_pr(base={"ref": "dev", "repo": {"full_name": "agentnameservice/ans-connectors"}}), [{"filename": "recipes/a/ans.json", "status": "added"}]),
            (make_pr(), [{"filename": "README.md", "status": "modified"}]),
            (make_pr(), [{"filename": "templates/remote-mcp/ans.json", "status": "added"}]),
        ]:
            client = MockClient(pr, files)
            res = mod.process_pr(client, 42, send=True, enabled=True)
            self.assertEqual(res["status"], "skip")
            self.assertEqual(len(client.posted), 0)

    def test_ambiguous_update_requires_maintainer_confirmation(self):
        client = MockClient(make_pr(), [{"filename": "recipes/remote-mcp/acme/ans.json", "status": "modified"}])
        res = mod.process_pr(client, 42, send=True, enabled=True, confirm_ambiguous=False)
        self.assertEqual(res["status"], "ambiguous")
        self.assertEqual(len(client.posted), 0)

        res2 = mod.process_pr(client, 42, send=True, enabled=True, confirm_ambiguous=True)
        self.assertEqual(res2["status"], "sent")
        self.assertEqual(len(client.posted), 1)

    def test_dedup_ignores_human_marker_and_blocks_bot_duplicate_across_versions(self):
        human_comment = {
            "user": {"login": "someone", "type": "User"},
            "body": "<!-- ans-blog-invite:v1:agentnameservice/ans-connectors#42 -->",
        }
        client = MockClient(make_pr(), [{"filename": "recipes/a/ans.json", "status": "added"}], [human_comment])
        res = mod.process_pr(client, 42, send=True, enabled=True)
        self.assertEqual(res["status"], "sent")

        bot_v0 = {
            "user": {"login": "github-actions[bot]", "type": "Bot"},
            "body": "<!-- ans-blog-invite:v0:agentnameservice/ans-connectors#42 -->",
        }
        client2 = MockClient(make_pr(), [{"filename": "recipes/a/ans.json", "status": "added"}], [bot_v0])
        res2 = mod.process_pr(client2, 42, send=True, enabled=True)
        self.assertEqual(res2["status"], "skipped")
        self.assertEqual(len(client2.posted), 0)


if __name__ == "__main__":
    unittest.main()
