# SPDX-License-Identifier: Apache-2.0
"""Unit tests for scripts/render-pr-comment.py."""

import importlib.util
import unittest
from pathlib import Path

MODULE_PATH = Path(__file__).resolve().parent / "render-pr-comment.py"
SPEC = importlib.util.spec_from_file_location("render_pr_comment", MODULE_PATH)
render_pr_comment = importlib.util.module_from_spec(SPEC)
assert SPEC and SPEC.loader
SPEC.loader.exec_module(render_pr_comment)


class RenderPRCommentTest(unittest.TestCase):
    def test_state_a_metadata_only_suppresses_scores_badges_and_ci_links(self):
        summary = {
            "schema": "ans-connectors-pr-summary.v1",
            "mode": "metadata-only",
            "overall_pass": True,
            "cli_version": "",
            "public_action_ref": "",
            "recipes": [
                {
                    "path": "recipes/remote-mcp/acme/ans.yaml",
                    "ambiguous": False,
                    "metadata_valid": True,
                    "source_url": "https://github.com/acme/mcp-echo",
                    "source_ref": "a" * 40,
                    "github_repo": "acme/mcp-echo",
                    "allowlisted_fixture": False,
                }
            ],
        }
        out = render_pr_comment.render_comment(
            summary,
            head_sha="b" * 40,
            run_id="12345",
            run_url="https://github.com/agentnameservice/ans-connectors/actions/runs/12345",
            conclusion="success",
        )
        self.assertIn("<!-- ans-readiness-check -->", out)
        self.assertIn(f"<!-- ans-readiness-meta:head={'b'*40}:run=12345 -->", out)
        self.assertIn("## ANS Connector Recipe Validation Passed", out)
        self.assertIn("[acme/mcp-echo](https://github.com/acme/mcp-echo)", out)
        self.assertIn("[`aaaaaaa`](https://github.com/acme/mcp-echo/tree/" + "a" * 40 + ")", out)
        self.assertNotIn("ans-ready.svg", out)
        self.assertNotIn("Add pinned readiness workflow", out)
        self.assertNotIn("/100", out)
        self.assertIn("make validate", out)

    def test_state_b_full_readiness_multi_recipe_and_pinned_ci(self):
        summary = {
            "schema": "ans-connectors-pr-summary.v1",
            "mode": "full-readiness",
            "overall_pass": True,
            "cli_version": "v0.3.0",
            "public_action_ref": "c" * 40,
            "recipes": [
                {
                    "path": "recipes/remote-mcp/ans-gateway-auth-mcpecho/ans.json",
                    "ambiguous": False,
                    "metadata_valid": True,
                    "source_url": "https://github.com/agentnameservice/ans-gateway-auth",
                    "source_ref": "1" * 40,
                    "github_repo": "agentnameservice/ans-gateway-auth",
                    "allowlisted_fixture": True,
                    "readiness": {
                        "score": 100,
                        "grade": "A",
                        "min_score": 75,
                        "policy_pass": True,
                        "readiness_pass": True,
                        "evidence_scope": {
                            "recipe_tested": True,
                            "client_tested": False,
                            "live_identity_verified": False,
                            "exercised_network": "local-fixture",
                        },
                        "checks": [
                            {
                                "check_id": "RCP-001",
                                "status": "PASS",
                                "severity": "critical",
                                "points": 10,
                                "max_points": 10,
                                "message": "schema valid",
                                "remediation": "",
                            }
                        ],
                    },
                },
                {
                    "path": "recipes/remote-mcp/org-a/ans.json",
                    "ambiguous": False,
                    "metadata_valid": True,
                    "source_url": "https://github.com/org-a/mcp-a",
                    "source_ref": "2" * 40,
                    "github_repo": "org-a/mcp-a",
                    "allowlisted_fixture": False,
                    "readiness": {
                        "score": 95,
                        "grade": "A",
                        "min_score": 75,
                        "policy_pass": True,
                        "readiness_pass": True,
                        "evidence_scope": {
                            "recipe_tested": True,
                            "client_tested": False,
                            "live_identity_verified": False,
                            "exercised_network": "offline",
                        },
                        "checks": [],
                    },
                },
                {
                    "path": "recipes/remote-mcp/org-b/ans.yaml",
                    "ambiguous": False,
                    "metadata_valid": True,
                    "source_url": "https://github.com/org-b/mcp-b",
                    "source_ref": "3" * 40,
                    "github_repo": "org-b/mcp-b",
                    "allowlisted_fixture": False,
                    "readiness": {
                        "score": 90,
                        "grade": "A",
                        "min_score": 75,
                        "policy_pass": True,
                        "readiness_pass": True,
                        "evidence_scope": {
                            "recipe_tested": True,
                            "client_tested": False,
                            "live_identity_verified": False,
                            "exercised_network": "offline",
                        },
                        "checks": [],
                    },
                },
            ],
        }
        out = render_pr_comment.render_comment(summary)
        self.assertIn("## ANS Connector Readiness Check Passed", out)
        self.assertIn("**95/100** (A, min 75)", out)
        self.assertIn("Add pinned readiness workflow to `org-a/mcp-a`", out)
        self.assertIn("Add pinned readiness workflow to `org-b/mcp-b`", out)
        self.assertNotIn("Add pinned readiness workflow to `agentnameservice/ans-gateway-auth`", out)
        self.assertIn("agentnameservice/ans-connectors@" + "c" * 40, out)
        self.assertIn('cli-version: "v0.3.0"', out)
        self.assertIn("ans-ready.svg", out)

    def test_state_b_suppresses_ci_workflow_when_ref_is_mutable_main(self):
        summary = {
            "schema": "ans-connectors-pr-summary.v1",
            "mode": "full-readiness",
            "overall_pass": True,
            "cli_version": "v0.3.0",
            "public_action_ref": "main",
            "recipes": [
                {
                    "path": "recipes/remote-mcp/acme/ans.json",
                    "ambiguous": False,
                    "metadata_valid": True,
                    "source_url": "https://github.com/acme/mcp",
                    "source_ref": "a" * 40,
                    "github_repo": "acme/mcp",
                    "allowlisted_fixture": False,
                    "readiness": {
                        "score": 100,
                        "grade": "A",
                        "min_score": 75,
                        "policy_pass": True,
                        "readiness_pass": True,
                        "evidence_scope": {"recipe_tested": True},
                        "checks": [],
                    },
                }
            ],
        }
        out = render_pr_comment.render_comment(summary)
        self.assertNotIn("Add pinned readiness workflow", out)
        self.assertNotIn("@main", out)

    def test_state_b_execution_error_does_not_downgrade_to_metadata_only(self):
        summary = {
            "schema": "ans-connectors-pr-summary.v1",
            "mode": "full-readiness",
            "overall_pass": False,
            "cli_version": "v0.2.0",
            "public_action_ref": "",
            "recipes": [
                {
                    "path": "recipes/remote-mcp/acme/ans.json",
                    "ambiguous": False,
                    "metadata_valid": True,
                    "source_url": "https://github.com/acme/mcp",
                    "source_ref": "a" * 40,
                    "github_repo": "acme/mcp",
                    "allowlisted_fixture": False,
                    "readiness_error": "ans-cli binary does not support readiness",
                    "readiness_exit_code": 2,
                }
            ],
        }
        out = render_pr_comment.render_comment(summary)
        self.assertIn("## ANS Connector Readiness Check Error", out)
        self.assertIn("did not downgrade to metadata-only validation", out)
        self.assertIn("Error (exit 2)", out)
        self.assertNotIn("ans-ready.svg", out)


if __name__ == "__main__":
    unittest.main()
