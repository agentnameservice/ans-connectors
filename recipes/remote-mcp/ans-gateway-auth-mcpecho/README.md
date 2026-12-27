<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Remote MCP Recipe: `ans-gateway-auth` MCP Echo (Local Fixture)

This recipe demonstrates the core ANS connector flow for a remote Model Context Protocol (MCP) service over `STREAMABLE-HTTP`:

1. **Discover and connect** to a remote MCP endpoint (`https://mcpecho.fixture.ans.example/mcp` routed over loopback).
2. **Verify peer identity before sending application data** using `github.com/agentnameservice/ans-sdk-go` `v0.2.0` (`verify.NewAnsVerifier`, `VerifyServer`, `CertIdentityFromX509`, `FailClosed`, and `WithTrustedRADomains`) inside `tls.Config.VerifyConnection`.
3. **Act only on verified peers**: initialize a real MCP session (`github.com/modelcontextprotocol/go-sdk` `v1.9.0`) and invoke the harmless read-only `echo` tool. When the peer's certificate fingerprint, host, PKI chain, badge status, DNS record, or transparency log origin fails verification, the TLS handshake aborts and **zero application HTTP requests** reach the server.

## Scope and limitations (important)

- **Evidence scope:** `recipe_tested`, `client_tested` (`local-fixture`). **Not** `live_identity_verified`.
- **Simulated registry evidence:** This harness generates an ephemeral in-memory ECDSA P-256 CA and server certificate, and uses `ans-sdk-go`'s exported mock DNS and transparency log clients pinned to `tlog.fixture.ans.example`.
- **What this proves:** Real TLS chain/hostname verification + real `ans-sdk-go v0.2.0` badge-to-certificate binding before application data + real MCP Streamable HTTP initialization and tool invocation, with zero-request fail-closed proof on denied peers.
- **What this does NOT prove:** Live public DNS ownership, an active public ANS registration, a signed SCITT transparency log proof, a Readiness Check score, or full ANS-6 conformance.
- **Upstream fixture boundary:** Modeled on the harmless `echo` path of `agentnameservice/ans-gateway-auth` (`examples/mcpecho/main.go` at `b734752a2aa336fd4eaf2842d7c7067c9b3d6c2a`). The upstream gateway demo's `secret` tool is intentionally omitted, and forwarded `X-ANS-Name` headers are neither trusted nor forged.
- **Why `tls.Config.VerifyConnection` instead of `ans.AgentClient.Do`:** In `ans-sdk-go v0.2.0`, `ans.AgentClient.Do` verifies the peer certificate after receiving the HTTP response. Running `VerifyServer` inside `tls.Config.VerifyConnection` guarantees fail-closed verification before any MCP request bytes leave the client.

## Pinned versions and provenance

| Component | Pin |
| --- | --- |
| Upstream MCP source | `https://github.com/agentnameservice/ans-gateway-auth` @ `b734752a2aa336fd4eaf2842d7c7067c9b3d6c2a` (`examples/mcpecho`) |
| ANS Go SDK | `github.com/agentnameservice/ans-sdk-go` `v0.2.0` |
| MCP Go SDK | `github.com/modelcontextprotocol/go-sdk` `v1.9.0` |
| YAML parser | `go.yaml.in/yaml/v3` `v3.0.6` |
| JSON Schema validator | `github.com/google/jsonschema-go` `v0.4.3` |
| Go toolchain | Go 1.25+ (tested on Go 1.26.4) |

## Prerequisites

- Go 1.25 or newer (`go version`).
- No ANS production credentials, hosted RA account, public domain, or external DNS/network calls are required after Go module download.

## Run from a clean checkout

```sh
# 1. Validate schema, starter templates, fixtures, and this recipe
make validate

# 2. Run the interactive positive + negative MCP verification demo
make demo

# 3. Run the full test suite (schema, importer, positive MCP, 12 fail-closed negative cases)
make test
```

## Expected demo output

```text
=== ANS Connectors — Local Remote MCP Verification Demo ===
Scope:      local-fixture (ephemeral CA + mock DNS/TLog; NOT live public ANS identity)
...
[1/2] POSITIVE CASE — Verified peer before MCP request
  ANS outcome:   VERIFIED
  Peer host:     mcpecho.fixture.ans.example
  MCP tools:     1 (echo)
  MCP response:  "hello from verified ANS client"
  HTTP requests: 6

[2/2] NEGATIVE CASE — Changed peer certificate rejected before application data
  ANS outcome:   FINGERPRINT_MISMATCH
  HTTP requests: 0 (zero application bytes sent)
  Result:        PASS (fail-closed pre-send gate enforced)
```

## Cleanup

All keys, certificates, and listeners are ephemeral and in-memory only. No files, keys, or background processes remain after `make demo` or `make test` exits.

## Catalog handoff preview (`awesome-ans`)

Once accepted in `ans-connectors`, this recipe can optionally be linked from `agentnameservice/awesome-ans` through normal human review using canonical stable identifiers:

- **Project ID:** `github:agentnameservice/ans-gateway-auth`
- **Child ID:** `github:agentnameservice/ans-gateway-auth:path:examples/mcpecho`
- **Recipe path:** `recipes/remote-mcp/ans-gateway-auth-mcpecho/ans.json`
- **Evidence scope:** `recipe_tested`, `client_tested` (local fixture; not live identity)
