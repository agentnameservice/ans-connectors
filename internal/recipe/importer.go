// SPDX-License-Identifier: Apache-2.0

package recipe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ImportOptions configures a deterministic local recipe metadata import.
type ImportOptions struct {
	SourceDir           string
	ExplicitInput       string
	OutputPath          string
	Force               bool
	AllowFixtureOrigins bool
	ValidateOnly        bool
}

// ImportResult summarizes a successful metadata import.
type ImportResult struct {
	Recipe         *Recipe
	InputPath      string
	OutputPath     string
	ResolvedURL    string
	ResolvedRef    string
	CanonicalBytes []byte
}

// Import reads a manifest from a clean local Git checkout, resolves and
// cross-checks source provenance, validates the normalized recipe, and writes
// canonical JSON atomically without clobbering existing files by default.
func Import(ctx context.Context, opts ImportOptions) (*ImportResult, error) {
	if opts.SourceDir == "" {
		return nil, ValidationError{
			Field:       "source",
			Code:        "missing_source_dir",
			Message:     "source checkout directory is required",
			Remediation: "pass --source <reviewed-checkout>",
		}
	}
	if !opts.ValidateOnly && opts.OutputPath == "" {
		return nil, ValidationError{
			Field:       "output",
			Code:        "missing_output_path",
			Message:     "output path is required unless --validate-only is set",
			Remediation: "pass --output <recipe-dir>/ans.json",
		}
	}

	absSource, err := filepath.Abs(opts.SourceDir)
	if err != nil {
		return nil, fmt.Errorf("resolve source directory: %w", err)
	}
	realSource, err := filepath.EvalSymlinks(absSource)
	if err != nil {
		return nil, fmt.Errorf("eval source directory symlinks: %w", err)
	}

	// Refuse dirty checkouts masquerading as pinned commits.
	dirty, err := gitIsDirty(ctx, realSource)
	if err != nil {
		return nil, err
	}
	if dirty {
		return nil, ValidationError{
			Field:       "source.ref",
			Code:        "dirty_checkout",
			Message:     "source checkout has uncommitted or untracked changes",
			Remediation: "commit or clean the reviewed source checkout before importing",
		}
	}

	headSHA, err := gitHeadSHA(ctx, realSource)
	if err != nil {
		return nil, err
	}
	originURL, err := gitOriginHTTPSURL(ctx, realSource)
	if err != nil {
		return nil, err
	}

	manifestPath, err := DiscoverManifest(realSource, opts.ExplicitInput)
	if err != nil {
		return nil, err
	}

	rec, rawMap, err := ParseFile(manifestPath)
	if err != nil {
		return nil, err
	}

	// Cross-check source.url against checkout origin when origin is configured.
	if originURL != "" && normalizeRepoURL(rec.Source.URL) != normalizeRepoURL(originURL) {
		return nil, ValidationError{
			Field:       "source.url",
			Code:        "source_url_mismatch",
			Message:     fmt.Sprintf("manifest source.url %q does not match checkout origin %q", rec.Source.URL, originURL),
			Remediation: "align source.url with the reviewed checkout remote origin",
		}
	}

	// Resolve UNRESOLVED ref from checkout HEAD, or cross-check an already-pinned ref.
	if rec.Source.Ref == UnresolvedRef {
		rec.Source.Ref = headSHA
		if srcMap, ok := rawMap["source"].(map[string]any); ok {
			srcMap["ref"] = headSHA
		}
	} else if rec.Source.Ref != headSHA {
		return nil, ValidationError{
			Field:       "source.ref",
			Code:        "source_ref_mismatch",
			Message:     fmt.Sprintf("manifest source.ref %q does not match checkout HEAD %q", rec.Source.Ref, headSHA),
			Remediation: "check out the exact pinned commit or set source.ref to UNRESOLVED in the source draft",
		}
	}

	// Verify optional source.path exists inside the checkout without symlink escape.
	if rec.Source.Path != "" {
		subPath := filepath.Join(realSource, filepath.FromSlash(rec.Source.Path))
		if err := ensureWithinRoot(realSource, subPath); err != nil {
			return nil, err
		}
	}

	// Re-build rawMap from canonical struct so schema validation sees the exact
	// normalized object being written.
	canonical, err := CanonicalJSON(rec)
	if err != nil {
		return nil, err
	}
	var normalizedMap map[string]any
	if err := json.Unmarshal(canonical, &normalizedMap); err != nil {
		return nil, fmt.Errorf("unmarshal canonical json: %w", err)
	}

	if err := Validate(rec, normalizedMap, ValidateOptions{
		Mode:                ModeSubmitted,
		AllowFixtureOrigins: opts.AllowFixtureOrigins,
	}); err != nil {
		return nil, err
	}

	res := &ImportResult{
		Recipe:         rec,
		InputPath:      manifestPath,
		OutputPath:     opts.OutputPath,
		ResolvedURL:    rec.Source.URL,
		ResolvedRef:    headSHA,
		CanonicalBytes: canonical,
	}

	if opts.ValidateOnly {
		return res, nil
	}

	if err := writeFileAtomic(opts.OutputPath, canonical, opts.Force); err != nil {
		return nil, err
	}
	return res, nil
}

func writeFileAtomic(dest string, data []byte, force bool) error {
	if !force {
		if _, err := os.Lstat(dest); err == nil {
			return ValidationError{
				Field:       "output",
				Code:        "output_exists",
				Message:     fmt.Sprintf("output file %q already exists", dest),
				Remediation: "pass --force to overwrite an existing file, or choose a new output path",
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat output path: %w", err)
		}
	}

	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".ans-recipe-import-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp output file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp output file: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp output file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp output file: %w", err)
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return fmt.Errorf("atomic rename to %q: %w", dest, err)
	}
	cleanup = false
	return nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	gctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(gctx, "git", append([]string{"-C", dir}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func gitIsDirty(ctx context.Context, dir string) (bool, error) {
	out, err := runGit(ctx, dir, "status", "--porcelain")
	if err != nil {
		return false, ValidationError{
			Field:       "source",
			Code:        "not_a_git_repo",
			Message:     fmt.Sprintf("source directory is not a readable Git checkout: %v", err),
			Remediation: "point --source to a clean local Git checkout of the connector repository",
		}
	}
	return out != "", nil
}

func gitHeadSHA(ctx context.Context, dir string) (string, error) {
	sha, err := runGit(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", ValidationError{
			Field:       "source.ref",
			Code:        "unresolved_head",
			Message:     fmt.Sprintf("cannot resolve HEAD commit: %v", err),
			Remediation: "ensure the source repository has at least one commit",
		}
	}
	sha = strings.ToLower(sha)
	if !commitSHARegex.MatchString(sha) {
		return "", ValidationError{
			Field:       "source.ref",
			Code:        "unresolved_head",
			Message:     fmt.Sprintf("resolved HEAD %q is not a 40-character commit SHA", sha),
			Remediation: "check out a valid Git commit",
		}
	}
	return sha, nil
}

func gitOriginHTTPSURL(ctx context.Context, dir string) (string, error) {
	raw, err := runGit(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		// Local test repos without an origin remote are permitted; manifest
		// source.url is still validated as a public HTTPS URL.
		return "", nil
	}
	return normalizeRepoURL(raw), nil
}

func normalizeRepoURL(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	if strings.HasPrefix(s, "git@github.com:") {
		s = "https://github.com/" + strings.TrimPrefix(s, "git@github.com:")
	}
	return s
}
