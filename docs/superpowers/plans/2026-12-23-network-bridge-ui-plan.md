# Konfigurasi Bridge dari UI (NM v1) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Halaman Network panel dapat membuat/menghapus bridge Linux dari interface host yang tersedia (Ethernet/Wi-Fi terhubung) melalui task agent NM dengan rollback, khusus administrator.

**Architecture:** Agent memperluas inventaris jaringan existing (`nodeinfo`) dengan interface + backend; paket baru `internal/hostnet` mengeksekusi create/delete bridge NM (termasuk 4addr Wi-Fi + uji tap-DHCP) lewat runner yang bisa di-fake; API menambah dua endpoint task berprivilege `Network.Modify`; Vue menambah form Buat/Hapus Bridge dengan polling status task.

**Tech Stack:** Go (agent/API/task worker), NetworkManager `nmcli`, `iw`, `ip`, Vue 3 + Naive UI.

**Spec:** `docs/superpowers/specs/2026-12-23-network-bridge-ui-design.md`

## Global Constraints

- Backend konfigurasi v1 hanya NetworkManager; node non-NM menampilkan inventaris dan Apply menjawab error jelas.
- Password Wi-Fi tidak pernah diterima/dicimpan/dilog: Wi-Fi v1 hanya memakai profil NM yang sudah aktif.
- Kegagalan sesudah mutasi wajib rollback ke profil standalone semula, dicatat di log task.
- Kontrak `bridges` pada `GET /api/v1/networks` tidak berubah bentuk; field baru hanya tambahan.
- Default bridge VM baru (`vmbr0`→`vmbr1`) tidak diubah dalam rencana ini.

## Review Focus

- Port sudah menjadi port bridge lain / nama bridge sudah ada → preflight menolak tanpa mutasi (Task 3).
- Agent tanpa izin polkit/kapabilitas (`nmcli`/`iw` ditolak) → task FAIL dengan output apa adanya, tanpa setengah mutasi tertinggal (Task 3).
- AP menolak MAC asing meski 4addr aktif → uji tap-DHCP Wi-Fi gagal → rollback (Task 3).
- Hapus bridge yang masih dipakai VM → API 409; create/delete bridge yang sama bersamaan → resource-lock 409 (Task 2).
- Operator/viewer memanggil endpoint mutasi → 403 privilege `Network.Modify` (Task 2).

---

### Task 1: Inventaris interface + backend di agent

**Files:**
- Modify: `internal/nodeinfo/networks.go` (tipe `InterfaceInfo`, field `Interfaces`/`Backend` pada `NetworksInfo`, koleksi di `CollectNetworks`)
- Test: `internal/nodeinfo/networks_test.go`

**Interfaces:**
- Consumes: `runNetCmd`, `sysClassNet` existing.
- Produces: `InterfaceInfo{Name, Type, MAC, OperState, IPv4 []string, SSID, Connection, BridgePortOf string}` dengan json `name/type/mac/operstate/ipv4/ssid/connection/bridge_port_of`; `NetworksInfo.Interfaces []InterfaceInfo`, `NetworksInfo.Backend string` (`networkmanager|netplan|unknown`).

- [ ] **Step 1: Test gagal** — fixture `ip -j link show` (ethernet `enp2s0f0` down, wireless `wlp1s0` up, bridge `vmbr0`, `lo`, tap), `ip -j addr show`, sysfs tmp (`wlp1s0/phy80211`, `enp2s0f0/device`), stub `nmcli device` + ssid profil, `bridge vlan show` memetakan `wlp1s0` sebagai port `vmbr0`. Assert: type benar, loopback absen, `BridgePortOf`, `Connection`/`SSID`, backend dari stub `nmcli general` = `networkmanager`; subtest nmcli error → backend jatuh ke deteksi netplan/unknown dan profil kosong, bukan crash.
- [ ] **Step 2: Run** `go test ./internal/nodeinfo/` → FAIL (field belum ada).
- [ ] **Step 3: Implementasi** — perluas `CollectNetworks`: link+addr JSON, klasifikasi type (bridge dari `info_kind`, wireless dari `phy80211`, ethernet dari `device` fisik, selain itu `other`), mapping port dari ports yang sudah dikumpulkan, info NM best-effort via `runNetCmd`, backend via `nmcli -t -f RUNNING general` lalu glob `*.yaml` pada var `netplanDir` (default `/etc/netplan`, dapat disuntik test).
- [ ] **Step 4: Run** `go test ./internal/nodeinfo/` → PASS (termasuk test lama tetap hijau).
- [ ] **Step 5: Commit** — `git add internal/nodeinfo/networks.go internal/nodeinfo/networks_test.go`, pesan `feat(nodeinfo): inventaris interface + backend untuk panel Network`.

### Task 2: Privilege + endpoint API create/delete bridge

**Files:**
- Modify: `internal/authz/authz.go` (`PrivNetworkModify = "Network.Modify"`; masuk `AllPrivileges`; operator tidak diberi)
- Create: `internal/api/networks.go` (`handleCreateNetworkBridge`, `handleDeleteNetworkBridge`, validasi via `hostnet.ValidBridgeName`)
- Create: `internal/hostnet/hostnet.go` (hanya `ValidBridgeName` pada task ini; sisanya dikembangkan Task 3)
- Modify: `internal/api/api.go` (route POST/DELETE di sebelah `GET /networks`, `requirePrivilege(authz.PrivNetworkModify, ...)`)
- Modify: `internal/api/tasks.go` (`allowedTaskTypes` + `privilegeForTaskType` untuk `network.bridge.create/delete` → `PrivNetworkModify`)
- Test: `internal/api/networks_test.go`

**Interfaces:**
- Consumes: `enqueueTaskNode(ctx, userID, type, params, resourceKey, nodeID)`, `db.Store.ListVMNICUsage`, `os.Hostname()` sebagai node lokal.
- Produces: POST body `{name, port, vlan_aware}` → 202 `db.Task` type `network.bridge.create`, params `{name,port,vlan_aware}`, resourceKey `network:<name>`; DELETE `/{name}` → 202 type `network.bridge.delete` atau 409 bila usage VM ada (pesan memuat vmid), 400 bila nama/port tidak valid.

- [ ] **Step 1: Test gagal** — dengan server test existing (pola `tasks_test.go`): admin POST valid → 202 + task ter-row dengan type/params benar; body nama `br0` / port berisi spasi → 400; viewer & operator POST → 403; DELETE bridge yang dipakai VM (seed db temp) → 409; DELETE nama invalid → 400; POST kedua nama sama saat task pertama masih aktif → 409 resource-lock. Run: `go test ./internal/api/ -run Bridge` → FAIL (route belum ada).
- [ ] **Step 2: Implementasi** sesuai Interfaces; decoder `DisallowUnknownFields`; `vlan_aware` default false.
- [ ] **Step 3: Run** `go test ./internal/api/` → PASS.
- [ ] **Step 4: Commit** — pesan `feat(api): endpoint konfigurasi bridge + privilege Network.Modify`.

### Task 3: Driver NM di agent (`internal/hostnet`) + registrasi task

**Files:**
- Create: `internal/hostnet/hostnet.go`, `internal/hostnet/hostnet_test.go`, `internal/hostnet/taptest.go`
- Modify: `cmd/ogpve-agent/main.go` (registrasi handler `network.bridge.create/delete` di map `handlers`, driver default memakai `nodeinfo.CollectNetworks` sebagai inventory)

**Interfaces:**
- Consumes: `InterfaceInfo`/`NetworksInfo` Task 1; `task.Handler`/`task.Context` existing (params JSON, `tc.Log`).
- Produces:
  - `ValidBridgeName(string) bool` — regex `^vmbr[0-9]+$`.
  - `type Runner func(ctx context.Context, name string, args ...string) (string, error)`
  - `type Logger func(level, format string, args ...any)`
  - `type Driver struct { Run Runner; Inventory func() nodeinfo.NetworksInfo; LookPath func(string)(string,error); DispatcherPath, BridgeConfPath string; PollInterval time.Duration; PollAttempts int; TapTest func(ctx context.Context, d *Driver, bridge string) error }`
  - `CreateRequest{Name, Port string; VLANAware bool}`, `DeleteRequest{Name string}`
  - `(*Driver).Create(ctx, log Logger, req CreateRequest) error`, `(*Driver).Delete(ctx, log Logger, req DeleteRequest) error`
  - `TapDHCPTest(ctx, run Runner, bridge string) error` — tap `ogtest0`+netns `ogtest`, `dhclient -1` bila ada di PATH (via `exec.LookPath` di pemanggil nyata) selain itu `busybox udhcpc -i ogtest0 -n -q -t 10 -T 3`, ping gateway dari default route; cleanup selalu.

- [ ] **Step 1: Test gagal** — fake runner merekam panggilan `(name,args)` dan mengembalikan output terprogram per urutan kunci. Kasus: (a) create ethernet tanpa profil → sekuens add bridge → add slave ethernet → up → sukses; (b) create wifi profil aktif → disconnect → `iw set 4addr on` → slave profil aktif → up → route+4addr ok → tap test (di-inject sukses) → dispatcher+bridge.conf tertulis di path tmp; (c) `iw` absen/tanpa profil → error sebelum mutasi, nol panggilan mutasi; (d) tap test gagal → FAIL + urutan rollback (lepas slave, hapus bridge, up profil asli); (e) port sudah `BridgePortOf` → error preflight; (f) delete sukses (lepas slave, hapus bridge, dispatcher dicabut) ; (g) backend bukan NM (`nmcli general` tidak running) → error unsupported.
- [ ] **Step 2: Run** `go test ./internal/hostnet/` → FAIL (paket belum ada).
- [ ] **Step 3: Implementasi** `hostnet.go` persis sekuens Interfaces/spec: preflight → (wifi: disconnect+4addr) → bridge conn (`ipv4.method auto`, `ipv6.method ignore`, `bridge.stp no`, `bridge.vlan-filtering yes/no`) → slave → up → verifikasi poll (wifi: default route via bridge + `iw dev info` `4addr: on` + TapTest; ethernet: bridge aktif + slave terpasang, tanpa lease hanya warning) → dispatcher (`90-ogpve-wifi-4addr`, pre-up, khusus port) + `allow <name>` di bridge.conf. Setiap error sesudah mutasi pertama memanggil rollback internal dan membungkus error asal. `Delete` adalah kebalikan terurut. Semua output perintah masuk log (dipotong 2000 char).
- [ ] **Step 4: Implementasi handler agent** — parse params strict ke `CreateRequest`/`DeleteRequest` (field asing ditolak), panggil driver, progress sederhana lewat `tc.Log`; daftarkan kedua tipe di `handlers` agent.
- [ ] **Step 5: Run** `go test ./internal/hostnet/ ./internal/nodeinfo/ ./internal/api/` → PASS.
- [ ] **Step 6: Commit** — pesan `feat(agent): driver NM konfigurasi bridge + task network.bridge.*`.

### Task 4: UI halaman Network (form buat/hapus + polling task)

**Files:**
- Modify: `web/src/api/client.ts` (`InterfaceInfo`, `NetworksResponse.interfaces/backend`, `createNetworkBridge`, `deleteNetworkBridge`)
- Modify: `web/src/views/NetworksView.vue` (tabel Interfaces, modal Buat Bridge dua tahap form→konfirmasi, tombol Hapus per bridge, polling `api.getTask` pola `VMsView.vue` resize (interval 2 dtk, pesan naive-ui), gating tombol mutasi mengikuti pola role yang sudah dipakai Views lain)

**Interfaces:**
- Consumes: kontrak Task 1–3. Produces: alur UI penuh; tidak ada kontrak baru.

- [ ] **Step 1: Implementasi client** — tipe + dua fungsi mengikuti pola `networks()`/`getTask()` existing.
- [ ] **Step 2: Implementasi view** — dropdown port hanya `type ethernet|wireless` dan `!bridge_port_of` (yang terpakai tampil disabled berisi keterangan bridge-nya); label memuat SSID/state; default nama: `vmbr1` bila belum dipakai bridge lain, else `vmbr0`, else kosong; peringatan konfirmasi bila interface terpilih punya `ipv4` terisi (IP host pindah) dan khusus wireless (butuh AP 4addr). Bila `backend !== 'networkmanager'`, tombol Buat Bridge disabled + alert penjelas.
- [ ] **Step 3: Verifikasi** — `cd web && npm run build` hijau (build menjalankan typecheck sesuai script yang ada).
- [ ] **Step 4: Commit** — pesan `feat(web): form Buat/Hapus Bridge di halaman Network`.

### Task 5: Verifikasi penuh + live smoke

**Files:**
- Tanpa file baru (kecuali temuan smoke yang memang bug).

- [ ] **Step 1:** `gofmt -l internal cmd` kosong untuk file yang diubah; `go vet ./internal/hostnet/ ./internal/nodeinfo/ ./internal/api/ ./cmd/ogpve-agent/` bersih; `go test ./internal/hostnet/ ./internal/nodeinfo/ ./internal/api/ ./internal/authz/` PASS.
- [ ] **Step 2:** `make build-go` PASS (UI ter-embed dari Task 4 bila sudah `npm run build`).
- [ ] **Step 3: Live smoke jujur** — jalankan agent hasil build di port uji, `curl /v1/networks` harus memuat `wlp1s0` (wireless) + `enp2s0f0` (ethernet). Percobaan create sungguhan hanya bila agent berjalan dengan izin yang cukup; bila polkit/kapabilitas menolak, catat error verbatim di laporan (jangan klaim sukses) dan berhenti di situ.
- [ ] **Step 4:** Commit perbaikan smoke bila ada (path-scoped, jangan ikutkan `go.sum` modifikasi lama yang bukan milik perubahan ini).
