# Panduan Menjalankan OGPVE Secara Manual di Host Ini

> Runbook host dev ini (`/home/origrata/OGPVE` — elementary OS 8 "noble", x86_64).
> State terverifikasi terakhir: 2026-12-20. Untuk alur generik di mesin dev apa pun lihat
> README §"Menjalankan di mesin dev"; untuk node produksi Ubuntu 26.04 lihat
> [`deploy/README.md`](../deploy/README.md).

## 1. Mengapa mode manual (bukan installer)

Installer satu-baris menarget **Ubuntu Server 26.04 LTS (resolute)** dan menolak distro
lain kecuali `--force-os` — host ini noble-based, jadi jalur yang benar di sini adalah
**mode dev/manual dari checkout repo**: build dari sumber, proses dijalankan langsung
(tanpa systemd unit, tanpa user `ogpve`, tanpa `/usr/local/bin`). Ini persis kondisi yang
sedang berjalan di host ini.

## 2. State aktual host (per 2026-12-20)

| Komponen | Nilai |
|---|---|
| Repo / branch | `/home/origrata/OGPVE`, `main` @ `afbb7f2` |
| API | `127.0.0.1:8080` — `./bin/ogpve-api` (dev, versi `dev`) |
| Agent | `127.0.0.1:8081` — `./bin/ogpve-agent` |
| Database | `data/ogpve.db` (SQLite, dipakai bersama API+agent; user `admin` sudah ada) |
| Storage `local` | `/home/origrata/storageogpve` (disk VM `images/<vmid>/`, vars EFI `efi/<vmid>_VARS.fd`, ISO/cloud-image) |
| Run-dir QEMU | `/tmp/ogpve-qemu` (`<vmid>.pid`, `<vmid>.qmp`, `<vmid>.qga.sock`) — fana, hilang saat reboot host |
| VM | `100 "ubuntu"` (q35, 2 core, 2048 MB, UEFI/OVMF, disk qcow2 `cache=none`, NAT user-net, VNC `127.0.0.1:100`) — **berjalan** |
| Log proses | `/tmp/opencode/api.log`, `/tmp/opencode/agent.log` (append; proses diluncurkan `setsid nohup … &`) |
| UI | ter-embed di `bin/ogpve-api` dari `internal/webui/dist` → `http://127.0.0.1:8080/` |

## 3. Prasyarat (semua TERSEDIA di host ini)

Verifikasi sekali jalan:

```bash
go version                                   # butuh 1.27.5 (go.mod; GOTOOLCHAIN=auto mengunduh bila perlu)
node --version && npm --version              # untuk make build-ui (host: v24.15.0 / 11.12.1)
qemu-system-x86_64 --version | head -1       # host: 8.2.2 — lebih tua dari QEMU resolute (10.2.x), tetap jalan untuk KVM
ls /usr/share/OVMF/OVMF_CODE_4M.fd /usr/share/OVMF/OVMF_VARS_4M.fd
test -r /dev/kvm && test -w /dev/kvm && echo "KVM OK"
command -v lxc-create lxc-start swtpm socat  # fitur kontainer LXC + console
```

Catatan KVM di host ini: user **tidak ada di grup `kvm`**, akses diberikan lewat ACL
(`getfacl /dev/kvm` → `user:origrata:rw-`). Bila ungu suatu saat ditolak:
`sudo setfacl -m u:$USER:rw /dev/kvm` (di node 26.04 installer yang mengurus ini via
`usermod -aG kvm`).

OVMF: flag agent `-ovmf-code`/`-ovmf-vars` dibiarkan kosong → manager memakai kandidat
distro (`internal/hypervisor/manager.go`): `/usr/share/OVMF/OVMF_CODE_4M.fd` dst. — cocok
dengan host ini. VARS per-VM disalin ke storage (`/home/origrata/storageogpve/efi/`).

## 4. Build

```bash
make build     # = build-ui (Vue → ter-embed ke bin/ogpve-api) + build-go
make test      # go test + selftest pelacak CVE + typecheck Vue
make lint      # gofmt + go vet
```

- `build-ui` menjalankan `npm ci` + `vue-tsc` + `vite build` di `web/` — hanya perlu diulang
  bila sumber `web/` berubah; binary API meng-embed hasil build (`internal/webui/dist`).
- Tanpa perubahan UI: `make build-go` saja (lebih cepat).
- Versi binary dev = `dev` (tanpa ldflags). Binary berversi (`v0.1.x`) hanya dari GitHub
  Releases dan untuk node 26.04 — bukan untuk host ini.

## 5. Menjalankan

### 5a. Mode foreground (dua terminal — cara interaktif)

```bash
# terminal 1
make run-agent
# = ./bin/ogpve-agent -listen 127.0.0.1:8081 -db data/ogpve.db \
#       -run-dir /tmp/ogpve-qemu -scope-file scripts/cve/ogpve-packages.txt

# terminal 2
make run-api
# = ./bin/ogpve-api -listen 127.0.0.1:8080 -db data/ogpve.db \
#       -agent-url http://127.0.0.1:8081
```

Ctrl-C = berhenti gracefull (SIGINT → shutdown HTTP 5 dtk, worker/collector stop).

**Login admin:** host ini sudah punya user `admin` di `data/ogpve.db` → langsung login dengan
password yang ada. seeding admin hanya terjadi bila DB kosong: tanpa `OGPVE_ADMIN_PASSWORD`
API membuat password acak dan **mencetaknya sekali di log startup** (baris
`admin awal dibuat dengan password acak — catat lalu ganti segera`); atau set eksplisit
`OGPVE_ADMIN_PASSWORD='...' make run-api` (hanya untuk dev — nilai env terlihat di
`ps`/argv; kebijakan secret lengkap di `deploy/README.md`).

### 5b. Mode background/detached (kondisi host saat ini)

```bash
setsid nohup ./bin/ogpve-agent -listen 127.0.0.1:8081 -db data/ogpve.db \
  -run-dir /tmp/ogpve-qemu -scope-file scripts/cve/ogpve-packages.txt \
  >> /tmp/opencode/agent.log 2>&1 &

setsid nohup ./bin/ogpve-api -listen 127.0.0.1:8080 -db data/ogpve.db \
  -agent-url http://127.0.0.1:8081 >> /tmp/opencode/api.log 2>&1 &
```

`setsid` = lepas dari sesi terminal (tetap hidup setelah SSH/sesi ditutup). Cek:

```bash
pgrep -af "bin/ogpve-(api|agent)"
curl -s localhost:8080/health   # {"component":"ogpve-api","status":"ok",...}
curl -s localhost:8081/health   # {"component":"ogpve-agent","status":"ok"}
```

Log JSON terstruktur (slog) → `tail -f /tmp/opencode/api.log` / `agent.log`. Baris startup
agent memuat `"version"` — bukti binary yang berjalan.

> **Jalan pintas (direkomendasikan):** `scripts/run-dev.sh` mengotomatiskan §5b dan §6 —
> `start [--build]` / `stop` / `restart [--build]` / `status` / `logs`, dengan tunggu-health,
> cek port, dan deteksi proses yang sudah jalan. Semantik identik dengan bagian ini.

## 6. Stop / restart dengan aman

```bash
pkill -TERM -f "bin/ogpve-api"
pkill -TERM -f "bin/ogpve-agent"
# tunggu_exit:
while pgrep -f "bin/ogpve-" >/dev/null; do sleep 1; done
```

Atau via skrip (semantik sama + laporan VM): `scripts/run-dev.sh stop` / `restart [--build]`.

**Semantik VM saat restart (terverifikasi 2026-12-19):**
- Agent **tidak membunuh VM** saat berhenti — proses QEMU tetap hidup dan di-reparent
  ke `systemd --user`. Uptime VM tersambung.
- Setelah agent baru start, **metrics collector (interval 10 dtk) me-reattach** ke VM via
  pidfile + socket QMP di run-dir → status DB tetap `running`, metrik mengalir lagi
  (bukti: baris `vm_metrics` baru tiap 10 dtk pasca-restart).
- Task: antrian task ada di DB bersama; setelah restart periksa halaman Tasks di UI —
  task yang tersangkut `running` dari proses lama tidak terverifikasi pulih otomatis.

**Reboot host:** VM **tidak** auto-start (tidak ada unit systemd di host ini) dan
`/tmp/ogpve-qemu` dikosongkan → setelah login, jalankan ulang API+agent (§5b), lalu start VM
dari UI (VM 100 → Start). Collector menandai VM `stopped` bila pidfile hilang.

## 7. Pemeliharaan rutin

```bash
git pull                       # update kode
make build && make test        # rebuild + uji
# restart proses (§6 stop → §5b start)
make cve-check                 # tracker CVE resolute vs baseline (jaringan ke Canonical)
```

- Tracker harian juga berjalan di GitHub Actions (`security-cve`, cron 06:00 UTC) — gagal =
  ada delta baseline yang wajib di-review; prosedur refresh: `docs/security/cve-tracking.md` §5.
- Jangan menjalankan **dua agent** pada `data/ogpve.db` yang sama (satu DB = satu antrian
  task; desain single-node).

## 8. Peringatan

- ⚠️ `make clean` menghapus `bin/` **dan `data/`** — `data/` berisi database (user, VM,
  task, storage record). Di host ini perintah itu destruktif; jangan dijalankan tanpa
  sengaja backup.
- ⚠️ Perubahan grup (`usermod -aG docker`) hanya berlaku di **login baru** — terminal
  lama mempertahankan set grup lama. Me-restart OGPVE dari terminal lama setelah masuk
  grup docker membuat agent tanpa akses `/var/run/docker.sock` (`docker_available:
  false`). Solusi: **sesi login baru** (SSH/terminal baru; verifikasi `id -nG | grep
  docker`), lalu `./scripts/run-dev.sh restart` dari sana. `run-dev.sh start`
  memperingatkan situasi ini otomatis. **JANGAN pakai `sg docker -c ... restart`**:
  egid=130 mematikan setup idmap child LXC unprivileged — `lxc-create` gagal dengan
  "Error setting up {g,u}id mappings" (terbukti 2026-12-20). `sg` hanya relevan untuk
  docker dan mengorbankan LXC.
- Port API/agent dev hanya listen di `127.0.0.1` — tidak terekspos ke LAN. Bila suatu hari
  perlu `-listen 0.0.0.0:...`, pikirkan auth/TLS dulu (di node produksi terobusan itu
  urusan installer/nginx, bukan mode dev).
- `/tmp/opencode/*.log` dan run-dir fana — log hilang saat reboot; pindahkan bila penting.
- QEMU host 8.2.2 < QEMU resolute 10.2.x: fitur/permintaan VM yang mengandaikan QEMU baru
  bisa berperilaku beda dari node produksi 26.04.

## 9. Rujukan cepat

| Kebutuhan | Perintah |
|---|---|
| Lifecycle dev | `scripts/run-dev.sh status\|start [--build]\|stop\|restart\|logs` |
| Health API/agent | `curl -s localhost:8080/health` · `curl -s localhost:8081/health` |
| Info node | `curl -s localhost:8081/v1/node/info` |
| UI | `http://127.0.0.1:8080/` (login `admin`) |
| Login API (sesi) | lihat README §dev (`POST /api/v1/auth/login` + cookie) |
| Log | `tail -f /tmp/opencode/{api,agent}.log` |
| Status VM di DB | `python3 -c "import sqlite3;print(sqlite3.connect('data/ogpve.db').execute('select vmid,status from vms').fetchall())"` |
| CVE tracker | `make cve-check` · kebijakan: `docs/security/cve-tracking.md` |
