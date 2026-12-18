<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Recipe Schema (`ans-readiness.v1`)

`schemas/ans-readiness.v1.schema.json` defines the versioned metadata contract for ANS connector recipes.

## Dialect and validator

- **JSON Schema dialect:** Draft 2020-12 (`https://json-schema.org/draft/2020-12/schema`).
- **Validator:** `github.com/google/jsonschema-go/jsonschema` (pinned in `go.mod`), combined with strict parsing and semantic validation in `internal/recipe`.
- **Canonical format:** `ans.json` (UTF-8, stable key order, LF line endings). `ans.yaml` is an accepted equivalent input format that normalizes identically.
- **Ambiguity rule:** A directory may contain at most one auto-detected root manifest (`ans.json` or `ans.yaml`). If both are present, callers must pass an explicit file path.

## Versioning and extension policy

- `schema_version` is a strict literal (`ans-readiness.v1`). Unknown versions are rejected.
- `additionalProperties: false` is enforced on every object. New fields require a reviewed schema update coordinated with `ans-sdk-go`.
- Breaking changes require a new schema version (`ans-readiness.v2`), not silent mutation of `v1`.
- Semantic readiness checks, security policy, and scoring live in `ans-sdk-go` (`ans-cli readiness`), not in this repository. The SDK embeds a pinned release copy of the schema rather than fetching a mutable file from GitHub.

## Semantic rules enforced beyond JSON Schema

The schema validator is paired with `internal/recipe` semantic checks that reject:

1. Duplicate keys in JSON or YAML, YAML aliases/anchors/merge keys (`<<`), and unsafe YAML tags.
2. Input size (> 64 KiB) or nesting depth (> 16) overflow.
3. Mutable or unresolved `source.ref` values on submitted recipes (must be a 40-character lowercase hex Git commit SHA; `UNRESOLVED` is permitted only in starter templates).
4. Credential-bearing URLs, non-HTTPS URLs, URLs with query/fragment components on endpoints, and private/loopback/link-local hosts.
5. Reserved test domains (`*.example`, `*.example.com`, `*.invalid`, `*.test`, `localhost`) on submitted live recipes, unless explicitly validated under maintainer-controlled fixture configuration (`evidence.network: "local-fixture"`).
6. Path traversal (`..`), absolute paths, backslashes, or symlink escapes in `source.path`.
7. Shell command syntax or secret-like values in `tests.*`, `evidence.secrets_env`, or metadata fields.
8. Missing `package` when `ans.install.method == "sdk"` or missing `binary` when `ans.install.method == "cli"`.
