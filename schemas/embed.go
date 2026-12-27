// Package schemas embeds the JSON Schemas generated from the configuration Go
// types (make schema). They are used for validation at runtime and printed by
// tapyr schema.
package schemas

import "embed"

// FS holds the schemas of tapyr/v1beta1, generated, under v1beta1/, and
// those of tapyr/v1alpha1, frozen until v1.0 stops reading it (ADR 0019),
// under v1alpha1/.
//
//go:embed v1alpha1/*.json v1beta1/*.json
var FS embed.FS

// Current is the directory of the schemas of the current format.
const Current = "v1beta1/"
