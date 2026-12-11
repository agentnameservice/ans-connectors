// SPDX-License-Identifier: Apache-2.0

package recipe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// MaxManifestBytes bounds untrusted recipe metadata size (64 KiB).
	MaxManifestBytes = 64 * 1024
	// MaxNestingDepth bounds JSON/YAML container nesting depth.
	MaxNestingDepth = 16
	// MaxCollectionItems bounds individual array or object sizes.
	MaxCollectionItems = 64
)

// DiscoverManifest locates ans.json or ans.yaml in dir, or validates an
// explicit manifest path. If both ans.json and ans.yaml exist at dir and
// explicitPath is empty, it fails with an explicit ambiguity error.
func DiscoverManifest(dir, explicitPath string) (string, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve directory: %w", err)
	}
	realDir, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return "", fmt.Errorf("eval directory symlinks: %w", err)
	}

	if explicitPath != "" {
		candidate := explicitPath
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(absDir, candidate)
		}
		if err := ensureWithinRoot(realDir, candidate); err != nil {
			return "", err
		}
		return candidate, nil
	}

	jsonPath := filepath.Join(absDir, "ans.json")
	yamlPath := filepath.Join(absDir, "ans.yaml")

	hasJSON := fileExists(jsonPath)
	hasYAML := fileExists(yamlPath)

	switch {
	case hasJSON && hasYAML:
		return "", ValidationError{
			Field:       "$",
			Code:        "ambiguous_manifest",
			Message:     "both ans.json and ans.yaml exist in directory",
			Remediation: "keep only one root manifest or pass an explicit file path with --input",
		}
	case hasJSON:
		if err := ensureWithinRoot(realDir, jsonPath); err != nil {
			return "", err
		}
		return jsonPath, nil
	case hasYAML:
		if err := ensureWithinRoot(realDir, yamlPath); err != nil {
			return "", err
		}
		return yamlPath, nil
	default:
		return "", ValidationError{
			Field:       "$",
			Code:        "manifest_not_found",
			Message:     "neither ans.json nor ans.yaml found in directory",
			Remediation: "create ans.json (or ans.yaml) from templates/remote-mcp/ or pass --input",
		}
	}
}

func fileExists(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

func ensureWithinRoot(realRoot, target string) error {
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return ValidationError{
			Field:       "source.path",
			Code:        "invalid_path",
			Message:     fmt.Sprintf("cannot resolve path %q: %v", target, err),
			Remediation: "ensure the target file exists inside the source checkout",
		}
	}
	rel, err := filepath.Rel(realRoot, realTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return ValidationError{
			Field:       "source.path",
			Code:        "path_escape",
			Message:     fmt.Sprintf("path %q resolves outside root directory", target),
			Remediation: "remove symlinks or traversal segments pointing outside the checkout",
		}
	}
	return nil
}

// ParseFile reads and strictly parses a JSON or YAML recipe file.
func ParseFile(path string) (*Recipe, map[string]any, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("stat manifest: %w", err)
	}
	if info.IsDir() {
		return nil, nil, ValidationError{
			Field:       "$",
			Code:        "invalid_input",
			Message:     "manifest path is a directory",
			Remediation: "specify a JSON or YAML manifest file",
		}
	}
	if info.Size() > MaxManifestBytes {
		return nil, nil, ValidationError{
			Field:       "$",
			Code:        "size_exceeded",
			Message:     fmt.Sprintf("manifest size %d bytes exceeds limit of %d bytes", info.Size(), MaxManifestBytes),
			Remediation: "keep recipe metadata concise and under 64 KiB",
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read manifest: %w", err)
	}

	ext := strings.ToLower(filepath.Ext(path))
	format := "json"
	switch ext {
	case ".json":
		format = "json"
	case ".yaml", ".yml":
		format = "yaml"
	default:
		if strings.HasSuffix(strings.ToLower(path), ".yaml.example") || strings.HasSuffix(strings.ToLower(path), ".yml.example") {
			format = "yaml"
		} else {
			return nil, nil, ValidationError{
				Field:       "$",
				Code:        "unsupported_format",
				Message:     fmt.Sprintf("unsupported manifest extension %q", ext),
				Remediation: "use .json or .yaml",
			}
		}
	}
	return ParseBytes(data, format)
}

// ParseBytes strictly parses raw JSON or YAML bytes into a Recipe and a
// normalized JSON-compatible map for JSON Schema validation.
func ParseBytes(data []byte, format string) (*Recipe, map[string]any, error) {
	if len(data) == 0 {
		return nil, nil, ValidationError{
			Field:       "$",
			Code:        "empty_manifest",
			Message:     "manifest is empty",
			Remediation: "provide a valid ans-readiness.v1 JSON or YAML object",
		}
	}
	if len(data) > MaxManifestBytes {
		return nil, nil, ValidationError{
			Field:       "$",
			Code:        "size_exceeded",
			Message:     fmt.Sprintf("manifest size %d bytes exceeds limit of %d bytes", len(data), MaxManifestBytes),
			Remediation: "keep recipe metadata under 64 KiB",
		}
	}

	var raw any
	var err error
	switch strings.ToLower(format) {
	case "json":
		raw, err = parseStrictJSON(data)
	case "yaml", "yml":
		raw, err = parseStrictYAML(data)
	default:
		return nil, nil, ValidationError{
			Field:       "$",
			Code:        "unsupported_format",
			Message:     fmt.Sprintf("unsupported format %q", format),
			Remediation: "use json or yaml",
		}
	}
	if err != nil {
		return nil, nil, err
	}

	rootMap, ok := raw.(map[string]any)
	if !ok {
		return nil, nil, ValidationError{
			Field:       "$",
			Code:        "invalid_root",
			Message:     "recipe root must be a JSON/YAML object",
			Remediation: "provide a top-level mapping/object",
		}
	}

	// Re-encode normalized map to JSON and decode strictly into Recipe struct.
	normalized, err := json.Marshal(rootMap)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal normalized manifest: %w", err)
	}

	var rec Recipe
	dec := json.NewDecoder(bytes.NewReader(normalized))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		// Return rootMap as well so schema validation can report field-level errors
		// when the issue is an unknown field or type mismatch.
		return nil, rootMap, ValidationError{
			Field:       "$",
			Code:        "decode_error",
			Message:     err.Error(),
			Remediation: "ensure all fields match schemas/ans-readiness.v1.schema.json",
		}
	}
	return &rec, rootMap, nil
}

func parseStrictJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	val, err := decodeJSONValue(dec, "$", 0)
	if err != nil {
		return nil, err
	}
	// Reject trailing tokens after root JSON value.
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, ValidationError{
			Field:       "$",
			Code:        "trailing_data",
			Message:     "unexpected trailing content after JSON document",
			Remediation: "ensure the file contains a single JSON object",
		}
	}
	return val, nil
}

func decodeJSONValue(dec *json.Decoder, path string, depth int) (any, error) {
	if depth > MaxNestingDepth {
		return nil, ValidationError{
			Field:       path,
			Code:        "depth_exceeded",
			Message:     fmt.Sprintf("nesting depth exceeds maximum of %d", MaxNestingDepth),
			Remediation: "flatten nested structures",
		}
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, ValidationError{
			Field:       path,
			Code:        "malformed_json",
			Message:     fmt.Sprintf("invalid JSON: %v", err),
			Remediation: "fix JSON syntax",
		}
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}

	switch delim {
	case '{':
		obj := make(map[string]any)
		count := 0
		for dec.More() {
			count++
			if count > MaxCollectionItems {
				return nil, ValidationError{
					Field:       path,
					Code:        "collection_exceeded",
					Message:     fmt.Sprintf("object exceeds maximum of %d keys", MaxCollectionItems),
					Remediation: "reduce object size",
				}
			}
			keyTok, err := dec.Token()
			if err != nil {
				return nil, ValidationError{
					Field:       path,
					Code:        "malformed_json",
					Message:     fmt.Sprintf("invalid JSON object key: %v", err),
					Remediation: "fix JSON syntax",
				}
			}
			key, ok := keyTok.(string)
			if !ok {
				return nil, ValidationError{
					Field:       path,
					Code:        "malformed_json",
					Message:     "JSON object key must be a string",
					Remediation: "use string keys",
				}
			}
			childPath := joinFieldPath(path, key)
			if _, exists := obj[key]; exists {
				return nil, ValidationError{
					Field:       childPath,
					Code:        "duplicate_key",
					Message:     fmt.Sprintf("duplicate JSON key %q", key),
					Remediation: "remove duplicate key",
				}
			}
			val, err := decodeJSONValue(dec, childPath, depth+1)
			if err != nil {
				return nil, err
			}
			obj[key] = val
		}
		// Consume closing '}'
		if _, err := dec.Token(); err != nil {
			return nil, ValidationError{
				Field:       path,
				Code:        "malformed_json",
				Message:     fmt.Sprintf("unterminated JSON object: %v", err),
				Remediation: "fix JSON syntax",
			}
		}
		return obj, nil

	case '[':
		arr := make([]any, 0)
		for dec.More() {
			if len(arr) >= MaxCollectionItems {
				return nil, ValidationError{
					Field:       path,
					Code:        "collection_exceeded",
					Message:     fmt.Sprintf("array exceeds maximum of %d items", MaxCollectionItems),
					Remediation: "reduce array length",
				}
			}
			elemPath := fmt.Sprintf("%s[%d]", path, len(arr))
			val, err := decodeJSONValue(dec, elemPath, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		// Consume closing ']'
		if _, err := dec.Token(); err != nil {
			return nil, ValidationError{
				Field:       path,
				Code:        "malformed_json",
				Message:     fmt.Sprintf("unterminated JSON array: %v", err),
				Remediation: "fix JSON syntax",
			}
		}
		return arr, nil

	default:
		return nil, ValidationError{
			Field:       path,
			Code:        "malformed_json",
			Message:     fmt.Sprintf("unexpected JSON delimiter %q", delim),
			Remediation: "fix JSON syntax",
		}
	}
}

func parseStrictYAML(data []byte) (any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, ValidationError{
			Field:       "$",
			Code:        "malformed_yaml",
			Message:     fmt.Sprintf("invalid YAML: %v", err),
			Remediation: "fix YAML syntax",
		}
	}
	// Reject multi-document YAML streams.
	var second yaml.Node
	if err := dec.Decode(&second); !errors.Is(err, io.EOF) {
		return nil, ValidationError{
			Field:       "$",
			Code:        "multi_document_yaml",
			Message:     "multi-document YAML streams are not allowed",
			Remediation: "provide a single YAML document",
		}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, ValidationError{
			Field:       "$",
			Code:        "empty_manifest",
			Message:     "YAML document is empty",
			Remediation: "provide a valid ans-readiness.v1 YAML mapping",
		}
	}
	return convertYAMLNode(doc.Content[0], "$", 0)
}

func convertYAMLNode(node *yaml.Node, path string, depth int) (any, error) {
	if depth > MaxNestingDepth {
		return nil, ValidationError{
			Field:       path,
			Code:        "depth_exceeded",
			Message:     fmt.Sprintf("nesting depth exceeds maximum of %d", MaxNestingDepth),
			Remediation: "flatten nested structures",
		}
	}
	if node.Anchor != "" {
		return nil, ValidationError{
			Field:       path,
			Code:        "unsafe_yaml_anchor",
			Message:     fmt.Sprintf("YAML anchor &%s is not permitted", node.Anchor),
			Remediation: "expand values explicitly without YAML anchors or aliases",
		}
	}
	if node.Kind == yaml.AliasNode {
		return nil, ValidationError{
			Field:       path,
			Code:        "unsafe_yaml_alias",
			Message:     "YAML aliases are not permitted",
			Remediation: "expand values explicitly without YAML aliases",
		}
	}
	if err := checkSafeYAMLTag(node.Tag, path); err != nil {
		return nil, err
	}

	switch node.Kind {
	case yaml.MappingNode:
		if len(node.Content)/2 > MaxCollectionItems {
			return nil, ValidationError{
				Field:       path,
				Code:        "collection_exceeded",
				Message:     fmt.Sprintf("mapping exceeds maximum of %d keys", MaxCollectionItems),
				Remediation: "reduce mapping size",
			}
		}
		obj := make(map[string]any, len(node.Content)/2)
		for i := 0; i < len(node.Content); i += 2 {
			kNode := node.Content[i]
			vNode := node.Content[i+1]
			if kNode.Kind != yaml.ScalarNode || kNode.Tag == "!!merge" || kNode.Value == "<<" {
				return nil, ValidationError{
					Field:       path,
					Code:        "unsafe_yaml_key",
					Message:     "YAML merge keys (<<) and non-string keys are not permitted",
					Remediation: "use plain string keys without merge operators",
				}
			}
			if kNode.Tag != "" && kNode.Tag != "!!str" {
				return nil, ValidationError{
					Field:       path,
					Code:        "unsafe_yaml_key",
					Message:     fmt.Sprintf("mapping key %q must be a string, got tag %s", kNode.Value, kNode.Tag),
					Remediation: "quote or write plain string keys",
				}
			}
			key := kNode.Value
			childPath := joinFieldPath(path, key)
			if _, exists := obj[key]; exists {
				return nil, ValidationError{
					Field:       childPath,
					Code:        "duplicate_key",
					Message:     fmt.Sprintf("duplicate YAML key %q", key),
					Remediation: "remove duplicate key",
				}
			}
			val, err := convertYAMLNode(vNode, childPath, depth+1)
			if err != nil {
				return nil, err
			}
			obj[key] = val
		}
		return obj, nil

	case yaml.SequenceNode:
		if len(node.Content) > MaxCollectionItems {
			return nil, ValidationError{
				Field:       path,
				Code:        "collection_exceeded",
				Message:     fmt.Sprintf("sequence exceeds maximum of %d items", MaxCollectionItems),
				Remediation: "reduce sequence length",
			}
		}
		arr := make([]any, 0, len(node.Content))
		for idx, item := range node.Content {
			elemPath := fmt.Sprintf("%s[%d]", path, idx)
			val, err := convertYAMLNode(item, elemPath, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		return arr, nil

	case yaml.ScalarNode:
		var decoded any
		if err := node.Decode(&decoded); err != nil {
			return nil, ValidationError{
				Field:       path,
				Code:        "malformed_yaml",
				Message:     fmt.Sprintf("invalid scalar value: %v", err),
				Remediation: "use standard JSON-compatible scalar values",
			}
		}
		// Normalize integer types to float64 so JSON Schema validation sees
		// identical value types for both JSON and YAML inputs.
		switch v := decoded.(type) {
		case int:
			return float64(v), nil
		case int64:
			return float64(v), nil
		case uint64:
			return float64(v), nil
		default:
			return decoded, nil
		}

	default:
		return nil, ValidationError{
			Field:       path,
			Code:        "malformed_yaml",
			Message:     fmt.Sprintf("unsupported YAML node kind %d", node.Kind),
			Remediation: "use standard mappings, sequences, and scalars",
		}
	}
}

func checkSafeYAMLTag(tag, path string) error {
	switch tag {
	case "", "!!map", "!!seq", "!!str", "!!int", "!!float", "!!bool", "!!null":
		return nil
	default:
		return ValidationError{
			Field:       path,
			Code:        "unsafe_yaml_tag",
			Message:     fmt.Sprintf("YAML tag %q is not permitted", tag),
			Remediation: "remove custom or non-JSON YAML tags",
		}
	}
}

func joinFieldPath(parent, key string) string {
	if parent == "$" || parent == "" {
		return key
	}
	return parent + "." + key
}
