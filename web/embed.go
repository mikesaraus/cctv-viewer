// Package web embeds the built frontend (web/dist, made by `npm run build`).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist is the built frontend, rooted at dist/ (index.html at its top).
var Dist fs.FS

func init() {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // dist is a fixed, valid path
	}
	Dist = sub
}
