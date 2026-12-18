package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"ogpve/internal/db"
)

func doJSON(t *testing.T, h http.Handler, cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rd)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStorageUploadAndVMPreview(t *testing.T) {
	h := testServer(t, "http://127.0.0.1:9")
	cookie := loginCookie(t, h, "admin", "benar")
	storagePath := filepath.Join(t.TempDir(), "pool")

	// Buat storage dir.
	rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/storages",
		`{"name":"local","type":"dir","path":"`+storagePath+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat storage -> %d %s", rec.Code, rec.Body.String())
	}
	var st db.Storage
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(storagePath, "iso")); err != nil {
		t.Fatalf("folder iso tidak dibuat: %v", err)
	}

	// Nama sama -> 409.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/storages",
		`{"name":"local","type":"dir","path":"`+storagePath+`"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("storage dobel -> %d, harap 409", rec.Code)
	}

	// Upload ISO (isi dummy) — streaming mentah.
	upReq := httptest.NewRequest(http.MethodPost,
		"/api/v1/storages/"+itoa64(st.ID)+"/upload?filename=uji.iso&kind=iso",
		strings.NewReader("ISI-ISO-INTI-PALSU"))
	upReq.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, upReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload -> %d %s", rec.Code, rec.Body.String())
	}
	var uploaded db.StorageFile
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	if uploaded.SizeBytes != int64(len("ISI-ISO-INTI-PALSU")) || uploaded.SHA256 == "" {
		t.Fatalf("upload tidak sesuai: %+v", uploaded)
	}
	if _, err := os.Stat(filepath.Join(storagePath, "iso", "uji.iso")); err != nil {
		t.Fatalf("berkas iso tidak ada di disk: %v", err)
	}

	// Upload traversal -> 400.
	badReq := httptest.NewRequest(http.MethodPost,
		"/api/v1/storages/"+itoa64(st.ID)+"/upload?filename=../jahat.iso&kind=iso",
		strings.NewReader("x"))
	badReq.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, badReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("upload traversal -> %d, harap 400", rec.Code)
	}

	// Buat VM dengan disk raw (tanpa perlu qemu-img di test).
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-uji","cores":2,"memory_mb":1024,"bios":"seabios","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":1,"format":"raw"}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat VM -> %d %s", rec.Code, rec.Body.String())
	}
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.VM.VMID != 100 || len(detail.Disks) != 1 {
		t.Fatalf("detail VM: %+v", detail)
	}
	diskPath := filepath.Join(storagePath, "images", "100", detail.Disks[0].Filename)
	if info, err := os.Stat(diskPath); err != nil || info.Size() != 1024*1024*1024 {
		t.Fatalf("berkas disk: %v size=%v", err, info)
	}

	// Preview qemu-args memuat disk & binary yang benar.
	rec = doJSON(t, h, cookie, http.MethodGet, "/api/v1/vms/100/qemu-args", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("qemu-args -> %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "qemu-system-x86_64") ||
		!strings.Contains(rec.Body.String(), "disk-virtio0.raw") {
		t.Fatalf("qemu-args tidak berisi harapan: %s", rec.Body.String())
	}

	// VM tidak dikenal -> 404; tanpa login -> 401 pada list VM.
	rec = doJSON(t, h, cookie, http.MethodGet, "/api/v1/vms/999", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("VM hantu -> %d, harap 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/vms", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("list VM tanpa login -> %d, harap 401", rec.Code)
	}
}

func TestVMActionEnqueuesTask(t *testing.T) {
	h := testServer(t, "http://127.0.0.1:9")
	cookie := loginCookie(t, h, "admin", "benar")
	storagePath := filepath.Join(t.TempDir(), "pool")
	rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/storages",
		`{"name":"local","type":"dir","path":"`+storagePath+`"}`)
	var st db.Storage
	_ = json.Unmarshal(rec.Body.Bytes(), &st)

	// Aksi tak dikenal -> 400 (VM pun belum ada; validasi aksi dulu).
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms/100/actions/terbang", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("aksi asing -> %d, harap 400", rec.Code)
	}
	// VM hantu -> 404.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms/100/actions/start", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("VM hantu -> %d, harap 404", rec.Code)
	}

	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-aksi","cores":1,"memory_mb":512,"disks":[{"storage_id":`+itoa64(st.ID)+`,"size_gb":1,"format":"raw"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat VM -> %d %s", rec.Code, rec.Body.String())
	}

	// Start -> 202 task vm.start; aksi kedua -> 409 (kunci resource vm:100).
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms/100/actions/start", "")
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"type":"vm.start"`) {
		t.Fatalf("start -> %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms/100/actions/reset", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("aksi kedua -> %d %s, harap 409", rec.Code, rec.Body.String())
	}

	// Console pada VM berhenti -> 409 vm_not_running (bukan 404).
	rec = doJSON(t, h, cookie, http.MethodGet, "/api/v1/vms/100/console", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("console VM mati -> %d %s, harap 409", rec.Code, rec.Body.String())
	}

	// Jadikan template (langsung): pertama 200 template=true, kedua 409.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms/100/actions/make-template", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"template":true`) {
		t.Fatalf("make-template -> %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms/100/actions/make-template", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("make-template dobel -> %d, harap 409", rec.Code)
	}
	// Snapshot pada VM template stopped boleh diantrekan (resource vm:100 masih
	// terkunci task start dari atas pada test ini, jadi di sini cukup pastikan
	// validasi nama buruk ditolak sebelum antrean dicek).
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms/100/snapshots", `{"name":"nama buruk!"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("snapshot nama buruk -> %d, harap 400", rec.Code)
	}
}

func TestValidateVMConfigPasswordNeedsUser(t *testing.T) {
	base := db.NewVM{Name: "vm-uji", Cores: 1, MemoryMB: 512}
	// Sandi tanpa user ditolak di batas API (create & update sama-sama lewat sini).
	noUser := base
	noUser.CloudInit = &db.VMCloudInit{Password: "rahasia123"}
	if msg := validateVMConfig(noUser); msg == "" {
		t.Fatal("password tanpa user harus ditolak validateVMConfig")
	}
	// Dengan user lolos; tanpa sandi+user juga lolos.
	withUser := base
	withUser.CloudInit = &db.VMCloudInit{User: "ubuntu", Password: "rahasia123"}
	if msg := validateVMConfig(withUser); msg != "" {
		t.Fatalf("password dengan user harus lolos, dapat: %s", msg)
	}
	noPass := base
	noPass.CloudInit = &db.VMCloudInit{User: "ubuntu"}
	if msg := validateVMConfig(noPass); msg != "" {
		t.Fatalf("tanpa password harus lolos, dapat: %s", msg)
	}
}

func TestValidateVMConfigBootOrder(t *testing.T) {
	base := db.NewVM{Name: "vm-uji", Cores: 1, MemoryMB: 512}
	for _, okOrder := range []string{"", "disk", "cdrom", "network", "cdrom;disk", "disk;cdrom", "scsi0;net0"} {
		v := base
		v.BootOrder = okOrder
		if msg := validateVMConfig(v); msg != "" {
			t.Fatalf("boot_order %q harus lolos, dapat: %s", okOrder, msg)
		}
	}
	for _, badOrder := range []string{"floppy", "disk;ngawur", "a=b", "disk;;cdrom", "dc"} {
		v := base
		v.BootOrder = badOrder
		if msg := validateVMConfig(v); msg == "" {
			t.Fatalf("boot_order %q harus ditolak", badOrder)
		}
	}
}

// PUT tanpa boot_order berarti "tidak mengubah": nilai tersimpan harus bertahan,
// bukan ditimpa string kosong yang membuat generator menghapus -boot order=.
func TestUpdateVMKeepsBootOrderWhenOmitted(t *testing.T) {
	h := testServer(t, "http://127.0.0.1:9")
	cookie := loginCookie(t, h, "admin", "benar")
	storagePath := filepath.Join(t.TempDir(), "pool")
	rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/storages",
		`{"name":"local","type":"dir","path":"`+storagePath+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat storage -> %d %s", rec.Code, rec.Body.String())
	}
	var st db.Storage
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-uji","cores":2,"memory_mb":1024,"bios":"seabios","boot_order":"cdrom;disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":1,"format":"raw"}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat VM -> %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, cookie, http.MethodPut, "/api/v1/vms/100",
		`{"name":"vm-uji","cores":2,"memory_mb":2048,"bios":"seabios"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update VM -> %d %s", rec.Code, rec.Body.String())
	}
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.VM.BootOrder != "cdrom;disk" {
		t.Fatalf("boot_order tertimpa saat PUT tanpa boot_order: %q", detail.VM.BootOrder)
	}
	if detail.VM.MemoryMB != 2048 {
		t.Fatalf("field lain ikut tersimpan: %+v", detail.VM)
	}
}

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }
