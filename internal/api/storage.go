package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	urlpkg "net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"ogpve/internal/db"
	"ogpve/internal/vmimg"
)

var (
	storageNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	bridgeNameRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	vmNameRe      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	macRe         = regexp.MustCompile(`^([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}$`)
)

const maxUploadBytes = 20 << 30 // 20 GiB batas satu upload M4

func parsePathInt64(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	v, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", name+" harus angka")
		return 0, false
	}
	return v, true
}

func (s *Server) storageOr404(w http.ResponseWriter, r *http.Request, id int64) (db.Storage, bool) {
	st, err := s.db.GetStorage(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "storage tidak ada")
		return db.Storage{}, false
	}
	if err != nil {
		s.logger.Error("ambil storage gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca storage")
		return db.Storage{}, false
	}
	return st, true
}

type createStorageRequest struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Path string `json:"path"`
}

// handleCreateStorage: POST /api/v1/storages {name,type:"dir",path}
func (s *Server) handleCreateStorage(w http.ResponseWriter, r *http.Request) {
	var req createStorageRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if !storageNameRe.MatchString(req.Name) {
		writeError(w, http.StatusBadRequest, "bad_request", "nama storage harus [A-Za-z0-9_-] dan diawali alfanumerik")
		return
	}
	if req.Type != "dir" {
		writeError(w, http.StatusBadRequest, "unsupported_type", "saat M4 hanya tipe storage 'dir' yang didukung")
		return
	}
	if !filepath.IsAbs(req.Path) {
		writeError(w, http.StatusBadRequest, "bad_request", "path storage harus absolut")
		return
	}
	for _, sub := range []string{"iso", "import", "images", "backups", "template"} {
		if err := os.MkdirAll(filepath.Join(req.Path, sub), 0o755); err != nil {
			writeError(w, http.StatusInternalServerError, "mkdir_failed", "tidak bisa membuat folder storage: "+err.Error())
			return
		}
	}
	st, err := s.db.CreateStorage(r.Context(), req.Name, req.Type, req.Path)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			writeError(w, http.StatusConflict, "already_exists", "nama storage sudah dipakai")
			return
		}
		s.logger.Error("buat storage gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat storage")
		return
	}
	writeJSON(w, http.StatusCreated, st)
}

// handleListStorages: GET /api/v1/storages
func (s *Server) handleListStorages(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListStorages(r.Context())
	if err != nil {
		s.logger.Error("list storage gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca storage")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"storages": list})
}

// handleGetStorage: GET /api/v1/storages/{id}
func (s *Server) handleGetStorage(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathInt64(w, r, "id")
	if !ok {
		return
	}
	if st, ok := s.storageOr404(w, r, id); ok {
		writeJSON(w, http.StatusOK, st)
	}
}

// handleDeleteStorage: DELETE /api/v1/storages/{id}
func (s *Server) handleDeleteStorage(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathInt64(w, r, "id")
	if !ok {
		return
	}
	if _, ok := s.storageOr404(w, r, id); !ok {
		return
	}
	if err := s.db.DeleteStorage(r.Context(), id); err != nil {
		writeError(w, http.StatusConflict, "in_use", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

func validateUploadFilename(kind, filename string) error {
	if filename == "" || filename != filepath.Base(filename) || strings.ContainsAny(filename, "/\\\n\r") {
		return errors.New("filename tidak valid (hanya nama berkas polos)")
	}
	ext := strings.ToLower(filepath.Ext(filename))
	switch kind {
	case "iso":
		if ext != ".iso" {
			return errors.New("kind=iso hanya menerima .iso")
		}
	case "import":
		switch ext {
		case ".qcow2", ".raw", ".img", ".vmdk":
		default:
			return errors.New("kind=import menerima .qcow2/.raw/.img/.vmdk")
		}
	default:
		return fmt.Errorf("kind tidak dikenal: %s", kind)
	}
	return nil
}

func kindDir(kind string) string {
	if kind == "import" {
		return "import"
	}
	return "iso"
}

// validateHTTPSImportURL adalah sisi API dari validasi URL import (versi
// dialer berjalan di agent, lihat internal/hypervisor): hanya https,
// host ada, tanpa userinfo.
func validateHTTPSImportURL(raw string) (*urlpkg.URL, error) {
	u, err := urlpkg.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("URL tidak valid: %w", err)
	}
	if u.Scheme != "https" {
		return nil, errors.New("hanya URL https yang diizinkan")
	}
	if u.User != nil {
		return nil, errors.New("URL dengan userinfo ditolak")
	}
	if u.Hostname() == "" {
		return nil, errors.New("URL tanpa host")
	}
	return u, nil
}

type importURLParams struct {
	StorageID int64  `json:"storage_id"`
	URL       string `json:"url"`
	Filename  string `json:"filename"`
}

// handleImportURL: POST /api/v1/storages/{id}/import-url {url, filename?}
// Memvalidasi lalu mengantrekan task storage.import-url (202); unduhan,
// probe, dan pendaftaran berkas berjalan di agent.
func (s *Server) handleImportURL(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathInt64(w, r, "id")
	if !ok {
		return
	}
	st, ok := s.storageOr404(w, r, id)
	if !ok {
		return
	}
	if !st.Enabled {
		writeError(w, http.StatusConflict, "storage_disabled", "storage nonaktif")
		return
	}
	var in struct {
		URL      string `json:"url"`
		Filename string `json:"filename,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	u, err := validateHTTPSImportURL(in.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	filename := in.Filename
	if filename == "" {
		filename = path.Base(u.Path)
		if filename == "." || filename == "/" {
			writeError(w, http.StatusBadRequest, "bad_request", "URL tidak memuat nama berkas; isi filename secara eksplisit")
			return
		}
	}
	if err := validateUploadFilename("import", filename); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	existing, _ := s.db.ListStorageFiles(r.Context(), id, "import")
	for _, f := range existing {
		if f.Filename == filename {
			writeError(w, http.StatusConflict, "already_exists", "berkas dengan nama itu sudah ada")
			return
		}
	}
	params, err := json.Marshal(importURLParams{StorageID: id, URL: in.URL, Filename: filename})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "gagal menyiapkan task")
		return
	}
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), "storage.import-url", params,
		fmt.Sprintf("storage:%d:import-url", id))
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// handleUploadContent: POST /api/v1/storages/{id}/upload?filename=x.iso&kind=iso
// Body adalah isi berkas mentah (streaming); SHA-256 dihitung saat streaming.
func (s *Server) handleUploadContent(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathInt64(w, r, "id")
	if !ok {
		return
	}
	st, ok := s.storageOr404(w, r, id)
	if !ok {
		return
	}
	if !st.Enabled {
		writeError(w, http.StatusConflict, "storage_disabled", "storage nonaktif")
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind == "" {
		kind = "iso"
	}
	filename := r.URL.Query().Get("filename")
	if err := validateUploadFilename(kind, filename); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if r.ContentLength > maxUploadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "ukuran melebihi batas 20 GiB")
		return
	}
	existing, _ := s.db.ListStorageFiles(r.Context(), id, kind)
	for _, f := range existing {
		if f.Filename == filename {
			writeError(w, http.StatusConflict, "already_exists", "berkas dengan nama itu sudah ada")
			return
		}
	}

	dir := filepath.Join(st.Path, kindDir(kind))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "mkdir_failed", err.Error())
		return
	}
	rnd := make([]byte, 8)
	_, _ = rand.Read(rnd)
	tmpPath := filepath.Join(dir, ".upload-"+hex.EncodeToString(rnd))
	tmp, err := os.Create(tmpPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "tidak bisa membuat berkas sementara")
		return
	}
	cleanupTmp := func() { _ = tmp.Close(); _ = os.Remove(tmpPath) }

	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(r.Body, maxUploadBytes+1))
	if err != nil {
		cleanupTmp()
		s.logger.Warn("upload gagal di tengah jalan", "error", err)
		writeError(w, http.StatusInternalServerError, "upload_failed", "stream upload gagal")
		return
	}
	if size > maxUploadBytes {
		cleanupTmp()
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "ukuran melebihi batas 20 GiB")
		return
	}
	if size == 0 {
		cleanupTmp()
		writeError(w, http.StatusBadRequest, "bad_request", "body upload kosong")
		return
	}
	if err := tmp.Sync(); err != nil {
		cleanupTmp()
		writeError(w, http.StatusInternalServerError, "internal", "gagal menyimpan berkas")
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menutup berkas")
		return
	}
	if kind == "import" {
		// Berkas .img/.raw bisa saja bukan disk image (mis. teks yang ganti nama);
		// probe sebelum rename supaya VM tidak lahir dari disk sampah.
		if err := vmimg.ProbeDiskImage(tmpPath, filename); err != nil {
			cleanupTmp()
			if errors.Is(err, exec.ErrNotFound) {
				writeError(w, http.StatusInternalServerError, "internal", "qemu-img tidak tersedia di server")
				return
			}
			s.logger.Warn("upload import ditolak probe", "error", err, "filename", filename)
			writeError(w, http.StatusBadRequest, "bad_request", "berkas import bukan disk image: "+filename)
			return
		}
	}
	finalPath := filepath.Join(dir, filename)
	if _, err := os.Stat(finalPath); err == nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusConflict, "already_exists", "berkas sudah ada di disk storage")
		return
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menempatkan berkas")
		return
	}
	saved, err := s.db.AddStorageFile(r.Context(), db.StorageFile{
		StorageID: id, Kind: kind, Filename: filename, SizeBytes: size, SHA256: hex.EncodeToString(hash.Sum(nil)),
	})
	if err != nil {
		_ = os.Remove(finalPath)
		s.logger.Error("daftar konten upload gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mendaftarkan berkas")
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

// handleListContent: GET /api/v1/storages/{id}/content?kind=
func (s *Server) handleListContent(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathInt64(w, r, "id")
	if !ok {
		return
	}
	if _, ok := s.storageOr404(w, r, id); !ok {
		return
	}
	files, err := s.db.ListStorageFiles(r.Context(), id, r.URL.Query().Get("kind"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca konten")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

// handleDeleteContent: DELETE /api/v1/storages/{id}/content/{fileId}
func (s *Server) handleDeleteContent(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathInt64(w, r, "id")
	if !ok {
		return
	}
	fileID, ok := parsePathInt64(w, r, "fileId")
	if !ok {
		return
	}
	st, ok := s.storageOr404(w, r, id)
	if !ok {
		return
	}
	file, err := s.db.GetStorageFile(r.Context(), fileID)
	if err != nil || file.StorageID != id {
		writeError(w, http.StatusNotFound, "not_found", "konten tidak ada")
		return
	}
	full := filepath.Join(st.Path, kindDir(file.Kind), filepath.Base(file.Filename))
	if err := s.db.DeleteStorageFile(r.Context(), fileID); err != nil {
		if errors.Is(err, db.ErrStorageFileInUse) {
			writeError(w, http.StatusConflict, "in_use", "berkas masih dipakai disk VM")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus konten")
		return
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.logger.Warn("hapus berkas konten gagal (baris sudah terhapus)", "path", full, "error", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// diskPathFor menghitung path absolut berkas disk VM pada storage-nya.
func diskPathFor(storagePath string, vmid int, filename string) string {
	return filepath.Join(storagePath, "images", strconv.Itoa(vmid), filepath.Base(filename))
}
