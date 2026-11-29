// Package taksha holds the assets embedded into the tak binary.
package taksha

import "embed"

// Templates contains the service templates that `tak new` scaffolds from.
//
//go:embed all:templates
var Templates embed.FS
