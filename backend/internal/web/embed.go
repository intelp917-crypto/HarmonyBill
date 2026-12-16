package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the embedded frontend build.
func Dist() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}
