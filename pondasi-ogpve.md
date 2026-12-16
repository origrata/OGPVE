# Pondasi OGPVE — Rancangan Awal Platform Virtualisasi

> **OGPVE** = platform hypervisor / PVE (*Proxmox-like Virtual Environment*) dibangun sendiri
> dengan backend **Go** dan frontend **Vue.js**.
>
> Dokumen ini adalah pondasi desain sebelum menulis kode. Tujuannya: keputusan arsitektur
> utama sudah jelas, scope MVP terukur, dan pengembangan bisa bertahap tanpa rombak besar.

| Atribut | Isi |
|---|---|
| Status | Draft pondasi v0.5 |
| Stack | Go (backend) + Vue 3 + TypeScript (frontend) |
| Target OS host | **Ubuntu 26.04 LTS** (Server, x86_64 dulu; ARM64 menyusul) |
| Model | Modular monolith untuk API + agent per-node |
| Lisensi/target awal | Single-node dulu, cluster kemudian |

---

## 1. Visi & Prinsip Desain

### 1.1 Visi

Membangun seperti Proxmox VE:

- Membuat & mengelola **VM (KVM/QEMU)** dan **container (LXC)** dari satu panel web.
- Mengelola **storage** (lokal, NFS, iSCSI, Ceph RBD belakangan), **networking** (bridge/VLAN),
  **cluster**, **HA**, **backup/restore**, **snapshot**, **migrasi live**, **firewall**, dan
  **RBAC/ACL** — semua lewat API yang sama dengan UI.
- UI adalah *klien* API. Tidak ada logika bisnis yang hanya ada di frontend/web-server.
  Semua yang bisa dilakukan UI harus bisa dilakukan API (prinsip Proxmox).

### 1.2 Prinsip

1. **API-first**: UI Vue hanya memanggil REST/WebSocket API. CLI dan UI berbagi API yang sama.
2. **Satu binary backend per peran**: tidak perlu banyak service/microservice di awal.
   Mudah di-deploy di 1 server, mudah dikembangkan jadi cluster.
3. **Host OS tetap diperhatikan**: OGPVE adalah *control plane* di atas host **Ubuntu 26.04 LTS**
   yang sudah terpasang (tidak harus membuat distro/ISO khusus di fase awal). Distro host
   resmi pertama ini **sudah diputuskan** — installer wajib memeriksa `/etc/os-release`
   (`ID=ubuntu`, `VERSION_ID=26.04`) dan menyiapkan dependensi khas Ubuntu (`apt`, netplan,
   AppArmor). Dukungan distro lain belum dijanjikan.
4. **Task adalah warga kelas satu**: hampir semua operasi mutasi (start VM, clone, backup,
   migrasi) adalah *job* asinkron yang bisa dipantau progresnya (`running/stopped`, `%`, log).
   Ini pola inti Proxmox (`UPID` task) dan wajib sejak awal — jangan tempel belakangan.
5. **Abstraksi hypervisor & storage**: kode bisnis tidak langsung memanggil `qemu-system-*` /
   `qm` / perintah shell mentah. Semua lewat interface, supaya bisa diganti/di-test/di-mock.
6. **Idempotent & aman**: operasi harus bisa diulang, divalidasi di server, dan tercatat
   (audit log). Validasi di frontend hanya untuk UX, bukan keamanan.
7. **Tanpa dependensi berat di MVP**: tidak wajib Redis/Kafka/Kubernetes untuk single-node.
   SQLite + worker di dalam proses cukup. Naik kelas nanti bila perlu.

---

## 2. Scope

### 2.1 MVP (Fase 1 — single node, VM saja)

Harus bisa: instalasi di 1 server Linux → login → lihat info node → upload ISO → buat VM →
start/stop/reboot/shutdown VM → console browser → atur CPU/RAM/disk/network dasar →
monitoring CPU/RAM/disk → snapshot sederhana → backup & restore VM.

### 2.2 Fase berikutnya (di luar MVP, tapi dirancang sejak awal)

LXC container, template VM, clone, migrasi live antar node, cluster multi-node, HA,
replikasi storage, Ceph, SDN/VLAN kompleks, firewall per-VM/per-node, marketplace template.

### 2.3 Bukan target awal

- Bukan pengganti Kubernetes / Docker orchestrator.
- Bukan distro Linux custom (ISO installer ala Proxmox menyusul setelah platform stabil).
- Tidak mendukung hypervisor non-KVM (Xen/Hyper-V) di awal.

---

## 3. Arsitektur Sistem

```
┌─────────────────────────────────────────────────────────────────┐
│ Browser (Vue 3 SPA)                                             │
│  Tree nodes/VMs │ Detail VM │ Console │ Charts │ Task log       │
└───────────────┬───────────────────────────────┬─────────────────┘
                │ HTTPS REST                    │ WSS (console+events)
┌───────────────▼───────────────────────────────▼─────────────────┐
│ ogpve-api  (Go) — control plane, 1 instance per cluster         │
│  HTTP API │ Auth/RBAC │ Task scheduler │ Event bus │ Frontend   │
└───┬───────────────┬───────────────────┬─────────────────────────┘
    │ DB            │ agent RPC         │ (nanti) API peer node
┌───▼───────────────▼───┐   ┌───────────▼────────────────────────┐
│ PostgreSQL/SQLite     │   │ ogpve-agent (Go) — per node        │
│ users, vms, tasks,    │   │  QEMU driver │ LXC driver          │
│ disks, acl, audit     │   │  Storage driver │ Network driver  │
└───────────────────────┘   │  Metrics collector │ QMP monitor   │
                            └──────┬──────────────────┬──────────┘
                                   │                  │
                          ┌────────▼──────┐  ┌────────▼────────┐
                          │ KVM/QEMU      │  │ Storage & Net   │
                          │ qemu-system   │  │ local/NFS/iSCSI │
                          │ LXC (fase 2)  │  │ bridge/VLAN     │
                          └───────────────┘  └─────────────────┘
```

### 3.1 Komponen

| Komponen | Bahasa | Tugas |
|---|---|---|
| `ogpve-api` | Go | REST+WS API, auth, RBAC, task queue, scheduling, menyajikan aset Vue (embed) |
| `ogpve-agent` | Go | Berjalan di tiap node, eksekusi operasi hypervisor/storage/network atas perintah API |
| Frontend Vue | Vue 3 + TS | SPA yang di-*embed* ke binary `ogpve-api` (`go:embed`) — satu file deploy |
| Task worker | Go (di dalam agent/api) | Eksekusi job asinkron, menulis progres & log ke DB, broadcast via WS |
| Metrics collector | Go (di agent) | Polling QMP/ `/proc`, struktur data resource VM & node |

**Keputusan awal single-node:** `ogpve-api` dan `ogpve-agent` boleh berjalan dalam satu host
(bahkan mode *all-in-one* untuk dev). Pada cluster, tiap node menjalankan agent, dan API
berbicara ke agent node tujuan (langsung via HTTPS mTLS/shared-token, bukan SSH shell).

> Alternatif yang ditunda: libvirt sebagai lapisan hypervisor. Fase awal pakai QEMU langsung
> (seperti Proxmox) karena kontrol penuh (monitor QMP, migrasi, snapshot). Interface dibuat
> sempit supaya opsi libvirt tetap terbuka. Lihat §8 & §22.

---

## 4. Pilihan Stack

### 4.1 Backend (Go)

| Kebutuhan | Pilihan awal | Catatan |
|---|---|---|
| HTTP framework | `net/http` stdlib + `chi` (ringan) *atau* Fiber/Gin | Utamakan stdlib agar awet; hindari framework opinionated berat |
| Routing & middleware | chi router: auth, RBAC check, logging, recover, CORS | |
| WebSocket | `coder/websocket` / `gorilla/websocket` | Untuk console, event task, metrics stream |
| DB | **SQLite (MVP dev/single-node)** → **PostgreSQL (cluster)** | Akses lewat repository; migrasi `golang-migrate` / `goose`. Driver: `modernc.org/sqlite` atau PostgreSQL `pgx` |
| ORM/query | `sqlc` atau `sqlx` (SQL eksplisit) | Hindari ORM "magic" berat; skema eksplisit lebih gampang dirawat |
| Konfigurasi | ENV + file YAML/TOML (`viper` opsional) | Secret selalu dari ENV/file terpisah |
| Logging | `slog` stdlib (JSON) | Terstruktur sejak awal |
| Validasi | `go-playground/validator` | Validasi payload di boundary API |
| Image/console | noVNC (frontend), `xterm.js` untuk console container/serial | |
| Packaging | Single binary + `systemd` unit + script installer | `go:embed` frontend hasil build Vite |

### 4.2 Frontend (Vue)

| Kebutuhan | Pilihan awal |
|---|---|
| Framework | Vue 3 + Vite + TypeScript |
| Router | Vue Router (view: dashboard, node, VM list/detail, storage, network, tasks, users/roles, backup, settings) |
| State | Pinia (auth, session, node/VM store, task store, WS store) |
| UI library | **Naive UI** atau **Element Plus** — pilih satu, jangan campur. Rekomendasi awal: Naive UI (ringan, TS baik, tema gelap) |
| Charts/monitoring | ECharts |
| HTTP client | `fetch` wrapper / `axios` (satu instance, interceptor token + error) |
| Console grafis | noVNC; terminal teks: xterm.js |
| i18n | `vue-i18n` (mulai dari `id` + `en`) |

### 4.3 Host — Ubuntu 26.04 LTS (dependensi sistem)

Target resmi pertama: **Ubuntu Server 26.04 LTS** (amd64/x86_64, kernel GA/HWE bawaan 26.04).
Semua nama paket memakai paket `apt` Ubuntu; jangan mengandalkan paket snap untuk dependensi host.

```bash
sudo apt update
sudo apt install -y \
  qemu-kvm qemu-utils qemu-bridge-helper ovmf seabios genisoimage cloud-image-utils cpu-checker lxc lxc-templates \
  bridge-utils iproute2 iptables nftables socat \
  lvm2 thin-provisioning-tools nfs-common open-iscsi
# fase berikutnya (sesuai storage/container yang diaktifkan):
#   zfsutils-linux (ZFS), lxc lxc-templates (LXC)
```

| Hal khas Ubuntu | Penanganan di OGPVE |
|---|---|
| Versi OS | Installer & agent memeriksa `/etc/os-release` = Ubuntu 26.04; versi lain hanya *warning* (belum didukung resmi) |
| Virtualisasi | `kvm-ok` (dari `cpu-checker`), modul `kvm_intel`/`kvm_amd`, akses `/dev/kvm` untuk user `ogpve` (grup `kvm`) |
| Network host | Dikelola **netplan** (`/etc/netplan/*.yaml`) + `systemd-networkd`/NetworkManager bawaan — OGPVE menambahkan bridge/VLAN secara aman & tidak menimpa file netplan interface manajemen tanpa rollback (§11) |
| AppArmor | Profil QEMU Ubuntu (`/etc/apparmor.d/`) dapat memblokir path disk di luar profil; installer/agent harus memverifikasi & menyediakan profil/path storage yang diizinkan |
| Firewall host | `nftables`/`ufw` — port UI OGPVE & agent hanya dibuka bila eksplisit disetujui operator |
| Library container | LXC di Ubuntu memakai LXD/snap di banyak instalasi; driver LXC fase 2 harus memutuskan integrasi `lxc` paket deb vs LXD — jangan asumsikan keduanya sama |

Cek prasyarat saat instalasi/agent start: `/dev/kvm` ada & bisa diakses, modul kernel, RAM/CPU,
izin grup `kvm`, serta tidak ada service lain yang sudah memakai port UI OGPVE.

---

## 5. Struktur Repository (Monorepo)

```
OGPVE/
├── pondasi-ogpve.md
├── README.md
├── Makefile            # build-ui, build-go, test, run, lint
├── go.mod
├── cmd/
│   ├── ogpve-api/main.go        # control plane
│   └── ogpve-agent/main.go      # per-node agent
├── internal/
│   ├── api/                     # handler HTTP, router, middleware
│   ├── auth/                    # password hashing, session/token, ACL
│   ├── node/                    # info node, join/leave (fase cluster)
│   ├── vm/                      # domain VM, lifecycle, config
│   ├── hypervisor/              # interface + qemu driver + qmp monitor
│   ├── container/               # LXC driver (fase 2), interface serupa VM
│   ├── storage/                 # interface + driver: local, lvm, nfs, iscsi, rbd
│   ├── network/                 # bridge, vlan, nic
│   ├── task/                    # antrian job, worker, progress, log
│   ├── backup/                  # backup/restore/snapshot orchestration
│   ├── metrics/                 # collector & query time-series ringan
│   ├── db/                      # koneksi, migrasi, repository (sqlc)
│   ├── events/                  # pub/sub internal -> WebSocket fan-out
│   └── config/                  # loader config + validasi
├── pkg/                         # boleh dipakai eksternal (hati-hati mengisi)
│   └── ogpveclient/             # client Go untuk CLI/automasi (menyusul)
├── web/                         # Vue 3 + Vite + TS
│   ├── src/
│   │   ├── api/  composables/  router/  stores/
│   │   ├── views/   components/  layouts/
│   │   └── assets/
│   └── package.json / vite.config.ts
├── migrations/                  # SQL migrasi DB
├── deploy/
│   ├── systemd/ogpve-api.service, ogpve-agent.service
│   ├── install.sh               # cek host, pasang dependensi, buat user, dst.
│   └── examples/                # config contoh
├── docs/                        # adr/, api.md, pengembangan lokal
└── scripts/                     # dev helpers, seeding
```

Aturan: `internal/` untuk semua logika; handler tipis (parse → panggil service → respons).
Logika bisnis tidak boleh tinggal di handler HTTP, driver shell, atau Pinia store.

---

## 6. Domain & Modul Backend

| Modul | Tanggung jawab inti | Fase |
|---|---|---|
| **Auth & ACL** | User, grup, role, privilege per path, API token, sesi, MFA (nanti) | 1 |
| **Node** | Info host (CPU/RAM/disk/uptime), status agent, maintenance mode | 1 |
| **VM** | CRUD config, lifecycle (start/stop/reset/shutdown/suspend), clone, template | 1–2 |
| **Hypervisor** | Abstraksi QEMU: argumen proses, QMP, monitor, migrasi, snapshot disk | 1 |
| **Storage** | Pool & volume, kapasitas, attach/detach, tipe: dir, lvm-thin, zfs, nfs, iscsi, rbd | 1 (dir+lvm) → 3 |
| **Network** | Bridge, VLAN tag per NIC, firewall rules (nanti) | 1 dasar → 3 |
| **Container** | LXC lifecycle, mirip VM (template rootfs, IP, resource) | 2 |
| **Task** | Job asinkron, antrean per node, lock resource, progres, retry/cancel | 1 |
| **Backup** | Jadwal, retensi, restore, snapshot (disk & VM state) | 1–2 |
| **Metrics** | CPU/RAM/disk/net per VM & node, retensi ringkas (RRD-like) | 1 |
| **Cluster** | Komunikasi antar-node, quorum, penjadwalan VM, migrasi live | 3 |
| **HA** | Aturan failover VM saat node down | 4 |
| **Audit/Events** | Log aksi penting + event real-time ke UI | 1 |

---

## 7. Model Data (draft awal)

```text
users        id, username (unik), email, password_hash, enabled, mfa_secret?, created_at
roles        id, name (Administrator, Operator, Viewer, ...), privileges (jsonb/bitmask)
user_roles / group_roles / acl_entries   subject_type, subject_id, path, role_id
api_tokens   id, user_id, name, token_hash, expires_at, last_used_at
nodes        id, hostname, fqdn, agent_url, status, version, joined_at
storages     id, node_id?, name, type(dir/lvm/zfs/nfs/iscsi/rbd), path, capacity, enabled
vms          id, node_id, name, vmid (unik per cluster), status, cores, memory_mb,
             bios/uefi, machine_type, boot_order, cloudinit_id?, template bool,
             ha_enabled, created_at, updated_at
vm_disks     id, vm_id, storage_id, type(virtio/scsi/ide), size_gb, format(raw/qcow2),
             file/path, cache, iothread?, position(bus-slot)
vm_nics      id, vm_id, model(virtio-net/e1000), bridge_id, vlan_tag?, mac, firewall bool
vm_cloudinit id, vm_id, ssh_keys, user, ipconfig(json), nameserver
containers   ... (struktural mirip vms, fase 2: distro, rootfs, unprivileged)
snapshots    id, owner_type(vm/container), owner_id, name, description, created_at, state_ref?
backups      id, owner_type, owner_id, storage_id, file/ref, size, mode, schedule_id?, created_at
backup_schedules id, owner_type/id atau label selector, cron, storage_id, retention, enabled
tasks        id/upid, type(vm.start, vm.clone, backup.create, ...), user_id, node_id,
             status(queued/running/success/error/cancelled), progress_pct, error_msg,
             params(jsonb), created_at, started_at, finished_at
task_logs    id, task_id, ts, level, message
metrics_rrd  entity_type, entity_id, ts, cpu_pct, mem_used, disk_read, disk_write, net_in, net_out
audit_log    id, user_id, action, target_type/id, result, ip, ts, detail(jsonb)
settings     key, value   (nama instansi, session timeout, versi, dll.)
```

Prinsip skema: `vmid`/ID numerik unik stabil (jangan pakai nama sebagai kunci), status VM
bukan sumber kebenaran tunggal — status aktual diverifikasi dari QEMU monitor oleh agent,
DB menyimpan *desired state* + status terakhir yang teramati.

---

## 8. Abstraksi Hypervisor

Interface sempit, implementasi QEMU sekarang, libvirt/container driver nanti:

```go
type Hypervisor interface {
    Create(ctx context.Context, cfg VMConfig) error
    Start(ctx context.Context, id VMID) error
    Stop(ctx context.Context, id VMID, mode StopMode) error // shutdown | stop | reset | suspend | resume
    Status(ctx context.Context, id VMID) (VMStatus, error)
    SnapshotCreate(ctx context.Context, id VMID, name string) error
    SnapshotRollback(ctx context.Context, id VMID, name string) error
    Migrate(ctx context.Context, id VMID, targetNode string) error // fase 3
    ConsoleURL(ctx context.Context, id VMID) (string, error)
    Metrics(ctx context.Context, id VMID) (Metrics, error)
}

type StorageDriver interface {
    CreateVolume(ctx context.Context, pool Storage, sizeGB int, format string) (Ref, error)
    DeleteVolume(ctx context.Context, ref Ref) error
    Attach(vm VMID, ref Ref, bus DeviceBus) (DeviceArg, error)
    CloneVolume(ctx context.Context, src, dst Ref) error
    SnapshotVolume(ctx context.Context, ref Ref, snap string) error
}

type TaskRunner interface {
    Submit(ctx context.Context, t Task) (TaskID, error)
    Cancel(ctx context.Context, id TaskID) error
    Stream(ctx context.Context, id TaskID, fn func(TaskLog) error) error
}
```

Detail QEMU yang wajib ditangani agent:

- Membangun argumen `qemu-system-x86_64` dari config VM (mirror Proxmox: config file
  `nodes/<node>/qemu-server/<vmid>.conf` — di OGPVE disimpan di DB, diekspor bila perlu).
- QMP socket per VM (`/run/ogpve/qemu/<vmid>.qmp`) untuk status, disk-IO, migrasi, snapshot.
- proses dijalankan sebagai user khusus (`ogpve`/`www-data`-like), dibatasi `systemd` unit
  per VM atau cgroup bila perlu.
- Cloud-init: generate ISO `NoCloud` per VM dari konfigurasi user/network/ssh key.
- UEFI: OVMF firmware + variabel NVRAM per VM; BIOS: SeaBIOS.
- Console: VNC (port/UIN secara internal) → diproksi WSS ke noVNC di browser.

Rencana serupa untuk LXC fase 2: interface container terpisah, driver memanggil
`lxc-create/-start/-freeze` — jangan paksa menyatu dengan interface VM.

---

## 9. Sistem Task (fondasi terpenting)

Semua operasi panjang/berisiko berjalan sebagai task:

```text
API terima request mutasi → validasi + cek ACL → buat baris tasks (queued)
  → kembalikan UPID/task-id segera (202) → worker agent ambil task
  → kunci resource terkait (vm:101, storage:backup) cegah konflik
  → eksekusi step-by-step, update progress_pct + tulis task_logs
  → publish event via WebSocket → UI menampilkan task viewer & progress
  → final: success/error (+ pesan jelas), lepas lock, tulis audit_log
```

Aturan task sejak fase 1:

- Tipe task terdaftar di katalog (`vm.create`, `vm.start`, `disk.clone`, `backup.restore`, …).
- Satu VM tidak boleh punya 2 task mutasi berjalan bersamaan (lock per resource).
- Task bisa **di-cancel** secara kooperatif; kegagalan menyisakan pesan + langkah terakhir.
- `params` disimpan JSON untuk audit/replay; password/secret tidak pernah masuk log.
- UI: panel task global (seperti Proxmox) + log per task yang bisa diunduh/disalin.

Transportasi task untuk MVP: tabel DB + polling worker per node (interval pendek).
Migrasi ke antrean eksternal (NATS/Redis) hanya bila cluster menuntut.

---

## 10. Storage

| Tipe | Fase | Catatan |
|---|---|---|
| `dir` (lokal, ISO/images/backups) | 1 | Format disk `raw`/`qcow2`; wajib ada untuk ISO & backup |
| `lvm` / `lvmthin` | 1 | Performa; butuh Volume Group khusus OGPVE |
| `zfs` | 2 | Snapshot/clone efisien |
| `nfs` | 2 | Berbagi antar node |
| `iscsi` | 3 | Target eksternal, multipath menyusul |
| `rbd` (Ceph) | 4 | Hanya bila cluster dirancang serius; livemigration+HA |

Model: *Storage Pool* (definisi + kapasitas) → *Volume* (ISO/disk VM/backup/template).
VM referencing volume by ref, bukan path mentah. Operasi format (`qcow2` vs `raw`), thin,
enkripsi disk: fase lanjutan.

---

## 11. Networking

- Fase 1: Linux bridge host (`vmbr0` dsb.), NIC VM virtio-net, VLAN tag opsional per NIC,
  MAC digenerate unik, IP statis via cloud-init/DHCP eksternal. Bridge/VLAN host di Ubuntu
  ditulis sebagai konfigurasi **netplan** (`netplan apply`) — bukan mengarang file
  `/etc/network/interfaces` ala Debian lama.
- Fase 3: trunk/bonding, SDN sederhana (VLAN zone), firewall node/VM (iptables/nftables),
  security groups menyusul.
- Jangan sentuh interface fisik manajemen node tanpa konfirmasi/rollback timer (risiko terputus).

---

## 12. Clustering & HA (dirancang awal, dibangun fase 3–4)

- Node bergabung dengan token + verifikasi agent (mTLS sertifikat internal adalah target ideal).
- API dapat berjalan di semua node (leader-less untuk baca; operasi mutasi di-route ke
  agent pemilik VM). DB bersama (PostgreSQL) sejak cluster — SQLite hanya mode single-node.
- VM punya node asal & node berjalan (saat migrasi). Placement manual dulu; scheduler HA
  (prioritas, restart saat node mati) fase 4.
- Live migration: QEMU micro-migration via QMP (shared/none storage dibedakan).
- Hindari split-brain: quorum/fencing adalah syarat HA — jangan aktifkan auto-failover
  tanpa quorum.

---

## 13. Keamanan, Autentikasi & Otorisasi

Meniru pola Proxmox yang terbukti:

- **Autentikasi**: username+password (hash Argon2id), sesi/token expiry, rate-limit login,
  API token per-user (`ogpve_…`, hash SHA-256 di DB, tampil sekali, bisa kedaluwarsa/dicabut,
  header `Authorization: Bearer` tunduk RBAC yang sama), audit login & semua mutasi terproteksi
  (termasuk penolakan 403).
- **MFA opt-in (M13, keputusan produk)**: **tidak aktif secara default untuk user mana pun**.
  Hanya administrator (`User.Modify`) yang boleh mengaktifkan/nonaktifkan MFA — untuk
  dirinya sendiri maupun user lain; user biasa tidak bisa enroll/disable sendiri.
  Aktivasi wajib dibuktikan kode TOTP (secret pending terenkripsi AES-256-GCM dengan
  `OGPVE_ENCRYPTION_KEY`; recovery code sekali pakai diterbitkan saat aktivasi).
  Login user ber-MFA menjadi dua langkah (sandi → tantangan TOTP/recovery yang berlaku 5 menit).
  Tanpa kunci di server, enrollment ditolak 503 dan login user non-MFA tetap normal.
- **RBAC/ACL berbasis path** (contoh):
  ```text
  /                        (global)
  /nodes/{node}            /vms/{vmid}   /storage/{id}
  /users  /roles  /backup-schedules  /firewall
  ```
  Subject: user langsung, group, atau token. Role: `Administrator` (semua), `Operator`
  (operasi VM), `Viewer` (baca), dst. Privilege granular: `VM.Allocate`, `VM.PowerMgmt`,
  `VM.Snapshot`, `Datastore.AllocateSpace`, `Sys.Audit`, dsb.
  **Status implementasi**: RBAC role-global per-endpoint + manajemen user + audit log (M12),
  ditambah grant ACL per-path untuk subject user **dan group** (M12 lanjutan: path seperti
  `/vms/100` atau `/` dengan role tertentu; keanggotaan group bisa diubah admin sewaktu-waktu
  dan langsung berlaku). Pemeriksaan selalu lewat satu titik
  `authz.EffectiveHas(roleGlobal, grants, privilege, objectPath)`.
- **Transport**: HTTPS wajib untuk non-localhost; agent↔API token/mTLS. CORS ketat di production.
- **Audit log** untuk login, perubahan ACL, operasi VM/storage, backup/restore.
- **Host hardening**: agent tidak menjalankan perintah shell bebas dari input user;
  semua argumen divalidasi & di-escape; jalankan proses QEMU dengan user terbatas.
- **Pelacakan CVE Ubuntu 26.04 (resolute) — wajib, terotomasi, tanpa lolos diam-diam**:
  kebijakan, baseline 2026-12-16, dan gerbang CI ada di
  [`docs/security/cve-tracking.md`](docs/security/cve-tracking.md); mesinnya
  `scripts/cve/track_ubuntu_cve.py` (feed OVAL resmi Canonical + cross-check API USN,
  diff vs baseline, cek manifest node). Setiap CVE dalam scope harus berstatus
  *fixed+terpasang*, *unfixed+mitigasi tertulis*, atau *not-affected terbukti* — bukan “belum dicek”.

---

## 14. Desain API

Basis: `/api/v1` (JSON). Operasi panjang membalas `202 {task_id}`.

```http
POST   /api/v1/auth/login            POST /api/v1/auth/logout
GET    /api/v1/nodes                 GET  /api/v1/nodes/{id}
GET    /api/v1/nodes/{id}/status     GET  /api/v1/nodes/{id}/tasks
GET    /api/v1/vms                   POST /api/v1/vms
GET    /api/v1/vms/{vmid}            PUT  /api/v1/vms/{vmid}          (config)
POST   /api/v1/vms/{vmid}/actions/start|stop|shutdown|reset|suspend|resume
POST   /api/v1/vms/{vmid}/clone      POST /api/v1/vms/{vmid}/snapshots
POST   /api/v1/vms/{vmid}/snapshots/{name}/rollback
POST   /api/v1/vms/{vmid}/backup     POST /api/v1/vms/{vmid}/restore
GET    /api/v1/vms/{vmid}/disks      POST /api/v1/vms/{vmid}/disks
GET    /api/v1/vms/{vmid}/metrics    GET  /api/v1/vms/{vmid}/console  (ticket WSS)
GET    /api/v1/storages              POST /api/v1/storages
POST   /api/v1/storages/{id}/upload  (ISO, chunked/streaming)
GET    /api/v1/networks              POST /api/v1/networks/bridges
GET    /api/v1/tasks                 GET  /api/v1/tasks/{id}   GET /api/v1/tasks/{id}/log
POST   /api/v1/tasks/{id}/cancel     GET  /api/v1/users         POST /api/v1/users
GET    /api/v1/audit                 GET  /api/v1/metrics/nodes/{id}
WS     /api/v1/ws/events             (task, status VM/node real-time)
WS     /api/v1/vms/{vmid}/console    (VNC proxy ke noVNC)
```

Konvensi: error JSON tunggal `{error:{code,message,details}}`, paging `?limit&offset`,
filter `?node=&status=`, idempotency key untuk `POST` mutasi bila memungkinkan di fase lanjut,
OpenAPI dihasilkan dari handler (atau ditulis berdampingan) untuk client/CLI.

---

## 15. Desain Frontend (Vue)

Layout meniru alur kerja Proxmox (dikenal administrator), bukan meniru visualnya mentah-mentah:

```text
┌──────────────┬───────────────────────────────────────────────┐
│ Sidebar tree │  Header: node status, task indicator, user    │
│  Dashboard   ├───────────────────────────────────────────────┤
│  Node        │  Tab: Summary | Console | Hardware | Options  │
│   └ VM 101   │       Snapshots | Backup | Manifest/Metrics   │
│   └ CT 201   │  Konten mengikuti tab                         │
│  Storage     │                                               │
│  Tasks       └───────────────────────────────────────────────┘
└──────────────┴───────────────────────────────────────────────┘
```

View prioritas MVP: **Login → Dashboard node → Daftar VM → Detail VM (Summary, Console,
Hardware, Options, Snapshot, Backup) → Storage (ISO, disk) → Tasks → Users & Roles → Settings.**

Komponen reusable yang dibuat sekali: `ResourceTree`, `TaskViewer`, `SparklineChart`,
`ConfirmDialog`, `VMStatusBadge`, `DiskEditor`, `NicEditor`, `UploadISO`. Dark mode
mendukung operator NOC. Semua teks lewat i18n.

Perilaku UX penting: polling/WS untuk status VM & task (jangan hanya load sekali),
konfirmasi destruktif memakai nama VM, disable tombol sesuai ACL & status VM.

---

## 16. Backup, Snapshot & Restore

- **Snapshot VM**: L1/L2 — snapshot disk saja dulu (QEMU internal/external `qcow2` snapshot),
  snapshot *state* (RAM) fase lanjut. Snapshot ≠ backup.
- **Backup**: mode snapshot/live → arsip ke storage backup (format bertahap: direktori
  `vzdump`-like berisi config + disk), jadwal cron + retensi (keep last N / harian), restore
  ke VM baru atau timpa.
- Verifikasi backup (checksum) wajib sejak format ditetapkan; backup tanpa restore-test
  dianggap belum selesai.
- Replikasi antar node adalah fitur storage/cluster terpisah (fase 4), bukan backup.

---

## 17. Monitoring & Observability

- Agent mengumpulkan tiap 5–10 dtk: CPU%, RAM (host & VM via QMP/guest-agent bila ada),
  IO disk, jaringan. Simpan sebagai RRD ringkas (retensi mis. 1 jam detail → agregat harian).
- Alert dasar: node down, disk >85%, VM crash loop (fase 2+ via webhook/email).
- Logging: `slog` JSON di API/agent, log task terpisah di DB, rotasi file/`journald`.
- Endpoint `/health` & `/ready` untuk systemd/monitoring eksternal.

---

## 18. Instalasi & Deployment

Target instalasi awal (bukan ISO):

```bash
# di server Ubuntu Server 26.04 LTS dengan /dev/kvm
sudo ./deploy/install.sh   # cek /etc/os-release & KVM, apt install dependensi §4.3,
                           # buat user ogpve (grup kvm), salin binary,
                           # systemd enable, buat admin pertama
systemctl status ogpve-agent ogpve-api
# buka https://<host>:8006  (port pilih-pertahankan mirip PVE) atau :8080 dev
```

- Satu binary untuk rilis (`ogpve` dengan sub-perintah `api`/`agent` — opsi desain §22)
  atau dua binary; frontend ter-embed sehingga cukup salin satu berkas.
- Upgrade: ganti binary + migrasi DB (`migrate up`) terstruktur, backup config otomatis.
  Sebelum/sesudah upgrade paket host: `apt update && apt upgrade` (security pocket) lalu verifikasi
  manifest node dengan pelacak CVE (§13) + `ubuntu-security-status` — node dengan paket scope
  tertinggal dari versi fixed tidak boleh dinyatakan sehat.
- Mode dev: `make run` (agent+api, SQLite) + `make dev-ui` (Vite HMR proxy ke API).

---

## 19. Roadmap Bertahap

### Fase 0 — Pondasi (dokumen ini → skeleton)
- [x] Repo: `go.mod` (Go 1.27.5), struktur folder §5, Makefile, CI build+test (linter penuh golangci-lint/eslint menyusul)
- [x] Vue 3+Vite+TS: layout sidebar, halaman login asli, dashboard node (M2, ter-embed ke binary API)
- [x] Go API: health/ready, config env/flag, SQLite + migrasi 0001–0002
- [x] Agent: info node (CPU/RAM/disk/uptime), cek `/dev/kvm`, deteksi OS (`/etc/os-release`); AppArmor & grup `kvm` dideteksi sebagai bagian info KVM/OS, uji di node Ubuntu 26.04 asli menyusul
- [x] Pelacakan CVE Ubuntu 26.04: kebijakan + baseline 2026-12-16 + skrip + workflow CI harian (`docs/security/cve-tracking.md`)
- [x] `govulncheck` bersih (Go 1.27.5) + audit npm 0 vulnerability; keduanya di CI

### Fase 1 — MVP single-node VM
- [x] Auth sesi cookie (Argon2id, login/logout/me, throttle login, seed admin pertama), user/role dasar — audit log penuh & RBAC per-path menyusul
- [x] Storage `dir`: buat/list/hapus pool, upload ISO streaming + SHA-256 (M4); LVM thin menyusul
- [x] VM CRUD config (M4) + generator argumen QEMU murni & teruji (`internal/qemu`), preview via `GET /vms/{vmid}/qemu-args`
- [x] Driver QEMU runtime (M5): launch qemu-system + QMP, start/stop/shutdown/reset/suspend/resume sebagai task, firmware OVMF (vars per-VM), cloud-init ISO (genisoimage), console VNC via WS proxy + noVNC — teruji live boot Ubuntu 26.04 minimal cloud image. Mode bridge penuh menunggu installer node (vmbr0 + qemu-bridge-helper); bila bridge/helper absen runtime jatuh ke user-mode dengan peringatan di log task
- [x] Mesin task (M3): antrean DB + worker agent, kunci resource, progres/log/cancel, stream WS, halaman Tasks — diuji end-to-end dengan task `node.inventory.refresh`
- [x] Console noVNC via WSS (M5, teruji live)
- [x] Metrics dasar per VM (M7): collector agent 10 dtk — CPU% dari /proc, disk I/O dari QMP blockstats, memori RSS host + balloon guest; disimpan di `vm_metrics` (retensi 7 hari), ditampilkan sebagai grafik ECharts di detail VM
- [x] Snapshot disk internal qcow2: create/rollback/delete sebagai task — stopped via qemu-img (M6a), live saat VM running via QMP `blockdev-snapshot-internal-sync` + fsfreeze guest best-effort (M11; rollback/delete tetap stopped); clone penuh; template & convert-to-vm
- [x] Backup/restore sederhana (M6b): arsip penuh saat VM stopped (metadata.json + disk qcow2) ke storage pilihan, restore membuat VM baru, hapus arsip
- [x] Jadwal backup + retensi (M9): aturan cron per VM (scheduler API 15 dtk), arsip terjadwal dipangkas otomatis sesuai keep per jadwal; live-backup menyusul
- [x] Installer script + systemd (M6c): `deploy/install.sh` (idempotent, `--dry-run`, bridge netplan berkonfirmasi, unit agent/API) — uji aktual di node Ubuntu 26.04 fisik/VM khusus menyusul; di mesin dev hanya dry-run
- [ ] Endpoint status keamanan/patch per node + allowlist perangkat QEMU (§13/§4.4 di `docs/security/cve-tracking.md`: tanpa virtio-snd/virtio-gpu GL/vhost-inflight/SLiRP prod selama CVE terkait belum fixed)

**Definisi selesai MVP:** dari server Ubuntu 26.04 LTS bersih → buat VM Ubuntu/Debian dari ISO/cloud-image →
login console → restart dari panel → backup → restore ke VM baru, semua tercatat sebagai task.

### Fase 2 — Kematangan single-node
LXC (M8: spike+ADR-0001, driver CLI `lxc` deb, create/destroy/live-start sebagai task + console PTY — start terverifikasi gagal-di-host-dev karena kebijakan AppArmor kernel, teruji create/destroy; boot aktual menunggu node Ubuntu 26.04; snapshot & clone container M16: `lxc-snapshot`/`lxc-copy` saat stopped, nama publik dipetakan ke snapN LXC di DB, hasil copy/restore dikoreksi ke storage pool bila perlu — di host dev keduanya gagal bersih pada mapped-root user-namespace yang sama dengan blocker start, teruji penuh lewat fake-runner Go), template & clone (VM sudah M6a), UEFI/OVMF (sudah M5), ZFS, guest-agent (M10: kanal virtio-serial + QGA langsung via socket, IP/hostname/OS guest ter-cache & tampil di UI, teruji live), penjadwalan backup (sudah M9),
RBAC role-based + audit log (sudah M12: privilege granular per endpoint, role administrator/operator/viewer, manajemen user, audit login & mutasi termasuk penolakan 403; ACL per-objek per-path untuk subject user dan group sudah di atas titik `authz.EffectiveHas`), firewall dasar per-VM (M14: tap deterministik `tapv<vmid>i<idx>` bila agent ber-CAP_NET_ADMIN + bridge ada, rantai iptables `OGPF<vmid>` default-drop inbound; mode helper/user tanpa tap bernama pasti melewatkan penerapan dengan peringatan), MFA opt-in khusus administrator (sudah M13: tidak default; enroll/confirm/disable hanya User.Modify untuk admin/user, login dua langkah + recovery code), notifikasi webhook (M15: hook per-event task.completed/task.failed/backup.completed/backup.failed dengan HMAC opsional, dispatcher claim task selesai anti-duplikat, riwayat delivery tercatat).

### Fase 3 — Cluster
Sudah ditandai sebagian (fondasi lapisan, diuji dengan unit test):
- migrasi `0020_cluster.sql`: `nodes.enabled`, `storages.node_id`;
- CRUD node via API (`GET/POST /api/v1/nodes`, `GET/PUT/DELETE /api/v1/nodes/{hostname}`,
  `POST /api/v1/nodes/{hostname}/refresh`, `POST /api/v1/nodes/{hostname}/tasks/inventory-refresh`);
  node offline = `last_seen_at` > 90 dtk; hapus node 409 bila ada workload;
- agent mendaftarkan diri (daftar + heartbeat 30 dtk) dan API `/v1/nodes/local/info` menyinkron info node lokal;
- penargetan node: `node_id` di task (otomatis dari VM/container tsb. lewat `vm_node_id_for`/`ctNodeIDFor`) dan di VM/container saat create; task yang `node_id` sesuai hanya di-claim oleh worker node itu; clone mempertahankan node sumber (bisa di-override lewat `node_id` di clone VM/container);
- storage harus cocok dengan node (bila `storages.node_id` diisi);
- console VM/container dial agen node pemilik; metrics collector hanya memproses VM milik node lokal.
Masih menunggu: PostgreSQL, join node, storage bersama (NFS/iSCSI), migrasi live, reordering VMID global, agent mTLS.

### Fase 4 — HA & lanjutan
HA rules + quorum/fencing, Ceph RBD, SDN/VLAN zone, replikasi, API publik stabil + CLI.

---

## 20. Testing & Kualitas

- `go test ./...` unit untuk service/driver (driver QEMU diuji terhadap argumen hasil
  generate & QMP mock, bukan VM sungguhan di CI).
- Uji integrasi opt-in (`-tags=integration`) di host KVM sungguhan: buat VM kecil headless.
- Frontend: Vitest component + Playwright smoke (login, buat VM dummy dengan API mock).
- Setiap fitur baru: handler test + migrasi naik/turun + catatan di `docs/`.
- CI: build Go+Vue, lint, test, bangun artefak rilis.
- **Gerbang CVE (harian + PR)**: diff feed CVE resolute vs baseline harus 0 atau sudah
  di-review manusia; cross-check USN API vs OVAL tidak boleh ada celah; manifest node tidak
  boleh tertinggal versi fixed. Detail: `docs/security/cve-tracking.md` §5–6.

---

## 21. Risiko & Mitigasi

| Risiko | Mitigasi |
|---|---|
| Scope membengkak ala Proxmox penuh | Patuhi fase; MVP VM-only single-node |
| QEMU argumen kompleks/sulit di-debug | Generator argumen murni (pure function) + unit test + simpan argumen final di log task |
| Keamanan perintah host (injeksi) | Tanpa shell bebas; validasi allowlist; agent user terbatas |
| Cluster terlalu dini | SQLite & single-node dulu; interface agent/API dibuat cluster-ready |
| Backup rusak tak terdeteksi | Checksum + restore-test sebagai bagian definisi selesai |
| Kehilangan koneksi manajemen saat utak-atik network | Rollback timer & larang perubahan IP manajemen dari UI awal |
| Konflik khas Ubuntu (netplan menimpa bridge, AppArmor memblokir disk QEMU) | Integrasi netplan resmi (§11); uji AppArmor di Fase 0 di Ubuntu 26.04 asli, bukan asumsi Debian |
| CVE QEMU/EDK2 unfixed di resolute (baseline 2026-12-16: qemu 97 CVE `needed`/`needs-triage` incl. CVE-2026-3886 high; edk2 69 incl. 2 high) | Allowlist perangkat (§13), multi-tenancy ditahan di Fase 1, pelacakan harian + triage tertulis (`docs/security/cve-tracking.md` §4.4) |
| Feed keamanan tertinggal dari API (OVAL vs USN API bisa selisih 1–2 hari) | Cross-check dua feed di CI; bila ada celah job gagal — jangan nyatakan node aman dari satu feed saja |

---

## 22. Keputusan Desain

### Sudah ditetapkan

| # | Keputusan | Isi |
|---|---|---|
| D1 | Distro host resmi pertama | **Ubuntu 26.04 LTS** (Server, x86_64; ARM64 menyusul) — lihat §4.3 |
| D2 | Pelacakan CVE tanpa lolos diam-diam | Feed OVAL+API harian, baseline ter-commit, diff wajib review; scope 44 source package — lihat `docs/security/cve-tracking.md` |

### Masih terbuka (ADR kandidat)

Catat sebagai `docs/adr/NNNN-judul.md` saat diputuskan:

1. Satu binary `ogpve api|agent` vs dua binary terpisah.
2. QEMU langsung vs libvirt (dimulai QEMU langsung — sudah diusulkan di dokumen ini).
3. SQLite→PostgreSQL: kapan pindah & strategi migrasi.
4. UI library: Naive UI vs Element Plus.
5. HTTP framework: chi vs net/http murni vs Fiber.
6. Format backup internal: tiru `vzdump` vs format sendiri berversi.
7. Komunikasi API↔agent: HTTPS+mTLS vs unix-socket+HTTP lokal untuk single-node.
8. Port default UI (8006 ala PVE vs 8080).
9. Nama & identitas produk: **OGPVE kepanjangan & logo** (belum ditetapkan pengguna).

---

## 23. Langkah Pertama yang Disarankan

1. Tetapkan keputusan §22 no. 4, 5, 8 (cepat, sekali pilih). Keputusan host **Ubuntu 26.04 LTS** sudah final (D1).
2. Kerjakan Fase 0: skeleton Go + Vue, `make run`, halaman login, info node dari agent.
3. Kerjakan Fase 1 secara vertikal: satu alur utuh (upload ISO → buat VM → console →
   shutdown) sebelum memperluas fitur sideways (LXC/cluster/dll.).
4. Setiap modul ditutup dengan: migrasi DB, handler+test, task log, audit, UI, PR/diff kecil.

> Dokumen ini hidup: saat keputusan §22 finalized, pindahkan ke ADR dan perbarui bagian
> terkait di sini.
