# Cloud Image Import via URL Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pengguna dapat mengimpor cloud image langsung dari URL https; server mengunduhnya sebagai task asinkron dengan pagar SSRF, mem-probe, lalu mendaftarkannya sebagai master kind `import`.

**Architecture:** Endpoint API memvalidasi URL/nama/bentrok lalu mengantrekan task `storage.import-url`; handler di agent (Manager) mengunduh streaming lewat dialer penjaga SSRF (validasi IP per koneksi), mem-probe lewat `vmimg.ProbeDiskImage` (dipindah dari paket api), lalu mendaftarkan berkas. UI Storage menyediakan form URL + polling progres task.

**Tech Stack:** Go (`internal/api`, `internal/hypervisor`, `internal/vmimg`), Vue 3 + Naive UI (web/), Playwright (venv `/tmp/opencode/pw-venv`) untuk uji live.

**Spec:** docs/superpowers/specs/2026-12-19-cloud-image-import-url-design.md

## Global Constraints

- Hanya skema `https`; userinfo pada URL ditolak; redirect maksimal 5 dan semuanya wajib https.
- Setiap IP hasil resolve divalidasi sebelum dial: tolak privat/loopback/link-local/multicast/unspecified (termasuk IPv4-mapped). Verifikasi sertifikat default tetap aktif.
- Batas ukuran 20 GiB sama dengan upload (`maxUploadBytes`); stream dibatasi `io.LimitReader` dan kelebihannya error.
- Berkas hanya terdaftar setelah lolos probe `vmimg.ProbeDiskImage`; gagal di langkah mana pun → tidak ada berkas final dan tidak ada baris DB.
- Privilege endpoint dan tipe task: `PrivDatastoreAllocate` (sama dengan upload).
- Commit per task gaya repo; verifikasi sebelum klaim selesai.

## Review Focus

1. **Redirect ke alamat internal/http**: lokasi redirect wajib https dan dialer memvalidasi IP tiap koneksi baru — redirect ke host privat tidak boleh terunduh. Pin test T2 (validasi redirect) + live T6.
2. **DNS rebinding (TOCTOU)**: validasi IP terjadi di `DialContext` yang sama dengan yang mendial (bukan resolve terpisah saat enqueue). Pin struktur T2 + test `validateIP`.
3. **Content-Length berbohong / stream tanpa batas**: cap `maxBytes` pada downloader (default 20 GiB) ditegakkan via LimitReader; pin test T4 dengan cap kecil.
4. **Bentrok nama saat unduhan selesai** (berkas ditambahkan orang lain selama download): cek ulang sebelum rename; error task jelas, temp dihapus, berkas lama utuh. Pin test T4.
5. **Konten lolos unduh tapi gagal probe** (mis. teks bernama `.qcow2`): task error, tidak ada baris DB atau berkas final. Pin test T4.

---
<!-- Task 1 — pindah probe ke vmimg -->

### Task 1: Pindah `probeDiskImage`/`expectedImportFormat` ke `internal/vmimg`

**Files:**
- Modify: `internal/vmimg/img.go` (tambah `ProbeDiskImage`, `ExpectedImportFormat`)
- Modify: `internal/api/storage.go` (hapus definisi lokal, pakai `vmimg.ProbeDiskImage`)

**Interfaces:**
- Consumes: implementasi probe existing di `internal/api/storage.go`.
- Produces: `vmimg.ProbeDiskImage(path, filename string) error` dan `vmimg.ExpectedImportFormat(path, filename string) (string, error)` dengan perilaku identik (termasuk pesan error); `handleUploadContent` memakainya.

- [ ] **Step 1: Pindahkan kode apa adanya**

Salin badan `probeDiskImage` dan `expectedImportFormat` ke `internal/vmimg/img.go` dengan nama baru di atas (export). Perbaiki import bila perlu (`encoding/json`, `fmt`, `os`, `os/exec`, `path/filepath`, `strings`, `errors`).

- [ ] **Step 2: Pakai dari api**

Di `internal/api/storage.go`: hapus kedua fungsi lokal; ganti panggilan `probeDiskImage(tmpPath, filename)` → `vmimg.ProbeDiskImage(tmpPath, filename)`; pertahankan penanganan `exec.ErrNotFound` → 500 (tetap dari paket api). Tambah import `ogpve/internal/vmimg` bila belum ada.

- [ ] **Step 3: Verifikasi regresi nol**

Run: `go test ./internal/api/ ./internal/vmimg/ -v`
Expected: PASS semua (test probe/import existing hijau tanpa perubahan; `go build ./...` bersih, tidak ada definisi ganda).

- [ ] **Step 4: Commit**

```bash
git add internal/vmimg/img.go internal/api/storage.go
git commit -m "refactor: probe disk image pindah ke vmimg untuk dipakai handler import URL"
```

---
<!-- Task 2 — dialer SSRF + validasi URL -->

### Task 2: Dialer penjaga SSRF + validasi IP/URL (unit test)

**Files:**
- Create: `internal/hypervisor/importurl.go`
- Test: `internal/hypervisor/importurl_test.go`

**Interfaces:**
- Consumes: —
- Produces: `validateIP(ip netip.Addr) error`; `ssrfDialContext(dialer *net.Dialer, allowPrivate bool) func(ctx context.Context, network, addr string) (net.Conn, error)`; `newGuardedClient(allowPrivate bool) *http.Client` (Transport dengan dialer di atas, `CheckRedirect` maks 5 + wajib https); `validateImportURL(raw string) (*url.URL, error)` (skema https, host ada, userinfo ditolak); `importFilenameFromURL(u *url.URL) string` (basename path, `""` bila tak ada).

- [ ] **Step 1: Write the failing tests**

```go
func TestValidateIP(t *testing.T) {
	for _, bad := range []string{"10.0.0.5", "172.16.0.1", "192.168.1.1", "127.0.0.1", "::1", "169.254.169.254", "fe80::1", "224.0.0.1", "0.0.0.0", "::ffff:10.0.0.1"} {
		ip := netip.MustParseAddr(bad)
		if err := validateIP(ip); err == nil {
			t.Fatalf("IP %s harus ditolak", bad)
		}
	}
	for _, good := range []string{"8.8.8.8", "1.1.1.1", "2001:4860:4860::8888"} {
		if err := validateIP(netip.MustParseAddr(good)); err != nil {
			t.Fatalf("IP publik %s harus lolos: %v", good, err)
		}
	}
}

func TestValidateImportURL(t *testing.T) {
	for _, bad := range []string{"http://example.com/x.qcow2", "https://user:pass@example.com/x.qcow2", "https:///x.qcow2", "ftp://example.com/x"} {
		if _, err := validateImportURL(bad); err == nil {
			t.Fatalf("URL %q harus ditolak", bad)
		}
	}
	u, err := validateImportURL("https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img")
	if err != nil {
		t.Fatal(err)
	}
	if got := importFilenameFromURL(u); got != "noble-server-cloudimg-amd64.img" {
		t.Fatalf("filename turunan = %q", got)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/hypervisor/ -run 'TestValidateIP|TestValidateImportURL' -v`
Expected: FAIL (build error: fungsi belum ada)

- [ ] **Step 3: Implement in `internal/hypervisor/importurl.go`**

- `validateIP`: `ip = ip.Unmap()`; tolak bila `IsPrivate() || IsLoopback() || IsLinkLocalMulticast() || IsLinkLocalUnicast() || IsMulticast() || IsUnspecified()`.
- `ssrfDialContext`: pecah `addr` via `net.SplitHostPort`; resolve `net.DefaultResolver.LookupIPAddr(ctx, host)`; untuk tiap IP: `netip.AddrFromSlice` → `validateIP` (kecuali `allowPrivate`); dial IP pertama yang lolos ke `ip:port` asli (`net.JoinHostPort(ip.String(), port)`) dengan dialer yang diberikan. Tanpa IP lolos → error jelas `host <host> ter-resolve ke alamat non-publik`.
- `newGuardedClient(allowPrivate)`: `&http.Client{Transport: &http.Transport{DialContext: ssrfDialContext(&net.Dialer{Timeout: 30s, KeepAlive: 30s}, allowPrivate), Proxy: nil, TLSClientConfig: nil}, CheckRedirect: maks 5 redirect; lokasi wajib skema https}`. `Proxy: nil` wajib agar HTTP_PROXY lingkungan tidak membypass dialer.
- `validateImportURL` + `importFilenameFromURL` sesuai Interfaces.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/hypervisor/ -run 'TestValidateIP|TestValidateImportURL' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/hypervisor/importurl.go internal/hypervisor/importurl_test.go
git commit -m "feat: dialer SSRF + validasi URL untuk import via URL"
```

---
<!-- Task 3 — endpoint + tipe task -->

### Task 3: Endpoint `POST /storages/{id}/import-url` dan registrasi tipe task

**Files:**
- Modify: `internal/api/storage.go` (handler `handleImportURL`)
- Modify: `internal/api/api.go` (route)
- Modify: `internal/api/tasks.go` (`allowedTaskTypes`, `privilegeForTaskType`)
- Test: `internal/api/vm_test.go`

**Interfaces:**
- Consumes: `hypervisor.ValidateImportURL`-ekuivalen lokal: implementasi validasi URL kecil di paket api memanggil logika yang sama dari Task 2 — **call builder: bila `internal/api` sudah mengimpor `internal/hypervisor` (cek `grep -rn hypervisor internal/api/*.go | grep import` / build), pakai fungsi Task 2 dari sana; bila tidak, duplikasi validasi URL 15 baris di api dan catat di ledger.** `enqueueTask`, `validateUploadFilename`, `kindDir`.
- Produces: endpoint menerima `{url, filename?}`; validasi sinkron: storage 404, nonaktif 409 (samakan gaya upload), URL tidak sah 400, nama berkas tidak sah 400, bentrok nama kind import 409; sukses → `202` task dengan params `{storage_id, url, filename}`; tipe task `storage.import-url`.

- [ ] **Step 1: Write the failing HTTP tests**

Di `internal/api/vm_test.go`, test `TestImportFromURLValidation`: buat storage; lalu:
- POST `{url:"http://example.com/x.qcow2"}` → 400
- POST `{url:"https://example.com/x.qcow2", filename:"../jahat.qcow2"}` → 400
- POST `{url:"https://example.com/"}` (tanpa basename, tanpa filename) → 400
- upload master `dup.qcow2` (isi valid kecil via `vmimg.Create`) kind import; POST `{url:"https://example.com/dup.qcow2"}` → 409
- POST ke storage id 9999 → 404
- POST valid `{url:"https://example.com/baru.qcow2"}` → 202, body task `type=="storage.import-url"` (tidak perlu mengeksekusi handler di test ini)
Test memakai `requireQemuImg(t)` (upload master butuh probe).

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/api/ -run TestImportFromURLValidation -v`
Expected: FAIL (route belum ada → 404)

- [ ] **Step 3: Implement**

- `tasks.go`: tambah `"storage.import-url": true` ke `allowedTaskTypes`; di `privilegeForTaskType` tambah case → `authz.PrivDatastoreAllocate`. Periksa juga `enqueueTaskNode` dedup berbasis resource key — pakai resource key `storage:<id>:import-url` (baca implementasinya sebelum memilih; catat pilihan di ledger bila berbeda).
- Route di `api.go`: `POST /api/v1/storages/{id}/import-url` dengan `requirePrivilege(authz.PrivDatastoreAllocate, s.handleImportURL)`.
- `handleImportURL`: parse id, `storageOr404`, cek `Enabled` (409 samakan upload); decode body maks 64 KiB `{url, filename}`; validasi URL (https, host, tanpa userinfo) → 400 `bad_request`; tentukan filename (body atau turunan URL); `validateUploadFilename("import", filename)` → 400; cek bentrok nama di daftar kind import storage → 409 `already_exists`; marshal params `{storage_id, url, filename}`; `enqueueTask` tipe `storage.import-url`; balas 202 task.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/api/ -run TestImportFromURLValidation -v` lalu `go test ./internal/api/ -v`
Expected: PASS semua.

- [ ] **Step 5: Commit**

```bash
git add internal/api/storage.go internal/api/api.go internal/api/tasks.go internal/api/vm_test.go
git commit -m "feat: endpoint import cloud image via URL (antrekan task)"
```

---
<!-- Task 4 — handler task agent -->

### Task 4: Handler task `storage.import-url` (unduh streaming + probe + daftar)

**Files:**
- Modify: `internal/hypervisor/importurl.go` (downloader + handler)
- Modify: `internal/hypervisor/manager.go` (`Handlers()` tambah entri)
- Test: `internal/hypervisor/importurl_test.go`

**Interfaces:**
- Consumes: `newGuardedClient` (Task 2), `vmimg.ProbeDiskImage` (Task 1), `Manager.Store`, `db.AddStorageFile`, `tc.Progress/tc.Ctx/Log`, const batas 20 GiB (tulis konstanta lokal `maxImportBytes = 20 << 30` di hypervisor — jangan impor dari api).
- Produces: `downloadImport(ctx context.Context, client *http.Client, storagePath, rawurl, filename string, maxBytes int64, progress func(int)) (finalPath string, size int64, shaHex string, err error)` — mengunduh ke temp di `<storagePath>/import/`, mem-probe, rename (tolak bila nama final sudah ada saat itu), mengembalikan path final + ukuran + sha256; pemanggil mendaftarkan DB. `handleImportURL(tc *task.Context) error` membungkusnya (muat storage via Store, panggil downloadImport, `AddStorageFile`, log).

- [ ] **Step 1: Write the failing tests**

Di `importurl_test.go` (server TLS uji `httptest.NewTLSServer`; downloader dari `newGuardedClient(true)`; `requireQemuImg`-ekuivalen lokal: skip bila `exec.LookPath("qemu-img")` gagal):
- Sukses: handler server menyajikan qcow2 valid kecil (dibuat `vmimg.Create` 8 MiB) → `downloadImport` → berkas final ada, isinya sama, sha cocok, size cocok.
- HTTP 404 dari server → error; tidak ada berkas final/temp tersisa di folder import.
- Cap: `maxBytes` kecil (1 KiB) terhadap konten 8 MiB → error; folder bersih.
- Bentrok akhir: buat berkas final duluan di folder import → error; berkas lama isinya tidak berubah.
- Gagal probe: sajikan teks 2 MiB dengan path nama `.qcow2` (handler membaca `filename` param `baru.qcow2`) → error; folder bersih.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/hypervisor/ -run 'TestDownloadImport' -v`
Expected: FAIL (fungsi belum ada)

- [ ] **Step 3: Implement**

`downloadImport`: GET dengan ctx; status != 2xx → error `unduh gagal: HTTP <code>`; `ContentLength > maxBytes` → error; stream `io.MultiWriter(tmpFile, sha256)` + `LimitReader(maxBytes+1)`; akumulasi byte untuk progres (panggil progress tiap ≥1% berubah bila ContentLength diketahui; error bila melebihi); `Sync+Close`; `vmimg.ProbeDiskImage(tmp, filename)`; cek nama final belum ada (O_EXCL rename manual: `os.Stat` lalu `os.Rename` — race antar-proses diterima, rename menimpa di POSIX sehingga cek+rename tidak atomik; mitigasi: buat final dengan `os.OpenFile(O_CREATE|O_EXCL)` lalu rename di atasnya? **Call builder: pilih pendekatan satu langkah (rename) + cek sebelum; catat di ledger**); semua jalur gagal menghapus temp.
`handleImportURL`: parse params; `Store.GetStorage`; panggil `downloadImport` dengan `newGuardedClient(false)` dan `maxImportBytes`; `Store.AddStorageFile{Kind:"import",...}`; di error DB hapus finalPath; log ringkas via `tc.Log`. Daftarkan di `Manager.Handlers()` sebagai `"storage.import-url"`.

- [ ] **Step 4: Run tests + suite terkait**

Run: `go test ./internal/hypervisor/ -v`
Expected: PASS (termasuk test worker existing).

- [ ] **Step 5: Commit**

```bash
git add internal/hypervisor/importurl.go internal/hypervisor/importurl_test.go internal/hypervisor/manager.go
git commit -m "feat: handler task storage.import-url — unduh streaming, probe, daftar master"
```

---
<!-- Task 5 — frontend -->

### Task 5: Form impor dari URL di StoragesView + polling task

**Files:**
- Modify: `web/src/api/client.ts` (`importFromURL`)
- Modify: `web/src/views/StoragesView.vue`

**Interfaces:**
- Consumes: endpoint Task 3; `api.getTask`, `api.cancelTask`.
- Produces: `api.importFromURL(storageId: number, url: string, filename: string) => Promise<Task>`; UI: input URL, input nama berkas (turunan basename URL, berhenti mengikuti setelah diedit manual), tombol "Impor dari URL", status berjalan dengan progres + tombol Batalkan.

- [ ] **Step 1: Implement client**

Tambah method mengikuti pola existing: POST JSON `{url, filename}` ke `/api/v1/storages/${storageId}/import-url`, tipe `Task`.

- [ ] **Step 2: Implement UI**

Di kartu konten storage: baris form (URL span lebar, nama berkas, tombol). State: `importUrl`, `importName`, `importNameTouched`, `importTaskId`, `importTaskStatus`/`importPct`. Saat `importUrl` berubah dan nama belum disentuh manual (flag clear saat input nama diketik), isi `importName` dari basename URL. Submit: panggil `importFromURL`; sukses → mulai polling `getTask` tiap 2 dtk (setInterval; bersihkan saat terminal/unmount); progres dari `task.progress_pct`; selesai `succeeded` → toast sukses + `loadFiles`; `error`/`cancelled` → toast error dari `task.error_msg`; tombol Batalkan memanggil `cancelTask`. Error submit langsung (400 dll) → toast `e.message`.

- [ ] **Step 3: Typecheck + build**

Run: `cd web && npm run build`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add web/src/api/client.ts web/src/views/StoragesView.vue
git commit -m "feat: form impor cloud image dari URL dengan progres task"
```

---
<!-- Task 6 — live E2E -->

### Task 6: Verifikasi live E2E impor via URL

**Files:**
- Test: `/tmp/opencode/ogpve-shots/cloudimg_url_test.py` (throwaway)

**Interfaces:**
- Consumes: seluruh Task 1–5; cloud image `https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img`; QGA VM.

- [ ] **Step 1: Tulis skrip uji live**

Playwright (pola `cloudimg_import_test.py`): login → `/storages` → pilih storage `local` → isi URL cloud image noble + nama berkas `noble-url-test.img` → klik "Impor dari URL" → tunggu task di sisi server selesai via polling API (`GET /api/v1/tasks/{id}` sampai terminal, timeout 900 dtk; progres sempat terlihat >0) → assert master tampil di daftar konten UI dengan badge Import (screenshot) → buat VM dari image impor itu (modal, sumber Image impor) dengan cloud-init user ubuntu → start → QGA `guest-ping` → `guest-exec` capture-output cek user ubuntu ada → cleanup VM.
Negatif (sebelum positif): isi URL `http://cloud-images.ubuntu.com/...` → submit → toast error terlihat, tidak ada task baru. URL privat: `https://127.0.0.1:9/x.qcow2` → submit diterima lalu task berakhir error (dialer menolak); assert pesan error task mengandung penolakan alamat; tidak ada berkas baru di daftar.

- [ ] **Step 2: Jalankan**

Run: `/tmp/opencode/pw-venv/bin/python /tmp/opencode/ogpve-shots/cloudimg_url_test.py`
Expected: `ALL OK`.

- [ ] **Step 3: Catat hasil di ledger; tidak ada commit kode dari task ini.**

---