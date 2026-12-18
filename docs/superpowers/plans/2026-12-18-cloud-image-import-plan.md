# Cloud Image Import Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pengguna dapat meng-upload cloud image (qcow2/raw `.img`) lewat UI, menjadikannya sumber disk VM "Buat VM" (salinan per-VM), dan cloud-init yang ada berlaku pada boot pertama.

**Architecture:** Pipeline backend salinan-per-VM sudah ada (`resolveSourceDisks` + `createOneDiskFile` + `detectImportFormat` + `vmimg.Copy/VirtualSizeGib`) namun belum teruji dan tanpa UI; plan ini mengunci perilakunya dengan test, menolak berkas impor yang bukan disk image saat upload (probe `qemu-img info`), lalu menambah UI upload impor di StoragesView dan opsi sumber disk di modal Buat VM. Cloud-init tidak diubah (ISO NoCloud sudah dilampirkan saat start).

**Tech Stack:** Go (`internal/api`), Vue 3 + Naive UI (web/), Playwright (venv `/tmp/opencode/pw-venv`) + QMP/QGA untuk uji live.

**Spec:** docs/superpowers/specs/2026-12-18-cloud-image-import-design.md

## Global Constraints

- UI upload impor hanya menawarkan `.qcow2,.raw,.img`; `.vmdk` tetap ditolak backend dengan pesan "import .vmdk butuh konversi qemu-img (menyusul)" — jangan janjikan di UI.
- Master impor tidak pernah dipakai langsung sebagai disk VM; selalu `vmimg.Copy` ke `images/<vmid>/`. Hapus VM hanya menghapus salinannya.
- Format disk dideteksi dari magic `QFI\xfb` lebih dulu, ekstensi kemudian; SizeGB qcow2 = ukuran virtual (`vmimg.VirtualSizeGib`), bukan ukuran berkas.
- Mekanisme cloud-init tidak berubah: `prepareCloudInit` melampirkan ISO NoCloud saat start untuk semua VM.
- Commit per task gaya repo (`feat:`, `test:`, `docs:`); verifikasi sebelum klaim selesai.
- Uji live memakai Playwright venv `/tmp/opencode/pw-venv` dan login admin `ogpve-reset-123`.

## Review Focus

1. **Berkas impor yang bukan disk image** (teks/acak berekstensi `.img`): upload harus 400, bukan VM gagal boot tanpa pesan. Pin test upload probe Task 1.
2. **`source_file_id` hilang/berkas master terhapus setelah VM dibuat**: create dengan id yang tidak ada → 400 jelas; master yang dihapus setelah VM dibuat tidak boleh merusak salinan VM. Pin Task 1.
3. **qcow2 dengan ukuran berkas ≠ virtual** (cloud image 403 MB berkas / 3,5 GiB virtual): SizeGB baris disk = virtual, bukan ukuran berkas. Pin Task 1.
4. **Master dipakai dua VM lalu salah satu VM dihapus**: master dan disk VM kedua tetap utuh (salinan independen). Pin Task 1.
5. **Modal: sumber "Image impor" tanpa berkas terpilih**: submit tidak boleh mengirim request (tombol submit disabled / pesan error), bukan `source_file_id` kosong yang jatuh ke disk baru. Pin Task 4 + langkah live Task 5.

---
<!-- Task 1 — backend: probe upload + karakterisasi jalur import -->

### Task 1: Probe upload kind=import + test karakterisasi jalur import→disk

**Files:**
- Modify: `internal/api/storage.go` (`handleUploadContent`: probe untuk kind=import)
- Test: `internal/api/vm_test.go` (test baru)

**Interfaces:**
- Consumes: endpoint `POST /api/v1/storages/{id}/upload?filename=x&kind=import` yang ada; `resolveSourceDisks`/`createOneDiskFile`/`detectImportFormat` (`internal/api/vmactions.go`); harness test `testServer`, `loginCookie`, `doJSON`; `vmimg.Create`, `vmimg.VirtualSizeGib`.
- Produces: upload kind=import menolak berkas yang gagal `qemu-img info` dengan 400 `bad_request` "berkas import bukan disk image: <filename>"; perilaku create-dari-import terkunci test (`TestCreateVMFromImportedSource`, `TestImportSourceValidation`).

- [ ] **Step 1: Write the failing test (probe upload)**

Tambahkan ke `internal/api/vm_test.go`:

```go
func TestImportUploadRejectsNonDisk(t *testing.T) {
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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/api/ -run TestImportUploadRejectsNonDisk -v`
Expected: FAIL (status 201 — probe belum ada)

- [ ] **Step 3: Implement probe di `handleUploadContent`**

Di `internal/api/storage.go`, setelah validasi ekstensi: tetap tulis berkas streaming seperti sekarang, lalu jalankan `qemu-img info <path>` (exit code != 0 = gagal probe). Bila gagal: hapus berkas yang tertulis dan balas 400 `bad_request` dengan pesan persis `berkas import bukan disk image: <filename>`. Probe hanya untuk `kind == "import"`; jalur ISO tidak berubah.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/api/ -run TestImportUploadRejectsNonDisk -v`
Expected: PASS

- [ ] **Step 5: Write characterization tests for import→disk path**

Tambahkan `TestCreateVMFromImportedSource` dan `TestImportSourceValidation` di `internal/api/vm_test.go`:

- Master raw: upload `master.img` (isi byte acak 4 MiB) kind=import; create VM `disks:[{storage_id, bus:"virtio", source_file_id:<id>}]` (tanpa size_gb/format) → 201; assert `disks[0].format=="raw"`, `size_gb==1`, `source_file_id` terisi; berkas `images/<vmid>/disk-virtio0.raw` ada dengan ukuran == 4 MiB.
- Master qcow2 virtual: `vmimg.Create(tmp, "qcow2", 2)` → upload `cloud.img` kind=import → create VM → assert `format=="qcow2"` (magic path) dan `size_gb==2` (virtual, bukan ukuran berkas); ukuran berkas salinan == ukuran berkas master.
- Dua VM dari master yang sama; hapus VM pertama → master tetap ada di `import/` dan disk VM kedua tetap ada.
- Setelah VM dibuat, hapus master lewat `DELETE /api/v1/storages/{id}/content/{fileId}` → disk VM tetap ada dan `GET detail` VM tetap 200 (salinan independen).
- `TestImportSourceValidation`: upload `x.vmdk` (isi dummy) → create → 400; upload ISO kind=iso → create disk virtio writable dengan `source_file_id` ISO → 400; create dengan `source_file_id` yang tidak ada → 400.

Test ini mengunci perilaku yang sudah ada — **expected PASS**; assertion yang gagal berarti bug backend: perbaiki minimal di task ini dan catat di ledger.

- [ ] **Step 6: Run all api tests**

Run: `go test ./internal/api/ -v`
Expected: PASS semua.

- [ ] **Step 7: Commit**

```bash
git add internal/api/storage.go internal/api/vm_test.go
git commit -m "feat: probe disk image saat upload import + kunci jalur VM dari image impor"
```

---
<!-- Task 2 — client.ts: uploadContent + listContent kind -->

### Task 2: Generalisasi upload dan listContent di client

**Files:**
- Modify: `web/src/api/client.ts`

**Interfaces:**
- Consumes: endpoint upload yang ada (`?kind=`), `GET /api/v1/storages/{id}/content?kind=`.
- Produces: `uploadContent(storageId: number, file: File, kind: 'iso' | 'import', onProgress?: (percent: number, loaded: number, total: number) => void, signal?: AbortSignal): Promise<StorageFile>` (XHR + progress + abort seperti `uploadISO` sekarang); `listContent(storageId: number, kind?: string): Promise<{ files: StorageFile[] }>`; `uploadISO` dihapus (satu-satunya pemakai diperbarui di Task 3).

- [ ] **Step 1: Implement**

Ganti fungsi `uploadISO` dengan `uploadContent` berparameter `kind` (isi query `kind=${kind}`); badan fungsi tetap seperti `uploadISO` sekarang (XHR, onprogress, abort). Tambah parameter opsional `kind` pada `api.listContent` yang disambung sebagai query bila terisi.

- [ ] **Step 2: Typecheck**

Run: `cd web && npm run typecheck`
Expected: PASS — `uploadISO` dipertahankan sebagai alias thin ke `uploadContent` dengan kind `'iso'` agar StoragesView tetap hijau sampai Task 3; alias dihapus di Task 3.

- [ ] **Step 3: Commit**

```bash
git add web/src/api/client.ts
git commit -m "feat: uploadContent kind-param dan filter kind di listContent"
```

---
<!-- Task 3 — StoragesView: UI impor image + badge kind -->

### Task 3: UI upload impor image + kolom Jenis di StoragesView

**Files:**
- Modify: `web/src/views/StoragesView.vue`

**Interfaces:**
- Consumes: `api.uploadContent(storageId, file, 'import', onProgress, signal)`, `api.listContent(storageId)` (semua kind), tipe `StorageFile` (field `kind`).
- Produces: tombol "Impor image" + input file `accept=".qcow2,.raw,.img"`; kolom "Jenis" pada tabel berkas; tidak ada interface baru untuk task lain.

- [ ] **Step 1: Implement**

- Parameterkan alur upload existing: `onFileChosen(event, kind: 'iso' | 'import')` memakai `api.uploadContent`; tombol/`pickFile` existing tetap untuk ISO; tambah tombol "Impor image" + input hidden kedua `accept=".qcow2,.raw,.img"` yang memanggil alur sama dengan `kind='import'`. Pesan sukses: `${file.name} terunggah`.
- Tambah kolom `Jenis` sebelum `Ukuran` di `fileColumns`: `h(NTag, { size: 'small', bordered: false, type: row.kind === 'iso' ? 'info' : 'success' }, { default: () => (row.kind === 'iso' ? 'ISO' : 'Import') })`; import `NTag` dari naive-ui.
- Ganti deskripsi `n-empty` menjadi "Belum ada berkas terunggah di storage ini".

- [ ] **Step 2: Typecheck + build**

Run: `cd web && npm run build`
Expected: PASS (vue-tsc + vite); hapus alias `uploadISO` di client.ts bila masih tersisa dan tak terpakai.

- [ ] **Step 3: Commit**

```bash
git add web/src/views/StoragesView.vue web/src/api/client.ts
git commit -m "feat: UI impor cloud image dan kolom jenis berkas di Storage"
```

---
<!-- Task 4 — VMsView: sumber disk image impor -->

### Task 4: Opsi sumber disk "Image impor" di modal Buat VM

**Files:**
- Modify: `web/src/views/VMsView.vue`

**Interfaces:**
- Consumes: `api.listContent(storageId, 'import')` → `StorageFile[]`; `api.createVM` dengan `VMCreateInput.disks[0].source_file_id`.
- Produces: state `diskSource: 'new' | 'import'`, `importFileId: number | null`, `importFiles: StorageFile[]`; submit mengirim `disks[0] = { storage_id, bus: 'virtio', size_gb: 0, format: '', source_file_id }` saat mode impor.

- [ ] **Step 1: Implement**

- Tab Disk: `n-select` "Sumber disk" (`Disk baru` default | `Image impor`) di atas input ukuran; saat `import`: tampilkan `n-select` berkas impor (opsi = `importFiles`, label `${filename} (${formatSize})`, value id), sembunyikan input ukuran+format; saat `new`: perilaku sekarang persis.
- Muat `importFiles` lewat `api.listContent(form.storage_id, 'import')` saat storage berubah dan saat mode berpindah ke `import`.
- `createVM()`: mode impor tanpa `importFileId` → `message.error('Pilih image impor terlebih dahulu')` dan return; tombol submit disabled saat mode impor dan `importFileId == null`.
- Disk payload mode impor: `{ storage_id: form.storage_id, bus: 'virtio', size_gb: 0, format: '', source_file_id: importFileId.value }`; setelah sukses reset `importFileId = null` dan kembalikan `diskSource = 'new'` bersama reset lain.
- Logika lampiran CD-ROM ISO tidak berubah.

- [ ] **Step 2: Typecheck + build**

Run: `cd web && npm run build`
Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add web/src/views/VMsView.vue
git commit -m "feat: sumber disk image impor di modal Buat VM"
```

---
<!-- Task 5 — live E2E import + cloud-init -->

### Task 5: Verifikasi live E2E — upload nyata, VM dari image impor, cloud-init boot

**Files:**
- Test: `/tmp/opencode/ogpve-shots/cloudimg_import_test.py` (skrip throwaway)

**Interfaces:**
- Consumes: seluruh UI Task 3+4; endpoint upload; QMP/QGA VM (`/tmp/ogpve-qemu/<vmid>.qmp`, `.qga.sock`); cloud image Ubuntu noble qcow2 dari `https://cloudimages.ubuntu.com/noble/ubuntu-noble-server-cloudimg-amd64.img`.
- Produces: log verifikasi; tidak ada interface kode.

- [ ] **Step 1: Unduh cloud image nyata ke temp**

Run: `curl -fL -o /tmp/opencode/cloudimg-noble.img https://cloudimages.ubuntu.com/noble/ubuntu-noble-server-cloudimg-amd64.img`
Expected: berkas ~600 MB; `qemu-img info` menampilkan format qcow2.

- [ ] **Step 2: Tulis skrip uji live**

Skrip Playwright (pola `vm_boot_test.py`): login → pastikan storage ada → upload `cloudimg-noble.img` via `ctx.request.post(.../upload?filename=ubuntu-noble-server-cloudimg-amd64.img&kind=import, data=bytes)` → assert 201 → buka `/storages` di UI, assert baris berkas dengan badge "Import" tampil (screenshot) → `/vms` → modal Buat VM: nama `vm-cloudimg-test`, tab Disk: sumber disk "Image impor", pilih berkas → tab "Jaringan & Cloud-Init": user `ubuntu`, sandi diisi, SSH key kosong → submit → assert 201 via API: `format=="qcow2"`, `size_gb>0`, `source_file_id` terisi; assert master tetap ada di daftar konten.
Lalu start VM (UI atau API), poll QGA `guest-ping` hingga 240 s; `guest-exec` `/bin/sh -c "grep -c '^ubuntu:' /etc/passwd"` + `guest-exec-status` → stdout berisi `1` (cloud-init menerapkan user); screenshot konsol via QMP `screendump`; cleanup: stop + delete VM (master tetap).

- [ ] **Step 3: Jalankan dan baca output**

Run: `/tmp/opencode/pw-venv/bin/python /tmp/opencode/ogpve-shots/cloudimg_import_test.py`
Expected: `ALL OK` — termasuk Review Focus 5 implisit (submit hanya sah setelah berkas dipilih; tombol disabled diverifikasi lewat assert DOM sebelum submit).

- [ ] **Step 4: Tidak ada commit kode; catat hasil**

Task ini murni verifikasi: simpan log + screenshot; klaim selesai hanya setelah output terbaca hijau.

---