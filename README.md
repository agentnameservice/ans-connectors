<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# ANS Connectors

Connectors and reproducible integration recipes for integrating Agent Name Service (ANS) into other tools and platforms.

The [ANS specifications](https://github.com/agentnameservice/ans-spec) describe the protocols that connectors integrate with. To contribute a connector or recipe, see [Contributing](CONTRIBUTING.md).

## Start Here

1. **Install `ans-cli`** from [agentnameservice/ans-sdk-go releases](https://github.com/agentnameservice/ans-sdk-go/releases):
   ```sh
   # Homebrew (macOS / Linux)
   brew install agentnameservice/ans/ans-cli

   # Or install from source (Go 1.25+)
   go install github.com/agentnameservice/ans-sdk-go/cmd/ans-cli@v0.2.0
   ```
   Official release archives for Linux, macOS, and Windows (`amd64` / `arm64`) include `checksums.txt` for SHA-256 verification.
2. **Run the first remote MCP recipe locally** (no production account, domain, or live registration required):
   ```sh
   make validate
   make demo
   make test
   ```
   See [recipes/remote-mcp/ans-gateway-auth-mcpecho/README.md](recipes/remote-mcp/ans-gateway-auth-mcpecho/README.md) for pinned provenance, expected output, and local-fixture limitations.
3. **Author a new remote MCP recipe** starting from [templates/remote-mcp/](templates/remote-mcp/README.md) and the versioned schema in [schemas/ans-readiness.v1.schema.json](schemas/ans-readiness.v1.schema.json).
4. **Import and validate metadata deterministically** from a clean local Git checkout:
   ```sh
   go run ./cmd/ans-recipe-import \
     --source <path-to-clean-checkout> \
     --output recipes/remote-mcp/<your-connector>/ans.json
   ```

### Submit with a coding agent

If you use a coding agent in your connector repository, paste this prompt to scaffold `ans.json`, validate it locally, and prepare a pull request:

```text
Read https://github.com/agentnameservice/ans-connectors/blob/main/templates/remote-mcp/ans.json
and https://github.com/agentnameservice/ans-connectors/blob/main/schemas/ans-readiness.v1.schema.json.
Create ans.json for this repository using our real pinned commit SHA and public STREAMABLE-HTTP MCP endpoint
(no secrets or placeholder values), validate it against the schema, and show me the diff before opening a PR
to agentnameservice/ans-connectors under recipes/remote-mcp/<name>/ans.json.
```

### README badge

Once your connector recipe is merged and passes readiness scoring in a release that ships `ans-cli readiness`, you can link back to it from your repository's README:

```markdown
[![ANS Readiness](https://ansinfo.ai/badges/ans-ready.svg)](https://github.com/agentnameservice/ans-connectors)
```

## GitHub Action (CI) and Operating States

This repository includes the reusable composite Action (`action.yml`) and two explicit CI operating states:

- **State A — Metadata validation only (current default):** While the latest published `ans-sdk-go` release (`v0.2.0`) does not yet ship `ans-cli readiness`, PR validation runs strict `ans-readiness.v1` schema and JSON/YAML metadata checks without fabricating readiness scores, badges, or unusable workflow install links.
- **State B — Full readiness evaluation:** Once an official `ans-sdk-go` release ships `ans-cli readiness` (or during local/isolated development using `cli-binary`), the reusable Action downloads the pinned `ans-cli_<version>_<os>_<arch>.tar.gz` release archive, verifies its SHA-256 digest against `checksums.txt`, checks that the binary supports `readiness`, and emits structured outputs (`score`, `grade`, `policy_pass`, `readiness_pass`, `findings_total`, `report_path`, `artifact_path`, `sarif_path`, `action_exit_code`, `comment_status`).

External repositories should only install the workflow below once a tagged `ans-sdk-go` release includes `ans-cli readiness` and both the Action reference and `cli-version` are pinned to immutable reviewed versions (never `@main` or `latest`):

```yaml
name: ANS Readiness Check
on:
  pull_request:
  push:
    branches: [main]

permissions:
  contents: read

jobs:
  readiness:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: agentnameservice/ans-connectors@<pinned-commit-sha-or-tag>
        with:
          recipe: auto
          profile: pr
          min-score: "75"
          fail-on-severity: critical
          cli-version: "<pinned-compatible-ans-cli-tag>"
```

Automated PR comments are published by a separate `workflow_run` job (`.github/workflows/comment-readiness.yml`) with `actions: read`, `contents: read`, and `pull-requests: write`. It renders comments on the trusted default branch from the structured `summary.json` artifact, verifies the PR head commit SHA before posting, and updates only its own bot-authored comment. Note: GitHub executes `workflow_run` workflows from the default branch, so end-to-end automated commenting activates once `.github/workflows/comment-readiness.yml` is merged to `main`; validation results are always visible in the Actions job summary.

## Repository layout

| Path | Purpose |
| --- | --- |
| `schemas/` | Versioned `ans-readiness.v1` JSON Schema (Draft 2020-12) and contract documentation. |
| `templates/remote-mcp/` | Starter `ans.json` and `ans.yaml.example` manifests with explicit placeholders and non-Go CLI guidance. |
| `recipes/remote-mcp/` | Reviewed, version-pinned connector recipes and reproducible setup docs. |
| `cmd/ans-recipe-import/` | Safe local metadata importer and strict schema/semantic validator (not a second `ans-cli`). |
| `cmd/mcp-demo/` | Self-contained loopback demonstration of TLS + `ans-sdk-go v0.2.0` verification before MCP requests. |
| `internal/recipe/` | Strict JSON/YAML parser, schema/semantic validator, and deterministic importer library. |
| `internal/mcpfixture/` | Controlled loopback TLS + MCP Streamable HTTP test harness and pre-application-data verifier. |
| `fixtures/recipes/` | Passing, minimal, and failing recipe test vectors. |

## Recipes vs. catalog listings and Readiness Check

- **This repository (`ans-connectors`)** holds reproducible connector recipes, starter templates, strict metadata import/validation, and runnable examples.
- **Semantic readiness checking (`ans-sdk-go`)** owns `ans-cli` and the upcoming `ans-cli readiness` checker and scoring contract. Published `ans-sdk-go v0.2.0` does not yet include the `readiness` subcommand; CI here validates schema, importer determinism, and trusted local fixtures without fabricating readiness scores.
- **Discovery index (`awesome-ans`)** is a separate, human-reviewed catalog. Existing ANS projects may list in `awesome-ans` without submitting a recipe here, and submitting a recipe here does not automatically enroll a project in any catalog.
- **Evidence boundaries:** Local fixture runs (`recipe_tested`, `client_tested`) prove TLS and SDK badge-binding behavior against ephemeral test credentials. They do not attest live public DNS ownership, active ANS registration (`live_identity_verified`), or ANS-6 compliance.

## Related repositories

- [ANS Specifications (`ans-spec`)](https://github.com/agentnameservice/ans-spec)
- [ANS Go SDK and CLI (`ans-sdk-go`)](https://github.com/agentnameservice/ans-sdk-go)
- [ANS Reference Implementation (`ans`)](https://github.com/agentnameservice/ans)
- [ANS Gateway Auth (`ans-gateway-auth`)](https://github.com/agentnameservice/ans-gateway-auth)
- [Awesome ANS (`awesome-ans`)](https://github.com/agentnameservice/awesome-ans)
