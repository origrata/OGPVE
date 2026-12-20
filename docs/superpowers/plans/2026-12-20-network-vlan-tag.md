# Network — VLAN Tag per NIC Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** VLAN tag per NIC VM ditegakkan di host ala Proxmox (PVID untagged di tap deterministik, fail-closed bila bridge belum VLAN-aware) + field & tampilan VLAN di UI.

**Architecture:** Plumbing `vlan_tag` sudah ada ujung-ke-ujung (DB → API → vmplan → qemu.NicSpec); yang hilang adalah penegakan host-side + UI. Agent: `ensureTapVlan`/`vlanUplinkWarning` di `internal/hypervisor/netdev.go` (perintah via `Manager.runCommand` injectable, sysfs root injectable), wiring di kasus `"tap"` `buildRuntimeConfig`, loop warning diperbaiki (celah bridge-helper). UI: field "VLAN Tag" di tab Jaringan modal Buat VM + render di detail NIC.

**Tech Stack:** Go 1.27.5 (unit test pola fake CommandRunner `firewall_test.go`), Vue 3 + Naive UI (verifikasi vue-tsc/vite).

**Spec:** docs/superpowers/specs/2026-12-20-network-vlan-tag-design.md

## Global Constraints

- **Fail-closed** (keputusan owner): tag ter-set + bridge belum `vlan_filtering=1` → task start GAGAL dengan pesan yang memuat nama bridge, tap, vid, dan perintah perbaikan persis: `ip link set <bridge> type bridge vlan_filtering 1`.
- Kontrak API/payload TIDAK berubah (`vlan_tag` validasi 0..4094 sudah ada; NULL/0 = tanpa tag).
- `qemu.NicSpec.VLANTag`, `vmplan`, `deploy/install.sh`, unit systemd: TIDAK disentuh.
- Semua perintah host lewat `Manager.runCommand` (CommandRunner injectable); pembacaan sysfs lewat `var sysClassNet = "/sys/class/net"` (package-level, bisa disuntik test).
- `vlanUplinkWarning` adalah fitur ONLY-WARNING: gagal perintah/parse → return "" — tidak pernah menggagalkan start.
- Idempoten: `bridge vlan del` (error diabaikan) lalu `bridge vlan add` pada tiap start.
- Commit gaya repo (prefix `feat:` + deskripsi Indonesia); verifikasi sebelum klaim selesai.

## Review Focus

1. **VM bertag di bridge non-VLAN-aware harus GAGAL dengan pesan actionable** — bukan sukses diam, bukan error kabur. Pin: unit `TestEnsureTapVlanNotAwareFailsClosed` (+ varian file filter hilang).
2. **VM tanpa tag (nil/0) tidak boleh tersentuh sama sekali** — kompatibilitas PVID-1 bridge VLAN-aware. Pin: `TestVlanWarningsNilZeroNoWarning` + `ensureTapVlan` tak dipanggil untuk nil/0 (wiring).
3. **Start ulang VM bertag tidak boleh duplikat/error** — del→add konvergen. Pin: `TestEnsureTapVlanDelErrorTolerated`.
4. **Mode bridge-helper tidak lagi diam-diam menelan tag** (celah yang diperbaiki). Pin: `TestVlanWarningsBridgeHelperWarns`.
5. **Check uplink tidak boleh pernah gagalkan start** — output aneh/error = skip. Pin: `TestVlanUplinkWarning*` (3 varian).

---

### Task 1: Penegakan VLAN di agent (fail-closed) + perbaikan warning mode non-tap

**Files:**
- Modify: `internal/hypervisor/netdev.go` (`sysClassNet`, `ensureTapVlan`, `vlanUplinkWarning`)
- Modify: `internal/hypervisor/firewall.go` (`TapBinding.VLANTag` + fill di `tapBindingsDariDetail`)
- Modify: `internal/hypervisor/manager.go` (wiring kasus `"tap"` + ekstraksi `vlanWarnings` + hapus loop lama baris 307-309)
- Test: `internal/hypervisor/netdev_vlan_test.go` (baru)

**Interfaces:**
- Consumes: `Manager.runCommand`/`CommandRunner` (netdev.go), `db.VMNIC.VLANTag *int`, `TapBinding{Tap, Bridge}` (firewall.go), kasus `"tap"` `buildRuntimeConfig` (manager.go).
- Produces: `var sysClassNet string`; `func (m *Manager) ensureTapVlan(ctx context.Context, bridge, tap string, vid int) error`; `func (m *Manager) vlanUplinkWarning(ctx context.Context, bridge, tap string, vid int) string`; `func vlanWarnings(nics []db.VMNIC, netMode string) []string`; `TapBinding.VLANTag *int`. Task 2 tidak mengonsumsinya (UI independen, kontrak API sudah ada).

- [ ] **Step 1: Tulis test yang GAGAL — `internal/hypervisor/netdev_vlan_test.go`**

Pola fake runner persis `firewall_test.go:46-49` (rekam `name+" "+strings.Join(args," ")` ke slice). Suntik sysfs: `old := sysClassNet; sysClassNet = t.TempDir() + "/net"; defer func() { sysClassNet = old }()`; buat `<tmp>/vmbr0/bridge/` + tulis `vlan_filtering` berisi `"1\n"` (atau `"0\n"`/hapus file per test). Test (nama = kontrak):

1. `TestEnsureTapVlanAwareAppliesPVIDUntagged` — filter `"1"`, `ensureTapVlan(ctx,"vmbr0","tapv100i0",10)` → err nil; calls berisi BERURUTAN `bridge vlan del dev tapv100i0 vid 10` lalu `bridge vlan add dev tapv100i0 vid 10 pvid untagged`.
2. `TestEnsureTapVlanNotAwareFailsClosed` — filter `"0"` → err != nil; `err.Error()` memuat: `vlan_filtering`, `vmbr0`, `tapv100i0`, `10`, `ip link set vmbr0 type bridge vlan_filtering 1`; calls TIDAK memuat `add`.
3. `TestEnsureTapVlanFilterMissingFailsClosed` — file `vlan_filtering` tidak ada → err != nil memuat `vlan_filtering` (sama actionable).
4. `TestEnsureTapVlanDelErrorTolerated` — runner: `del` → error `"RTNETLINK answers: No such file"`; `add` → nil → hasil: err nil DAN `add` tetap terpanggil.
5. `TestVlanUplinkWarningPresentWhenOnlyTap` — runner `bridge -j vlan show dev vmbr0` output JSON:
   `{"vlan":{"tapv100i0":{"10":{"flags":["pvid","untagged"]}}}}` → `vlanUplinkWarning(ctx,"vmbr0","tapv100i0",10)` non-empty, memuat `trunk uplink` dan `10`.
6. `TestVlanUplinkWarningAbsentWhenUplinkTagged` — `{"vlan":{"eno1":{"10":{}},"tapv100i0":{"10":{"flags":["pvid","untagged"]}}}}` → return "".
7. `TestVlanUplinkWarningSkipsOnErrorOrJunk` — runner error → ""; output `"not json"` → ""; keduanya tanpa panic.
8. `TestVlanWarningsTapModeSilent` — `vlanWarnings([]db.VMNIC{{Bridge:"vmbr0", VLANTag: ptr(10)}}, "tap")` → kosong (ditegakkan di jalur ensure).
9. `TestVlanWarningsBridgeHelperWarns` — netMode `"bridge"`, tag 10 → 1 warning memuat `bridge-helper` dan `10`.
10. `TestVlanWarningsUserModeKeepsExistingText` — netMode `"user"`, tag 10 → warning memuat `diabaikan pada mode user` (teks existing dipertahankan).
11. `TestVlanWarningsNilZeroNoWarning` — tag nil dan tag 0 di semua netMode → kosong.

Helper `ptr` kecil di file test bila belum ada. Jalankan: `go test ./internal/hypervisor/ -run 'Vlan' -v`.
Expected: GAGAL compile — symbols belum ada (`sysClassNet`, `ensureTapVlan`, `vlanUplinkWarning`, `vlanWarnings`, field `VLANTag`) = RED dalam idiom Go.

- [ ] **Step 2: Implementasi `netdev.go`**

```go
var sysClassNet = "/sys/class/net" // root sysfs — disuntik unit test
```
`ensureTapVlan(ctx, bridge, tap, vid) error`: baca `filepath.Join(sysClassNet, bridge, "bridge", "vlan_filtering")` → `strings.TrimSpace`; bukan `"1"` → error persis pola:
`bridge %q belum VLAN-aware (vlan_filtering != 1) — vlan_tag %d pada tap %s tidak dapat ditegakkan; aktifkan: ip link set %s type bridge vlan_filtering 1 (persisten via netplan), atau kosongkan VLAN tag NIC`.
Lalu `runCommand(ctx,"bridge","vlan","del","dev",tap,"vid",strconv.Itoa(vid))` — error DIABAIKAN (komentar: belum ada = OK); lalu `runCommand(ctx,"bridge","vlan","add","dev",tap,"vid",...,vid,"pvid","untagged")` — error → wrap `fmt.Errorf("vlan add %s vid %d: %w: %s", ...)`.

`vlanUplinkWarning(ctx, bridge, tap, vid) string`: `runCommand(ctx,"bridge","-j","vlan","show","dev",bridge)` → JSON `{"vlan":{"<dev>":{"<vid>":{...}}}}` (encoding/json; `bridge -j` tersedia di iproute2 noble/resolute). Kumpulkan device yang punya key `vid` (key JSON = string). HANYA bila parse sukses DAN himpunan device == {tap} persis → warning: `vlan_tag %d: tidak ter-tag pada port bridge lain — trunk uplink belum dikonfigurasi; trafik VM di VLAN %d tidak akan keluar host sampai port uplink meng-tag VLAN %d`. Error/parse gagal/himpunan kosong → "" (skip diam-diam, never-fail; komentar eksplisit).

- [ ] **Step 3: Implementasi `firewall.go` + `manager.go`**

`firewall.go`: `TapBinding` tambah `VLANTag *int`; `tapBindingsDariDetail`: `TapBinding{Tap: TapNameFor(...), Bridge: n.Bridge, VLANTag: n.VLANTag}`.

`manager.go` kasus `"tap"` (setelah `ensureTap` + `tc.Log` per binding):
```go
if b.VLANTag != nil && *b.VLANTag != 0 {
    if err := m.ensureTapVlan(ctx, b.Bridge, b.Tap, *b.VLANTag); err != nil {
        return qemu.Config{}, nil, err // fail-closed (keputusan owner)
    }
    if w := m.vlanUplinkWarning(ctx, b.Bridge, b.Tap, *b.VLANTag); w != "" {
        warnings = append(warnings, w)
    }
    tc.Log("vlan_tag %d ditegakkan pada %s (pvid untagged)", *b.VLANTag, b.Tap)
}
```
Ekstrak loop warning lama (manager.go:307-309) menjadi `func vlanWarnings(nics []db.VMNIC, netMode string) []string` dengan semantik BARU: netMode `"tap"` → skip total; `"bridge"` + tag≠0 → `vlan_tag %d diabaikan pada mode bridge-helper (tap anonim — tanpa nama tap deterministik untuk filter VLAN)`; `"user"`/`"none"` + tag≠0 → teks existing dipertahankan persis; tag nil/0 → skip. Panggil di tempat loop lama: `warnings = append(warnings, vlanWarnings(detail.NICs, netMode)...)`.

- [ ] **Step 4: Verifikasi GREEN + suite penuh**

Run: `go test ./internal/hypervisor/ -run 'Vlan' -v && gofmt -l cmd internal && go vet ./... && go test ./...`
Expected: semua test Vlan PASS; gofmt kosong; vet bersih; suite penuh ok.
(Bila wiring `buildRuntimeConfig` terlampau dalam untuk fake runner — sesuai spec — cukup unit di atas + baca wiring oleh reviewer; catat di ledger.)

- [ ] **Step 5: Commit**

```bash
git add internal/hypervisor/netdev.go internal/hypervisor/firewall.go internal/hypervisor/manager.go internal/hypervisor/netdev_vlan_test.go
git commit -m "feat: network — penegakan vlan tag per NIC (fail-closed) + warning jujur mode non-tap"
```

---

### Task 2: UI — field VLAN Tag (Buat VM) + tampilkan di detail NIC

**Files:**
- Modify: `web/src/views/VMsView.vue`
- Kemungkinan: `web/src/api/client.ts` (hanya bila vue-tsc menuntut tipe payload — cek `vlan_tag?: number | null` yang sudah ada di ~baris 630)

**Interfaces:**
- Consumes: kontrak API existing — `POST /api/v1/vms` `nics[].vlan_tag` (validated 0..4094; `db.NewNIC.VLANTag *int`); tipe NIC response `vlan_tag?: number | null` (client.ts).
- Produces: tidak ada downstream.

- [ ] **Step 1: Implementasi UI**

Di `VMsView.vue`:
1. `form` reactive: tambah `vlan_tag: null as number | null`.
2. Tab **Jaringan & Cloud-Init**, sesudah `<n-form-item label="Bridge">`:
   `<n-form-item label="VLAN Tag"><n-input-number v-model:value="form.vlan_tag" :min="1" :max="4094" placeholder="kosong = tanpa tag" style="width: 100%" /></n-form-item>`
   dan note `vm-form-note` (span-2): "VLAN tag memerlukan bridge VLAN-aware (vlan_filtering=1); start VM gagal dengan pesan jelas bila bridge belum VLAN-aware."
3. Payload create (kini `nics: [{ bridge: form.bridge || 'vmbr0' }]` ~baris 1081):
   `nics: [{ bridge: form.bridge || 'vmbr0', ...(form.vlan_tag != null ? { vlan_tag: form.vlan_tag } : {}) }]`.
4. Detail NIC (~baris 1457): `${n.bridge}` → `` `${n.bridge}${n.vlan_tag ? ` · VLAN ${n.vlan_tag}` : ''}` ``.
5. Reset form pasca-sukes: ikut pola reset create yang ada + `form.vlan_tag = null`.

- [ ] **Step 2: Verifikasi build**

Run: `cd web && npm run build`
Expected: vue-tsc bersih + `✓ built` (exit 0).

- [ ] **Step 3: Checklist visual owner (tanpa test runner frontend — preseden spec)**

Di browser (`http://127.0.0.1:8080/` → VMs → Buat VM):
1. Tab Jaringan menampilkan "VLAN Tag" + hint VLAN-aware di bawahnya.
2. Buat VM dengan VLAN tag 10 → task jalan (di host dev: warning user-mode wajar) → detail NIC menampilkan `vmbr0 · VLAN 10`.
3. Buat VM tanpa tag → tidak ada `vlan_tag` terkirim; detail tanpa teks VLAN.

- [ ] **Step 4: Commit**

```bash
git add web/src/views/VMsView.vue web/src/api/client.ts
git commit -m "feat: UI — field VLAN Tag buat VM + tampilkan tag di detail NIC"
```
