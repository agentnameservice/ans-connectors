// SPDX-License-Identifier: Apache-2.0

package recipe_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentnameservice/ans-connectors/internal/recipe"
	"github.com/agentnameservice/ans-connectors/schemas"
)

func TestSchemaDigestPinned(t *testing.T) {
	if err := schemas.VerifyANSReadinessV1Digest(); err != nil {
		t.Fatalf("schema digest verification failed: %v", err)
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func TestPassingFixturesAndJSONYAMLParity(t *testing.T) {
	root := repoRoot(t)
	jsonPath := filepath.Join(root, "fixtures", "recipes", "passing", "remote-mcp.json")
	yamlPath := filepath.Join(root, "fixtures", "recipes", "passing", "remote-mcp.yaml")

	recJSON, rawJSON, err := recipe.ParseFile(jsonPath)
	if err != nil {
		t.Fatalf("parse json: %v", err)
	}
	if err := recipe.Validate(recJSON, rawJSON, recipe.ValidateOptions{Mode: recipe.ModeSubmitted}); err != nil {
		t.Fatalf("validate json: %v", err)
	}

	recYAML, rawYAML, err := recipe.ParseFile(yamlPath)
	if err != nil {
		t.Fatalf("parse yaml: %v", err)
	}
	if err := recipe.Validate(recYAML, rawYAML, recipe.ValidateOptions{Mode: recipe.ModeSubmitted}); err != nil {
		t.Fatalf("validate yaml: %v", err)
	}

	canJSON, err := recipe.CanonicalJSON(recJSON)
	if err != nil {
		t.Fatalf("canonical json: %v", err)
	}
	canYAML, err := recipe.CanonicalJSON(recYAML)
	if err != nil {
		t.Fatalf("canonical yaml: %v", err)
	}
	if !bytes.Equal(canJSON, canYAML) {
		t.Fatalf("JSON/YAML canonical output mismatch:\n--- JSON ---\n%s\n--- YAML ---\n%s", canJSON, canYAML)
	}

	for _, rel := range []string{
		"fixtures/recipes/passing/cli-non-go.json",
		"fixtures/recipes/minimal/pre-registration.json",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		rec, raw, err := recipe.ParseFile(p)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		if err := recipe.Validate(rec, raw, recipe.ValidateOptions{Mode: recipe.ModeSubmitted}); err != nil {
			t.Fatalf("validate %s: %v", rel, err)
		}
	}
}

func TestStarterTemplateParityAndRejectionAsSubmission(t *testing.T) {
	root := repoRoot(t)
	tplJSON := filepath.Join(root, "templates", "remote-mcp", "ans.json")
	tplYAML := filepath.Join(root, "templates", "remote-mcp", "ans.yaml.example")

	// Auto-discovery on templates/remote-mcp must find ans.json unambiguously.
	found, err := recipe.DiscoverManifest(filepath.Join(root, "templates", "remote-mcp"), "")
	if err != nil {
		t.Fatalf("discover template: %v", err)
	}
	if filepath.Base(found) != "ans.json" {
		t.Fatalf("expected ans.json, got %s", found)
	}

	recJ, rawJ, err := recipe.ParseFile(tplJSON)
	if err != nil {
		t.Fatalf("parse template json: %v", err)
	}
	recY, rawY, err := recipe.ParseFile(tplYAML)
	if err != nil {
		t.Fatalf("parse template yaml: %v", err)
	}

	// Both must pass ModeTemplate.
	if err := recipe.Validate(recJ, rawJ, recipe.ValidateOptions{Mode: recipe.ModeTemplate}); err != nil {
		t.Fatalf("validate template json: %v", err)
	}
	if err := recipe.Validate(recY, rawY, recipe.ValidateOptions{Mode: recipe.ModeTemplate}); err != nil {
		t.Fatalf("validate template yaml: %v", err)
	}

	// Canonical output must be identical.
	bJ, _ := recipe.CanonicalJSON(recJ)
	bY, _ := recipe.CanonicalJSON(recY)
	if !bytes.Equal(bJ, bY) {
		t.Fatalf("template JSON/YAML mismatch:\n%s\nvs\n%s", bJ, bY)
	}

	// Template placeholders must be REJECTED as a submitted recipe.
	if err := recipe.Validate(recJ, rawJ, recipe.ValidateOptions{Mode: recipe.ModeSubmitted}); err == nil {
		t.Fatal("expected template with UNRESOLVED ref / example.org to fail ModeSubmitted validation")
	}
}

func TestFailingFixtures(t *testing.T) {
	root := repoRoot(t)
	cases := []struct {
		file     string
		wantCode string
	}{
		{"duplicate-keys.json", "duplicate_key"},
		{"duplicate-keys.yaml", "duplicate_key"},
		{"yaml-alias.yaml", "unsafe_yaml_anchor"},
		{"unsupported-schema.json", "unsupported_schema_version"},
		{"unknown-field.json", "decode_error"},
		{"credential-url.json", "credential_bearing_url"},
		{"private-endpoint.json", "private_or_ip_host"},
		{"mutable-ref.json", "mutable_ref"},
		{"unresolved-ref.json", "unresolved_ref"},
		{"unsupported-transport.json", "schema_validation"},
		{"unsafe-step-command.json", "unsafe_test_step"},
		{"unsafe-path-traversal.json", "path_traversal"},
		{"secret-value.json", "secret_detected"},
	}

	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			p := filepath.Join(root, "fixtures", "recipes", "failing", tc.file)
			rec, raw, err := recipe.ParseFile(p)
			if err == nil {
				err = recipe.Validate(rec, raw, recipe.ValidateOptions{Mode: recipe.ModeSubmitted})
			}
			if err == nil {
				t.Fatalf("expected %s to fail with %q, but it succeeded", tc.file, tc.wantCode)
			}
			if !strings.Contains(err.Error(), tc.wantCode) {
				t.Fatalf("expected error containing %q for %s, got: %v", tc.wantCode, tc.file, err)
			}
		})
	}
}

func TestAmbiguousDirectoryDiscovery(t *testing.T) {
	root := repoRoot(t)
	ambDir := filepath.Join(root, "fixtures", "recipes", "failing", "ambiguous")

	if _, err := recipe.DiscoverManifest(ambDir, ""); err == nil || !strings.Contains(err.Error(), "ambiguous_manifest") {
		t.Fatalf("expected ambiguous_manifest error, got: %v", err)
	}
	// Explicit path must disambiguate cleanly.
	got, err := recipe.DiscoverManifest(ambDir, "ans.yaml")
	if err != nil {
		t.Fatalf("explicit disambiguation failed: %v", err)
	}
	if filepath.Base(got) != "ans.yaml" {
		t.Fatalf("expected ans.yaml, got %s", got)
	}
}

func TestDepthAndSizeBounds(t *testing.T) {
	// Deeply nested JSON must be rejected.
	deep := strings.Repeat(`{"a":`, 25) + "1" + strings.Repeat("}", 25)
	if _, _, err := recipe.ParseBytes([]byte(deep), "json"); err == nil || !strings.Contains(err.Error(), "depth_exceeded") {
		t.Fatalf("expected depth_exceeded, got: %v", err)
	}

	// Oversized manifest must be rejected.
	huge := append([]byte(`{"a":"`), bytes.Repeat([]byte("x"), recipe.MaxManifestBytes+10)...)
	huge = append(huge, []byte(`"}`)...)
	if _, _, err := recipe.ParseBytes(huge, "json"); err == nil || !strings.Contains(err.Error(), "size_exceeded") {
		t.Fatalf("expected size_exceeded, got: %v", err)
	}
}

func initTestGitRepo(t *testing.T, manifestName string, content []byte, origin string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	fakeHome := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		fullArgs := append([]string{
			"-C", dir,
			"-c", "user.name=Test Author",
			"-c", "user.email=test@example.invalid",
			"-c", "commit.gpgsign=false",
		}, args...)
		cmd := exec.Command("git", fullArgs...)
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + fakeHome,
			"GIT_CONFIG_NOSYSTEM=1",
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	run("init", "-b", "main")
	if origin != "" {
		run("remote", "add", "origin", origin)
	}
	if err := os.MkdirAll(filepath.Join(dir, "examples", "mcpecho"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "examples", "mcpecho", "README.md"), []byte("fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifestName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "initial")
	sha := run("rev-parse", "HEAD")
	return dir, sha
}

func TestImporterDeterminismNoClobberAndSafety(t *testing.T) {
	manifest := []byte(`schema_version: ans-readiness.v1
project:
  name: Imported Remote MCP
source:
  url: https://github.com/agentnameservice/ans-gateway-auth
  ref: UNRESOLVED
  path: examples/mcpecho
ans:
  api_profile: v1
  install:
    method: sdk
    package: github.com/agentnameservice/ans-sdk-go
    version: v0.2.0
identity:
  host: imported.acme-agent.org
  version: v1.0.0
endpoint:
  url: https://imported.acme-agent.org/mcp
  protocol: MCP
  transports:
    - STREAMABLE-HTTP
tests:
  setup: local-loopback-tls-mcpecho
  verify: ans-sdk-go-verify-server-tls-hook
  connect: mcp-streamable-http-echo
`)

	srcDir, headSHA := initTestGitRepo(t, "ans.yaml", manifest, "https://github.com/agentnameservice/ans-gateway-auth.git")
	outDir := t.TempDir()
	out1 := filepath.Join(outDir, "run1", "ans.json")
	out2 := filepath.Join(outDir, "run2", "ans.json")

	ctx := context.Background()
	res1, err := recipe.Import(ctx, recipe.ImportOptions{SourceDir: srcDir, OutputPath: out1})
	if err != nil {
		t.Fatalf("import run1: %v", err)
	}
	if res1.ResolvedRef != headSHA {
		t.Fatalf("expected ref %s, got %s", headSHA, res1.ResolvedRef)
	}

	res2, err := recipe.Import(ctx, recipe.ImportOptions{SourceDir: srcDir, OutputPath: out2})
	if err != nil {
		t.Fatalf("import run2: %v", err)
	}
	b1, _ := os.ReadFile(out1)
	b2, _ := os.ReadFile(out2)
	if !bytes.Equal(b1, b2) || !bytes.Equal(b1, res2.CanonicalBytes) {
		t.Fatal("importer output is not byte-for-byte deterministic across runs")
	}

	// No-clobber by default.
	if _, err := recipe.Import(ctx, recipe.ImportOptions{SourceDir: srcDir, OutputPath: out1}); err == nil || !strings.Contains(err.Error(), "output_exists") {
		t.Fatalf("expected output_exists without --force, got: %v", err)
	}

	// Dirty checkout must be refused and must leave no output file.
	if err := os.WriteFile(filepath.Join(srcDir, "dirty.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outDirty := filepath.Join(outDir, "dirty", "ans.json")
	if _, err := recipe.Import(ctx, recipe.ImportOptions{SourceDir: srcDir, OutputPath: outDirty}); err == nil || !strings.Contains(err.Error(), "dirty_checkout") {
		t.Fatalf("expected dirty_checkout, got: %v", err)
	}
	if _, err := os.Stat(outDirty); !os.IsNotExist(err) {
		t.Fatal("failed dirty import must not create output file")
	}
	_ = os.Remove(filepath.Join(srcDir, "dirty.txt"))

	// Mismatched source.url vs origin must fail with no output.
	badOriginDir, _ := initTestGitRepo(t, "ans.yaml", manifest, "https://github.com/other-org/other-repo.git")
	outMismatch := filepath.Join(outDir, "mismatch", "ans.json")
	if _, err := recipe.Import(ctx, recipe.ImportOptions{SourceDir: badOriginDir, OutputPath: outMismatch}); err == nil || !strings.Contains(err.Error(), "source_url_mismatch") {
		t.Fatalf("expected source_url_mismatch, got: %v", err)
	}
	if _, err := os.Stat(outMismatch); !os.IsNotExist(err) {
		t.Fatal("failed mismatch import must not create output file")
	}
}

func TestCanonicalFixtureRecipeRequiresFixtureMode(t *testing.T) {
	root := repoRoot(t)
	recipePath := filepath.Join(root, "recipes", "remote-mcp", "ans-gateway-auth-mcpecho", "ans.json")

	rec, raw, err := recipe.ParseFile(recipePath)
	if err != nil {
		t.Fatalf("parse canonical recipe: %v", err)
	}
	if err := recipe.Validate(rec, raw, recipe.ValidateOptions{
		Mode:                recipe.ModeSubmitted,
		AllowFixtureOrigins: true,
	}); err != nil {
		t.Fatalf("expected canonical fixture recipe to pass with AllowFixtureOrigins=true, got: %v", err)
	}
	if err := recipe.Validate(rec, raw, recipe.ValidateOptions{
		Mode:                recipe.ModeSubmitted,
		AllowFixtureOrigins: false,
	}); err == nil || !strings.Contains(err.Error(), "reserved_test_domain") {
		t.Fatalf("expected reserved_test_domain error without AllowFixtureOrigins, got: %v", err)
	}
}
