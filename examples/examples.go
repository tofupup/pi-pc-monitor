// Package examples holds the shared example Reports that fix the Report's
// field names and shapes for the Reporter and the Kiosk.
package examples

import "embed"

//go:embed reports/*.json
var files embed.FS

// Report returns the named example Report, such as "valid".
func Report(name string) ([]byte, error) {
	return files.ReadFile("reports/" + name + ".json")
}
