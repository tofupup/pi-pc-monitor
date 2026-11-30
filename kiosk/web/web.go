// Package web embeds the Kiosk's page.
package web

import "embed"

// Files is the page, served from the root.
//
//go:embed index.html page.css page.js fonts
var Files embed.FS
