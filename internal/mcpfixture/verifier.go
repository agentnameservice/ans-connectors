// SPDX-License-Identifier: Apache-2.0

package mcpfixture

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/agentnameservice/ans-sdk-go/verify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ClientConfig configures a verify-before-application-data MCP client bound to
// a single approved host and loopback port.
type ClientConfig struct {
	ExpectedHost    string
	ApprovedPort    string
	RootCAs         *x509.CertPool
	Verifier        *verify.AnsVerifier
	Timeout         time.Duration
	VerifyTimeout   time.Duration
	AllowBypassTest bool // kept false in normal operation; used only by bypass-detection test
}

// OutcomeName returns a human-readable label for a verify.OutcomeType.
func OutcomeName(t verify.OutcomeType) string {
	switch t {
	case verify.OutcomeVerified:
		return "VERIFIED"
	case verify.OutcomeNotAnsAgent:
		return "NOT_ANS_AGENT"
	case verify.OutcomeFingerprintMismatch:
		return "FINGERPRINT_MISMATCH"
	case verify.OutcomeInvalidStatus:
		return "INVALID_STATUS"
	case verify.OutcomeHostnameMismatch:
		return "HOSTNAME_MISMATCH"
	case verify.OutcomeDNSError:
		return "DNS_ERROR"
	case verify.OutcomeTlogError:
		return "TLOG_ERROR"
	case verify.OutcomeURLValidationError:
		return "URL_VALIDATION_ERROR"
	case verify.OutcomeFailOpen:
		return "FAIL_OPEN"
	default:
		return fmt.Sprintf("OUTCOME_%d", int(t))
	}
}

// CallOutcome records the actual SDK verification outcome and MCP echo response.
type CallOutcome struct {
	Verification *verify.VerificationOutcome
	EchoText     string
	ToolCount    int
}

// VerifiedHTTPClient creates an *http.Client that:
//  1. Enforces normal TLS X.509 chain & hostname verification (InsecureSkipVerify=false).
//  2. Invokes ans-sdk-go v0.2.0 AnsVerifier.VerifyServer inside tls.Config.VerifyConnection
//     so peer ANS verification completes BEFORE any HTTP/MCP application data is sent.
//  3. Pins dialing strictly to 127.0.0.1:<ApprovedPort> only for ExpectedHost:<ApprovedPort>.
//  4. Disables proxies and HTTP redirects.
func VerifiedHTTPClient(cfg ClientConfig) (*http.Client, func() *verify.VerificationOutcome, error) {
	if cfg.ExpectedHost == "" || cfg.ApprovedPort == "" {
		return nil, nil, errors.New("expected host and approved port are required")
	}
	if cfg.RootCAs == nil {
		return nil, nil, errors.New("root CA pool is required")
	}
	if cfg.Verifier == nil && !cfg.AllowBypassTest {
		return nil, nil, errors.New("ANS verifier is required (fail closed)")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	verifyTimeout := cfg.VerifyTimeout
	if verifyTimeout <= 0 {
		verifyTimeout = 3 * time.Second
	}

	var (
		mu          sync.Mutex
		lastOutcome *verify.VerificationOutcome
	)
	recordOutcome := func(o *verify.VerificationOutcome) {
		mu.Lock()
		lastOutcome = o
		mu.Unlock()
	}
	getOutcome := func() *verify.VerificationOutcome {
		mu.Lock()
		defer mu.Unlock()
		return lastOutcome
	}

	approvedAddr := net.JoinHostPort(cfg.ExpectedHost, cfg.ApprovedPort)
	loopbackAddr := net.JoinHostPort("127.0.0.1", cfg.ApprovedPort)

	dialer := &net.Dialer{Timeout: timeout}

	transport := &http.Transport{
		Proxy:               nil, // Explicitly disable ambient HTTP/HTTPS proxies.
		TLSHandshakeTimeout: timeout,
		DisableKeepAlives:   true, // Ensure every test/call binds cleanly to a verified TLS session.
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != approvedAddr {
				return nil, fmt.Errorf("destination %q rejected: only approved loopback target %q is permitted", addr, approvedAddr)
			}
			return dialer.DialContext(ctx, "tcp", loopbackAddr)
		},
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: false,
			RootCAs:            cfg.RootCAs,
			ServerName:         cfg.ExpectedHost,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if cfg.Verifier == nil {
					return nil
				}
				if len(cs.PeerCertificates) == 0 {
					return errors.New("peer presented no TLS certificate")
				}
				leaf := cs.PeerCertificates[0]
				certID := verify.CertIdentityFromX509(leaf)
				vctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
				defer cancel()

				outcome := cfg.Verifier.VerifyServer(vctx, cfg.ExpectedHost, certID)
				recordOutcome(outcome)
				if outcome == nil {
					return errors.New("ANS verifier returned nil outcome (fail closed)")
				}
				if !outcome.IsSuccess() {
					return fmt.Errorf("ANS peer verification rejected (%s): %v", OutcomeName(outcome.Type), outcome.Error)
				}
				return nil
			},
		},
	}

	httpClient := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return errors.New("HTTP redirects are disabled for ANS-verified connections")
		},
	}
	return httpClient, getOutcome, nil
}

// CallEcho initializes a real MCP Streamable HTTP session over the ANS-verified
// TLS client, lists tools, and invokes the harmless read-only `echo` tool.
func CallEcho(ctx context.Context, cfg ClientConfig, endpointURL, text string) (*CallOutcome, error) {
	httpClient, getOutcome, err := VerifiedHTTPClient(cfg)
	if err != nil {
		return nil, err
	}
	defer httpClient.CloseIdleConnections()

	transport := &mcp.StreamableClientTransport{
		Endpoint:             endpointURL,
		HTTPClient:           httpClient,
		MaxRetries:           -1, // Do not silently retry failed verification handshakes.
		DisableStandaloneSSE: true,
	}

	client := mcp.NewClient(&mcp.Implementation{
		Name:    "ans-connectors-verified-mcp-client",
		Version: "0.0.1",
	}, nil)

	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return &CallOutcome{Verification: getOutcome()}, fmt.Errorf("mcp connect: %w", err)
	}
	defer func() { _ = session.Close() }()

	// Fail closed if the TLS ANS verification hook was somehow bypassed.
	outcome := getOutcome()
	if outcome == nil || !outcome.IsSuccess() {
		return &CallOutcome{Verification: outcome}, errors.New("ANS verification hook did not record a verified outcome (bypass detected)")
	}

	toolsRes, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		return &CallOutcome{Verification: outcome}, fmt.Errorf("mcp list tools: %w", err)
	}

	callRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "echo",
		Arguments: map[string]any{"text": text},
	})
	if err != nil {
		return &CallOutcome{Verification: outcome, ToolCount: len(toolsRes.Tools)}, fmt.Errorf("mcp call echo: %w", err)
	}
	if callRes.IsError {
		return &CallOutcome{Verification: outcome, ToolCount: len(toolsRes.Tools)}, errors.New("mcp echo tool returned error result")
	}

	echoText, err := extractEchoText(callRes)
	if err != nil {
		return &CallOutcome{Verification: outcome, ToolCount: len(toolsRes.Tools)}, err
	}

	return &CallOutcome{
		Verification: outcome,
		EchoText:     echoText,
		ToolCount:    len(toolsRes.Tools),
	}, nil
}

func extractEchoText(res *mcp.CallToolResult) (string, error) {
	if res.StructuredContent != nil {
		b, err := json.Marshal(res.StructuredContent)
		if err == nil {
			var parsed EchoResult
			if json.Unmarshal(b, &parsed) == nil && parsed.Text != "" {
				return parsed.Text, nil
			}
		}
	}
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			var parsed EchoResult
			if json.Unmarshal([]byte(tc.Text), &parsed) == nil && parsed.Text != "" {
				return parsed.Text, nil
			}
			if tc.Text != "" {
				return tc.Text, nil
			}
		}
	}
	return "", errors.New("mcp echo response contained no text payload")
}
