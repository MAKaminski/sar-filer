// Package web embeds the front-end. One HTML file, one script, one
// stylesheet: the screens in the blueprint's prototype, wired to /v1.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var static embed.FS

// FS is the served tree (index.html at the root).
func FS() fs.FS {
	sub, _ := fs.Sub(static, "static")
	return sub
}
