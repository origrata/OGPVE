package api

import (
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// serveStatic menyajikan aset Vue ter-embed dengan fallback SPA ke index.html.
// Mengembalikan false bila index.html tidak ada (frontend belum dibuild),
// sehingga handleRoot jatuh ke respons JSON (perilaku dev pra-M2).
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) bool {
	if s.webFS == nil {
		return false
	}
	if _, err := fs.Stat(s.webFS, "index.html"); err != nil {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		return false
	}

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	// Aset nyata (berkas ada) disajikan langsung; rute SPA jatuh ke index.html.
	if s.serveFile(w, name) {
		return true
	}
	if path.Ext(name) != "" {
		writeError(w, http.StatusNotFound, "not_found", "aset tidak ada")
		return true
	}
	return s.serveFile(w, "index.html")
}

// serveFile menulis satu berkas dari FS; false bila tidak ada/di-rektor.
func (s *Server) serveFile(w http.ResponseWriter, name string) bool {
	f, err := s.webFS.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if strings.HasPrefix(name, "assets/") {
		// Aset hasil build Vite sudah ter-hash per berkas: aman di-cache lama.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return true
}
