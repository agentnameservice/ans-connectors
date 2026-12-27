<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Contributing

Sign off each commit with `git commit -s`. Follow the [ANS contribution guide](https://github.com/agentnameservice/.github/blob/main/CONTRIBUTING.md) for pull request titles, issue references, and disclosure of AI assistance.

The [project contribution policy](https://github.com/agentnameservice/governance/blob/main/CONTRIBUTING.md) sets out the review process. The [Code of Conduct](CODE_OF_CONDUCT.md) applies to all participants. Report vulnerabilities through the [security policy](SECURITY.md).

## Submitting a connector recipe

1. **Choose a supported profile:** v1 supports remote MCP services using `STREAMABLE-HTTP`. Non-Go projects can pin the official `ans-cli` release under `ans.install` (`method: "cli"`) without rewriting code in Go.
2. **Start from the template:** Copy `templates/remote-mcp/ans.json` (or rename `ans.yaml.example` to `ans.yaml`; do not place both in the same root directory) into your clean reviewed Git checkout. Keep `source.ref` set to `"UNRESOLVED"` while authoring in the source commit so you never fabricate a self-referential commit hash.
3. **Import and normalize locally:**
   ```sh
   go run ./cmd/ans-recipe-import \
     --source <path-to-clean-checkout> \
     --output recipes/remote-mcp/<your-connector>/ans.json
   ```
   The importer verifies the checkout is clean, resolves the exact 40-character commit SHA, cross-checks `source.url`, validates against `schemas/ans-readiness.v1.schema.json`, and writes deterministic canonical JSON atomically.
4. **Validate and test locally:**
   ```sh
   make validate
   make test
   ```
5. **Keep secrets and untrusted commands out of Git:**
   - Never commit private keys, certificates, API tokens, or credential-bearing URLs.
   - Reference required environment variables by name only in `evidence.secrets_env`.
   - Use only documented, allowlisted named identifiers in `tests.setup`, `tests.verify`, and `tests.connect` (never shell scripts or commands).
   - Ordinary PR CI runs read-only metadata validation (`make validate`) and does not execute submitted code, probe live endpoints, or register agents. Both `ans.json` and `ans.yaml` manifests are validated through the same strict Go parser (`cmd/ans-recipe-import`) and receive identical feedback.
   - Automated PR comments are posted by `.github/workflows/comment-readiness.yml` from the default branch once merged; until then (and whenever commenting is unavailable), validation results remain in the Actions job summary.
6. **State actual evidence scope honestly:**
   - Distinguish `recipe_tested`, `client_tested`, and `live_identity_verified`.
   - Pre-registration recipes do not require a live `identity.agent_id`, production credentials, or source-owned CI.
   - Local mock/fixture runs must be labeled as `local-fixture`, never as live public ANS identity.
7. **Open a pull request:**
   - Use a Conventional Commits title (for example, `feat(recipes): add <service> remote MCP recipe`).
   - Include a human DCO sign-off (`git commit -s`), honest testing commands/results, and an **AI assistance** disclosure naming any tools and models used.
   - Do not self-approve or bypass maintainer review.

## Optional catalog linking (`awesome-ans`)

Accepted recipes may optionally be linked in `agentnameservice/awesome-ans` through a separate reviewed PR using stable canonical identifiers:

- Project ID: `github:<owner>/<repo>`
- Monorepo child ID: `github:<owner>/<repo>:path:<case-preserving-path>`
- Accepted recipe path: `recipes/<profile>/<slug>/ans.json`

Listing in `awesome-ans` is optional and never automated from PR artifacts. Documentation-only projects may still list in `awesome-ans` without a recipe in `ans-connectors`.

## Licensing

Code, configuration, machine-readable interface definitions, and test material use [Apache-2.0](LICENSES/Apache-2.0.txt). Documentation and specifications use [CC BY 4.0](LICENSES/CC-BY-4.0.txt). Rights in contributed data use [CDLA-Permissive-2.0](https://cdla.dev/permissive-2-0/). Third-party material retains its applicable licenses and notices. [ANS Charter, section 7](https://github.com/agentnameservice/governance/blob/main/CHARTER.md#7-intellectual-property-policy)
