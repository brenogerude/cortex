// internal/assets/assets.go
package assets

import (
	"embed"
	"io/fs"
)

// distFS holds the built SPA. Go's embed cannot reference paths outside the
// package dir (no ".."), so `make build` copies ui/dist into ./dist before
// compiling. A placeholder index.html keeps the package compiling beforehand.
//
//go:embed all:dist
var distFS embed.FS

// FS returns the embedded SPA build rooted at its top (index.html at "/").
func FS() (fs.FS, error) {
	return fs.Sub(distFS, "dist")
}
