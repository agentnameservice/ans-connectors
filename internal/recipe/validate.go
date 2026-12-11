// SPDX-License-Identifier: Apache-2.0

package recipe

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/agentnameservice/ans-connectors/schemas"
	"github.com/google/jsonschema-go/jsonschema"
)

var (
	schemaOnce     sync.Once
	resolvedSchema *jsonschema.Resolved
	schemaInitErr  error

	commitSHARegex   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	fqdnLabelRegex   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	safeStepIDRegex  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
	secretValueRegex = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|ghp_[0-9A-Za-z]{20,}|gho_[0-9A-Za-z]{20,}|github_pat_[0-9A-Za-z_]{20,}|AKIA[0-9A-Z]{16}|Bearer\s+[A-Za-z0-9._-]{16,}|(?:password|secret|api[_-]?key|token)\s*[:=]\s*[^\s]{6,})`)
	shellDangerRegex = regexp.MustCompile("[;&|`$<>\\n\\r\\t]")
)

// TrustedSetupSteps enumerates allowlisted named setup identifiers for v1.
var TrustedSetupSteps = map[string]bool{
	"local-loopback-tls-mcpecho": true,
	"local-loopback-tls-mcp":     true,
	"manual-pre-registration":    true,
	"cli-pre-registration":       true,
}

// TrustedVerifySteps enumerates allowlisted named verification identifiers for v1.
var TrustedVerifySteps = map[string]bool{
	"ans-sdk-go-verify-server-tls-hook": true,
	"ans-cli-verify-offline":            true,
	"ans-sdk-verify-server":             true,
}

// TrustedConnectSteps enumerates allowlisted named MCP connect/invocation identifiers for v1.
var TrustedConnectSteps = map[string]bool{
	"mcp-streamable-http-echo": true,
	"mcp-streamable-http-call": true,
	"mcp-initialize-readonly":  true,
}

func getCompiledSchema() (*jsonschema.Resolved, error) {
	schemaOnce.Do(func() {
		var s jsonschema.Schema
		if err := json.Unmarshal(schemas.ANSReadinessV1, &s); err != nil {
			schemaInitErr = fmt.Errorf("unmarshal embedded schema: %w", err)
			return
		}
		resolvedSchema, schemaInitErr = s.Resolve(nil)
	})
	return resolvedSchema, schemaInitErr
}

// Validate runs JSON Schema validation followed by strict semantic checks.
func Validate(rec *Recipe, rawMap map[string]any, opts ValidateOptions) error {
	errs := &MultiError{}

	rs, err := getCompiledSchema()
	if err != nil {
		return fmt.Errorf("load schema: %w", err)
	}
	if rawMap != nil {
		if err := rs.Validate(rawMap); err != nil {
			errs.Add("$", "schema_validation", err.Error(), "align manifest with schemas/ans-readiness.v1.schema.json")
		}
	}
	if rec == nil {
		if errs.HasErrors() {
			return errs
		}
		return ValidationError{Field: "$", Code: "nil_recipe", Message: "recipe could not be decoded"}
	}

	// Secret-value scan across all string fields in rawMap.
	if rawMap != nil {
		scanForSecrets(rawMap, "$", errs)
	}

	if rec.SchemaVersion != SchemaVersionV1 {
		errs.Add("schema_version", "unsupported_schema_version",
			fmt.Sprintf("unsupported schema_version %q", rec.SchemaVersion),
			fmt.Sprintf("set schema_version to %q", SchemaVersionV1))
	}

	allowReserved := opts.Mode == ModeTemplate ||
		(opts.AllowFixtureOrigins && rec.Evidence != nil && rec.Evidence.Network == "local-fixture")

	// Source validation
	validatePublicHTTPSURL("source.url", rec.Source.URL, false, opts.Mode == ModeTemplate, errs)
	validateSourceRef("source.ref", rec.Source.Ref, opts.Mode, errs)
	if rec.Source.Path != "" {
		validateRelativePath("source.path", rec.Source.Path, errs)
	}

	// Project URLs
	if rec.Project.Homepage != "" {
		validatePublicHTTPSURL("project.homepage", rec.Project.Homepage, false, opts.Mode == ModeTemplate, errs)
	}
	if rec.Project.DocsURL != "" {
		validatePublicHTTPSURL("project.docs_url", rec.Project.DocsURL, false, opts.Mode == ModeTemplate, errs)
	}

	// ANS install & origins
	validateInstall("ans.install", rec.ANS.Install, opts.Mode == ModeTemplate, errs)
	if rec.ANS.BaseURL != "" {
		validatePublicHTTPSURL("ans.base_url", rec.ANS.BaseURL, false, allowReserved, errs)
	}
	if rec.ANS.TransparencyURL != "" {
		validatePublicHTTPSURL("ans.transparency_url", rec.ANS.TransparencyURL, false, allowReserved, errs)
	}

	// Identity
	validateHost("identity.host", rec.Identity.Host, allowReserved, errs)

	// Endpoint
	validatePublicHTTPSURL("endpoint.url", rec.Endpoint.URL, true, allowReserved, errs)
	if rec.Endpoint.MetadataURL != "" {
		validatePublicHTTPSURL("endpoint.metadata_url", rec.Endpoint.MetadataURL, false, allowReserved, errs)
	}

	// Named test steps (never shell code)
	validateTestStep("tests.setup", rec.Tests.Setup, TrustedSetupSteps, opts.Mode, errs)
	validateTestStep("tests.verify", rec.Tests.Verify, TrustedVerifySteps, opts.Mode, errs)
	validateTestStep("tests.connect", rec.Tests.Connect, TrustedConnectSteps, opts.Mode, errs)

	// Evidence
	if rec.Evidence != nil {
		for i, host := range rec.Evidence.Allowlist {
			validateHost(fmt.Sprintf("evidence.allowlist[%d]", i), host, allowReserved, errs)
		}
		for i, envName := range rec.Evidence.SecretsEnv {
			if strings.Contains(envName, "=") || shellDangerRegex.MatchString(envName) {
				errs.Add(fmt.Sprintf("evidence.secrets_env[%d]", i), "invalid_secret_env",
					"secrets_env must contain environment variable names only, never values",
					"list only UPPER_SNAKE_CASE variable names")
			}
		}
	}

	if errs.HasErrors() {
		return errs
	}
	return nil
}

func validateSourceRef(field, ref string, mode ValidationMode, errs *MultiError) {
	if ref == UnresolvedRef {
		if mode != ModeTemplate {
			errs.Add(field, "unresolved_ref",
				"source.ref is UNRESOLVED and cannot be used in a submitted recipe",
				"run cmd/ans-recipe-import against a clean reviewed checkout to pin the 40-character commit SHA")
		}
		return
	}
	if !commitSHARegex.MatchString(ref) {
		errs.Add(field, "mutable_ref",
			fmt.Sprintf("source.ref %q is not an immutable 40-character lowercase Git commit SHA", ref),
			"pin an exact 40-character commit SHA instead of a branch, tag, or short hash")
	}
}

func validateRelativePath(field, p string, errs *MultiError) {
	if strings.ContainsRune(p, 0) || strings.Contains(p, "\\") {
		errs.Add(field, "unsafe_path",
			fmt.Sprintf("source.path %q contains disallowed characters", p),
			"use forward slashes in a clean relative path")
		return
	}
	if strings.HasPrefix(p, "/") {
		errs.Add(field, "unsafe_path",
			fmt.Sprintf("source.path %q must be relative, not absolute", p),
			"remove the leading slash")
		return
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			errs.Add(field, "path_traversal",
				fmt.Sprintf("source.path %q contains disallowed segment %q", p, seg),
				"provide a normalized relative path without '.' or '..' segments")
			return
		}
	}
}

func validateInstall(field string, inst InstallConfig, allowReserved bool, errs *MultiError) {
	switch inst.Method {
	case "sdk":
		if inst.Package == "" {
			errs.Add(field+".package", "missing_sdk_package",
				"ans.install.package is required when method is 'sdk'",
				"specify the pinned SDK package/module name (e.g. github.com/agentnameservice/ans-sdk-go)")
		}
		if inst.Binary != "" {
			errs.Add(field+".binary", "conflicting_install_field",
				"ans.install.binary must not be set when method is 'sdk'",
				"remove binary or change method to 'cli'")
		}
	case "cli":
		if inst.Binary == "" {
			errs.Add(field+".binary", "missing_cli_binary",
				"ans.install.binary is required when method is 'cli'",
				"set binary to 'ans-cli'")
		}
		if inst.Package != "" {
			errs.Add(field+".package", "conflicting_install_field",
				"ans.install.package must not be set when method is 'cli'",
				"remove package or change method to 'sdk'")
		}
		if inst.DocsURL == "" {
			errs.Add(field+".docs_url", "missing_cli_docs",
				"ans.install.docs_url is required when method is 'cli'",
				"link the official pinned ans-cli release or installation documentation")
		}
	}
	if inst.DocsURL != "" {
		validatePublicHTTPSURL(field+".docs_url", inst.DocsURL, false, allowReserved, errs)
	}
}

func validatePublicHTTPSURL(field, raw string, rejectQuery bool, allowReserved bool, errs *MultiError) {
	u, err := url.Parse(raw)
	if err != nil {
		errs.Add(field, "invalid_url", fmt.Sprintf("invalid URL: %v", err), "provide a valid HTTPS URL")
		return
	}
	if u.Scheme != "https" {
		errs.Add(field, "insecure_url_scheme",
			fmt.Sprintf("URL scheme %q is not allowed; must be https", u.Scheme),
			"use an https:// URL")
		return
	}
	if u.User != nil {
		errs.Add(field, "credential_bearing_url",
			"URL must not contain embedded username or password credentials",
			"remove userinfo from the URL and reference credential env var names in evidence.secrets_env if needed")
		return
	}
	if u.Fragment != "" {
		errs.Add(field, "invalid_url",
			"URL must not contain a fragment (#...)",
			"remove the URL fragment")
		return
	}
	if rejectQuery && u.RawQuery != "" {
		errs.Add(field, "invalid_url",
			"endpoint URL must not contain query parameters",
			"remove query parameters from endpoint.url")
		return
	}
	host := u.Hostname()
	if host == "" {
		errs.Add(field, "invalid_url", "URL is missing a host", "provide a valid HTTPS URL with an FQDN host")
		return
	}
	validateHost(field, host, allowReserved, errs)
}

func validateHost(field, host string, allowReserved bool, errs *MultiError) {
	if host != strings.ToLower(host) {
		errs.Add(field, "invalid_host",
			fmt.Sprintf("host %q must be lowercase", host),
			"lowercase the FQDN")
		return
	}
	if strings.HasSuffix(host, ".") {
		errs.Add(field, "invalid_host",
			fmt.Sprintf("host %q must not have a trailing dot", host),
			"remove the trailing dot")
		return
	}
	if ip := net.ParseIP(host); ip != nil {
		errs.Add(field, "private_or_ip_host",
			fmt.Sprintf("IP literal host %q is not permitted", host),
			"use a valid public FQDN (or reserved fixture FQDN inside a maintainer-controlled local fixture)")
		return
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		errs.Add(field, "private_or_ip_host",
			fmt.Sprintf("private/local host %q is not permitted", host),
			"use a public FQDN or an RFC 2606 *.example fixture FQDN under local-fixture mode")
		return
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		errs.Add(field, "invalid_host",
			fmt.Sprintf("host %q must be a fully qualified domain name", host),
			"provide at least two DNS labels (e.g. agent.example.org)")
		return
	}
	for _, lbl := range labels {
		if !fqdnLabelRegex.MatchString(lbl) {
			errs.Add(field, "invalid_host",
				fmt.Sprintf("host %q contains invalid DNS label %q", host, lbl),
				"use valid RFC 1123 lowercase DNS labels")
			return
		}
	}
	if isReservedTestDomain(host) && !allowReserved {
		errs.Add(field, "reserved_test_domain",
			fmt.Sprintf("reserved test domain %q is not permitted for a live submitted recipe", host),
			"use a real public domain, or validate under local-fixture mode for maintainer-controlled test fixtures")
	}
}

func isReservedTestDomain(host string) bool {
	if host == "example.com" || host == "example.net" || host == "example.org" {
		return true
	}
	for _, suffix := range []string{".example", ".example.com", ".example.net", ".example.org", ".invalid", ".test"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func validateTestStep(field, step string, allowlist map[string]bool, mode ValidationMode, errs *MultiError) {
	if shellDangerRegex.MatchString(step) || strings.Contains(step, " ") || strings.Contains(step, "/") {
		errs.Add(field, "unsafe_test_step",
			fmt.Sprintf("test step %q looks like a command or path, not a named runner ID", step),
			"use an allowlisted named step identifier without shell syntax")
		return
	}
	if !safeStepIDRegex.MatchString(step) {
		errs.Add(field, "unsafe_test_step",
			fmt.Sprintf("test step %q does not match safe runner identifier syntax", step),
			"use lowercase alphanumeric characters, dots, underscores, or hyphens")
		return
	}
	if mode == ModeSubmitted && !allowlist[step] {
		errs.Add(field, "unallowlisted_test_step",
			fmt.Sprintf("test step %q is not an allowlisted trusted runner ID", step),
			"choose a documented allowlisted step identifier from templates/remote-mcp/README.md")
	}
}

func scanForSecrets(val any, path string, errs *MultiError) {
	switch v := val.(type) {
	case map[string]any:
		for k, child := range v {
			scanForSecrets(child, joinFieldPath(path, k), errs)
		}
	case []any:
		for i, child := range v {
			scanForSecrets(child, fmt.Sprintf("%s[%d]", path, i), errs)
		}
	case string:
		if secretValueRegex.MatchString(v) {
			errs.Add(path, "secret_detected",
				"field appears to contain a secret, private key, or credential value",
				"remove secrets from recipe metadata; list only variable names in evidence.secrets_env")
		}
	}
}
