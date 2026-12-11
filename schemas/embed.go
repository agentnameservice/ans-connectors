// SPDX-License-Identifier: Apache-2.0

// Package schemas embeds the versioned ANS connector recipe JSON Schema.
package schemas

import _ "embed"

// ANSReadinessV1 contains the canonical Draft 2020-12 JSON Schema for ans-readiness.v1.
//
//go:embed ans-readiness.v1.schema.json
var ANSReadinessV1 []byte
