// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func captureRun(t *testing.T, args []string) (int, string) {
	t.Helper()
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	rc := run(args)
	_ = w.Close()
	os.Stdout = origStdout
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	_ = r.Close()
	return rc, buf.String()
}

func TestInspectJSONParityBetweenJSONAndYAML(t *testing.T) {
	root := filepath.Join("..", "..")
	jsonPath := filepath.Join(root, "fixtures", "recipes", "passing", "remote-mcp.json")
	yamlPath := filepath.Join(root, "fixtures", "recipes", "passing", "remote-mcp.yaml")

	rcJSON, outJSON := captureRun(t, []string{"--validate", jsonPath, "--inspect-json"})
	rcYAML, outYAML := captureRun(t, []string{"--validate", yamlPath, "--inspect-json"})

	if rcJSON != 0 || rcYAML != 0 {
		t.Fatalf("expected both fixtures to pass: json rc=%d (%s), yaml rc=%d (%s)", rcJSON, outJSON, rcYAML, outYAML)
	}

	var resJSON, resYAML inspectResult
	if err := json.Unmarshal([]byte(outJSON), &resJSON); err != nil {
		t.Fatalf("unmarshal json inspect: %v", err)
	}
	if err := json.Unmarshal([]byte(outYAML), &resYAML); err != nil {
		t.Fatalf("unmarshal yaml inspect: %v", err)
	}

	if !resJSON.Valid || !resYAML.Valid {
		t.Fatalf("expected valid=true for both: json=%+v yaml=%+v", resJSON, resYAML)
	}
	if resJSON.SourceURL != resYAML.SourceURL || resJSON.SourceRef != resYAML.SourceRef || resJSON.GitHubRepo != resYAML.GitHubRepo {
		t.Fatalf("JSON/YAML metadata mismatch:\njson=%+v\nyaml=%+v", resJSON, resYAML)
	}
	if resJSON.GitHubRepo == "" {
		t.Fatalf("expected non-empty github_repo, got %+v", resJSON)
	}
}

func TestInspectJSONReportsValidationFailure(t *testing.T) {
	badPath := filepath.Join("..", "..", "fixtures", "recipes", "failing", "mutable-ref.json")
	rc, out := captureRun(t, []string{"--validate", badPath, "--inspect-json"})
	if rc != 1 {
		t.Fatalf("expected rc=1 for failing fixture, got %d (%s)", rc, out)
	}
	var res inspectResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("unmarshal failing inspect: %v", err)
	}
	if res.Valid || res.Error == "" {
		t.Fatalf("expected valid=false with error message, got %+v", res)
	}
}
