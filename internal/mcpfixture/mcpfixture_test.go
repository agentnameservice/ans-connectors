// SPDX-License-Identifier: Apache-2.0

package mcpfixture_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agentnameservice/ans-connectors/internal/mcpfixture"
	"github.com/agentnameservice/ans-sdk-go/models"
	"github.com/agentnameservice/ans-sdk-go/verify"
)

func setupPositiveFixture(t *testing.T) (*mcpfixture.EphemeralCA, *mcpfixture.Server, *verify.AnsVerifier, string) {
	t.Helper()
	ca, err := mcpfixture.NewEphemeralCA()
	if err != nil {
		t.Fatalf("new ca: %v", err)
	}
	tlsCert, leaf, err := ca.IssueServerCert(mcpfixture.FixtureHost)
	if err != nil {
		t.Fatalf("issue cert: %v", err)
	}
	srv, err := mcpfixture.StartServer(tlsCert, leaf, nil)
	if err != nil {
		t.Fatalf("start server: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	ver := models.NewVersion(1, 0, 0)
	dnsRec := verify.AnsBadgeRecord{
		FormatVersion: "ans-badge1",
		Version:       &ver,
		URL:           mcpfixture.FixtureBadgeURL,
	}
	badge := mcpfixture.NewFixtureBadge(
		mcpfixture.FixtureHost,
		mcpfixture.FixtureVersion,
		models.BadgeStatusActive,
		srv.Fingerprint.String(),
	)

	dns := verify.NewMockDNSResolver().WithRecords(mcpfixture.FixtureHost, []verify.AnsBadgeRecord{dnsRec})
	tlog := verify.NewMockTransparencyLogClient().WithBadge(mcpfixture.FixtureBadgeURL, badge)
	verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

	endpoint := fmt.Sprintf("https://%s:%s/mcp", mcpfixture.FixtureHost, srv.Port)
	return ca, srv, verifier, endpoint
}

func TestPositiveVerifiedMCPExchange(t *testing.T) {
	ca, srv, verifier, endpoint := setupPositiveFixture(t)

	res, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
		ExpectedHost: mcpfixture.FixtureHost,
		ApprovedPort: srv.Port,
		RootCAs:      ca.Pool,
		Verifier:     verifier,
		Timeout:      5 * time.Second,
	}, endpoint, "hello verified mcp")
	if err != nil {
		t.Fatalf("expected verified MCP call to succeed, got: %v", err)
	}
	if res.Verification == nil || res.Verification.Type != verify.OutcomeVerified {
		t.Fatalf("expected OutcomeVerified, got: %+v", res.Verification)
	}
	if res.EchoText != "hello verified mcp" {
		t.Fatalf("expected echoed text 'hello verified mcp', got %q", res.EchoText)
	}
	if res.ToolCount != 1 {
		t.Fatalf("expected 1 harmless tool (echo), got %d", res.ToolCount)
	}
	if srv.RequestCount() == 0 {
		t.Fatal("expected actual HTTP MCP requests to reach fixture server")
	}
}

func TestNegativeIdentityAndTLSCasesSendZeroRequests(t *testing.T) {
	ver := models.NewVersion(1, 0, 0)
	dnsRec := verify.AnsBadgeRecord{
		FormatVersion: "ans-badge1",
		Version:       &ver,
		URL:           mcpfixture.FixtureBadgeURL,
	}

	t.Run("wrong_cert_fingerprint", func(t *testing.T) {
		ca, srv, _, endpoint := setupPositiveFixture(t)
		wrongFP := "SHA256:0000000000000000000000000000000000000000000000000000000000000000"
		badge := mcpfixture.NewFixtureBadge(mcpfixture.FixtureHost, mcpfixture.FixtureVersion, models.BadgeStatusActive, wrongFP)
		dns := verify.NewMockDNSResolver().WithRecords(mcpfixture.FixtureHost, []verify.AnsBadgeRecord{dnsRec})
		tlog := verify.NewMockTransparencyLogClient().WithBadge(mcpfixture.FixtureBadgeURL, badge)
		verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

		res, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
		}, endpoint, "must-not-send")
		if err == nil {
			t.Fatal("expected fingerprint mismatch to fail")
		}
		if srv.RequestCount() != 0 {
			t.Fatalf("expected 0 application requests on denied peer, got %d", srv.RequestCount())
		}
		if res.Verification == nil || res.Verification.Type != verify.OutcomeFingerprintMismatch {
			t.Fatalf("expected OutcomeFingerprintMismatch, got %+v", res.Verification)
		}
	})

	t.Run("wrong_host", func(t *testing.T) {
		ca, err := mcpfixture.NewEphemeralCA()
		if err != nil {
			t.Fatal(err)
		}
		tlsCert, leaf, err := ca.IssueServerCert("other.fixture.ans.example")
		if err != nil {
			t.Fatal(err)
		}
		srv, err := mcpfixture.StartServer(tlsCert, leaf, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()

		badge := mcpfixture.NewFixtureBadge(mcpfixture.FixtureHost, mcpfixture.FixtureVersion, models.BadgeStatusActive, srv.Fingerprint.String())
		dns := verify.NewMockDNSResolver().WithRecords(mcpfixture.FixtureHost, []verify.AnsBadgeRecord{dnsRec})
		tlog := verify.NewMockTransparencyLogClient().WithBadge(mcpfixture.FixtureBadgeURL, badge)
		verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

		endpoint := fmt.Sprintf("https://%s:%s/mcp", mcpfixture.FixtureHost, srv.Port)
		_, err = mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
		}, endpoint, "must-not-send")
		if err == nil {
			t.Fatal("expected wrong host cert to fail TLS hostname verification")
		}
		if srv.RequestCount() != 0 {
			t.Fatalf("expected 0 application requests, got %d", srv.RequestCount())
		}
	})

	t.Run("revoked_badge", func(t *testing.T) {
		ca, srv, _, endpoint := setupPositiveFixture(t)
		badge := mcpfixture.NewFixtureBadge(mcpfixture.FixtureHost, mcpfixture.FixtureVersion, models.BadgeStatusRevoked, srv.Fingerprint.String())
		dns := verify.NewMockDNSResolver().WithRecords(mcpfixture.FixtureHost, []verify.AnsBadgeRecord{dnsRec})
		tlog := verify.NewMockTransparencyLogClient().WithBadge(mcpfixture.FixtureBadgeURL, badge)
		verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

		_, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
		}, endpoint, "must-not-send")
		if err == nil {
			t.Fatal("expected revoked badge to fail")
		}
		if srv.RequestCount() != 0 {
			t.Fatalf("expected 0 application requests, got %d", srv.RequestCount())
		}
	})

	t.Run("missing_badge", func(t *testing.T) {
		ca, srv, _, endpoint := setupPositiveFixture(t)
		dns := verify.NewMockDNSResolver()
		tlog := verify.NewMockTransparencyLogClient()
		verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

		res, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
		}, endpoint, "must-not-send")
		if err == nil {
			t.Fatal("expected missing badge to fail")
		}
		if srv.RequestCount() != 0 {
			t.Fatalf("expected 0 application requests, got %d", srv.RequestCount())
		}
		if res.Verification == nil || res.Verification.Type != verify.OutcomeNotAnsAgent {
			t.Fatalf("expected OutcomeNotAnsAgent, got %+v", res.Verification)
		}
	})

	t.Run("dns_error_fail_closed", func(t *testing.T) {
		ca, srv, _, endpoint := setupPositiveFixture(t)
		dns := verify.NewMockDNSResolver().WithError(mcpfixture.FixtureHost, errors.New("simulated DNS failure"))
		tlog := verify.NewMockTransparencyLogClient()
		verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

		_, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
		}, endpoint, "must-not-send")
		if err == nil {
			t.Fatal("expected DNS error to fail closed")
		}
		if srv.RequestCount() != 0 {
			t.Fatalf("expected 0 application requests, got %d", srv.RequestCount())
		}
	})

	t.Run("tlog_error_fail_closed", func(t *testing.T) {
		ca, srv, _, endpoint := setupPositiveFixture(t)
		dns := verify.NewMockDNSResolver().WithRecords(mcpfixture.FixtureHost, []verify.AnsBadgeRecord{dnsRec})
		tlog := verify.NewMockTransparencyLogClient().WithError(mcpfixture.FixtureBadgeURL, errors.New("simulated TLog outage"))
		verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

		_, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
		}, endpoint, "must-not-send")
		if err == nil {
			t.Fatal("expected TLog error to fail closed")
		}
		if srv.RequestCount() != 0 {
			t.Fatalf("expected 0 application requests, got %d", srv.RequestCount())
		}
	})

	t.Run("untrusted_tlog_origin", func(t *testing.T) {
		ca, srv, _, endpoint := setupPositiveFixture(t)
		untrustedURL := "https://evil-tlog.fixture.ans.example/v1/agents/1"
		badRec := verify.AnsBadgeRecord{FormatVersion: "ans-badge1", Version: &ver, URL: untrustedURL}
		badge := mcpfixture.NewFixtureBadge(mcpfixture.FixtureHost, mcpfixture.FixtureVersion, models.BadgeStatusActive, srv.Fingerprint.String())
		dns := verify.NewMockDNSResolver().WithRecords(mcpfixture.FixtureHost, []verify.AnsBadgeRecord{badRec})
		tlog := verify.NewMockTransparencyLogClient().WithBadge(untrustedURL, badge)
		verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

		_, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
		}, endpoint, "must-not-send")
		if err == nil {
			t.Fatal("expected untrusted TLog origin to be rejected")
		}
		if srv.RequestCount() != 0 {
			t.Fatalf("expected 0 application requests, got %d", srv.RequestCount())
		}
	})

	t.Run("invalid_pki_chain", func(t *testing.T) {
		trustedCA, err := mcpfixture.NewEphemeralCA()
		if err != nil {
			t.Fatal(err)
		}
		untrustedCA, err := mcpfixture.NewEphemeralCA()
		if err != nil {
			t.Fatal(err)
		}
		tlsCert, leaf, err := untrustedCA.IssueServerCert(mcpfixture.FixtureHost)
		if err != nil {
			t.Fatal(err)
		}
		srv, err := mcpfixture.StartServer(tlsCert, leaf, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()

		badge := mcpfixture.NewFixtureBadge(mcpfixture.FixtureHost, mcpfixture.FixtureVersion, models.BadgeStatusActive, srv.Fingerprint.String())
		dns := verify.NewMockDNSResolver().WithRecords(mcpfixture.FixtureHost, []verify.AnsBadgeRecord{dnsRec})
		tlog := verify.NewMockTransparencyLogClient().WithBadge(mcpfixture.FixtureBadgeURL, badge)
		verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

		endpoint := fmt.Sprintf("https://%s:%s/mcp", mcpfixture.FixtureHost, srv.Port)
		_, err = mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      trustedCA.Pool,
			Verifier:     verifier,
		}, endpoint, "must-not-send")
		if err == nil {
			t.Fatal("expected untrusted CA chain to fail TLS verification")
		}
		if srv.RequestCount() != 0 {
			t.Fatalf("expected 0 application requests, got %d", srv.RequestCount())
		}
	})

	t.Run("wrong_destination_blocked", func(t *testing.T) {
		ca, srv, verifier, _ := setupPositiveFixture(t)
		_, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
		}, fmt.Sprintf("https://escape.fixture.ans.example:%s/mcp", srv.Port), "must-not-send")
		if err == nil || !strings.Contains(err.Error(), "only approved loopback target") {
			t.Fatalf("expected destination rejection, got: %v", err)
		}
		if srv.RequestCount() != 0 {
			t.Fatalf("expected 0 application requests, got %d", srv.RequestCount())
		}
	})

	t.Run("redirects_disabled", func(t *testing.T) {
		ca, err := mcpfixture.NewEphemeralCA()
		if err != nil {
			t.Fatal(err)
		}
		tlsCert, leaf, err := ca.IssueServerCert(mcpfixture.FixtureHost)
		if err != nil {
			t.Fatal(err)
		}
		redirectHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://other.example/mcp", http.StatusFound)
		})
		srv, err := mcpfixture.StartServer(tlsCert, leaf, redirectHandler)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()

		badge := mcpfixture.NewFixtureBadge(mcpfixture.FixtureHost, mcpfixture.FixtureVersion, models.BadgeStatusActive, srv.Fingerprint.String())
		dns := verify.NewMockDNSResolver().WithRecords(mcpfixture.FixtureHost, []verify.AnsBadgeRecord{dnsRec})
		tlog := verify.NewMockTransparencyLogClient().WithBadge(mcpfixture.FixtureBadgeURL, badge)
		verifier := mcpfixture.NewFixtureVerifier(dns, tlog, []string{mcpfixture.FixtureTLogHost})

		httpClient, _, err := mcpfixture.VerifiedHTTPClient(mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: srv.Port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer httpClient.CloseIdleConnections()

		_, err = httpClient.Get(fmt.Sprintf("https://%s:%s/mcp", mcpfixture.FixtureHost, srv.Port))
		if err == nil || !strings.Contains(err.Error(), "redirects are disabled") {
			t.Fatalf("expected redirect rejection, got: %v", err)
		}
	})

	t.Run("handshake_timeout_fails_closed", func(t *testing.T) {
		ca, err := mcpfixture.NewEphemeralCA()
		if err != nil {
			t.Fatal(err)
		}
		// Raw TCP listener that accepts and stalls before TLS handshake.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		go func() {
			conn, err := ln.Accept()
			if err == nil {
				defer func() { _ = conn.Close() }()
				time.Sleep(2 * time.Second)
			}
		}()
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		verifier := mcpfixture.NewFixtureVerifier(verify.NewMockDNSResolver(), verify.NewMockTransparencyLogClient(), []string{mcpfixture.FixtureTLogHost})

		_, err = mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost: mcpfixture.FixtureHost,
			ApprovedPort: port,
			RootCAs:      ca.Pool,
			Verifier:     verifier,
			Timeout:      250 * time.Millisecond,
		}, fmt.Sprintf("https://%s:%s/mcp", mcpfixture.FixtureHost, port), "must-not-send")
		if err == nil {
			t.Fatal("expected stalled handshake to time out and fail closed")
		}
	})

	t.Run("bypass_detection", func(t *testing.T) {
		ca, srv, _, endpoint := setupPositiveFixture(t)
		_, err := mcpfixture.CallEcho(context.Background(), mcpfixture.ClientConfig{
			ExpectedHost:    mcpfixture.FixtureHost,
			ApprovedPort:    srv.Port,
			RootCAs:         ca.Pool,
			Verifier:        nil,
			AllowBypassTest: true,
		}, endpoint, "bypass")
		if err == nil || !strings.Contains(err.Error(), "bypass detected") {
			t.Fatalf("expected bypass detection error, got: %v", err)
		}
	})
}
