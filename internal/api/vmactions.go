package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ogpve/internal/db"
	"ogpve/internal/vmimg"
)

func isVMTaskType(t string) bool { return strings.HasPrefix(t, "vm.") }

// vmActionMap memetakan aksi REST ke tipe task + mode.
var vmActionMap = map[string]struct {
	taskType string
	mode     string
}{
	"start":    {"vm.start", ""},
	"stop":     {"vm.stop", "stop"},
	"shutdown": {"vm.shutdown", "shutdown"},
	"reset":    {"vm.reset", ""},
	"suspend":  {"vm.suspend", ""},
	"resume":   {"vm.resume", ""},
}

// handleVMAction: POST /api/v1/vms/{vmid}/actions/{action} -> 202 task.
func (s *Server) handleVMAction(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	action := r.PathValue("action")
	spec, known := vmActionMap[action]
	if !known {
		writeError(w, http.StatusBadRequest, "bad_request", "aksi tidak dikenal: "+action)
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	params := map[string]any{"vmid": vmid}
	if spec.mode != "" {
		params["mode"] = spec.mode
	}
	rawParams, _ := json.Marshal(params)
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), spec.taskType, rawParams, "vm:"+strconv.Itoa(vmid))
	if aerr != nil {
		writeError(w, aerr.status, aerr.code, aerr.message)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

// resolveSourceDisks mengisi format/ukuran disk dari berkas import sumbernya.
// Mengembalikan false bila sudah menulis respons error.
func (s *Server) resolveSourceDisks(w http.ResponseWriter, r *http.Request, disks []db.NewDisk) bool {
	for i := range disks {
		srcID := disks[i].SourceFileID
		if srcID <= 0 {
			continue
		}
		// Disk CD-ROM ISO: bus ide + readonly menunjuk berkas ISO terunggah;
		// ditautkan langsung (tidak disalin), storage mengikuti pemilik ISO.
		if disks[i].Readonly && disks[i].Bus == "ide" {
			file, err := s.db.GetStorageFile(r.Context(), srcID)
			if err != nil {
				writeError(w, http.StatusBadRequest, "bad_request", "source_file_id tidak ditemukan: "+strconv.FormatInt(srcID, 10))
				return false
			}
			if file.Kind != "iso" {
				writeError(w, http.StatusBadRequest, "bad_request", "disk CD-ROM harus menunjuk berkas kind=iso")
				return false
			}
			disks[i].Filename = file.Filename
			disks[i].Format = "raw"
			disks[i].SizeGB = 1
			disks[i].StorageID = file.StorageID
			continue
		}
		file, err := s.db.GetStorageFile(r.Context(), srcID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "source_file_id tidak ditemukan: "+strconv.FormatInt(srcID, 10))
			return false
		}
		if file.Kind != "import" {
			writeError(w, http.StatusBadRequest, "bad_request", "source_file_id harus berkas kind=import")
			return false
		}
		format, convErr := s.detectImportFormat(r, file)
		if convErr != nil {
			writeError(w, http.StatusBadRequest, "bad_request", convErr.Error())
			return false
		}
		if disks[i].Format == "" {
			disks[i].Format = format
		}
		if disks[i].SizeGB <= 0 {
			sizeGB := int((file.SizeBytes + (1 << 30) - 1) >> 30)
			if disks[i].Format == "qcow2" {
				// Ukuran berkas qcow2 != ukuran virtualnya (cloud image: 403 MB berkas, 3,5 GiB virtual).
				if srcStorage, sErr := s.db.GetStorage(r.Context(), file.StorageID); sErr == nil {
					if vs := vmimg.VirtualSizeGib(diskPathForImport(srcStorage.Path, file)); vs > 0 {
						sizeGB = vs
					}
				}
			}
			if sizeGB < 1 {
				sizeGB = 1
			}
			disks[i].SizeGB = sizeGB
		}
	}
	return true
}

// detectImportFormat membaca magic bytes berkas import: cloud image Ubuntu
// (.img) pada dasarnya qcow2 (magic "QFI\xfb") — ekstensi saja tidak cukup.
func (s *Server) detectImportFormat(r *http.Request, file db.StorageFile) (string, error) {
	srcStorage, err := s.db.GetStorage(r.Context(), file.StorageID)
	if err != nil {
		return "", errors.New("storage asal berkas import tidak ditemukan")
	}
	full := filepath.Join(srcStorage.Path, kindDir(file.Kind), filepath.Base(file.Filename))
	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	magic := make([]byte, 4)
	if _, err := f.Read(magic); err == nil && string(magic) == "QFI\xfb" {
		return "qcow2", nil
	}
	return importFormat(file.Filename)
}

func importFormat(filename string) (string, error) {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".qcow2"):
		return "qcow2", nil
	case strings.HasSuffix(lower, ".raw"), strings.HasSuffix(lower, ".img"):
		return "raw", nil
	case strings.HasSuffix(lower, ".iso"):
		return "raw", nil
	case strings.HasSuffix(lower, ".vmdk"):
		return "", errors.New("import .vmdk butuh konversi qemu-img (menyusul)")
	default:
		return "", errors.New("format berkas import tidak didukung: " + filename)
	}
}

// createOneDiskFile membuat berkas satu disk (salinan import atau kosong baru).
func (s *Server) createOneDiskFile(r *http.Request, vmid int, d db.VMDisk, destStoragePath string) error {
	if d.Readonly && d.Bus == "ide" {
		return nil // CD-ROM: berkas ISO sudah ada di folder iso/ storage pemiliknya
	}
	dest := diskPathFor(destStoragePath, vmid, d.Filename)
	if d.SourceFileID != nil && *d.SourceFileID > 0 {
		file, err := s.db.GetStorageFile(r.Context(), *d.SourceFileID)
		if err != nil {
			return err
		}
		srcStorage, err := s.db.GetStorage(r.Context(), file.StorageID)
		if err != nil {
			return err
		}
		srcPath := diskPathForImport(srcStorage.Path, file)
		return vmimg.Copy(srcPath, dest)
	}
	return vmimg.Create(dest, d.Format, d.SizeGB)
}

func diskPathForImport(storagePath string, file db.StorageFile) string {
	return storagePath + "/" + kindDir(file.Kind) + "/" + baseName(file.Filename)
}

func baseName(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}
