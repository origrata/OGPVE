# Desain: Network — VLAN tag per NIC ala Proxmox

**Tanggal:** 2026-12-20 · **Status:** Disetujui (owner: "setuju" 2026-12-20 — semantik fail-closed dikonfirmasi)
**Roadmap:** `pondasi-ogpve.md` §11 Fase 1 ("VLAN tag opsional per NIC"); skrip API `GET /api/v1/networks` = masa depan (non-goal ini).

## Intent & mengapa

Plumbing `vlan_tag` sudah ada ujung-ke-ujung — kolom DB `vm_nics.vlan_tag` (migrasi 0004),
validasi API `0..4094` (create VM + add-NIC), propagasi `vmplan` → `qemu.NicSpec.VLANTag`,
meta backup — **tetapi tidak pernah ditegakkan di host**: mode tap/user/none memberi warning
"diabaikan (v1 tanpa vlan filtering bridge)", mode bridge-helper justru diam-diam tanpa
warning (celah menyesatkan), dan UI tidak punya field VLAN sama sekali. Milestone ini
membuat VLAN tag berfungsi ala Proxmox: VM melihat trafik untagged pada VLAN N; host yang
men-tag (PVID untagged di tap; trunk uplink = urusan admin, seperti PVE).

## Goals

1. **Penegakan (mode tap):** NIC bertag N≠0 → `bridge vlan add dev tapv<vmid>i<idx> vid N pvid untagged`
   (idempoten: del-abaikan-hilang lalu add). Bridge harus VLAN-aware (`vlan_filtering=1`),
   jika tidak → **gagal fail-closed** dengan pesan yang memuat perintah perbaikan persis.
2. **Warning jujur uplink (best-effort):** VLAN N tidak ter-tag pada port bridge lain →
   warning "trunk uplink belum dikonfigurasi"; tidak pernah menggagalkan start; gagal parse = skip diam-diam.
3. **Perbaiki celah silent:** tag ter-set di mode non-tap (bridge-helper/user/none) → SELALU
   warning (bridge-helper saat ini diam — regresi yang diperbaiki).
4. **UI ala PVE:** field "VLAN Tag" di tab Jaringan modal Buat VM + hint kewajiban VLAN-aware;
   detail NIC menampilkan `vmbr0 · VLAN 10`.

## Non-goals

- VLAN untuk container LXC (jalur veth) — iterasi tersendiri.
- Halaman Networks / `GET /api/v1/networks` — masa depan.
- Manajemen netplan / flag installer `--bridge-vlan-aware` — menyentuh jaringan host =
  territory berbahaya; bridge VLAN-aware adalah **prasyarat operasional** (pesan error memuat perintahnya).
- Trunk/bonding/SDN (Fase 3), firewall per-VLAN, CRUD NIC penuh via UI (tag NIC lama lewat API).

## Konstraksi

- **Fail-closed** (keputusan owner): tag ter-set + bridge tak bisa menegakkan → task start GAGAL.
  Budaya fail-closed sama seperti firewall M14; semantik jaringan salah lebih buruk daripada start gagal.
- Kontrak API/payload TIDAK berubah (`vlan_tag` sudah tervalidasi; NULL/0 = tanpa tag).
- Unit systemd, installer, `deploy/install.sh`: tidak disentuh.
- Testable tanpa root: perintah host lewat `Manager.runCommand` (CommandRunner injectable —
  pola `firewall_test.go`); pembacaan sysfs lewat root path package-level yang bisa disuntik
  (default `/sys/class/net`, pola `bridgeExists`/`tapExists`).
- Idempoten pada start ulang VM; tanpa teardown saat stop/destroy (entri VLAN hilang bersama
  interface; tap persisten = tidak berbahaya).

## Desain — Agent (`internal/hypervisor`)

1. `TapBinding` (firewall.go): tambah field `VLANTag *int`; `tapBindingsDariDetail` mengisinya dari NIC.
2. `ensureTapVlan(ctx, bridge, tap string, vid int) error` (netdev.go, baru):
   - Baca `<sysClassNet>/<bridge>/bridge/vlan_filtering`; bukan `"1"` → error:
     `bridge "<bridge>" belum VLAN-aware (vlan_filtering != 1) — vlan_tag <vid> pada tap <tap> tidak dapat ditegakkan; aktifkan: ip link set <bridge> type bridge vlan_filtering 1 (persisten via netplan), atau kosongkan VLAN tag NIC`.
   - `bridge vlan del dev <tap> vid <vid>` — error diabaikan (belum ada = OK).
   - `bridge vlan add dev <tap> vid <vid> pvid untagged` — error → fail (fail-closed).
3. `vlanUplinkWarning(ctx, bridge, tap string, vid int) string` (netdev.go, baru):
   `bridge vlan show` (teks) → parse blok per-device; `vid` tidak muncul pada device selain
   `tap` → warning: `vlan_tag <vid>: tidak ter-tag pada port bridge lain — trunk uplink belum
   dikonfigurasi; trafik VM di VLAN <vid> tidak akan keluar host sampai port uplink meng-tag VLAN <vid>`.
   Gagal perintah/parse → "" (skip, never-fail).
4. Wiring `buildRuntimeConfig` kasus `"tap"` (manager.go): di loop bindings, setelah `ensureTap`:
   bila `b.VLANTag != nil && *b.VLANTag != 0` → `ensureTapVlan` (error = return err, fail-closed);
   sukses → append `vlanUplinkWarning` (bila tidak kosong) ke `warnings`.
5. Perbaikan loop warning (manager.go:307-309): kondisi lama `netMode != "bridge"` SALAH
   (mode tap ikut dipojorkan padahal kini ditegakkan; bridge-helper justru diam). Baru:
   - `netMode == "tap"` → tidak ada warning (sudah ditegakkan di #4).
   - `netMode == "bridge"` (helper) dan tag≠0 → warning BARU: `vlan_tag <n> diabaikan pada mode
     bridge-helper (tap anonim — tanpa nama tap deterministik untuk filter VLAN)`.
   - `netMode == "user"` / `"none"` dan tag≠0 → teks warning existing dipertahankan.

`qemu.NicSpec.VLANTag`, `vmplan`, API, backup: TIDAK berubah (QEMU tidak butuh tag — penegakan
murni host-side; args.go tetap validasi rentang).

## Desain — UI (`web/src/views/VMsView.vue`)

- Tab **Jaringan & Cloud-Init** modal Buat VM, sesudah field Bridge: **VLAN Tag** —
  `n-input-number :min="1" :max="4094"` placeholder "kosong = tanpa tag" (`form.vlan_tag: number | null`).
  Note `vm-form-note`: "VLAN tag memerlukan bridge VLAN-aware (vlan_filtering=1); start VM gagal
  dengan pesan jelas bila bridge belum VLAN-aware."
- Payload create: `nics: [{ bridge: ..., vlan_tag: form.vlan_tag ?? undefined }]` (tipe client
  sudah punya `vlan_tag?: number | null` — vue-tsc yang mengunci).
- Detail VM: render NIC `${n.bridge}` → tambahkan ` · VLAN ${n.vlan_tag}` bila ter-set.
- Reset form pasca-sukses: `vlan_tag → null` (ikut reset create yang ada).

## Pengujian

- **Go unit** (pola `firewall_test.go`: CommandRunner fake merekam panggilan; sysClassNet disuntik):
  1. tag + `vlan_filtering=1` → perintah `del` lalu `add ... pvid untagged` dengan argumen persis; tanpa error.
  2. tag + `vlan_filtering=0`/file absen → error memuat `vlan_filtering`, perintah perbaikan, nama tap.
  3. tag nil / 0 → TIDAK ada perintah `bridge vlan` sama sekali.
  4. uplink: output `bridge vlan show` dengan vid N hanya di tap → warning ada; ada di port lain → kosong;
     perintah error/output kacau → kosong + tanpa error.
  5. `bridge vlan del` error (hilang) → `add` tetap dijalankan.
  6. Wiring: mode bridge-helper + tag → warning hadir (regresi celah silent); kasus fail-closed di
     `buildRuntimeConfig` bila fake runner cukup mencakupnya (jika terlalu dalam, cukup unit #1-#5 +
     jalur wiring dibaca reviewer).
- **Web:** `cd web && npm run build` (vue-tsc + vite) exit 0; checklist visual owner (field + hint +
   detail + payload create).
- **Live di node 26.04 (owner, pasca-milestone):** vmbr0 VLAN-aware + uplink di-trunk → VM bertag
   boot dan trafik masuk VLAN N; tag + bridge tidak aware → start gagal dengan pesan jelas.
   Host dev ini TIDAK bisa menjalankan mode tap (tanpa vmbr0 + tanpa CAP_NET_ADMIN) — dinyatakan jujur.

## Risiko

- Mengaktifkan `vlan_filtering` pada bridge berjalan mengubah perilaku port (default PVID 1
  mempertahankan trafik untagged — kompatibel); OGPVE tidak mengaktifkannya, hanya menolak
  dengan pesan — keputusan operasional di tangan admin (sama seperti PVE).
- Parse teks `bridge vlan show` bergantung format iproute2 — fitur hanya-warning; gagal parse = skip.
- Fail-closed bisa mengejutkan konfigurasi lama yang "jalan" dengan tag ter-set — pesan error memuat
  perbaikan persis + hint UI; tercatat di sini sebagai konsekuensi disengaja.
