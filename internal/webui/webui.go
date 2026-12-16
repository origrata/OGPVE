// Package webui men-embed hasil build frontend Vue (web/ -> dist/ saat `make build-ui`).
// Folder dist/ sengaja nyaris kosong di repo (.gitkeep) agar `go build` tetap berhasil
// sebelum frontend dibuild; index.html yang absen membuat API menyajikan JSON root.
package webui

import (
	"embed"
	"io/fs"
	"log/slog"
)

//go:embed all:dist
var distFS embed.FS

// Root mengembalikan FS pada folder dist hasil build Vue.
func Root() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		slog.Warn("webui: sub fs dist gagal", "error", err)
		return nil
	}
	return sub
}
