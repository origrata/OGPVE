# Desain: Installer satu-baris dari GitHub Releases

**Tanggal:** 2026-12-19
**Status:** Disetujui (2026-12-19) — terimplementasi oleh `docs/superpowers/plans/2026-12-19-release-installer-plan.md`
**Spec terkait:** hasil audit dependensi fresh Ubuntu 26.04 cloud image (ringkasan di bagian Constraints)

## Intent & Why

Alur install terdokumentasi hari ini butuh repo + Go 1.27.5 + Node 24 di mesin target
(`git clone` → `make build` → `sudo ./deploy/install.sh`), dan belum ada artefak rilis
sama sekali (`build.yml` hanya build+test, tidak pernah publish). Cloud image Ubuntu 26.04
fresh tidak punya satu pun dari itu — alur terdokumentasi gagal di langkah pertama.

Tujuan: satu baris yang cukup di node mana pun:

```bash
curl -fsSL https://github.com/origrata/OGPVE/releases/latest/download/install.sh | sudo bash
```

→ node OGPVE utuh di Ubuntu 26.04 fresh (paket host, user, service, health hijau) tanpa
toolchain apa pun di target. Pola URL meniru praktik installer produk lain (curl|bash dari
`releases/latest/download/`).

## Goals

1. Push tag `v*` ke repo OGPVE → workflow CI build + publish GitHub Release berisi:
   `install.sh`, `sha256sums.txt`, `ogpve-api-linux-amd64`, `ogpve-agent-linux-amd64`,
   `ogpve-api.service`, `ogpve-agent.service`, `ogpve-packages.txt`.
2. `install.sh` self-contained (aman di bawah `curl | bash`): unduh aset dari rilis yang
   sama, verifikasi SHA-256, pasang paket apt, user `ogpve` (+grup kvm/docker opsional),
   direktori, konfigurasi LXC unprivileged, override AppArmor, unit systemd, env file
   (kunci enkripsi MFA via `openssl rand`), enable+start, health check — perilaku setara
   `deploy/install.sh` existing.
3. Idempotent dan bisa naik versi: jalankan ulang = upgrade (versi ter-pin via
   `OGPVE_VERSION`/`--version`, atau latest). Service di-stop sebelum biner diganti.
4. Flag dipertahankan + baru: `--dry-run`, `--force-os`, `--skip-apt`, `--storage-path`,
   `--api-listen`, `--bridge`, `--bridge-iface`, `--admin-user`, `--yes`, `--uninstall`,
   `--version V`, **`--with-docker`** (baru), `-h`.
5. Semua prompt interaktif membaca `/dev/tty`, tidak pernah stdin (keamanan curl|bash).
6. Perbaikan gap audit dependensi:
   - `openssl` masuk daftar paket (dipanggil kode: `openssl passwd -6` untuk hash sandi
     autoinstall subiquity — `internal/cloudinit/cloudinit.go`; juga dipakai installer
     untuk kunci MFA).
   - `ubuntu-advantage-tools` masuk daftar paket (pesan akhir installer menyarankan
     `ubuntu-security-status`).
7. `--with-docker`: instal `docker.io`, enable+start daemon, `usermod -aG docker ogpve`,
   restart `ogpve-agent`, verifikasi akses socket sebagai user `ogpve`, cetak catatan
   keamanan (grup docker ≈ root di host). Fitur container Docker (merged 2026-12-19)
   langsung hidup setelah install tanpa langkah manual.
8. Version stamp binary: variabel `version` di-set ldflags dari tag; flag `-version`;
   versi dicatat di log startup — verifikasi upgrade di node jadi mungkin.
9. Mode repo tetap jalan (alur dev tidak putus): `sudo ./deploy/install.sh` dari checkout
   memakai `bin/` lokal + unit + `ogpve-packages.txt` lokal bila ada; kalau tidak, unduh
   dari rilis. Satu skrip, dua mode, tanpa duplikasi sumber.
10. Dokumentasi: README + `deploy/README.md` memuat satu-baris install, pin versi,
    uninstall, `--with-docker`, dan **kebijakan secret**: alur install utama tidak butuh
    secret di baris — API membuat password admin acak (dicetak sekali di journal, ganti
    dari UI); bentuk `sudo OGPVE_ADMIN_PASSWORD='...' bash` didokumentasikan dengan
    peringatan eksplisit soal paparan argv/`ps`/history shell. Tidak ada flag
    `--admin-password` (keputusan owner, 2026-12-19).

## Non-Goals

- Aset arm64 (target resmi x86_64 — README; jalur unduhan rilis menolak arsitektur lain
  dengan error jelas). Kandidat menyusul.
- Signing kriptografis biner/installer (minisign/cosign) — v1 memakai SHA-256 + TLS.
- Docker CE dari repo docker.com (v1 pakai `docker.io` arsip Ubuntu).
- Distro selain Ubuntu 26.04 (error jelas kecuali `--force-os`).
- Menghapus data/storage saat uninstall (perilaku existing: data tetap).
- Wrapper cloud-init/user-data untuk install otomatis massal (bisa dibungkus di atas
  `install.sh` yang sama nanti; bukan bagian v1).
- Rollback otomatis bila upgrade gagal (v1: peringatan + arah ke journal; data tidak
  disentuh — semantik existing).

## Anti-Goals

- `install.sh` tidak boleh build dari sumber di target (tanpa Go/Node di node).
- Tidak ada prompt yang bisa "memakan" stdin skrip di bawah pipe.
- Tidak menyentuh `/etc/netplan` tanpa `--bridge-iface` + konfirmasi (safety existing).

## Constraints

- Repo `origrata/OGPVE` **publik** (owner konfirmasi 2026-12-19) — premis curl|bash
  anonymous berlaku; GitHub melayani 404 ke rilis repo privat tanpa autentikasi. Verifikasi
  ulang visibilitas sekali sebelum tag pertama.
- Target: Ubuntu Server 26.04 LTS (resolute) x86_64 cloud image, KVM aktif di firmware
  (atau nested virt bila host itu VM). Cloud image asumsi punya `curl`, `sudo`, `bash`.
- Nama paket terverifikasi terhadap arsip resolute:
  - 27 paket `deploy/install.sh` existing — lewat `scripts/cve/ogpve-packages.txt` yang
    divalidasi CI terhadap feed OVAL + laporan baseline 2026-12-16.
  - `docker.io` ✅ resolute 29.1.3-0ubuntu4.1 (amd64, universe) — dicek 2026-12-19 di
    packages.ubuntu.com.
  - `ubuntu-advantage-tools` ✅ resolute 37.2ubuntu0.1 (paket transisi → `ubuntu-pro-client`)
    — dicek 2026-12-19. ⚠️ Biner `ubuntu-security-status` masih ships atau tidak perlu
    dikonfirmasi di host/runner 26.04 nyata; bila hilang, sesuaikan pesan akhir installer
    (daftar paket tidak berubah).
- Rilis di repo yang sama (OGPVE) → `GITHUB_TOKEN` workflow cukup untuk publish, tanpa PAT
  lintas repo; workflow butuh permission `contents: write`.
- Binary: `CGO_ENABLED=0` (SQLite modernc pure-Go) → statis, tanpa syarat libc.
- Unit systemd agent harus tetap: `NoNewPrivileges=false` (qemu-bridge-helper setuid),
  `AmbientCapabilities=CAP_NET_ADMIN`, `RuntimeDirectory=ogpve/qemu`.
- `build.yml` sudah me-lint `deploy/install.sh` (`bash -n` + shellcheck) — skrip baru
  harus lolos, dan CI runner `ubuntu-26.04` sudah dipakai repo ini.
- Rilis pertama: nomor tag keputusan owner (usulan: `v0.1.0`); semua `v*` lain ikut pola.

## Approaches

1. **Aset rilis di repo OGPVE, pemicu tag (dipilih).** URL persis pola yang diminta
   (`github.com/origrata/OGPVE/releases/latest/download/...`), tanpa repo/token ekstra,
   versi biner+installer terikat satu tag (tidak mungkin beda versi). `GITHUB_TOKEN`
   cukup untuk publish. Repo publik → konsumsi anonymous.
2. **Repo rilis terpisah** (pola `*-releases` seperti contoh awal owner): butuh token
   lintas repo (PAT/fine-grained/App) dan langkah sinkron versi tambahan. Ditolak karena
   kompleksitas tanpa manfaat — contoh nama tadi hanya contoh pola.
3. **Installer dari `raw.githubusercontent.com` + biner dari rilis:** memisahkan sumber
   skrip dan artefak → risiko skew versi dan dua tempat yang harus dijaga. Ditolak.
4. **Cloud-init user-data sebagai antarmuka install:** bagus untuk otomasi, bukan UX
   satu-baris yang diminta. Catatan: bisa dibungkus di atas `install.sh` yang sama nanti.

## Desain

### 1. Workflow rilis — `.github/workflows/release.yml`

- Pemicu: `push: tags: "v*"` **dan** `workflow_dispatch` (mode uji: build artefak +
  `actions/upload-artifact` saja, tanpa publish — menguji pipeline sebelum tag pertama).
- Gerbang mencerminkan `build.yml` (tag rilis harus punya jaminan yang sama dengan PR):
  `gofmt`, `go vet`, apt `qemu-utils` (dibutuhkan test probe upload), `go test ./...`,
  Node 24 + `npm ci` + `npm audit --audit-level=moderate` + `npm run build` (UI ter-embed),
  selftest pelacak CVE. Tag hanya rilis bila semua hijau.
- Build: `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-X main.version=<tag>"`
  untuk `./cmd/ogpve-api` dan `./cmd/ogpve-agent`.
- Aset di-upload ke GitHub Release (mekanisme: pilihan builder — `softprops/action-gh-release`,
  `gh release create`, atau `actions/create-release`; semua cukup dengan `GITHUB_TOKEN`):
  `install.sh` (disalin dari `deploy/install.sh` — satu sumber kebenaran),
  `sha256sums.txt` (SHA-256 semua aset **kecuali** `install.sh` itu sendiri — mustahil
  memuat hash dirinya; integritas skrip mengandalkan TLS+GitHub, signing = non-goal v1),
  `ogpve-api-linux-amd64`, `ogpve-agent-linux-amd64`, `ogpve-api.service`,
  `ogpve-agent.service`, `ogpve-packages.txt` (dari `scripts/cve/`).

### 2. `deploy/install.sh` — tulis ulang, satu skrip dua mode

- **Deteksi mode:** bila SCRIPT_DIR berhasil diresolve dan `deploy/systemd/` +
  `scripts/cve/ogpve-packages.txt` ada di checkout → mode repo (pakai `bin/` lokal bila
  ada, unit lokal, packages.txt lokal). Selain itu → mode rilis (unduh). Di bawah
  `curl | bash`, `BASH_SOURCE` tidak terdefinisi → guard `${BASH_SOURCE[0]:-}` → mode rilis.
- **URL rilis:** `REPO=origrata/OGPVE` di-hardcode; `OGPVE_VERSION`/`--version` ter-set →
  `https://github.com/origrata/OGPVE/releases/download/<ver>/<aset>`; tidak ter-set →
  `.../releases/latest/download/<aset>`.
- **Unduh + verifikasi:** semua aset ke direktori kerja temp; `sha256sums.txt` diunduh
  bersama; verifikasi `sha256sum -c`; gagal/mismatch → `die` jelas.
- **`--dry-run` melewati unduhan** (cetak aset yang akan diunduh/dipasang) — smoke logika
  CI per-PR bisa jalan sebelum rilis pertama ada.
- **Cek arsitektur:** hanya berlaku bila aset rilis akan dipakai (jalur unduhan):
  `uname -m` ≠ `x86_64` → `die` ("aset amd64 saja; arm64 belum tersedia"). Mode repo dengan
  `bin/` lokal (build native) TIDAK digate — alur dev arm64 tetap jalan (keputusan dari
  builder check; sebelumnya skrip sama sekali tanpa gate dan build native di arm64 valid).
- **Logika existing dipertahankan apa adanya** (audit membuktikan benar): cek OS/root,
  uninstall, daftar paket (+`openssl`, +`ubuntu-advantage-tools`), user `ogpve` + grup kvm,
  subuid/subgid + `lxc-usernet` + `~/.config/lxc/default.conf`, direktori
  `/var/lib/ogpve/{data,storage/...}`, `/etc/ogpve` + `api.env`/`agent.env`
  (kunci MFA `openssl rand -base64 32`, hormati env yang sudah ada), ACL
  `/etc/qemu/bridge.conf`, netplan bridge opsional berkonfirmasi, override AppArmor lokal,
  `daemon-reload` + enable + start, loop health check, cek `/dev/kvm` oleh user ogpve,
  `kvm-ok` bila ada.
- **Upgrade safety:** bila service sudah ada/terpasang → `systemctl stop` kedua service
  sebelum memasang biner baru (hindari ETXTBSY + restart bersih), lalu start seperti biasa.
  Upgrade gagal (health check merah setelah start) → peringatan + arah ke journal, tanpa
  rollback otomatis di v1 (semantik existing; data tidak disentuh).
- **`--with-docker`:** `apt-get install docker.io` → `systemctl enable --now docker` →
  `usermod -aG docker ogpve` → `systemctl restart ogpve-agent` → verifikasi
  `runuser -u ogpve -- docker version` (gagal → peringatan jujur, instalasi tetap sukses
  dengan catatan) → cetak catatan keamanan: grup docker setara root di host.
  `OGPVE_DOCKER_SOCKET` tidak perlu diset (default `/var/run/docker.sock` — `dockdrv`).
- **Prompt:** semua `read` dari `/dev/tty`; tanpa tty dan tanpa `--yes`/`OGPVE_CONFIRM_BRIDGE=1`
  → konfirmasi bridge dilewati dengan peringatan (semantik existing).
- **Secret (keputusan owner):** alur terdokumentasi utama = satu-baris polos (password acak
  → journal → ganti dari UI). Operator yang ingin menyetel password di muka memakai bentuk
  `curl ... | sudo OGPVE_ADMIN_PASSWORD='...' bash`; dokumentasi WAJIB memuat peringatan
  bahwa nilai terlihat di argv/`ps`/history shell. Tidak ada mekanisme secret baru di skrip.
- **Versi:** log versi yang dipasang (`<tag>` bila ter-pin, atau "latest" + hasil resolusi);
  setelah start, catat keluaran `ogpve-api -version`/`ogpve-agent -version` ke log instalasi.

### 3. Version stamp — `cmd/ogpve-api`, `cmd/ogpve-agent`

- `var version = "dev"` per package main; flag `-version` cetak lalu exit; log startup
  (`slog.Info`) memuat versi. CI menyuntikkan tag via `-ldflags "-X main.version=..."`.

### 4. Verifikasi

- **CI (murah, tiap PR):** `bash -n` + shellcheck `deploy/install.sh` (sudah ada pola di
  `build.yml`) + `./deploy/install.sh --dry-run --force-os` di runner `ubuntu-26.04`
  (smoke logika tanpa mengubah sistem dan tanpa unduhan) + konfirmasi biner
  `ubuntu-security-status` ada di 26.04 (bila tidak, sesuaikan pesan akhir installer).
- **E2E live (standar repo — "Teruji live"):** setelah workflow rilis teruji via
  `workflow_dispatch`, buat tag rilis pertama, lalu di host dev (KVM tersedia):
  1. unduh cloud image Ubuntu 26.04 fresh → boot QEMU/UEFI dengan user-data cloud-init;
  2. jalankan **persis satu baris curl yang dipublikasikan** di dalam guest (anonymous —
     repo publik, terverifikasi);
  3. assert: `systemctl is-active` kedua service, `/health` 200, UI/login admin bisa,
     node terdaftar, laporan KVM jujur (bila nested virt tidak tersedia, agent tetap jalan
     dengan KVM unavailable — nyatakan keterbatasan, jangan klaim boot VM guest);
  4. pass kedua: instal ulang dengan `--with-docker` → node-info `docker_available=true` →
     buat container busybox via API → log screenshot seperti E2E milestone sebelumnya
     (`/tmp/opencode/ogpve-shots/`, throwaway).
- Bukti + keterbatasan dicatat di log sesi/ledger seperti milestone sebelumnya.

### 5. Dokumentasi

- `README.md`: bagian "Menjalankan di mesin dev" ditambah jalur node satu-baris.
- `deploy/README.md`: satu-baris install + varisi (`--with-docker`, pin versi,
  `bash -s -- --uninstall`), kebijakan secret + peringatan argv, catatan Docker manual
  sebagai alternatif, pertahankan bagian bridge & manual-existing.
- Spec ini di-commit oleh path.

## Keputusan dari builder check (2026-12-19)

- **Jawaban owner:** repo publik (premis anonymous berlaku); tidak ada secret di baris
  install (alur password acak utama; bentuk `sudo VAR=...` + peringatan).
- **Keputusan builder-side (bisa dikoreksi owner saat membaca):**
  1. Gate arsitektur hanya di jalur unduhan; mode repo + `bin/` lokal bebas arsitektur.
  2. Gerbang rilis mencerminkan `build.yml` penuh (qemu-utils, npm audit, CVE selftest) +
     `contents: write`.
  3. `--dry-run` melewati unduhan (smoke CI per-PR tanpa rilis pertama).
  4. Upgrade gagal → peringatan tanpa rollback (semantik existing).
  5. Resolusi "latest tag" (redirect vs API) = mekanisme builder.
- **Verifikasi paket yang sudah dilakukan:** `docker.io` dan `ubuntu-advantage-tools` ada
  di resolute; `ubuntu-security-status` → item verifikasi CI/E2E.

## Yang tersisa untuk builder

- Pilihan mekanisme publish rilis (softprops/gh CLI/create-release) — semua lolos constraint.
- Path persis ldflags variabel version setelah struktur `cmd/` dibaca.
- Detail user-data cloud-init VM uji (SSH key, user) — ikuti pola E2E milestone sebelumnya.
- Nomor tag rilis pertama: keputusan owner (usulan `v0.1.0`); tidak mengubah desain.
- Urutan commit per bagian (gaya repo: commit per task, verifikasi sebelum klaim selesai).