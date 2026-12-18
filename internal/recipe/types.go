// SPDX-License-Identifier: Apache-2.0

// Package recipe implements strict parsing, schema/semantic validation, and
// deterministic local metadata import for ans-readiness.v1 connector recipes.
package recipe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// SchemaVersionV1 is the canonical schema_version literal for v1 recipes.
const SchemaVersionV1 = "ans-readiness.v1"

// UnresolvedRef is the explicit placeholder allowed only in starter templates
// or pre-import source drafts. Submitted recipes must carry an immutable 40-char
// lowercase Git commit SHA.
const UnresolvedRef = "UNRESOLVED"

// ValidationMode selects whether a manifest is validated as a submitted recipe
// or as a starter template with explicit placeholders.
type ValidationMode int

const (
	// ModeSubmitted enforces full submission rules (immutable source.ref,
	// no template placeholders, no reserved test domains unless fixture mode).
	ModeSubmitted ValidationMode = iota
	// ModeTemplate permits explicit template placeholders (e.g. UNRESOLVED ref
	// and RFC 2606 example domains) while still enforcing schema and safety rules.
	ModeTemplate
)

// ValidateOptions configures semantic validation behavior.
type ValidateOptions struct {
	Mode ValidationMode
	// AllowFixtureOrigins permits RFC 2606 reserved test domains (*.example,
	// *.example.com, etc.) ONLY when evidence.network == "local-fixture".
	// Intended for maintainer-controlled fixture tests, never live agents.
	AllowFixtureOrigins bool
}

// Recipe is the canonical ans-readiness.v1 connector recipe structure.
type Recipe struct {
	SchemaVersion string    `json:"schema_version"`
	Project       Project   `json:"project"`
	Source        Source    `json:"source"`
	ANS           ANSConfig `json:"ans"`
	Identity      Identity  `json:"identity"`
	Endpoint      Endpoint  `json:"endpoint"`
	Tests         Tests     `json:"tests"`
	Evidence      *Evidence `json:"evidence,omitempty"`
}

// Project describes the connector project metadata.
type Project struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	DocsURL     string `json:"docs_url,omitempty"`
	Maintainer  string `json:"maintainer,omitempty"`
}

// Source records immutable upstream source provenance.
type Source struct {
	URL  string `json:"url"`
	Ref  string `json:"ref"`
	Path string `json:"path,omitempty"`
}

// ANSConfig declares the ANS API lane, optional origins, and SDK/CLI installation.
type ANSConfig struct {
	APIProfile      string        `json:"api_profile"`
	BaseURL         string        `json:"base_url,omitempty"`
	TransparencyURL string        `json:"transparency_url,omitempty"`
	Install         InstallConfig `json:"install"`
}

// InstallConfig pins either an SDK package or the official ans-cli release.
type InstallConfig struct {
	Method  string `json:"method"`
	Package string `json:"package,omitempty"`
	Binary  string `json:"binary,omitempty"`
	Version string `json:"version"`
	DocsURL string `json:"docs_url,omitempty"`
}

// Identity declares the agent's FQDN, version, and optional live agent ID.
type Identity struct {
	Host    string `json:"host"`
	Version string `json:"version"`
	AgentID string `json:"agent_id,omitempty"`
}

// Endpoint describes the remote service endpoint and declared functions.
type Endpoint struct {
	URL         string     `json:"url"`
	Protocol    string     `json:"protocol"`
	Transports  []string   `json:"transports"`
	MetadataURL string     `json:"metadata_url,omitempty"`
	Functions   []Function `json:"functions,omitempty"`
}

// Function describes one declared capability/tool exposed by the endpoint.
type Function struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	ReadOnly    *bool  `json:"read_only,omitempty"`
}

// Tests declares named, allowlisted verification/connection step identifiers.
type Tests struct {
	Setup   string `json:"setup"`
	Verify  string `json:"verify"`
	Connect string `json:"connect"`
}

// Evidence declares optional network scope, allowlist, and secret env var names.
type Evidence struct {
	Network    string   `json:"network,omitempty"`
	Allowlist  []string `json:"allowlist,omitempty"`
	SecretsEnv []string `json:"secrets_env,omitempty"`
	Scope      []string `json:"scope,omitempty"`
}

// ValidationError reports a single actionable failure with its field path.
type ValidationError struct {
	Field       string
	Code        string
	Message     string
	Remediation string
}

func (e ValidationError) Error() string {
	var b strings.Builder
	if e.Field != "" {
		b.WriteString(e.Field)
		b.WriteString(": ")
	}
	if e.Code != "" {
		b.WriteString("[")
		b.WriteString(e.Code)
		b.WriteString("] ")
	}
	b.WriteString(e.Message)
	if e.Remediation != "" {
		b.WriteString(" (remediation: ")
		b.WriteString(e.Remediation)
		b.WriteString(")")
	}
	return b.String()
}

// MultiError aggregates one or more ValidationErrors.
type MultiError struct {
	Errors []ValidationError
}

func (m *MultiError) Add(field, code, msg, remediation string) {
	m.Errors = append(m.Errors, ValidationError{
		Field:       field,
		Code:        code,
		Message:     msg,
		Remediation: remediation,
	})
}

func (m *MultiError) HasErrors() bool {
	return len(m.Errors) > 0
}

func (m *MultiError) Error() string {
	lines := make([]string, len(m.Errors))
	for i, e := range m.Errors {
		lines[i] = e.Error()
	}
	return strings.Join(lines, "\n")
}

// CanonicalJSON serializes a Recipe to deterministic UTF-8 JSON with 2-space
// indentation, stable field order, unescaped HTML characters, and a trailing LF.
// It never embeds timestamps or runtime-dependent fields.
func CanonicalJSON(r *Recipe) ([]byte, error) {
	if r == nil {
		return nil, fmt.Errorf("recipe is nil")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return nil, fmt.Errorf("encode canonical json: %w", err)
	}
	return buf.Bytes(), nil
}
