// SPDX-License-Identifier: AGPL-3.0-only

// Package web embeds the built single-page app (web/dist, produced by
// `pnpm -C web build`) into the liftoss binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built SPA. It holds only .gitkeep when the web app was
// not built; the API server then serves a short notice instead.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
