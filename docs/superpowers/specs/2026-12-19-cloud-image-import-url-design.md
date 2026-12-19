# Desain: Import Cloud Image via URL

**Tanggal:** 2026-12-19
**Status:** pendekatan disetujui pemilik repo (opsi A — task asinkron)

## Intent & Why

Melengkapi import cloud image manual (upload dari laptop, plan 2026-12-18) dengan impor dari URL: server mengunduh cloud image langsung dari mirror upstream (mis. `cloud-images.ubuntu.com`) ke storage, sehingga operator tidak perlu mengunduh 600 MB–2 GB ke laptop lalu mengunggahnya lagi. Ini masuk jalur provisioning standar (Proxmox "download from URL").

## Goals

- Endpoint API mengantrekan unduhan URL sebagai task asinkron `storage.import-url` dengan progres dan pembatalan lewat sistem task existing.
- Hasil akhir identik jalur upload manual: master terdaftar sebagai berkas kind `import` di storage, lolos probe disk image, langsung bisa dipakai modal Buat VM.
- UI Storage: form URL + nama berkas (terisi otomatis dari URL, bisa diubah), status unduhan terlihat (progres task, pesan sukses/gagal).

## Non-goals

- Mendukung skema selain `https` (http plaintext ditolak).
- Allowlist host mirror tertentu (semua host publik boleh, dengan pagar SSRF di bawah).
- Resume unduhan yang terputus; unduhan paralel banyak berkas.
- Konversi `.vmdk`.

## Anti-goals

- Server menjadi proksi terbuka ke jaringan internal (SSRF): alamat privat/loopback/link-local/reserved/metadata tidak boleh terjangkau lewat URL mana pun, termasuk lewat redirect dan DNS rebinding.
- Mendaftarkan berkas yang belum lolos probe disk image (sama seperti upload manual).
- Memblokir request HTTP selama unduhan besar berjalan.

## Constraints (temuan recon 2026-12-19)

- Sistem task: antrean DB, worker proses agent mengklaim task `queued`, handler terdaftar di `Manager.Handlers()` (`internal/hypervisor/manager.go:71`), progres via `tc.Progress`, cancel kooperatif via `tc.Ctx()`. Tipe task yang boleh diantre lewat API digerbang `allowedTaskTypes` + `privilegeForTaskType` (`internal/api/tasks.go`).
- Upload manual sinkron di API (`handleUploadContent`): stream ke berkas temp `.upload-<hex>` → `tmp.Sync/Close` → probe → rename → `AddStorageFile`. Privilege route: `PrivDatastoreAllocate` (upload/delete/create storage).
- Probe disk image (`probeDiskImage` + `expectedImportFormat`) tinggal di paket `internal/api`; handler task jalan di proses agent (paket `internal/hypervisor`) — keduanya tidak bisa saling impor (api mengimpor hypervisor). Probe harus pindah ke paket bersama: `internal/vmimg` (sudah menjadi rumah operasi citra `qemu-img`).
- `Manager` punya `Store *db.Store` — handler task bisa membaca storage dan mendaftarkan berkas.
- Frontend punya `api.getTask(id)` + `api.cancelTask(id)`; halaman Tasks menampilkan progres existing.
- Batas ukuran upload existing: 20 GiB (`maxUploadBytes`), nama berkas divalidasi `validateUploadFilename(kind, filename)`.

## Approaches

1. **Task asinkron via agent worker (dipilih).** Endpoint API hanya memvalidasi (URL, nama berkas, bentrok nama) lalu mengantrekan task; handler di agent mengunduh streaming dengan dialer penjaga SSRF, mem-probe, mendaftarkan. Progres/batal/restart-safety mengikuti sistem task existing. Biaya: probe dipindah ke `internal/vmimg`, satu tipe task baru.
2. **Unduh sinkron dalam request HTTP.** Tanpa task baru, tapi request menggantung bermenit-menit, tidak ada progres/batal, timeout browser/proxy memotong di tengah. Ditolak.
3. **Goroutine lepas di proses API.** Tanpa persistensi task: hilang saat restart, tidak terlihat di halaman Tasks, tidak bisa dibatalkan bersih. Ditolak.

## Keputusan how (call saya, atas persetujuan pendekatan A)

- **Endpoint:** `POST /api/v1/storages/{id}/import-url` body `{url, filename?}` → `202` + task. Privilege `PrivDatastoreAllocate` (sama dengan upload). Validasi sinkron di endpoint: skema `https`, host ada, nama berkas (dari body atau basename path URL) lolos `validateUploadFilename("import", …)`, tidak bentrok dengan berkas existing kind import, storage ada dan enabled. Gagal validasi → 400/404/409 yang jelas sebelum antrean.
- **Tipe task:** `storage.import-url` ditambahkan ke `allowedTaskTypes` dan `privilegeForTaskType` (→ `PrivDatastoreAllocate`). Resource key `storage:<id>:import-url` (mencegah dua unduhan storage sama bersamaan lewat kunci unik antrean existing bila ada).
- **Handler agent** (`internal/hypervisor`, metode Manager, terdaftar di `Handlers()`): baca params `{storage_id, url, filename}`; muat storage; buat berkas temp di folder `import/` storage; stream unduhan dengan `io.MultiWriter(file, sha256)` + `LimitReader(maxUploadBytes+1)`; `tc.Progress` dari byte terkirim bila `Content-Length` diketahui (selain itu 0→100 di akhir); hormati `tc.Ctx()` untuk cancel (HTTP request memakai context itu); selesai → probe `vmimg.ProbeDiskImage` → rename ke nama final (cek ulang bentrok; bentrok = error task) → `AddStorageFile`. Error apa pun: hapus temp, task error dengan pesan.
- **Penjaga SSRF** (inti keamanan fitur):
  - Hanya skema `https`; host wajib ada; userinfo ditolak.
  - `DialContext` kustom: resolve host via `net.Resolver`, setiap IP hasil resolve divalidasi — tolak bila `IsPrivate || IsLoopback || IsLinkLocal || IsMulticast || IsUnspecified` (termasuk IPv4-mapped IPv6). Dial hanya ke IP yang lolos; TLS memakai nama host asli (Transport menangani ServerName dari URL), verifikasi sertifikat default tetap aktif (tanpa `InsecureSkipVerify`).
  - Redirect: maksimal 5; tiap lokasi redirect wajib `https` — dialer tetap memvalidasi IP tiap koneksi baru, jadi redirect ke host/IP internal tertolak di lapisan dial.
  - Timeout dial 30 dtk; tidak ada timeout total selain context task (bisa dibatalkan pengguna/API).
  - Respons non-2xx → error task ("unduh gagal: HTTP <code>").
  - `Content-Length` > 20 GiB → error sebelum menulis; stream dibatasi `LimitReader` dan kelebihan = error.
- **Probe bersama:** pindahkan `probeDiskImage` → `vmimg.ProbeDiskImage(path, filename)` dan `expectedImportFormat` → `vmimg.ExpectedImportFormat(path, filename)`; `handleUploadContent` memakai nama baru (perilaku identik). Test probe existing tetap hijau tanpa perubahan ekspektasi.
- **UI Storage:** di kartu konten storage terpilih, form kecil: input URL (placeholder contoh `https://cloud-images.ubuntu.com/.../noble-server-cloudimg-amd64.img`), input nama berkas (terisi otomatis dari basename URL saat URL berubah dan belum diedit manual), tombol "Impor dari URL". Submit → `api.importFromURL(storageId, url, filename)` (`client.ts`) → toast "Impor dimulai" + polling `api.getTask` tiap 2 dtk: Progress ditampilkan pada tombol/status; selesai sukses → muat ulang daftar berkas + toast sukses; error → toast pesan error task; tombol "Batalkan" appears selama berjalan (`api.cancelTask`). Tanpa polling berhenti permanen: maksimum mengikuti umur task (task terminal = berhenti).
- **Hasil identik upload manual:** berkas kind `import`, sha256 terhitung saat streaming, probe sama, bentrok nama ditolak.

## Verifikasi

- **Backend (RED dulu):**
  - Unit SSRF: tabel URL/host — host yang me-resolve ke IP privat/loopback/link-local ditolak pada validasi dialer (resolver stub di test); skema `http` → 400; URL userinfo → 400; redirect ke `http` → error; redirect ke host privat → error dial.
  - Penjaga dialer adalah fungsi murni `validateIPs(ips []netip.Addr) error` agar bisa diuji tanpa jaringan.
  - HTTP test: endpoint import-url dengan URL `http://…` → 400; URL https dengan nama berkas tidak valid → 400; nama bentrok → 409; storage tidak ada → 404. Handler task: server HTTPS lokal test (`httptest.NewTLSServer` dengan dialer yang mengizinkan loopback khusus test melalui injeksi resolver/dialer) — call builder: buat dialer dapat diinjeksi (field opsi) agar test lokal tidak membuka SSRF sungguhan. E2E tetap dibuktikan live.
  - Probe pindahan: suite api existing hijau tanpa perubahan ekspektasi (regresi pemindahan paket).
- **Live E2E (Playwright):** UI Storage → impor dari URL cloud image kecil yang sah (mirror Ubuntu noble ~580 MB atau image lebih kecil yang dapat dijangkau) dengan nama berkas eksplisit → task jalan dengan progres → selesai: master tampil di daftar (badge Import) → buat VM dari image itu → start → QGA `guest-ping` → cleanup VM. Juga satu percobaan URL `http://` dan URL host privat (mis. `https://127.0.0.1/…`) dari UI untuk membuktikan keduanya ditolak dengan pesan jelas. Screenshot form + status.
- Typecheck/build frontend per task (pola repo).

## Left to builder

- Wording persis pesan error SSRF/task (bahasa mengikuti pesan existing).
- Apakah polling UI berhenti saat komponen unmount (ulang: wajib berhenti; pola interval existing ditiru).
- Urutan commit: pindah probe (refactor hijau) → dialer SSRF + unit → endpoint + handler + test HTTP → client + UI → live E2E.

## Size

Kecil-menengah: satu paket dipindah (probe), satu handler task + dialer penjaga, satu endpoint, satu form UI kecil. Plan dengan ~6 task.