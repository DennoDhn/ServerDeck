// Package web embeds the user interface into the binary.
package web

import "embed"

//go:embed index.html app.css sw.js manifest.webmanifest js icons
var FS embed.FS
