// Package locales holds the texts of the CLI, one JSON file per language.
package locales

import "embed"

// FS contains a file named <language>.json for each language.
//
//go:embed *.json
var FS embed.FS
