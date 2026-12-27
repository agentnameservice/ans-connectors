// SPDX-License-Identifier: Apache-2.0

// Package schemas embeds the versioned ANS connector recipe JSON Schema.
package schemas

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
)

// ANSReadinessV1Digest is the pinned immutable SHA-256 hex digest of
// ans-readiness.v1.schema.json, coordinated with agentnameservice/ans-sdk-go.
const ANSReadinessV1Digest = "78fa69a0c7d3eb4af99bdeefae28b2cf3e1ede777e9863f12f22bce92f7d5015"

// ANSReadinessV1 contains the canonical Draft 2020-12 JSON Schema for ans-readiness.v1.
//
//go:embed ans-readiness.v1.schema.json
var ANSReadinessV1 []byte

// VerifyANSReadinessV1Digest checks that the embedded schema bytes match the
// pinned immutable SHA-256 digest.
func VerifyANSReadinessV1Digest() error {
	sum := sha256.Sum256(ANSReadinessV1)
	got := hex.EncodeToString(sum[:])
	if got != ANSReadinessV1Digest {
		return fmt.Errorf("ans-readiness.v1 schema digest mismatch: got %s, want %s", got, ANSReadinessV1Digest)
	}
	return nil
}
