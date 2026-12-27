// SPDX-License-Identifier: Apache-2.0

// Command ans-recipe-import validates or deterministically imports ans.json /
// ans.yaml connector metadata from a local reviewed Git checkout.
//
// It handles metadata provenance, strict parsing, and schema/semantic validation
// only. Readiness semantics, security scoring, and policy remain in ans-sdk-go.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/agentnameservice/ans-connectors/internal/recipe"
)

type inspectResult struct {
	Path          string `json:"path"`
	Valid         bool   `json:"valid"`
	SchemaVersion string `json:"schema_version,omitempty"`
	ProjectName   string `json:"project_name,omitempty"`
	SourceURL     string `json:"source_url,omitempty"`
	SourceRef     string `json:"source_ref,omitempty"`
	GitHubRepo    string `json:"github_repo,omitempty"`
	Error         string `json:"error,omitempty"`
}

var githubSlugRe = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)

func extractGitHubRepo(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	repo := strings.TrimSuffix(parts[1], ".git")
	slug := parts[0] + "/" + repo
	if !githubSlugRe.MatchString(slug) {
		return ""
	}
	return slug
}

func emitInspectJSON(res inspectResult) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(res)
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("ans-recipe-import", flag.ContinueOnError)
	sourceDir := fs.String("source", "", "Path to a clean local Git checkout to import")
	inputFile := fs.String("input", "", "Explicit manifest path (disambiguates when both ans.json and ans.yaml exist)")
	outputPath := fs.String("output", "", "Destination path for normalized canonical ans.json")
	validateFile := fs.String("validate", "", "Validate a single manifest file directly without Git checkout import")
	inspectJSON := fs.Bool("inspect-json", false, "Emit canonical structured JSON metadata and validation outcome (use with --validate)")
	templateMode := fs.Bool("template", false, "Validate in starter-template mode (permits UNRESOLVED ref and example domains)")
	allowFixture := fs.Bool("allow-fixture-origins", false, "Permit RFC 2606 reserved domains for maintainer-controlled local-fixture recipes")
	validateOnly := fs.Bool("validate-only", false, "Run import validation without writing output")
	force := fs.Bool("force", false, "Allow overwriting an existing output file")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *validateFile != "" {
		rec, rawMap, err := recipe.ParseFile(*validateFile)
		if err != nil {
			if *inspectJSON {
				emitInspectJSON(inspectResult{
					Path:  *validateFile,
					Valid: false,
					Error: err.Error(),
				})
				return 1
			}
			fmt.Fprintf(os.Stderr, "parse error (%s):\n%v\n", *validateFile, err)
			return 1
		}
		mode := recipe.ModeSubmitted
		if *templateMode {
			mode = recipe.ModeTemplate
		}
		res := inspectResult{
			Path:          *validateFile,
			Valid:         true,
			SchemaVersion: rec.SchemaVersion,
			ProjectName:   rec.Project.Name,
			SourceURL:     rec.Source.URL,
			SourceRef:     rec.Source.Ref,
			GitHubRepo:    extractGitHubRepo(rec.Source.URL),
		}
		if err := recipe.Validate(rec, rawMap, recipe.ValidateOptions{
			Mode:                mode,
			AllowFixtureOrigins: *allowFixture,
		}); err != nil {
			if *inspectJSON {
				res.Valid = false
				res.Error = err.Error()
				emitInspectJSON(res)
				return 1
			}
			fmt.Fprintf(os.Stderr, "validation error (%s):\n%v\n", *validateFile, err)
			return 1
		}
		if *inspectJSON {
			emitInspectJSON(res)
			return 0
		}
		fmt.Printf("OK %s (%s)\n", *validateFile, rec.SchemaVersion)
		return 0
	}

	if *sourceDir == "" {
		fmt.Fprintln(os.Stderr, "usage: ans-recipe-import --source <checkout> --output <path> | --validate <file>")
		fs.PrintDefaults()
		return 2
	}

	res, err := recipe.Import(context.Background(), recipe.ImportOptions{
		SourceDir:           *sourceDir,
		ExplicitInput:       *inputFile,
		OutputPath:          *outputPath,
		Force:               *force,
		AllowFixtureOrigins: *allowFixture,
		ValidateOnly:        *validateOnly,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "import error:\n%v\n", err)
		return 1
	}

	if *validateOnly {
		fmt.Printf("VALIDATED %s (source=%s ref=%s)\n", res.InputPath, res.ResolvedURL, res.ResolvedRef)
	} else {
		fmt.Printf("IMPORTED %s -> %s (source=%s ref=%s)\n", res.InputPath, res.OutputPath, res.ResolvedURL, res.ResolvedRef)
	}
	return 0
}
