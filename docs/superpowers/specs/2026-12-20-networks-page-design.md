# Desain: Halaman Networks (read-only) — sidebar "Network" tidak lagi "segera"

**Tanggal:** 2026-12-20 · **Status:** Disetujui (owner: "lanjutkan" 2026-12-20 — usulan read-only diterima)
**Konteks:** Sidebar `Network` disabled + badge "segera" (AppLayout.vue:33,140) karena halaman
Networks belum ada — non-goal eksplisit spec VLAN tag kemarin ("Networks page /
GET /api/v1/networks — masa depan"). Roadmap `pondasi-ogpve.md:460` memang mensketse
endpoint ini. Milestone ini membangunnya: versi read-only yang jujur.

## Intent & mengapa

VLAN tag per NIC sudah ship (live di VMs → Buat VM), tapi kebenaran host (bridge apa saja
ada, VLAN-aware apa tidak, port + VLAN per bridge) tidak terlihat di mana pun. Halaman Networks
read-only menutup gap visibilitas itu dan mengaktifkan menu sidebar.

## Goals

1. **Agent**: `GET /v1/networks` — koleksi kebenaran host: daftar bridge, status
   `vlan_filtering` per bridge, port + entri VLAN per port (vid, pvid/untagged flags).
2. **API**: `GET /api/v1/networks` (requirePrivilege `authz.PrivSysAudit` — konsisten
   dengan nodes/local/info) — proxy agent + merge pemakaian bridge oleh VM dari DB
   (`vm_nics` ⋈ `vms`), sehingga UI tidak perlu N+1 `getVM`.
3. **UI**: `NetworksView` — tabel Bridge | VLAN-aware (badge) | Port | VLAN per port |
   VM pemakai; catatan jujur "read-only — manajemen bridge/trunk lewat netplan host";
   empty state jujur; tombol muat ulang.
4. **Sidebar/router**: item Network → route nyata `/networks` (badge "segera" hilang otomatis).

## Non-goals

- Aksi manajemen apa pun: buat/hapus bridge, toggle `vlan_filtering`, trunk/port management
  (territory netplan — sudah di-rule out spec VLAN; halaman ini read-only penuh).
- VLAN container LXC, edit VLAN per port, halaman detail per-bridge.
- Autentikasi agent baru (pola existing dipertahankan).

## Konstraksi

- Agent gagal → `502 agent_unavailable` (pola persis `handleLocalNodeInfo`, internal/api/api.go:197-208).
- Merge VM-usage dari DB bersifat best-effort: error DB → warning log + list VM kosong
  (halaman tetap berguna; degradation jujur, bukan 500).
- Kolektor agent testable tanpa root: exec + root sysfs injectable (pola `sysClassNet`/
  CommandRunner hypervisor — versi package-level di nodeinfo).
- Format JSON sumber: `ip -j link show type bridge`, `bridge -j vlan show` (stabil —
  preseden ruling `bridge -j` di ledger VLAN), sysfs `vlan_filtering`.
- Host dev ini tidak punya bridge → empty state ADALAH hasil live-test yang sah di sini;
  verifikasi penuh (bridge+VLAN nyata) di node 26.04 owner pasca-merge.

## Desain — backend

1. `internal/nodeinfo/networks.go` (baru):
   - Tipe: `NetworksInfo{ Bridges []BridgeInfo }`, `BridgeInfo{ Name string; VLANTagFiltering bool;
     Ports []PortInfo }`, `PortInfo{ Name string; Vlans []VlanInfo }`, `VlanInfo{ Vid int; PVID bool; Untagged bool }`.
   - `CollectNetworks() NetworksInfo`: bridge list via `ip -j link show type bridge` (name only,
     exclude default? TIDAK — tampilkan semua bridge apa adanya); per bridge: baca
     `<sysClassNet>/<name>/bridge/vlan_filtering` ("1" → true); `bridge -j vlan show` →
     peta dev→vid→flags (`pvid`/`untagged` dari flags array); bridge tanpa port VLAN = Ports kosong.
   - Exec + root sysfs injectable (package var, disuntik test).
2. `cmd/ogpve-agent/main.go`: `mux.HandleFunc("GET /v1/networks", ...)` → writeJSON(CollectNetworks()).
3. `internal/agent/client.go`: `FetchNetworks(ctx) (nodeinfo.NetworksInfo, error)` — pola FetchNodeInfo.
4. `internal/db/vm.go`: `ListVMNICUsage(ctx) ([]VMNICUsage, error)` — `VMNICUsage{VMID int64; Name string; Bridge string}`;
   query JOIN vms⋈vm_nics (semua VM, termasuk template — jujur apa adanya).
5. `internal/api/api.go`: `handleNetworks` — FetchNetworks (15d timeout, 502 pola node-info) +
   ListVMNICUsage (best-effort) → merge `BridgeInfo.VMs []{vmid,name}` → writeJSON.
   Route: `GET /api/v1/networks` requirePrivilege(PrivSysAudit).

## Desain — frontend

6. `web/src/api/client.ts`: tipe `NetworksResponse`/`BridgeInfo`/... + `networks: () => request<NetworksResponse>('/api/v1/networks')`.
7. `web/src/views/NetworksView.vue` (baru, pola view existing): n-alert error; `.page-toolbar`
   ("N bridge terdaftar" + Muat ulang); n-card tabel: Bridge | VLAN-aware (n-tag success/default) |
   Port (chips/nama) | VLAN (per port: `vid N` + tanda pvid/untagged) | VM pemakai (vmid·name);
   n-empty "Belum ada bridge di host ini — installer node membuat vmbr0; di host dev (mode user/NAT) wajar kosong";
   n-text catatan read-only/netplan.
8. `web/src/router/index.ts`: import NetworksView + route `{ path: '/networks', name: 'networks' }`.
9. `web/src/layouts/AppLayout.vue:33`: `{ key: 'network', label: 'Network', icon: 'globe', disabled: true }`
   → `{ key: '/networks', label: 'Network', icon: 'globe', to: '/networks' }`.

## Pengujian

- **Go unit** (`internal/nodeinfo/networks_test.go`): fixture JSON `ip -j` + `bridge -j` + sysfs tmp —
  (a) bridge + vlan_filtering=1 + port bertag → struktur benar (vid/pvid/untagged);
  (b) vlan_filtering=0/absen → false; (c) output junk/error exec → Bridges kosong/bersih, tanpa panic
  (never-crash agent); (d) beberapa bridge terurut nama.
- DB: `ListVMNICUsage` dengan sqlite temp (pola test db existing) — join benar + VM tanpa NIC absen.
- API: build; handler diverifikasi live via agent curl (host dev: agent jalan → `curl :8081/v1/networks`
  = honest empty/bridge host) + checklist UI owner.
- Web: `cd web && npm run build` exit 0; checklist owner: badge "segera" hilang; route /networks
  terbuka; tabel/empty state wajar di host dev; refresh jalan.

## Risiko

- Parse JSON iproute2 bergantung versi — mitigasi: never-crash (error → kosong/bersih + log),
  preseden ruling VLAN; bentuk output diverifikasi live di node owner (catatan checklist).
- `PrivSysAudit` mungkin lebih sempit dari harapan operator untuk halaman infra — konsisten
  dengan Nodes (preseden); ACL per-role bisa disesuaikan kemudian via sistem ACL existing.
