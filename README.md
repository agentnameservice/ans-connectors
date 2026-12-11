<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# ANS Connectors

Connectors and reproducible integration recipes for integrating Agent Name Service (ANS) into other tools and platforms.

The [ANS specifications](https://github.com/agentnameservice/ans-spec) describe the protocols that connectors integrate with. To contribute a connector or recipe, see [Contributing](CONTRIBUTING.md).

## Start Here

1. **Run the first remote MCP recipe locally** (no production account, domain, or live registration required):
   ```sh
   make validate
   make demo
   make test
   ```
   See [recipes/remote-mcp/ans-gateway-auth-mcpecho/README.md](recipes/remote-mcp/ans-gateway-auth-mcpecho/README.md) for pinned provenance, expected output, and local-fixture limitations.
2. **Author a new remote MCP recipe** starting from [templates/remote-mcp/](templates/remote-mcp/README.md) and the versioned schema in [schemas/ans-readiness.v1.schema.json](schemas/ans-readiness.v1.schema.json).
3. **Import and validate metadata deterministically** from a clean local Git checkout:
   ```sh
   go run ./cmd/ans-recipe-import \
     --source <path-to-clean-checkout> \
     --output recipes/remote-mcp/<your-connector>/ans.json
   ```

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
