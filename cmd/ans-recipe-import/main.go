// SPDX-License-Identifier: Apache-2.0

// Command ans-recipe-import validates or deterministically imports ans.json /
// ans.yaml connector metadata from a local reviewed Git checkout.
//
// It handles metadata provenance, strict parsing, and schema/semantic validation
// only. Readiness semantics, security scoring, and policy remain in ans-sdk-go.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/agentnameservice/ans-connectors/internal/recipe"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("ans-recipe-import", flag.ContinueOnError)
	sourceDir := fs.String("source", "", "Path to a clean local Git checkout to import")
	inputFile := fs.String("input", "", "Explicit manifest path (disambiguates when both ans.json and ans.yaml exist)")
	outputPath := fs.String("output", "", "Destination path for normalized canonical ans.json")
	validateFile := fs.String("validate", "", "Validate a single manifest file directly without Git checkout import")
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
			fmt.Fprintf(os.Stderr, "parse error (%s):\n%v\n", *validateFile, err)
			return 1
		}
		mode := recipe.ModeSubmitted
		if *templateMode {
			mode = recipe.ModeTemplate
		}
		if err := recipe.Validate(rec, rawMap, recipe.ValidateOptions{
			Mode:                mode,
			AllowFixtureOrigins: *allowFixture,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "validation error (%s):\n%v\n", *validateFile, err)
			return 1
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
