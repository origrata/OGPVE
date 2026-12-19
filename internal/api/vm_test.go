package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"ogpve/internal/auth"
	"ogpve/internal/db"
	"ogpve/internal/vmimg"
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
	// Autoinstall tanpa user ditolak; dengan user lolos.
	autoNoUser := base
	autoNoUser.CloudInit = &db.VMCloudInit{Autoinstall: true}
	if msg := validateVMConfig(autoNoUser); msg != "autoinstall membutuhkan user cloud-init" {
		t.Fatalf("autoinstall tanpa user -> %q, harap pesan autoinstall", msg)
	}
	autoUser := base
	autoUser.CloudInit = &db.VMCloudInit{Autoinstall: true, User: "ubuntu"}
	if msg := validateVMConfig(autoUser); msg != "" {
		t.Fatalf("autoinstall dengan user harus lolos, dapat: %s", msg)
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

func requireQemuImg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img tidak ada di mesin uji (CI memasang qemu-utils) — test import dilewati")
	}
}

func TestImportUploadRejectsNonDisk(t *testing.T) {
	requireQemuImg(t)
	h := testServer(t, "http://127.0.0.1:9")
	cookie := loginCookie(t, h, "admin", "benar")
	storagePath := filepath.Join(t.TempDir(), "pool")
	rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/storages",
		`{"name":"local","type":"dir","path":"`+storagePath+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat storage -> %d %s", rec.Code, rec.Body.String())
	}
	var st db.Storage
	json.Unmarshal(rec.Body.Bytes(), &st)
	upReq := httptest.NewRequest(http.MethodPost,
		"/api/v1/storages/"+itoa64(st.ID)+"/upload?filename=palsu.img&kind=import",
		strings.NewReader("bukan disk image sama sekali"))
	upReq.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, upReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("upload berkas non-disk -> %d, harap 400 (%s)", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(storagePath, "import", "palsu.img")); !os.IsNotExist(err) {
		t.Fatal("berkas non-disk tersimpan di folder import")
	}
}

func uploadImportFile(t *testing.T, h http.Handler, cookie *http.Cookie, storageID int64, filename string, content []byte) int64 {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/storages/"+itoa64(storageID)+"/upload?filename="+filename+"&kind=import",
		bytes.NewReader(content))
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload %s -> %d %s", filename, rec.Code, rec.Body.String())
	}
	var f db.StorageFile
	if err := json.Unmarshal(rec.Body.Bytes(), &f); err != nil {
		t.Fatal(err)
	}
	return f.ID
}

func TestCreateVMFromImportedSource(t *testing.T) {
	requireQemuImg(t)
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

	rawMaster := make([]byte, 4<<20)
	for i := range rawMaster {
		rawMaster[i] = byte(i)
	}
	masterRawID := uploadImportFile(t, h, cookie, st.ID, "master.img", rawMaster)
	qcowSrc := filepath.Join(t.TempDir(), "src.qcow2")
	if err := vmimg.Create(qcowSrc, "qcow2", 2); err != nil {
		t.Fatal(err)
	}
	qcowBytes, err := os.ReadFile(qcowSrc)
	if err != nil {
		t.Fatal(err)
	}
	masterQcowID := uploadImportFile(t, h, cookie, st.ID, "cloud.img", qcowBytes)

	mkVM := func(name string, srcID int64) db.VMDetail {
		rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
			`{"name":"`+name+`","cores":1,"memory_mb":512,"bios":"seabios","boot_order":"disk",`+
				`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","source_file_id":`+itoa64(srcID)+`}],`+
				`"nics":[{"bridge":"vmbr0"}]}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s -> %d %s", name, rec.Code, rec.Body.String())
		}
		var d db.VMDetail
		if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}

	d1 := mkVM("vm-imp-raw", masterRawID)
	if len(d1.Disks) != 1 || d1.Disks[0].Format != "raw" || d1.Disks[0].SizeGB != 1 ||
		d1.Disks[0].SourceFileID == nil || *d1.Disks[0].SourceFileID != masterRawID {
		t.Fatalf("disk raw dari import: %+v", d1.Disks)
	}
	diskDir := func(vmid int, name string) string {
		return filepath.Join(storagePath, "images", strconv.Itoa(vmid), name)
	}
	if info, err := os.Stat(diskDir(d1.VM.VMID, "disk-virtio0.raw")); err != nil || info.Size() != int64(len(rawMaster)) {
		t.Fatalf("salinan disk raw: err=%v size=%v", err, info.Size())
	}

	d2 := mkVM("vm-imp-qcow", masterQcowID)
	if d2.Disks[0].Format != "qcow2" || d2.Disks[0].SizeGB != 2 {
		t.Fatalf("qcow2 dari magic .img: format=%q size_gb=%d (harap qcow2/2 virtual)", d2.Disks[0].Format, d2.Disks[0].SizeGB)
	}
	if info, err := os.Stat(diskDir(d2.VM.VMID, "disk-virtio0.qcow2")); err != nil || info.Size() != int64(len(qcowBytes)) {
		t.Fatalf("salinan disk qcow2: err=%v size=%v", err, info.Size())
	}
	if copied, err := os.ReadFile(diskDir(d2.VM.VMID, "disk-virtio0.qcow2")); err != nil || !bytes.Equal(copied, qcowBytes) {
		t.Fatalf("isi salinan qcow2 tidak identik dengan master (err=%v)", err)
	}

	d3 := mkVM("vm-imp-dua", masterRawID)
	if rec = doJSON(t, h, cookie, http.MethodDelete, "/api/v1/vms/"+itoa64(int64(d1.VM.VMID)), ""); rec.Code != http.StatusOK {
		t.Fatalf("hapus vm pertama -> %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(storagePath, "import", "master.img")); err != nil {
		t.Fatal("master raw hilang setelah VM pertama dihapus")
	}
	d3Disk := diskDir(d3.VM.VMID, "disk-virtio0.raw")
	if _, err := os.Stat(d3Disk); err != nil {
		t.Fatal("disk VM kedua hilang setelah VM pertama dihapus")
	}
	if rec = doJSON(t, h, cookie, http.MethodDelete,
		"/api/v1/storages/"+itoa64(st.ID)+"/content/"+itoa64(masterRawID), ""); rec.Code != http.StatusOK {
		t.Fatalf("hapus master -> %d %s", rec.Code, rec.Body.String())
	}
	if rec = doJSON(t, h, cookie, http.MethodGet, "/api/v1/vms/"+itoa64(int64(d3.VM.VMID)), ""); rec.Code != http.StatusOK {
		t.Fatalf("detail VM setelah master dihapus -> %d", rec.Code)
	}
	if _, err := os.Stat(d3Disk); err != nil {
		t.Fatal("disk VM ketiga hilang setelah master dihapus (salinan tidak independen)")
	}
}

func TestImportSourceValidation(t *testing.T) {
	requireQemuImg(t)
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

	// vmdk valid lolos probe upload tapi ditolak saat create (belum ada konversi).
	vmdkPath := filepath.Join(t.TempDir(), "x.vmdk")
	if out, err := exec.Command("qemu-img", "create", "-f", "vmdk", vmdkPath, "2M").CombinedOutput(); err != nil {
		t.Fatalf("qemu-img create vmdk: %v %s", err, out)
	}
	vmdkBytes, err := os.ReadFile(vmdkPath)
	if err != nil {
		t.Fatal(err)
	}
	vmdkID := uploadImportFile(t, h, cookie, st.ID, "x.vmdk", vmdkBytes)
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-vmdk","cores":1,"memory_mb":512,"bios":"seabios","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","source_file_id":`+itoa64(vmdkID)+`}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "vmdk") {
		t.Fatalf("create dari vmdk -> %d %s, harap 400 dengan pesan vmdk", rec.Code, rec.Body.String())
	}

	// ISO bukan sumber disk tulis.
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/storages/"+itoa64(st.ID)+"/upload?filename=uji.iso&kind=iso", strings.NewReader("ISO-PALSU"))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload iso -> %d %s", rec.Code, rec.Body.String())
	}
	var isoF db.StorageFile
	json.Unmarshal(rec.Body.Bytes(), &isoF)
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-isosrc","cores":1,"memory_mb":512,"bios":"seabios","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","source_file_id":`+itoa64(isoF.ID)+`}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("disk tulis dari ISO -> %d, harap 400", rec.Code)
	}

	// source_file_id tidak dikenal.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-hantu","cores":1,"memory_mb":512,"bios":"seabios","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","source_file_id":999999}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("source_file_id hantu -> %d, harap 400", rec.Code)
	}
}

func TestImportProbeRejectsMismatchedAndBrokenImages(t *testing.T) {
	requireQemuImg(t)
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
	tryUpload := func(filename string, content []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost,
			"/api/v1/storages/"+itoa64(st.ID)+"/upload?filename="+filename+"&kind=import",
			bytes.NewReader(content))
		req.AddCookie(cookie)
		r := httptest.NewRecorder()
		h.ServeHTTP(r, req)
		return r
	}
	reject := func(filename string, content []byte) {
		t.Helper()
		rec := tryUpload(filename, content)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("upload %s -> %d, harap 400 (%s)", filename, rec.Code, rec.Body.String())
		}
		if _, err := os.Stat(filepath.Join(storagePath, "import", filename)); !os.IsNotExist(err) {
			t.Fatalf("berkas %s yang ditolak masih tersimpan", filename)
		}
	}

	junk := make([]byte, 2<<20)
	for i := range junk {
		junk[i] = byte('a' + i%26)
	}
	reject("rusak.qcow2", junk)
	reject("mentah.qcow2", make([]byte, 2<<20))

	validPath := filepath.Join(t.TempDir(), "valid.qcow2")
	if err := vmimg.Create(validPath, "qcow2", 1); err != nil {
		t.Fatal(err)
	}
	validBytes, err := os.ReadFile(validPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(validBytes) > 100<<10 {
		reject("terpotong.img", validBytes[:100<<10])
	}
	basePath := filepath.Join(t.TempDir(), "base.qcow2")
	overPath := filepath.Join(t.TempDir(), "overlay.qcow2")
	if out, err := exec.Command("qemu-img", "create", "-f", "qcow2", basePath, "8M").CombinedOutput(); err != nil {
		t.Fatalf("qemu-img create base: %v %s", err, out)
	}
	if out, err := exec.Command("qemu-img", "create", "-f", "qcow2", "-b", basePath, "-F", "qcow2", overPath, "8M").CombinedOutput(); err != nil {
		t.Fatalf("qemu-img create overlay: %v %s", err, out)
	}
	overBytes, err := os.ReadFile(overPath)
	if err != nil {
		t.Fatal(err)
	}
	reject("rantai.qcow2", overBytes)
}

func TestDeleteContentISOInUse(t *testing.T) {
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
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/storages/"+itoa64(st.ID)+"/upload?filename=uji.iso&kind=iso", strings.NewReader("ISI-ISO-INTI-PALSU"))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload iso -> %d %s", rec.Code, rec.Body.String())
	}
	var isoF db.StorageFile
	if err := json.Unmarshal(rec.Body.Bytes(), &isoF); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-dengan-iso","cores":1,"memory_mb":512,"bios":"seabios","boot_order":"cdrom;disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":1,"format":"raw"},`+
			`{"storage_id":`+itoa64(st.ID)+`,"bus":"ide","readonly":true,"source_file_id":`+itoa64(isoF.ID)+`}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create VM dengan CD-ROM -> %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, cookie, http.MethodDelete,
		"/api/v1/storages/"+itoa64(st.ID)+"/content/"+itoa64(isoF.ID), "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("hapus ISO yang masih dipakai -> %d, harap 409 (%s)", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(storagePath, "iso", "uji.iso")); err != nil {
		t.Fatal("berkas ISO terhapus padahal masih dipakai VM")
	}
}

func TestImportFromURLValidation(t *testing.T) {
	requireQemuImg(t)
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
	post := func(storageID int64, body string) *httptest.ResponseRecorder {
		return doJSON(t, h, cookie, http.MethodPost,
			"/api/v1/storages/"+itoa64(storageID)+"/import-url", body)
	}
	if rec := post(st.ID, `{"url":"http://example.com/x.qcow2"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("skema http -> %d, harap 400", rec.Code)
	}
	if rec := post(st.ID, `{"url":"https://example.com/x.qcow2","filename":"../jahat.qcow2"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("nama berkas jahat -> %d, harap 400", rec.Code)
	}
	if rec := post(st.ID, `{"url":"https://example.com/"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("tanpa basename -> %d, harap 400", rec.Code)
	}
	if rec := post(9999, `{"url":"https://example.com/x.qcow2"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("storage hantu -> %d, harap 404", rec.Code)
	}

	masterPath := filepath.Join(t.TempDir(), "dup.qcow2")
	if err := vmimg.Create(masterPath, "qcow2", 1); err != nil {
		t.Fatal(err)
	}
	masterBytes, err := os.ReadFile(masterPath)
	if err != nil {
		t.Fatal(err)
	}
	uploadImportFile(t, h, cookie, st.ID, "dup.qcow2", masterBytes)
	if rec := post(st.ID, `{"url":"https://example.com/dup.qcow2"}`); rec.Code != http.StatusConflict {
		t.Fatalf("nama bentrok -> %d, harap 409", rec.Code)
	}

	rec = post(st.ID, `{"url":"https://example.com/baru.qcow2"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("import valid -> %d, harap 202 (%s)", rec.Code, rec.Body.String())
	}
	var task db.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task.Type != "storage.import-url" {
		t.Fatalf("tipe task = %q", task.Type)
	}
}

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

func TestImportURLNotQueueableViaGenericTasks(t *testing.T) {
	h := testServer(t, "http://127.0.0.1:9")
	cookie := loginCookie(t, h, "admin", "benar")
	rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/tasks",
		`{"type":"storage.import-url","params":{"storage_id":1,"url":"http://example.com/x.qcow2","filename":"../escape.qcow2"}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("antre via /tasks generik -> %d, harap 400 (hanya endpoint khusus yang boleh)", rec.Code)
	}
}

func TestVMCloudInitAutoinstallRoundTrip(t *testing.T) {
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
		`{"name":"vm-auto","cores":1,"memory_mb":512,"bios":"ovmf","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":1,"format":"raw"}],`+
			`"nics":[{"bridge":"vmbr0"}],`+
			`"cloudinit":{"user":"ubuntu","password":"rahasia123","autoinstall":true}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create VM autoinstall -> %d %s", rec.Code, rec.Body.String())
	}
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.CloudInit == nil || !detail.CloudInit.Autoinstall {
		t.Fatalf("autoinstall tidak tersimpan: %+v", detail.CloudInit)
	}
	rec = doJSON(t, h, cookie, http.MethodGet, "/api/v1/vms/100", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.CloudInit == nil || !detail.CloudInit.Autoinstall {
		t.Fatalf("autoinstall tidak terbaca ulang: %+v", detail.CloudInit)
	}
}

func TestCreateVMAutoinstallNeedsUserHTTP(t *testing.T) {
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
		`{"name":"vm-auto-bad","cores":1,"memory_mb":512,"bios":"ovmf","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":1,"format":"raw"}],`+
			`"nics":[{"bridge":"vmbr0"}],`+
			`"cloudinit":{"user":"","autoinstall":true,"ipconfig":"dhcp","sshkeys":"","nameserver":"","packages":""}}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "autoinstall membutuhkan user") {
		t.Fatalf("autoinstall tanpa user -> %d %s, harap 400", rec.Code, rec.Body.String())
	}
}

func TestResizeDisk(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hash, err := auth.HashPassword("benar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(context.Background(), "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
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
		`{"name":"vm-resize","cores":1,"memory_mb":512,"bios":"seabios","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":10,"format":"raw"}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create VM -> %d %s", rec.Code, rec.Body.String())
	}
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	vmid := detail.VM.VMID
	diskID := detail.Disks[0].ID
	resize := func(id int64, size int) *httptest.ResponseRecorder {
		return doJSON(t, h, cookie, http.MethodPut,
			"/api/v1/vms/"+itoa64(int64(vmid))+"/disks/"+itoa64(id),
			`{"size_gb":`+strconv.Itoa(size)+`}`)
	}
	getSize := func() int {
		r := doJSON(t, h, cookie, http.MethodGet, "/api/v1/vms/"+itoa64(int64(vmid)), "")
		var d db.VMDetail
		if err := json.Unmarshal(r.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		return d.Disks[0].SizeGB
	}

	if rec := resize(diskID, 20); rec.Code != http.StatusOK {
		t.Fatalf("resize 10->20 -> %d %s", rec.Code, rec.Body.String())
	}
	diskPath := filepath.Join(storagePath, "images", strconv.Itoa(vmid), "disk-virtio0.raw")
	if info, err := os.Stat(diskPath); err != nil || info.Size() != int64(20)<<30 {
		t.Fatalf("berkas fisik setelah resize: err=%v size=%v", err, info.Size())
	}
	if rec := resize(diskID, 5); rec.Code != http.StatusBadRequest || getSize() != 20 {
		t.Fatalf("shrink harus 400 dan ukuran tetap 20 (code=%d size=%d)", rec.Code, getSize())
	}
	if rec := resize(diskID, 20); rec.Code != http.StatusOK {
		t.Fatalf("resize ukuran sama harus 200 no-op: %d %s", rec.Code, rec.Body.String())
	}
	if rec := resize(9999, 30); rec.Code != http.StatusNotFound {
		t.Fatalf("disk hantu -> %d, harap 404", rec.Code)
	}

	// Berkas fisik hilang -> 500, DB tidak berubah.
	if err := os.Remove(diskPath); err != nil {
		t.Fatal(err)
	}
	if rec := resize(diskID, 30); rec.Code != http.StatusInternalServerError || getSize() != 20 {
		t.Fatalf("resize berkas hilang -> %d size=%d, harap 500/20", rec.Code, getSize())
	}

	// Guard running: status disetel langsung lewat store. Resize online
	// mengantrekan task (202) dan DB belum berubah (tidak ada worker di test).
	if err := store.SetVMStatus(context.Background(), vmid, "running"); err != nil {
		t.Fatal(err)
	}
	if rec := resize(diskID, 30); rec.Code != http.StatusAccepted {
		t.Fatalf("resize saat running -> %d, harap 202 antrean online", rec.Code)
	}
	if getSize() != 20 {
		t.Fatalf("DB berubah sebelum handler online jalan: %d", getSize())
	}
	if err := store.SetVMStatus(context.Background(), vmid, "stopped"); err != nil {
		t.Fatal(err)
	}
}

func TestResizeDiskGuards(t *testing.T) {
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

	// VM dengan disk sistem qcow2 + CD-ROM ISO.
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/storages/"+itoa64(st.ID)+"/upload?filename=uji.iso&kind=iso", strings.NewReader("ISO-PALSU"))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload iso -> %d %s", rec.Code, rec.Body.String())
	}
	var isoF db.StorageFile
	if err := json.Unmarshal(rec.Body.Bytes(), &isoF); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-guard","cores":1,"memory_mb":512,"bios":"ovmf","boot_order":"cdrom;disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":10,"format":"qcow2"},`+
			`{"storage_id":`+itoa64(st.ID)+`,"bus":"ide","readonly":true,"source_file_id":`+itoa64(isoF.ID)+`}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create VM -> %d %s", rec.Code, rec.Body.String())
	}
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	vmid := detail.VM.VMID
	var sysDisk, cdDisk db.VMDisk
	for _, d := range detail.Disks {
		if d.Readonly {
			cdDisk = d
		} else {
			sysDisk = d
		}
	}
	resize := func(id int64, size int) *httptest.ResponseRecorder {
		return doJSON(t, h, cookie, http.MethodPut,
			"/api/v1/vms/"+itoa64(int64(vmid))+"/disks/"+itoa64(id),
			`{"size_gb":`+strconv.Itoa(size)+`}`)
	}

	// CD-ROM readonly ditolak.
	if rec := resize(cdDisk.ID, 5); rec.Code != http.StatusBadRequest {
		t.Fatalf("resize CD-ROM -> %d, harap 400", rec.Code)
	}

	// qcow2 HTTP grow + snapshot rollback self-heal.
	diskPath := filepath.Join(storagePath, "images", strconv.Itoa(vmid), sysDisk.Filename)
	if _, err := exec.LookPath("qemu-img"); err == nil {
		if err := vmimg.SnapshotCreate(diskPath, "pre"); err != nil {
			t.Fatal(err)
		}
	}
	if rec := resize(sysDisk.ID, 20); rec.Code != http.StatusOK {
		t.Fatalf("grow qcow2 10->20 -> %d %s", rec.Code, rec.Body.String())
	}
	if _, err := exec.LookPath("qemu-img"); err == nil {
		if err := vmimg.SnapshotApply(diskPath, "pre"); err != nil {
			t.Fatal(err)
		}
		if got := vmimg.VirtualSizeGib(diskPath); got != 10 {
			t.Fatalf("virtual pasca snapshot-apply = %d, harap 10 (prasyarat test)", got)
		}
		// DB masih 20; resize ke 15 harus self-heal (DB->aktual 10) lalu tumbuh ke 15.
		if rec := resize(sysDisk.ID, 15); rec.Code != http.StatusOK {
			t.Fatalf("resize pasca snapshot-apply -> %d %s, harap 200 self-heal", rec.Code, rec.Body.String())
		}
		if got := vmimg.VirtualSizeGib(diskPath); got != 15 {
			t.Fatalf("virtual akhir = %d, harap 15", got)
		}
	}
}

func TestResizeDiskRollbackOnDBFailure(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hash, err := auth.HashPassword("benar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(context.Background(), "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(store, "http://127.0.0.1:9", nil, nil)
	h := srv.Handler()
	cookie := loginCookie(t, h, "admin", "benar")
	storagePath := filepath.Join(t.TempDir(), "pool")
	rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/storages",
		`{"name":"local","type":"dir","path":"`+storagePath+`"}`)
	var st db.Storage
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-rb","cores":1,"memory_mb":512,"bios":"seabios","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":10,"format":"qcow2"}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create VM -> %d %s", rec.Code, rec.Body.String())
	}
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	vmid := detail.VM.VMID
	diskID := detail.Disks[0].ID
	diskPath := filepath.Join(storagePath, "images", strconv.Itoa(vmid), detail.Disks[0].Filename)

	// Kegagalan DB setelah berkas ter-resize -> rollback berkas ke 10G, DB tetap 10.
	srv.updateDiskSizeFn = func(ctx context.Context, vmid int, diskID int64, expectedOldGB, newGB int) (db.VMDisk, error) {
		return db.VMDisk{}, errors.New("injeksi kegagalan DB")
	}
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("butuh qemu-img untuk kaki qcow2")
	}
	rec = doJSON(t, h, cookie, http.MethodPut,
		"/api/v1/vms/"+itoa64(int64(vmid))+"/disks/"+itoa64(diskID), `{"size_gb":20}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("resize dengan DB gagal -> %d, harap 500 (%s)", rec.Code, rec.Body.String())
	}
	if got := vmimg.VirtualSizeGib(diskPath); got != 10 {
		t.Fatalf("berkas setelah rollback = %dG, harap 10G", got)
	}
	rec = doJSON(t, h, cookie, http.MethodGet, "/api/v1/vms/"+itoa64(int64(vmid)), "")
	var after db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if after.Disks[0].SizeGB != 10 {
		t.Fatalf("DB berubah saat gagal: %d", after.Disks[0].SizeGB)
	}
}

func TestResizeDiskOnlineEndpoint(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hash, err := auth.HashPassword("benar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(context.Background(), "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	cookie := loginCookie(t, h, "admin", "benar")
	storagePath := filepath.Join(t.TempDir(), "pool")
	rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/storages",
		`{"name":"local","type":"dir","path":"`+storagePath+`"}`)
	var st db.Storage
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-online","cores":1,"memory_mb":512,"bios":"ovmf","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":10,"format":"qcow2"}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create VM -> %d %s", rec.Code, rec.Body.String())
	}
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	vmid := detail.VM.VMID
	diskID := detail.Disks[0].ID
	resize := func(size int) *httptest.ResponseRecorder {
		return doJSON(t, h, cookie, http.MethodPut,
			"/api/v1/vms/"+itoa64(int64(vmid))+"/disks/"+itoa64(diskID),
			`{"size_gb":`+strconv.Itoa(size)+`}`)
	}
	if err := store.SetVMStatus(context.Background(), vmid, "running"); err != nil {
		t.Fatal(err)
	}

	// Shrink saat running ditolak sebelum antrean.
	if rec := resize(5); rec.Code != http.StatusBadRequest {
		t.Fatalf("shrink online -> %d, harap 400", rec.Code)
	}

	// Grow saat running -> 202 + task terantre, DB belum berubah.
	rec = resize(20)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("grow online -> %d, harap 202 (%s)", rec.Code, rec.Body.String())
	}
	var tk db.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &tk); err != nil {
		t.Fatal(err)
	}
	if tk.Type != "vm.disk.resize" {
		t.Fatalf("tipe task = %q", tk.Type)
	}
	got, err := store.GetVM(context.Background(), vmid)
	if err != nil {
		t.Fatal(err)
	}
	if got.Disks[0].SizeGB != 10 {
		t.Fatalf("DB berubah sebelum handler jalan: %d", got.Disks[0].SizeGB)
	}

	// Tipe tidak boleh diantrekan lewat endpoint generik.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/tasks",
		`{"type":"vm.disk.resize","params":{"vmid":100,"disk_id":1,"size_gb":20}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("antre generik -> %d, harap 400", rec.Code)
	}

	// Kunci resource berisi (task resize di atas masih queued) -> resize kedua 409.
	if rec := resize(30); rec.Code != http.StatusConflict {
		t.Fatalf("resize kedua saat task aktif -> %d, harap 409", rec.Code)
	}
}

func TestResizeDiskForbiddenForOperator(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hash, err := auth.HashPassword("benar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(context.Background(), "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	opHash, err := auth.HashPassword("operator123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(context.Background(), "operator1", opHash, "operator"); err != nil {
		t.Fatal(err)
	}
	h := NewServer(store, "http://127.0.0.1:9", nil, nil).Handler()
	adminCookie := loginCookie(t, h, "admin", "benar")
	opCookie := loginCookie(t, h, "operator1", "operator123")

	storagePath := filepath.Join(t.TempDir(), "pool")
	rec := doJSON(t, h, adminCookie, http.MethodPost, "/api/v1/storages",
		`{"name":"local","type":"dir","path":"`+storagePath+`"}`)
	var st db.Storage
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, adminCookie, http.MethodPost, "/api/v1/vms",
		`{"name":"vm-rbac","cores":1,"memory_mb":512,"bios":"seabios","boot_order":"disk",`+
			`"disks":[{"storage_id":`+itoa64(st.ID)+`,"bus":"virtio","size_gb":10,"format":"raw"}],`+
			`"nics":[{"bridge":"vmbr0"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create VM -> %d %s", rec.Code, rec.Body.String())
	}
	var detail db.VMDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	url := "/api/v1/vms/" + itoa64(int64(detail.VM.VMID)) + "/disks/" + itoa64(detail.Disks[0].ID)
	if rec := doJSON(t, h, opCookie, http.MethodPut, url, `{"size_gb":20}`); rec.Code != http.StatusForbidden {
		t.Fatalf("resize sebagai operator -> %d, harap 403", rec.Code)
	}
	if rec := doJSON(t, h, adminCookie, http.MethodPut, url, `{"size_gb":20}`); rec.Code != http.StatusOK {
		t.Fatalf("resize sebagai admin -> %d, harap 200 (%s)", rec.Code, rec.Body.String())
	}
}
