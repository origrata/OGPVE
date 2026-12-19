# OGPVE — Platform Virtualisasi ala Proxmox (Go + Vue)

PVE buatan sendiri: backend **Go** (`ogpve-api` + `ogpve-agent`), frontend **Vue 3**.
Host target resmi: **Ubuntu 26.04 LTS** dengan KVM.

Dokumen utama:

- [`pondasi-ogpve.md`](pondasi-ogpve.md) — rancangan arsitektur & roadmap (v0.3)
- [`docs/security/cve-tracking.md`](docs/security/cve-tracking.md) — pelacakan CVE Ubuntu tanpa lolos diam-diam

## Status

Fase 0/M0–M6a selesai: skeleton dua binary, SQLite+migrasi, agent info node read-only
(CPU/RAM/disk/uptime, cek `/dev/kvm`, deteksi OS, versi paket scope CVE), API yang
mengambil info itu dari agent, **login admin (Argon2id + cookie sesi)**, **frontend Vue 3
ter-embed** (dashboard, Tasks, Storage, Virtual Machines, Console noVNC), **mesin task**
(antrean DB, worker agent, kunci resource, progres+log, cancel kooperatif, stream WebSocket),
**storage `dir` + upload ISO/import (streaming+SHA-256, deteksi format dari magic bytes)**,
CRUD VM + **generator argumen QEMU**, dan **runtime hypervisor**: agent meluncurkan
`qemu-system` sungguhan (QMP, OVMF per-VM, ISO cloud-init, jaringan bridge bila
bridge+helper tersedia bila tidak fallback user-mode dengan peringatan), lifecycle
start/stop/shutdown/reset/suspend/resume sebagai task, dan console VNC lewat proxy
WebSocket. Teruji live: boot Ubuntu 26.04 minimal cloud image (UEFI) di KVM.
Ditambah **snapshot internal qcow2 (live saat VM running via QMP + fsfreeze bila guest-agent mendukung, stopped via qemu-img), clone penuh, template VM, dan
backup/restore arsip penuh + jadwal cron & retensi otomatis** — semuanya sebagai task dengan log (M6a–M6b, M9, M11), serta
**installer node Ubuntu 26.04 + unit systemd** di `deploy/` (M6c, lihat `deploy/README.md`)
dan **metrics VM** (collector QMP//proc 10 dtk + grafik ECharts, M7).
Fase 2 dimulai dengan **LXC container** (ADR-0001: driver CLI `lxc` deb — create di storage pool, lifecycle sebagai task, console terminal; start terverifikasi terblokir kebijakan kernel host dev, lihat ADR) dan **qemu-guest-agent** (IP/hostname/OS guest via kanal virtio-serial langsung, tampil di detail VM; M10), ditambah **RBAC administrator/operator/viewer dengan privilege per-endpoint, grant ACL per-path per-user dan per-group, dan audit log** (M12), **MFA opt-in khusus administrator** (nonaktif secara default; hanya super admin yang bisa mengaktifkan untuk admin/user lain, M13), dan **API token per-user** untuk otomasi (M13 lanjasan), ditambah **jaringan tap deterministik + firewall dasar per-VM** (iptables per-tap, default-drop inbound; M14) dan **notifikasi webhook** untuk event task/backup (M15), ditambah **snapshot & clone untuk LXC container** (paritas VM saat stopped; M16).
Fase 3 (fondasi) dimulai dengan **nodes**: tabel `nodes` (+`enabled`, `storages.node_id` lewat migrasi `0020_cluster.sql`), CRUD node via API `GET/POST/PUT/DELETE /api/v1/nodes[/{hostname}]`, refresh node lewat probe agent, agent mendaftarkan diri sendiri (+heartbeat 30 dtk), task dan VM/container dapat menargetkan node lewat `node_id` (task yang `node_id` sesuai hanya di-claim oleh worker node itu), VM/container yang memakai storage node tidak boleh mengontradikannya, console VM/container dial agen node pemilik, dan metrics collector hanya memproses VM node lokal. UI Nodes baru di menu.

## Menjalankan di mesin dev

Butuh Go (lihat direktif `go` di `go.mod` — saat ini **1.27.5**, versi stabil terbaru;
`GOTOOLCHAIN=auto` bawaan akan mengunduhnya otomatis per proyek, tanpa perlu install
sistem) dan akses `/dev/kvm` untuk laporan KVM yang utuh (agent tetap berjalan
tanpanya, hanya melapor tidak tersedia).

> Kenapa harus patch terbaru, bukan cukup “1.27”? Rilis 1.27.5 (2026-12-08) membawa fix
> keamanan stdlib (`net/http` dkk.) yang tidak ada di 1.27.0–1.27.4 — `govulncheck ./...`
> pada 1.27.0 melaporkan 15 vuln stdlib yang terjangkau kode OGPVE; pada 1.27.5 bersih.

```bash
make build          # UI Vue -> bin/ogpve-api (ter-embed) + bin/ogpve-agent
make test           # go test + uji diri pelacak CVE + typecheck Vue
make run-agent &    # terminal 1: agent di 127.0.0.1:8081
OGPVE_ADMIN_PASSWORD='ganti-sandi-ini' make run-api   # terminal 2: API di 127.0.0.1:8080

curl -s localhost:8080/health
curl -s localhost:8080/                  # halaman Vue (login)
curl -s -X POST -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"ganti-sandi-ini"}' -c /tmp/cookies.txt \
  localhost:8080/api/v1/auth/login
curl -s -b /tmp/cookies.txt localhost:8080/api/v1/nodes/local/info | jq .
```

Login pertama: bila `OGPVE_ADMIN_PASSWORD` tidak di-set dan belum ada user, API membuat
admin dengan password acak yang **dicetak sekali di log startup** (ganti segera).
Endpoint `/api/v1/nodes/*` kini wajib sesi login; `/` menyajikan SPA Vue.

Konfigurasi lewat flag CLI atau env `OGPVE_API_LISTEN`, `OGPVE_DB_PATH`,
`OGPVE_AGENT_URL`, `OGPVE_AGENT_LISTEN`, `OGPVE_CVE_SCOPE`, `OGPVE_DISK_PATH`
(lihat `internal/config`).

> Runbook khusus host dev ini — state aktual, prosedur start/stop/restart aman terhadap VM
> yang berjalan, dan jebakan yang sudah terverifikasi:
> [`docs/run-manual-host-dev.md`](docs/run-manual-host-dev.md).

### Install di node (Ubuntu 26.04)

Untuk node **Ubuntu Server 26.04 LTS (x86_64) fresh** — tanpa Go/Node/repo di target:

```bash
curl -fsSL https://github.com/origrata/OGPVE/releases/latest/download/install.sh | sudo bash
```

Installer dari rilis terbaru mengunduh aset (binary, unit systemd, daftar paket CVE) dari
GitHub Releases, memverifikasi SHA-256 **sebelum perubahan sistem apa pun**, lalu memasang
paket host (QEMU/KVM, OVMF, LXC, …), user `ogpve`, dan menyalakan service `ogpve-api`
(port default 8006) + `ogpve-agent`. Password admin pertama dibuat acak dan dicetak sekali
di log — catat lalu ganti dari UI: `journalctl -u ogpve-api | grep -i password`. Pin versi,
Docker (`--with-docker`), uninstall, dan bridge fisik → [`deploy/README.md`](deploy/README.md).

## Struktur

```text
cmd/ogpve-api/     control plane (REST API, UI ter-embed menyusul)
cmd/ogpve-agent/   agent per-node (info node; operasi VM di M5)
internal/          config, api, agent (client), db (+migrations), nodeinfo
web/               Vue 3 (M2)
scripts/cve/       pelacak CVE Ubuntu 26.04 + daftar scope paket
docs/security/     kebijakan CVE, baseline, laporan
deploy/            systemd & installer (menyusul)
```
