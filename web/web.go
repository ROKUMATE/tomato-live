// Package web holds the built frontend. `make web` fills dist; without it the binary
// still builds, and serves only the API.
package web

import (
	"embed"
	"io/fs"
)

// all: or files that start with a dot are left out, and without a build
// dist/.gitkeep is the only one.
//
//go:embed all:dist
var dist embed.FS

// Files returns the built frontend, or nil when it was not built.
func Files() fs.FS {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // unreachable: the directory is embedded above
	}
	if _, err := fs.Stat(files, "index.html"); err != nil {
		return nil
	}
	return files
}
