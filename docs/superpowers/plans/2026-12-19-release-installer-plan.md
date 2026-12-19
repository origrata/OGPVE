# Release Installer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Satu baris `curl -fsSL https://github.com/origrata/OGPVE/releases/latest/download/install.sh | sudo bash` menghasilkan node OGPVE utuh di Ubuntu 26.04 cloud image fresh — tanpa toolchain (Go/Node/repo) di target.

**Architecture:** Push tag `v*` memicu GitHub Actions yang mem-build UI+binary (CGO_ENABLED=0, version stamp dari tag) lalu publish GitHub Release berisi aset self-contained: `install.sh`, dua binary, dua unit systemd, daftar paket CVE, `sha256sums.txt`. `deploy/install.sh` ditulis ulang menjadi satu skrip dua mode (repo untuk dev, rilis untuk curl|bash) dengan verifikasi SHA-256 sebelum perubahan sistem apa pun, dan opsional `--with-docker`.

**Tech Stack:** Bash (installer), GitHub Actions, Go 1.27.5 (`-ldflags "-X main.version=..."`), QEMU + cloud image Ubuntu 26.04 (E2E live).

**Spec:** docs/superpowers/specs/2026-12-19-release-installer-design.md

## Global Constraints

- Target resmi: Ubuntu Server 26.04 LTS (resolute) x86_64; installer menolak distro lain kecuali `--force-os` (logika existing dipertahankan).
- Repo `origrata/OGPVE` publik (owner konfirmasi 2026-12-19) — konsumsi anonymous; verifikasi ulang visibilitas sebelum tag pertama.
- Rilis di repo yang sama → `GITHUB_TOKEN` cukup; workflow butuh `contents: write`.
- Binary: `CGO_ENABLED=0` (modernc sqlite pure-Go); nama aset rilis PERSIS: `ogpve-api-linux-amd64`, `ogpve-agent-linux-amd64`, `ogpve-api.service`, `ogpve-agent.service`, `ogpve-packages.txt`, `sha256sums.txt`, `install.sh`.
- Unit systemd agent tidak boleh berubah: `NoNewPrivileges=false`, `AmbientCapabilities=CAP_NET_ADMIN`, `RuntimeDirectory=ogpve/qemu`.
- Tidak ada build dari sumber di target (tanpa Go/Node di node); tidak ada secret di baris install (password acak → journal → ganti dari UI; bentuk `sudo OGPVE_ADMIN_PASSWORD='...' bash` hanya dokumentasi + peringatan argv).
- Prompt interaktif hanya dari `/dev/tty`, tidak pernah stdin (keamanan `curl | bash`).
- Tidak menyentuh `/etc/netplan` tanpa `--bridge-iface` + konfirmasi (safety existing).
- Upgrade gagal → peringatan + arah ke journal, tanpa rollback (semantik existing); data/storage tidak pernah dihapus installer.
- Paket yang ditambahkan ke daftar: `openssl`, `ubuntu-advantage-tools` (keduanya terverifikasi ada di resolute).
- Implementasi di branch `release-installer` (gaya repo: branch per milestone); merge ke main + push + tag = konfirmasi eksplisit owner di Task 5.
- Commit per task gaya repo (prefix `feat:`/`ci:`/`docs:` + deskripsi Indonesia); verifikasi sebelum klaim selesai.

## Review Focus

1. **Perintah di install.sh yang membaca stdin di bawah `curl | bash`** akan "memakan" baris skrip → instalasi mati di tengah dengan error sintaks aneh. Pin: Task 2 (`confirm()` baca `/dev/tty`; smoke CI menjalankan skrip non-interaktif) + Task 5 (E2E menjalankan satu-baris pipe persis seperti dipublikasikan).
2. **Aset korup / versi tak ada (404) / checksum mismatch** harus `die` SEBELUM perubahan sistem apa pun — tidak ada node setengah terpasang. Pin: Task 2 (blok unduh+verifikasi diletakkan sebelum mutasi sistem pertama; urutan ini dicek reviewer + dry-run menampilkan URL ter-resolve) + Task 5 (happy path anonim).
3. **Instalasi ulang di node yang sudah jalan (upgrade)**: biner diganti saat service hidup (ETXTBSY) atau service campur versi. Pin: Task 2 (stop sebelum install — terlihat di output dry-run yang diautomasi build.yml) + Task 5 pass 2 (instalasi ulang di atas instalasi yang ada).
4. **Mesin dev arm64 menjalankan mode repo**: tidak boleh mati (perilaku existing: build native valid). Pin: Task 2 (cek arsitektur HANYA di cabang unduhan; reviewer mengonfirmasi letak ceknya — runner CI x86_64 tidak bisa menguji arm64 secara langsung, nyatakan keterbatasan ini).
5. **`--with-docker` gagal** (docker.io gagal pasang / socket tidak terjangkau user ogpve): peringatan jujur, sisa instalasi tetap sukses, opsi Docker di UI tetap nonaktif. Pin: Task 3 (verifikasi = warn bukan die — dicek reviewer) + Task 5 pass 2 (jalur positif: `docker_available=true`).

---
<!-- Task 1 — version stamp -->

### Task 1: Version stamp `ogpve-api` + `ogpve-agent`

**Files:**
- Modify: `cmd/ogpve-api/main.go`
- Modify: `cmd/ogpve-agent/main.go`

**Interfaces:**
- Consumes: tidak ada (task pertama).
- Produces: variabel `version` (package main, default `"dev"`) di kedua binary; flag `-version` (cetak versi lalu keluar, exit 0); field `version` di log startup; jalur ldflags `main.version` — dipakai Task 4 (`-ldflags "-X main.version=<tag>"`) dan Task 2 (installer mencatat `ogpve-api -version` setelah instal).

- [ ] **Step 1: Tambah version stamp di `cmd/ogpve-api/main.go`**

Di atas `func main()`:
```go
// version disuntik CI saat rilis: -ldflags "-X main.version=v0.1.0"
var version = "dev"
```
Di dalam `main()`, setelah deklarasi flag lain, sebelum `flag.Parse()`:
```go
showVersion := flag.Bool("version", false, "cetak versi lalu keluar")
```
Segera setelah `flag.Parse()`:
```go
if *showVersion {
	fmt.Println(version)
	return
}
```
(tambah import `"fmt"`). Pada log startup yang ada (`logger.Info("ogpve-api mulai", ...)`), tambahkan `"version", version` sebagai pasangan kunci-nilai pertama.

- [ ] **Step 2: Terapkan pola sama di `cmd/ogpve-agent/main.go`**

Variabel `version` identik; flag `-version` + blok cetak setelah `flag.Parse()`; tambah import `"fmt"`; pada log startup agent yang ada, tambahkan `"version", version`. (Cari baris `logger.Info(...)` startup agent — polanya sama dengan API.)

- [ ] **Step 3: Verifikasi build + flag + ldflags**

Run:
```bash
go build -o bin/ogpve-api ./cmd/ogpve-api && go build -o bin/ogpve-agent ./cmd/ogpve-agent
./bin/ogpve-api -version
./bin/ogpve-agent -version
go build -ldflags "-X main.version=v9.9.9-test" -o /tmp/ogpve-ver-api ./cmd/ogpve-api && /tmp/ogpve-ver-api -version
gofmt -l cmd internal
go vet ./... && go test ./...
```
Expected: dua `-version` lokal mencetak `dev`; binary ber-ldflags mencetak `v9.9.9-test`; gofmt kosong; vet+test PASS (regresi nol).

- [ ] **Step 4: Commit**

```bash
git add cmd/ogpve-api/main.go cmd/ogpve-agent/main.go
git commit -m "feat: flag -version + versi di log startup (ldflags main.version)"
```

---
<!-- Task 2 — installer self-contained -->

### Task 2: `deploy/install.sh` self-contained dua mode + smoke CI

**Files:**
- Modify: `deploy/install.sh` (tulis ulang; logika existing dipertahankan — referensi: isi skrip saat plan ini ditulis, commit `e5a0960`)
- Modify: `.github/workflows/build.yml` (tambah step smoke setelah "Lint skrip installer")

**Interfaces:**
- Consumes: flag `-version` binary (Task 1) untuk logging pasca-instal; `deploy/systemd/ogpve-{api,agent}.service` + `scripts/cve/ogpve-packages.txt` sebagai sumber mode repo.
- Produces:
  - Skrip dua mode: **mode repo** (SCRIPT_DIR ter-resolve DAN `${REPO_ROOT}/deploy/systemd/` + `${REPO_ROOT}/scripts/cve/ogpve-packages.txt` ada → unit & packages.txt lokal; binary dari `bin/` lokal bila ada) / **mode rilis** (selainnya — termasuk `curl | bash` dengan `BASH_SOURCE` tak terdefinisi → guard `${BASH_SOURCE[0]:-}` — semua aset diunduh).
  - Konstanta `RELEASE_REPO="origrata/OGPVE"`; `VERSION_PIN` dari flag `--version V` atau env `OGPVE_VERSION`; `RELEASE_BASE` = `https://github.com/origrata/OGPVE/releases/download/<pin>` bila ter-pin, selain itu `https://github.com/origrata/OGPVE/releases/latest/download`.
  - Nama aset PERSIS (lihat Global Constraints); `sha256sums.txt` memuat hash SEMUA aset kecuali `install.sh`.
  - Flag baru: `--version V` (+ env `OGPVE_VERSION`). Flag lain tidak berubah.
  - `PACKAGES` += `openssl` `ubuntu-advantage-tools`.
  - Step smoke di `build.yml` (lihat Step 1).

- [ ] **Step 1: Tulis test yang gagal — step smoke di `build.yml`**

Tambah step berikut SEBELUM step "go build" (BUKAN di akhir setelah "Lint skrip installer"):
```yaml
      - name: Smoke installer — pin versi & dry-run
        run: |
          ./deploy/install.sh --version v9.9.9 --dry-run --force-os 2>&1 | grep -q "releases/download/v9.9.9"
          ./deploy/install.sh --dry-run --force-os >/dev/null
```
Alasan posisi: setelah step "go build", `bin/` sudah ada → mode repo memakai biner lokal → URL rilis tidak tercetak → assertion gagal. Sebelum "go build", checkout bersih tanpa `bin/` → jalur binary = rilis → assertion valid. (Dry-run tidak butuh binary sama sekali.)

Reproduksi lokal (sebelum implementasi):
Run: `./deploy/install.sh --version v9.9.9 --dry-run --force-os 2>&1 | grep -q "releases/download/v9.9.9"; echo $?`
Expected: FAIL (skrip lama: `opsi tidak dikenal: --version`, exit 2 → grep tidak match).
Catatan lokal: bila `bin/` ADA di host (Task 1 membuatnya), pindahkan sementara saat reproduksi/verifikasi: `mv bin /tmp/ogpve-bin-off` → jalankan assertion → `mv /tmp/ogpve-bin-off bin`. Tanpa ini, mode repo memakai biner lokal dan URL rilis tidak tercetak (bukan bug skrip).

- [ ] **Step 2: Tulis ulang `deploy/install.sh`**

Struktur yang WAJIB (delta terhadap skrip existing; semua logika lain disalin apa adanya):

1. **Guard mode** di atas segalanya:
```bash
set -euo pipefail
SCRIPT_SRC="${BASH_SOURCE[0]:-}"
SCRIPT_DIR=""; REPO_ROOT=""; REPO_MODE=0
if [[ -n "${SCRIPT_SRC}" ]]; then
  SCRIPT_DIR="$(cd "$(dirname "${SCRIPT_SRC}")" && pwd)"
  REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
  if [[ -d "${REPO_ROOT}/deploy/systemd" && -f "${REPO_ROOT}/scripts/cve/ogpve-packages.txt" ]]; then
    REPO_MODE=1
  fi
fi
```
2. **Argumen**: tambah `--version) shift; VERSION_PIN="${1:?--version butuh nilai}" ;;` ke case existing; setelah parsing: `VERSION_PIN="${VERSION_PIN:-${OGPVE_VERSION:-}}"`. Update `usage()` (deskripsi `--version V` = pin versi rilis).
3. **Sumber aset**: binary → pakai `${REPO_ROOT}/bin/ogpve-api` + `${REPO_ROOT}/bin/ogpve-agent` bila `REPO_MODE=1` DAN kedua file ada DAN executable; selain itu dari rilis. Unit + `ogpve-packages.txt` → lokal bila `REPO_MODE=1`, selain itu dari rilis. (Skrip lama membangun dari sumber via `go` bila `bin/` absent — JALUR ITU DIHAPUS; tanpa `bin/` → unduh dari rilis. Tanpa `go` di target memang tidak boleh ada build.)
4. **Blok unduh rilis** (mode rilis saja; dilewati utuh saat `DRY_RUN=1` dengan mencetak URL yang akan diambil via `run curl -fsSL <url> -o <dir>/<aset>` untuk tiap aset + `sha256sums.txt`):
   - Cek arsitektur PALING AWAL di blok ini: `[[ "$(uname -m)" == "x86_64" ]] || die "aset rilis amd64 saja; arsitektur ini $(uname -m) — jalankan dari checkout repo (mode repo) atau tunggu aset arm64"`.
   - `WORK="$(mktemp -d)"; trap 'rm -rf "${WORK}"' EXIT` (gabungkan trap yang ada bila ada).
   - Unduh semua aset + `sha256sums.txt`; verifikasi `(cd "${WORK}" && sha256sum -c sha256sums.txt)`; gagal apa pun → `die "verifikasi aset rilis gagal"`.
   - **Blok ini selesai SEBELUM mutasi sistem pertama** (Review Focus #2). Setelah blok ini, semua referensi file instalasi (binary, unit, packages.txt) menunjuk `${WORK}` (mode rilis) atau path lokal (mode repo).
5. **`confirm()` dari `/dev/tty`**:
```bash
confirm() {
  if [[ "${ASSUME_YES}" -eq 1 || "${OGPVE_CONFIRM_BRIDGE:-}" == "1" ]]; then return 0; fi
  if [[ ! -e /dev/tty ]]; then return 1; fi
  local ans
  read -r -p "$1 [y/N] " ans < /dev/tty || return 1
  [[ "${ans}" == "y" || "${ans}" == "Y" ]]
}
```
6. **`PACKAGES`**: tambah `openssl` dan `ubuntu-advantage-tools` (daftar lain tidak berubah).
7. **Upgrade safety**: tepat sebelum `install` binary ke `/usr/local/bin`, bila unit sudah terpasang (`[[ -f /etc/systemd/system/ogpve-api.service || -f /etc/systemd/system/ogpve-agent.service ]]`) → `run systemctl stop ogpve-api.service ogpve-agent.service || true`.
8. **Logging versi**: setelah health check — catat `versi terpasang: ${VERSION_PIN:-latest (resolves ke rilis terbaru)}` lalu `run ogpve-api -version || true` dan `run ogpve-agent -version || true` (output masuk log instalasi; Task 1 menjamin flag ini ada).
9. **Yang TIDAK berubah** (salin persis dari skrip existing): cek OS/root, `--uninstall`, user `ogpve` + `usermod -aG kvm`, subuid/subgid + `lxc-usernet` + `~/.config/lxc/default.conf`, direktori `/var/lib/ogpve/{data,storage,...}` + `/etc/ogpve`, `write_env_if_absent` api.env/agent.env (kunci MFA `openssl rand -base64 32`, hormati env ada), ACL `/etc/qemu/bridge.conf`, netplan bridge berkonfirmasi, override AppArmor lokal, `daemon-reload`+enable+start, loop health check 30 dtk, cek `/dev/kvm` oleh ogpve, `kvm-ok`, pesan akhir.

- [ ] **Step 3: Jalankan smoke + lint**

Run:
```bash
./deploy/install.sh --version v9.9.9 --dry-run --force-os 2>&1 | grep -q "releases/download/v9.9.9" && echo PIN-OK
./deploy/install.sh --dry-run --force-os >/dev/null && echo DRYRUN-OK
./deploy/install.sh --dry-run --force-os 2>&1 | grep -q "openssl" && echo PACKAGES-OK
bash -n deploy/install.sh
command -v shellcheck >/dev/null && shellcheck deploy/install.sh
go test ./...
```
Expected: `PIN-OK`, `DRYRUN-OK`, `PACKAGES-OK` tercetak; `bash -n` bersih; shellcheck tanpa error (bila terpasang); go test PASS.

Tambahan manual (bukti mode repo): `./deploy/install.sh --dry-run` (tanpa `--force-os`, dari checkout — host dev bukan 26.04 → hanya lolos karena dry-run; pastikan output menunjukkan packages.txt/unit LOKAL, mis. path `scripts/cve/ogpve-packages.txt`, bukan URL rilis). Untuk assertion URL rilis di atas, terapkan note "pindahkan `bin/` sementara" dari Step 1 bila `bin/` ada di host.

- [ ] **Step 4: Commit**

```bash
git add deploy/install.sh .github/workflows/build.yml
git commit -m "feat: installer self-contained dua mode (rilis + repo) dengan verifikasi SHA-256"
```

---
<!-- Task 3 — with-docker -->

### Task 3: `--with-docker` pada installer

**Files:**
- Modify: `deploy/install.sh`
- Modify: `.github/workflows/build.yml`

**Interfaces:**
- Consumes: skrip Task 2 (`run`, `warn`, `die`, urutan instalasi, `REPO_MODE`/`WORK`).
- Produces: flag `--with-docker` (env setara tidak diperlukan); urutan docker: apt `docker.io` → `systemctl enable --now docker` → `usermod -aG docker ogpve` → (start/restart agent seperti biasa) → verifikasi `runuser -u ogpve -- docker version` → catatan keamanan selalu dicetak.

- [ ] **Step 1: Tulis test yang gagal — step smoke di `build.yml`**

Setelah step "Smoke installer — pin versi & dry-run", tambah:
```yaml
      - name: Smoke installer — --with-docker dry-run
        run: |
          ./deploy/install.sh --with-docker --dry-run --force-os 2>&1 | grep -q "docker.io"
          ./deploy/install.sh --with-docker --dry-run --force-os 2>&1 | grep -q "usermod -aG docker"
```
Run lokal: `./deploy/install.sh --with-docker --dry-run --force-os 2>&1 | grep -q "docker.io"; echo $?`
Expected: FAIL (skrip Task 2 belum mengenal flag → `opsi tidak dikenal: --with-docker`, exit 2).

- [ ] **Step 2: Implementasi**

- Parsing: `--with-docker) WITH_DOCKER=1 ;;` + entri `usage()`.
- Setelah apt `PACKAGES`: bila `WITH_DOCKER=1` → `run env DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io` lalu `run systemctl enable --now docker`.
- Tepat setelah `run usermod -aG kvm ogpve`: bila `WITH_DOCKER=1` → `run usermod -aG docker ogpve`.
- Setelah loop health check + cek kvm: bila `WITH_DOCKER=1`:
  - `if runuser -u ogpve -- docker version >/dev/null 2>&1; then echo "Docker aktif — user ogpve bisa mengakses socket."; else warn "Docker terpasang tapi user ogpve belum bisa akses socket. Periksa: id ogpve; lalu: sudo systemctl restart ogpve-agent"; fi` — **warn, bukan die** (Review Focus #5).
  - Selalu cetak: `cat >&2 <<'EOF'` catatan keamanan: grup docker setara root di host; batasi siapa yang boleh menginstal dengan flag ini.
- Dry-run: semua baris docker di atas melewati `run` (tampak di output) dan blok verifikasi memakai `warn`/`echo` biasa.

- [ ] **Step 3: Jalankan smoke + lint**

Run:
```bash
./deploy/install.sh --with-docker --dry-run --force-os 2>&1 | grep -q "docker.io" && echo DOCKER-OK
./deploy/install.sh --with-docker --dry-run --force-os 2>&1 | grep -q "usermod -aG docker" && echo GROUP-OK
bash -n deploy/install.sh && (command -v shellcheck >/dev/null && shellcheck deploy/install.sh)
```
Expected: `DOCKER-OK`, `GROUP-OK`; lint bersih.

- [ ] **Step 4: Commit**

```bash
git add deploy/install.sh .github/workflows/build.yml
git commit -m "feat: --with-docker pada installer (docker.io + grup docker + verifikasi socket)"
```

---
<!-- Task 4 — release workflow -->

### Task 4: Workflow rilis `.github/workflows/release.yml`

**Files:**
- Create: `.github/workflows/release.yml`

**Interfaces:**
- Consumes: jalur ldflags `main.version` (Task 1); nama aset PERSIS + `deploy/install.sh` final (Task 2/3); gerbang `build.yml` (dicerminkan).
- Produces: pipeline rilis — tag `v*` → GitHub Release berisi 7 aset; `workflow_dispatch` → build artefak saja (`actions/upload-artifact`, nama `ogpve-release-dryrun`) untuk menguji pipeline sebelum tag pertama.

- [ ] **Step 1: Tulis `release.yml`**

Struktur (nilai persis):
- `on:` — `push: tags: ["v*"]` dan `workflow_dispatch:`.
- `permissions: contents: write`.
- Job tunggal `release` di `runs-on: ubuntu-26.04`:
  1. `actions/checkout@v4`; `actions/setup-go@v5` dengan `go-version-file: go.mod`.
  2. Gerbang (urutan sama dengan `build.yml`): `test -z "$(gofmt -l cmd internal)"`; `go vet ./...`; `sudo apt-get update -y && sudo apt-get install -y qemu-utils`; `go test ./...`.
  3. `actions/setup-node@v4` (`node-version: "24"`, cache npm, `cache-dependency-path: web/package-lock.json`); di `web/`: `npm ci`, `npm audit --audit-level=moderate`, `npm run build`.
  4. Selftest CVE: `python3 scripts/cve/track_ubuntu_cve.py --selftest`.
  5. Versi: `VERSION="${GITHUB_REF_NAME}"` bila ref tag; selain itu (dispatch) `VERSION="dev-${GITHUB_SHA::7}"`.
  6. Build binary:
     ```bash
     mkdir -p dist
     GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o dist/ogpve-api-linux-amd64 ./cmd/ogpve-api
     GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o dist/ogpve-agent-linux-amd64 ./cmd/ogpve-agent
     ```
  7. Rakit aset: `cp deploy/install.sh dist/install.sh`; `cp deploy/systemd/ogpve-api.service deploy/systemd/ogpve-agent.service dist/`; `cp scripts/cve/ogpve-packages.txt dist/`; generatesums: `(cd dist && sha256sum ogpve-api-linux-amd64 ogpve-agent-linux-amd64 ogpve-api.service ogpve-agent.service ogpve-packages.txt > sha256sums.txt)` — `install.sh` SENGAJA tidak masuk sums (spec: integritas skrip = TLS+GitHub).
  8. Publikasi bersarang pada `startsWith(github.ref, 'refs/tags/')`:
     - Tag → publish GitHub Release dengan SEMUA isi `dist/` (mekanisme pilihan builder: `softprops/action-gh-release@v2` dengan `files: dist/*` + `tag_name: ${{ github.ref_name }}`, atau `gh release create` — keduanya lolos dengan `GITHUB_TOKEN`; pilih satu dan konsisten).
     - Dispatch → `actions/upload-artifact` (path `dist/`, nama `ogpve-release-dryrun`).

- [ ] **Step 2: Verifikasi statis + uji dispatch bila memungkinkan**

Run:
```bash
python3 -c "import yaml; yaml.safe_load(open('.github/workflows/release.yml')); print('YAML-OK')"
command -v actionlint >/dev/null && actionlint .github/workflows/release.yml
```
Expected: `YAML-OK`; actionlint bersih bila terpasang.

Bila `gh` terautentikasi di host dev (cek `gh auth status`): push branch, `gh workflow run release.yml --ref release-installer`, `gh run watch` → artefak `ogpve-release-dryrun` terunduh berisi 7 file + sums benar. Bila tidak terjangkau: catat, verifikasi penuh terjadi di Task 5 (tag pertama).

- [ ] **Step 3: Commit**

```bash
git add .github/workflows/release.yml
git commit -m "ci: workflow rilis tag v* — build + publish aset installer ke GitHub Release"
```

---
<!-- Task 5 — rilis pertama + E2E live -->

### Task 5: Rilis pertama + E2E live di cloud image 26.04 fresh

**Files:**
- Test: `/tmp/opencode/ogpve-shots/release_e2e.py` (throwaway — pola skrip E2E milestone sebelumnya di direktori yang sama; TIDAK ada commit kode dari task ini)

**Interfaces:**
- Consumes: seluruh Task 1–4; owner: nomor tag + consent push/merge; repo publik.
- Produces: GitHub Release tag pertama (usulan `v0.1.0`) + bukti E2E (screenshot + log) satu-baris anonim dan pass `--with-docker`.

- [ ] **Step 1: Prasyarat — konfirmasi owner (BERHENTI bila belum ada jawaban)**

Minta konfirmasi eksplisit owner untuk: (a) merge branch `release-installer` → `main`, (b) `git push origin main` (menerbitkan 9+ commit termasuk fitur Docker + docs — repo publik, aksi ini publik), (c) nomor tag (usulan `v0.1.0`), (d) push tag. Juga verifikasi visibilitas repo anonymous (buka `https://github.com/origrata/OGPVE` tanpa login — host dev mungkin tidak terjangkau HTTPS; gunakan browser owner bila perlu).

- [ ] **Step 2: Merge, push, tag**

```bash
git checkout main && git merge release-installer   # fast-forward bila mungkin
git push origin main
git tag <ver> && git push origin <ver>
```

- [ ] **Step 3: Pantau workflow rilis**

Run: `gh run watch` (atau pantau run yang sedang berjalan di Actions) sampai selesai; lalu `gh release view <ver>` (atau halaman rilis).
Expected: release berisi PERSIS 7 aset: `install.sh`, `sha256sums.txt`, `ogpve-api-linux-amd64`, `ogpve-agent-linux-amd64`, `ogpve-api.service`, `ogpve-agent.service`, `ogpve-packages.txt`. Gagal → perbaiki di branch, ulangi tag (hapus tag lokal+remote lebih dulu).

- [ ] **Step 4: E2E pass 1 — satu-baris anonim di guest fresh**

Ikuti pola skrip E2E sebelumnya (`/tmp/opencode/ogpve-shots/*.py`, QEMU + cloud image + Playwright/QGA; pakai image cache host bila ada):
1. Unduh `ubuntu-26.04-server-cloudimg-amd64.img` (URL resmi `https://cloud-images.ubuntu.com/releases/26.04/...` — pastikan filename persis dari direktori rilis).
2. Boot QEMU/UEFI dengan seed cloud-init (user + SSH key) — pola skrip sebelumnya.
3. Di guest jalankan PERSIS: `curl -fsSL https://github.com/origrata/OGPVE/releases/latest/download/install.sh | sudo bash` (tanpa secret — kebijakan password acak).
4. Assert: `systemctl is-active ogpve-api ogpve-agent` → active; `curl -fsS http://127.0.0.1:8006/health` → 200; password admin dari `sudo journalctl -u ogpve-api --no-pager | grep -i password` (format JSON slog — ambil field `password`); login API dengan password itu → sesi; `GET /api/v1/nodes/local/info` → node terdaftar, `docker_available=false` (tanpa Docker), laporan KVM jujur.
5. Catat keberadaan `ubuntu-security-status` di guest (`command -v ubuntu-security-status`): ada → OK; tidak ada → catat sebagai temuan (follow-up: sesuaikan pesan akhir installer sesuai spec; BUKAN penghalang rilis).
6. Screenshot UI (login + dashboard) → `/tmp/opencode/ogpve-shots/`.
7. Keterbatasan nested KVM: bila guest tidak punya `/dev/kvm`, agent tetap harus jalan dengan KVM unavailable — nyatakan apa adanya, JANGAN klaim boot VM guest.

Expected: `ALL OK` (atau keterbatasan tercatat jujur).

- [ ] **Step 5: E2E pass 2 — upgrade + `--with-docker`**

Di guest yang SAMA (membuktikan jalur upgrade):
`curl -fsSL https://github.com/origrata/OGPVE/releases/latest/download/install.sh | sudo bash -s -- --with-docker`
Assert: kedua service kembali active (upgrade tanpaETXTBSY); `GET /api/v1/nodes/local/info` → `docker_available=true` + `docker_version` terisi; buat container Docker via API (runtime `docker`, image `busybox:latest`, command `["sleep","infinity"]`) → task sukses → status `running`; di guest: `sudo docker exec ogpve-<ctid> printenv` membuktikannya; screenshot halaman Containers → `/tmp/opencode/ogpve-shots/`.

- [ ] **Step 6: Catat bukti; tidak ada commit kode**

Hasil + keterbatasan (nested KVM, status `ubuntu-security-status`, dsb.) dicatat di log sesi/ledger seperti milestone sebelumnya.

---
<!-- Task 6 — dokumentasi -->

### Task 6: Dokumentasi satu-baris + kebijakan secret

**Files:**
- Modify: `README.md`
- Modify: `deploy/README.md`
- Modify: `docs/superpowers/specs/2026-12-19-release-installer-design.md` (status → disetujui & terimplementasi)

**Interfaces:**
- Consumes: satu-baris terverifikasi Task 5; perilaku flag final Task 2/3.
- Produces: dokumentasi pengguna final.

- [ ] **Step 1: `README.md`**

Di bagian "Menjalankan di mesin dev", tambah subbagian "Install di node (Ubuntu 26.04)" berisi satu-baris curl|bash, satu paragraf: tanpa toolchain di target; password admin acak dicetak sekali di `journalctl -u ogpve-api | grep -i password` lalu ganti dari UI; varian (`--with-docker`, pin versi, uninstall) → `deploy/README.md`. Alur dev existing (make build dsb.) tidak berubah.

- [ ] **Step 2: `deploy/README.md`**

Seksi baru di atas "Installer (disarankan)": "Installer satu-baris (node fresh Ubuntu 26.04)" dengan:
- Satu-baris utama.
- Varian: pin versi `... | sudo bash -s -- --version <ver>` (atau `sudo OGPVE_VERSION=<ver> bash` — env tidak melewati pipe, jadi bentuk flag yang utama); `--with-docker`; uninstall `... | sudo bash -s -- --uninstall`; bridge `--bridge-iface`.
- **Kebijakan secret + peringatan**: alur utama tanpa secret; bentuk `curl ... | sudo OGPVE_ADMIN_PASSWORD='...' bash` menaruh nilai di argv/`ps`/history shell — pakai hanya bila menerima risiko itu, atau lebih aman: instal dengan password acak lalu ganti dari UI.
- Catatan Docker manual sebagai alternatif `--with-docker` (paket `docker.io`, `usermod -aG docker ogpve`, restart agent) + catatan keamanan grup docker.
- Seksi existing (bridge, manual, path penting) dipertahankan; bagian "Installer (disarankan)" repo-mode tetap dijelaskan sebagai alur dev.

- [ ] **Step 3: Verifikasi + commit**

Run: `grep -n "releases/latest/download/install.sh" README.md deploy/README.md` → kedua file match.
```bash
git add README.md deploy/README.md docs/superpowers/specs/2026-12-19-release-installer-design.md
git commit -m "docs: dokumentasi installer satu-baris + kebijakan secret"
```