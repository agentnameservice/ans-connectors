// SPDX-License-Identifier: Apache-2.0

// Command mcp-demo runs a reproducible, self-contained local demonstration of
// ANS peer verification before sending an MCP Streamable HTTP tool request.
//
// It uses an ephemeral loopback CA, a local MCP echo fixture modeled on
// agentnameservice/ans-gateway-auth/examples/mcpecho, and ans-sdk-go v0.2.0
// verify.NewAnsVerifier with mock DNS/TLog clients. All evidence is explicitly
// labeled as local-fixture scope, not live public ANS identity.
package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/agentnameservice/ans-connectors/internal/mcpfixture"
	"github.com/agentnameservice/ans-sdk-go/models"
	"github.com/agentnameservice/ans-sdk-go/verify"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "demo failed: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	fmt.Println("=== ANS Connectors — Local Remote MCP Verification Demo ===")
	fmt.Printf("Scope:      local-fixture (ephemeral CA + mock DNS/TLog; NOT live public ANS identity)\n")
	fmt.Printf("Runtime:    %s (%s/%s)\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	fmt.Printf("SDK:        github.com/agentnameservice/ans-sdk-go v0.2.0\n")
	fmt.Printf("MCP SDK:    github.com/modelcontextprotocol/go-sdk v1.9.0\n")
	fmt.Printf("Source Pin: https://github.com/agentnameservice/ans-gateway-auth @ b734752a2aa336fd4eaf2842d7c7067c9b3d6c2a (examples/mcpecho)\n\n")

	ca, err := mcpfixture.NewEphemeralCA()
	if err != nil {
		return err
	}
	tlsCert, leaf, err := ca.IssueServerCert(mcpfixture.FixtureHost)
	if err != nil {
		return err
	}
	srv, err := mcpfixture.StartServer(tlsCert, leaf, nil)
	if err != nil {
		return err
	}
	defer func() { _ = srv.Close() }()

	ver := models.NewVersion(1, 0, 0)
	dnsRec := verify.AnsBadgeRecord{
		FormatVersion: "ans-badge1",
		Version:       &ver,
		URL:           mcpfixture.FixtureBadgeURL,
	}
	endpoint := fmt.Sprintf("https://%s:%s/mcp", mcpfixture.FixtureHost, srv.Port)

	// 1. Positive path: matching certificate fingerprint + ACTIVE badge.
	goodBadge := mcpfixture.NewFixtureBadge(
		mcpfixture.FixtureHost,
		mcpfixture.FixtureVersion,
		models.BadgeStatusActive,
		srv.Fingerprint.String(),
	)
	goodVerifier := mcpfixture.NewFixtureVerifier(
		verify.NewMockDNSResolver().WithRecords(mcpfixture.FixtureHost, []verify.AnsBadgeRecord{dnsRec}),
		verify.NewMockTransparencyLogClient().WithBadge(mcpfixture.FixtureBadgeURL, goodBadge),
		[]string{mcpfixture.FixtureTLogHost},
	)

	res, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
		ExpectedHost: mcpfixture.FixtureHost,
		ApprovedPort: srv.Port,
		RootCAs:      ca.Pool,
		Verifier:     goodVerifier,
		Timeout:      5 * time.Second,
	}, endpoint, "hello from verified ANS client")
	if err != nil {
		return fmt.Errorf("positive case failed: %w", err)
	}
	fmt.Println("[1/2] POSITIVE CASE — Verified peer before MCP request")
	fmt.Printf("  ANS outcome:   %s\n", mcpfixture.OutcomeName(res.Verification.Type))
	fmt.Printf("  Peer host:     %s\n", mcpfixture.FixtureHost)
	fmt.Printf("  MCP tools:     %d (echo)\n", res.ToolCount)
	fmt.Printf("  MCP response:  %q\n", res.EchoText)
	fmt.Printf("  HTTP requests: %d\n\n", srv.RequestCount())

	// 2. Negative path: changed certificate / mismatched fingerprint on fresh server.
	badCert, badLeaf, err := ca.IssueServerCert(mcpfixture.FixtureHost)
	if err != nil {
		return err
	}
	badSrv, err := mcpfixture.StartServer(badCert, badLeaf, nil)
	if err != nil {
		return err
	}
	defer func() { _ = badSrv.Close() }()

	badEndpoint := fmt.Sprintf("https://%s:%s/mcp", mcpfixture.FixtureHost, badSrv.Port)
	badRes, badErr := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
		ExpectedHost: mcpfixture.FixtureHost,
		ApprovedPort: badSrv.Port,
		RootCAs:      ca.Pool,
		Verifier:     goodVerifier, // Expects original srv.Fingerprint, NOT badSrv.Fingerprint
		Timeout:      5 * time.Second,
	}, badEndpoint, "must never be sent")
	if badErr == nil {
		return fmt.Errorf("negative case unexpectedly succeeded")
	}
	if badSrv.RequestCount() != 0 {
		return fmt.Errorf("negative case leaked %d application requests", badSrv.RequestCount())
	}

	outcomeName := "REJECTED"
	if badRes != nil && badRes.Verification != nil {
		outcomeName = mcpfixture.OutcomeName(badRes.Verification.Type)
	}
	fmt.Println("[2/2] NEGATIVE CASE — Changed peer certificate rejected before application data")
	fmt.Printf("  ANS outcome:   %s\n", outcomeName)
	fmt.Printf("  HTTP requests: %d (zero application bytes sent)\n", badSrv.RequestCount())
	fmt.Printf("  Result:        PASS (fail-closed pre-send gate enforced)\n")
	return nil
}
