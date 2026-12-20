# Halaman Networks (read-only) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Halaman `/networks` read-only (bridge host + status VLAN-aware + port/VLAN + VM pemakai) sehingga item sidebar "Network" tidak lagi berbadge "segera".

**Architecture:** Agent koleksi kebenaran host (`ip -j link show type bridge` + sysfs `vlan_filtering` + `bridge -j vlan show`) via `GET /v1/networks`; API proxy (pola `handleLocalNodeInfo`, 502 `agent_unavailable`) + merge pemakaian VM dari DB (`vm_nics ⋈ vms`, best-effort); UI `NetworksView` + router + sidebar diaktifkan.

**Tech Stack:** Go 1.27.5 (unit test exec/sysfs injectable + sqlite temp), Vue 3 + Naive UI (verifikasi vue-tsc/vite).

**Spec:** docs/superpowers/specs/2026-12-20-networks-page-design.md

## Global Constraints

- READ-ONLY penuh: tidak ada endpoint/aksi manajemen jaringan (buat bridge, toggle vlan_filtering, trunk/netplan) di milestone ini.
- Agent gagal/tak terjangkau → API `502` dengan `writeError(..., "agent_unavailable", ...)` — pola persis `handleLocalNodeInfo` (internal/api/api.go:197-208).
- Route API: `GET /api/v1/networks` dengan `s.requirePrivilege(authz.PrivSysAudit, ...)` (konsisten nodes).
- Kolektor agent NEVER-CRASH: error exec/parse/output aneh → struktur bersih (Bridges kosong/port kosong), tanpa panic — agent tidak boleh mati karena halaman ini.
- Merge VM-usage dari DB best-effort: error DB → warning log + `vms` kosong (bukan 500).
- Exec + root sysfs injectable di package nodeinfo (package var) — unit test tanpa root.
- Bentuk JSON kontrak (agent & API sama, API menambah `vms` per bridge):
  `{"bridges":[{"name":"vmbr0","vlan_filtering":true,"ports":[{"name":"tapv100i0","vlans":[{"vid":10,"pvid":true,"untagged":true}]}],"vms":[{"vmid":100,"name":"ubuntu"}]}]}`.
- Commit gaya repo (prefix `feat:` + deskripsi Indonesia); verifikasi sebelum klaim selesai.

## Review Focus

1. **Output iproute2 aneh / error exec / bridge absen saat baca sysfs** → agent tetap hidup, halaman jujur kosong; bukan crash/500. Pin: `TestCollectNetworksNeverCrashes` + `TestCollectNetworksNotAware`.
2. **Join VM-usage akurat** (cocok nama bridge persis; VM tanpa NIC tidak muncul; nama+vmid benar). Pin: `TestListVMNICUsage`.
3. **DB error tidak menjatuhkan halaman** (best-effort merge). Pin: kode handler dibaca reviewer (jalur error sulit diunit tanpa mock store — dicatat di ledger bila fallback).
4. **Kredensial/role**: route di balik `PrivSysAudit` (bukan anonymous) — konsisten Nodes. Pin: baris route dibaca reviewer + checklist owner (login viewer/admin).
5. **Badge "segera" hilang & route hidup** — Pin: checklist visual owner (tanpa test runner frontend; build vue-tsc mengikat tipe).

---

### Task 1: Backend — kolektor agent + endpoint + API merge

**Files:**
- Create: `internal/nodeinfo/networks.go`, `internal/nodeinfo/networks_test.go`
- Modify: `cmd/ogpve-agent/main.go` (route), `internal/agent/client.go` (`FetchNetworks`), `internal/db/vm.go` (`ListVMNICUsage` + tipe), `internal/api/api.go` (`handleNetworks` + route)
- Test: `internal/nodeinfo/networks_test.go`, `internal/db/vm_test.go` (tambah test method)

**Interfaces:**
- Consumes: pola `FetchNodeInfo` (internal/agent/client.go:30), pola `handleLocalNodeInfo` (api.go:197), `writeJSON`/`writeError` (api), `nodeinfo.Collect` style os/exec (nodeinfo.go:445), test sqlite temp db (db/vm_test.go existing).
- Produces: `nodeinfo.CollectNetworks() NetworksInfo`; tipe `NetworksInfo/BridgeInfo/PortInfo/VlanInfo` (+ field `VMs []VMUsage` untuk merge API — tag json `vms,omitempty`); package var injectable `runNetCmd func(name string, args ...string) (string, error)` + `sysClassNet string` (nodeinfo); `agent.Client.FetchNetworks(ctx) (nodeinfo.NetworksInfo, error)`; `db.Store.ListVMNICUsage(ctx) ([]VMNICUsage, error)` + `db.VMNICUsage{VMID int64; Name string; Bridge string}`; route `GET /api/v1/networks`. Task 2 consumes bentuk JSON kontrak (Global Constraints).

- [ ] **Step 1: RED — tulis test yang gagal**

`internal/nodeinfo/networks_test.go` (pola: suntik `runNetCmd` fake + `sysClassNet` tmp, seperti netdev_vlan_test.go):
1. `TestCollectNetworksParsesBridgesVlans` — keputusan pin: **Ports = semua device di map `vlan` hasil `bridge -j vlan show dev <name>` per bridge kecuali nama bridge itu sendiri** (bridge = switch, bukan port; per-bridge command WAJIB — map global datar tidak punya info parent). Fixture stub (key = `name + " " + join(args)`): `ip -j link show type bridge` → `[{"ifname":"vmbr1"},{"ifname":"vmbr0"}]` (sengaja tak terurut); `bridge -j vlan show dev vmbr0` → `{"vlan":{"vmbr0":{},"tapv100i0":{"10":{"flags":["pvid","untagged"]}}}}`; `bridge -j vlan show dev vmbr1` → `{"vlan":{"vmbr1":{}}}`; sysfs: vmbr0 `vlan_filtering`=1, vmbr1=0. Expect: Bridges terurut nama (vmbr0 dulu); vmbr0 `vlan_filtering=true` + ports=[{name:tapv100i0, vlans:[{vid:10, pvid:true, untagged:true}]}]; vmbr1 `vlan_filtering=false` + ports kosong.
2. `TestCollectNetworksNotAware` — vlan_filtering `0` dan file absen (dua subtest) → `vlan_filtering=false`, tanpa error.
3. `TestCollectNetworksNeverCrashes` — runNetCmd error di setiap panggilan / output `"junk"` / output JSON valid tapi `vlan` null → `Bridges` kosong (atau tanpa port), TIDAK panic.
4. `TestListVMNICUsage` (di `internal/db/vm_test.go`, pola sqlite temp existing) — seed: VM A (vmid 101) NIC di vmbr0 + vmbr1, VM B (102) NIC di vmbr0, VM C (103) tanpa NIC → hasil: 3 baris (A-vmbr0, A-vmbr1, B-vmbr0), C absen; name/vmid cocok.

Run: `go test ./internal/nodeinfo/ ./internal/db/ -run 'Networks|VMNICUsage' -v`
Expected: GAGAL compile (symbols belum ada) = RED Go.

- [ ] **Step 2: Implementasi `internal/nodeinfo/networks.go` + `internal/db/vm.go`**

`networks.go`: package var `sysClassNet = "/sys/class/net"` dan `runNetCmd = func(name string, args ...string) (string, error) { out, err := exec.Command(name, args...).CombinedOutput(); return string(out), err }`. Tipe sesuai kontrak JSON (json tag: `bridges/name/vlan_filtering/ports/vlans/vid/pvid/untagged/vms/vmid`; `BridgeInfo.VMs []VMUsage json:"vms,omitempty"`; `VMUsage{VMID int64 json:"vmid"; Name string json:"name"}`). `CollectNetworks() NetworksInfo`:
- `ip -j link show type bridge` → parse array `{ifname}`; error → return kosong (log-free, never-crash).
- urut nama.
- per bridge: baca `<sysClassNet>/<name>/bridge/vlan_filtering` TrimSpace=="1" (error/absen → false).
- per bridge: `bridge -j vlan show dev <name>` → map dev→vid→flags (per-bridge command — asosiasi port→bridge benar; map global datar tidak punya info parent); ports = dev kecuali nama bridge; per vid (strconv.Atoi; skip non-numeric): pvid/untagged dari flags; urut ports by name, vlans by vid. Error/parse gagal per bridge → bridge tetap tampil, ports kosong.
- Gagal parse `vlan` JSON → ports kosong semua (bridge tetap tampil).

`internal/db/vm.go`: tipe `VMNICUsage` + `ListVMNICUsage(ctx)`: `SELECT v.vmid, v.name, n.bridge FROM vms v JOIN vm_nics n ON n.vm_id = v.id ORDER BY n.bridge, v.vmid` → slice.

- [ ] **Step 3: Wiring agent + client + API**

- `cmd/ogpve-agent/main.go`: `mux.HandleFunc("GET /v1/networks", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, nodeinfo.CollectNetworks()) })` (pola handler /v1/node/info).
- `internal/agent/client.go`: `FetchNetworks(ctx) (nodeinfo.NetworksInfo, error)` — pola FetchNodeInfo persis (GET /v1/networks, decode).
- `internal/api/api.go`: `handleNetworks` — timeout 15d; `s.agent.FetchNetworks` error → `writeError(w, http.StatusBadGateway, "agent_unavailable", "agent node lokal tidak menjawab: "+err.Error())` (pola node-info); lalu `s.db.ListVMNICUsage` (error → `s.logger.Warn` + slice kosong); merge: petakan bridge→[]VMUsage by `n.Bridge` (exact match) → isi `BridgeInfo.VMs`; `writeJSON(200, info)`. Route di grup nodes-ish: `mux.HandleFunc("GET /api/v1/networks", s.requirePrivilege(authz.PrivSysAudit, s.handleNetworks))`.

- [ ] **Step 4: GREEN + suite + smoke live agent**

Run: `go test ./internal/nodeinfo/ ./internal/db/ -run 'Networks|VMNICUsage' -v && gofmt -l cmd internal && go vet ./... && go test ./...`
Expected: semua PASS; gofmt kosong; suite hijau.
Smoke (host dev — agent di-rebuild+restart): `make build-go && ./scripts/run-dev.sh restart` lalu `curl -fsS http://127.0.0.1:8081/v1/networks` → JSON `{"bridges":[...]}` jujur (host dev tanpa bridge → `{"bridges":[]}`; JANGAN anggap gagal — empty state sah per spec).

- [ ] **Step 5: Commit**

```bash
git add internal/nodeinfo/networks.go internal/nodeinfo/networks_test.go internal/db/vm.go internal/db/vm_test.go cmd/ogpve-agent/main.go internal/agent/client.go internal/api/api.go
git commit -m "feat: network — endpoint /v1/networks (agent+API read-only) + merge VM-usage dari DB"
```

---

### Task 2: Frontend — NetworksView + route + sidebar aktif

**Files:**
- Create: `web/src/views/NetworksView.vue`
- Modify: `web/src/api/client.ts`, `web/src/router/index.ts`, `web/src/layouts/AppLayout.vue`

**Interfaces:**
- Consumes: kontrak JSON Global Constraints (Task 1 Produces); pola view existing (`.page-toolbar`, n-alert error, n-card).
- Produces: `api.networks()`, tipe `NetworksResponse/BridgeInfo/PortInfo/VlanInfo`; route `/networks`. Tidak ada downstream.

- [ ] **Step 1: Implementasi UI**

1. `client.ts`: tipe sesuai kontrak (`BridgeInfo.vms?: { vmid: number; name: string }[]`) + `networks: () => request<NetworksResponse>('/api/v1/networks')` di objek api (pola listVMs client.ts:165).
2. `NetworksView.vue` (baru; AppLayout root; pola toolbar like VMsView):
   - state: `networks` ref, `loading`, `error`; `loadAll()` = api.networks() (catch → error.value).
   - `.page-toolbar`: "{{ n }} bridge terdaftar" + Muat ulang (`:loading`) + (tanpa tombol create — read-only).
   - n-alert error; n-card "Bridges" + n-data-table kolom: Bridge (`name`, mono) | VLAN-aware (n-tag success "Ya" / default "Tidak") | Port (daftar nama, `-` bila kosong) | VLAN (per port: `tapv100i0: vid 10 (pvid, untagged)` — ringkas per baris) | VM (chip `100 · ubuntu`, `-` bila kosong).
   - n-empty: "Belum ada bridge di host ini — installer node membuat vmbr0; di host dev (mode user/NAT) wajar kosong."
   - n-text depth=3 catatan: "Read-only — manajemen bridge/trunk (netplan) di luar OGPVE; VLAN tag NIC diatur di halaman VMs."
   - onMounted load.
3. `router/index.ts`: `import NetworksView from '../views/NetworksView.vue'` + route `{ path: '/networks', name: 'networks', component: NetworksView }` (setelah containers, sebelum users — grup Infrastruktur).
4. `AppLayout.vue:33`: `{ key: 'network', label: 'Network', icon: 'globe', disabled: true }` → `{ key: '/networks', label: 'Network', icon: 'globe', to: '/networks' }`.

- [ ] **Step 2: Verifikasi build**

Run: `cd web && npm run build`
Expected: vue-tsc bersih + `✓ built` exit 0.

- [ ] **Step 3: Restart instance + smoke**

`make build-go && ./scripts/run-dev.sh restart` → `curl -fsS -o /dev/null -w "%{http_code}" http://127.0.0.1:8080/` = 200.

- [ ] **Step 4: Checklist visual owner**

1. Sidebar: item Network TANPA badge "segera", klik → `/networks` terbuka.
2. Tabel/empty state wajar di host dev (tanpa bridge → empty state teks spec).
3. Muat ulang jalan; agent mati → alert error jujur (opsional: matikan agent sementara untuk uji — atau lewati, reviewer baca kode).

- [ ] **Step 5: Commit**

```bash
git add web/src/views/NetworksView.vue web/src/api/client.ts web/src/router/index.ts web/src/layouts/AppLayout.vue
git commit -m "feat: UI — halaman Networks read-only + sidebar Network aktif"
```
