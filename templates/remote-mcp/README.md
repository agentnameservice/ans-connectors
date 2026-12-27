<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Remote MCP Connector Starter Template

Use this template to author a pre-registration or submitted ANS connector recipe for a remote MCP service using `STREAMABLE-HTTP`.

## Files in this template

- `ans.json` — canonical JSON starter manifest.
- `ans.yaml.example` — equivalent YAML starter manifest. It uses the `.example` suffix so a directory does not contain both `ans.json` and `ans.yaml` simultaneously. Both files normalize to identical canonical JSON.

## Placeholders vs. submitted recipes

This starter template intentionally uses explicit placeholders:

- `source.ref: "UNRESOLVED"` — valid only in starter templates and pre-import source drafts. Never invent or self-reference a Git commit hash.
- `example.org` domains — valid only in starter templates (or maintainer-controlled `local-fixture` test harnesses).

A submitted recipe under `recipes/` must replace all placeholders with a real public source URL, an immutable 40-character lowercase Git commit SHA resolved from a clean checkout, and real endpoint/identity declarations (or explicitly documented `local-fixture` test origins).

## Prerequisites

- Go 1.25+ (Go 1.26 recommended for `ans-gateway-auth` examples) for running the local importer and Go SDK verification tests.
- No ANS production account, live agent ID, or public DNS registration is required for pre-registration readiness.

## Non-Go projects (CLI / API path)

Non-Go projects do not need to rewrite their service or client in Go. Declare the pinned official `ans-cli` release under `ans.install`:

```json
"install": {
  "method": "cli",
  "binary": "ans-cli",
  "version": "v0.2.0",
  "docs_url": "https://github.com/agentnameservice/ans-sdk-go/releases/tag/v0.2.0"
}
```

Official `ans-cli` release archives (darwin/linux/windows amd64 and arm64) include `checksums.txt` for reproducible installation.

## Allowlisted `tests` step identifiers

Recipe manifests never contain shell commands. Use named, allowlisted identifiers:

- `tests.setup`: `local-loopback-tls-mcpecho`, `local-loopback-tls-mcp`, `manual-pre-registration`, `cli-pre-registration`
- `tests.verify`: `ans-sdk-go-verify-server-tls-hook`, `ans-cli-verify-offline`, `ans-sdk-verify-server`
- `tests.connect`: `mcp-streamable-http-echo`, `mcp-streamable-http-call`, `mcp-initialize-readonly`

## Import and validate locally

1. Copy `ans.json` (or rename `ans.yaml.example` to `ans.yaml`) into the root of your clean reviewed Git checkout.
2. Replace project, source, identity, and endpoint values. Keep `source.ref` as `"UNRESOLVED"` while authoring in your source commit.
3. Commit your changes in your source checkout, then import into `ans-connectors`:

```sh
go run ./cmd/ans-recipe-import \
  --source <path-to-clean-checkout> \
  --output recipes/remote-mcp/<your-connector>/ans.json
```

4. Validate the generated recipe:

```sh
go run ./cmd/ans-recipe-import \
  --validate recipes/remote-mcp/<your-connector>/ans.json
```

5. Optional CI check in your own repository (once a tagged `ans-sdk-go` release ships `ans-cli readiness`):

```yaml
- uses: agentnameservice/ans-connectors@<pinned-commit-or-tag>
  with:
    recipe: auto
    profile: pr
    min-score: "75"
    cli-version: "<pinned-ans-cli-release-tag>"
```
