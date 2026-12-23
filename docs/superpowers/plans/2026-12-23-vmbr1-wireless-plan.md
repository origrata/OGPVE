# vmbr1 Wireless (4addr Spike) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Buktikan secara reversibel apakah `vmbr1`+`wlp1s0` (4addr) bisa meneruskan DHCP router ke VM di host dev ini; bila lolos, permanenkan dan jadikan `vmbr1` default VM baru.

**Architecture:** Satu script bash dengan subcommand (`preflight|backup|spike|test-tap|permanent|rollback`) dan mode `--dry-run` mengikuti pola `run()` di `deploy/install.sh`. Spike memakai profil WiFi NM yang ada (`SHANUM_4G`) sebagai slave bridge agar tidak ada entri PSK baru; bukti keberhasilan adalah lease DHCP pada tap uji di network-namespace sendiri. Perubahan kode default hanya dikerjakan setelah spike lolos.

**Tech Stack:** bash, NetworkManager `nmcli` (1.46), `iw`, `ip`/`bridge`, `dhclient`, Go (test default NIC), Vue (typecheck).

**Spec:** `docs/superpowers/specs/2026-12-23-vmbr1-wireless-design.md`

## Global Constraints

- Host target hanya host dev ini: elementary OS 8.1/Ubuntu 24.04, NM-managed, `wlp1s0` Intel 9260 `iwlwifi`, SSID `SHANUM_4G`, router `192.168.1.1`.
- Tidak ada perubahan permanen sebelum tap uji mendapat lease `192.168.1.x` dari router melalui `vmbr1`.
- VM lama 101/102 dan NIC `vmbr0`-nya tidak disentuh script maupun perubahan default.
- Migrasi DB lama (kolom `vm_nics.bridge DEFAULT 'vmbr0'`) tidak diedit; insert selalu eksplisit dari `insertNIC`.

## Review Focus

- `iw` absen / driver menolak 4addr → `preflight` berhenti tanpa mutasi (Task 1).
- NM/wpa_supplicant mereset `4addr: off` setelah connect → spike dinyatakan belum konklusif, bukan PASS (Task 1 `spike`).
- AP tidak mendukung WDS → `test-tap` timeout DHCP → rollback, fallback NAT B (Task 1).
- Script dijalankan tanpa root → mati sebelum mutasi pertama (Task 1).
- Profil WiFi tersimpan per-user (keyring) → pakai ulang profil `SHANUM_4G` sebagai slave, jangan buat profil WiFi baru berisi PSK (Task 1).

---

### Task 1: Script spike vmbr1 wireless + rollback

**Files:**
- Create: `scripts/dev-vmbr1-wifi.sh`
- Test: `scripts/dev-vmbr1-wifi.sh --dry-run preflight|spike|test-tap|rollback|permanent` (grep output), `bash -n scripts/dev-vmbr1-wifi.sh`

**Interfaces:**
- Consumes: koneksi NM aktif `SHANUM_4G` pada `wlp1s0`; perintah `nmcli`, `iw`, `ip`, `dhclient`.
- Produces: subcommand di atas; direktori backup `~/ogpve-wifi-backup-<timestamp>/` berisi `nm-SHANUM_4G.txt`, `ip-addr.txt`, `ip-route.txt`, dan `spike-result.txt` (`PASS`/`FAIL`/kosong); hook dispatcher dibuat hanya oleh `permanent`.

- [ ] **Step 1: Uji dry-run saat ini gagal (script belum ada)**

Run: `bash -n scripts/dev-vmbr1-wifi.sh`
Expected: FAIL "No such file or directory".

- [ ] **Step 2: Tulis script dengan kontrak berikut**

Flag global `--dry-run` (cetak perintah lewat `run()` ala `deploy/install.sh`, tidak mengeksekusi mutasi; semua subcommand non-root mati dengan pesan `sudo` sebelum mutasi kecuali `preflight`).
`preflight`: wajib ada `iw` (bila absen: cetak `sudo apt install -y iw`, exit 2); `iw phy phy0 info` harus memuat dukungan 4-address (bila tidak: exit 3, tanpa mutasi); laporkan SSID aktif + BSSID dari `nmcli`.
`backup`: buat `~/ogpve-wifi-backup-$(date +%Y%m%d%H%M%S)/`, simpan `nmcli connection show SHANUM_4G`, `ip -br addr`, `ip route`, dan salinan `/etc/NetworkManager/system-connections/*SHANUM*` bila ada.
`spike`: jalankan `backup`; `nmcli device disconnect wlp1s0`; `iw dev wlp1s0 set 4addr on` + verifikasi `iw dev wlp1s0 info` memuat `4addr: on`; buat/ubah koneksi `type bridge ifname vmbr1 con-name vmbr1 ipv4.method auto ipv6.method ignore bridge.stp no`; `nmcli connection modify SHANUM_4G connection.master vmbr1 connection.slave-type bridge`; `nmcli connection up vmbr1`; dalam 60 detik wajib ada default route via `vmbr1` dan `iw dev wlp1s0 info` tetap `4addr: on` — bila keduanya tidak terpenuhi: tulis `FAIL` ke `spike-result.txt`, panggil `rollback`, exit 1.
`test-tap`: buat tap `ogtest0` + netns `ogtest`, pasang tap ke `vmbr1`, pindah ke netns, `dhclient -1 -v ogtest0` di netns; PASS hanya bila lease `192.168.1.*` diperoleh dan `ping -c2 192.168.1.1` di netns berhasil → tulis `PASS` ke `spike-result.txt` backup terbaru; selalu bersihkan tap/netns.
`permanent`: menolak jalan tanpa `OGPVE_CONFIRM_PERMANENT=1` dan `spike-result.txt` terbaru berisi `PASS`; pasang `/etc/NetworkManager/dispatcher.d/90-ogpve-vmbr1-4addr` (chmod 0755, isi: pada `$1=wlp1s0` dan `$2=pre-up` jalankan `iw dev wlp1s0 set 4addr on`), tambah `allow vmbr1` pada `/etc/qemu/bridge.conf`, lalu `nmcli connection up vmbr1` ulang dan verifikasi `4addr: on`.
`rollback`: `nmcli connection delete vmbr1`; `nmcli connection modify SHANUM_4G connection.master "" connection.slave-type ""`; `nmcli device disconnect wlp1s0`; `nmcli connection up SHANUM_4G`; verifikasi IP di `wlp1s0` + default route, cetak hasil.

- [ ] **Step 3: Verifikasi script**

Run: `bash -n scripts/dev-vmbr1-wifi.sh && bash scripts/dev-vmbr1-wifi.sh --dry-run preflight && bash scripts/dev-vmbr1-wifi.sh --dry-run spike | grep -E 'set 4addr on|type bridge|connection.master vmbr1' && bash scripts/dev-vmbr1-wifi.sh --dry-run rollback | grep -E 'delete vmbr1|up SHANUM_4G'`
Expected: semua exit 0 dan grep menemukan perintah kunci; tanpa `--dry-run` sebagai user biasa, subcommand mutasi menolak dengan pesan sudo.

- [ ] **Step 4: Commit**

```bash
git add scripts/dev-vmbr1-wifi.sh docs/superpowers/specs/2026-12-23-vmbr1-wireless-design.md docs/superpowers/plans/2026-12-23-vmbr1-wireless-plan.md
git commit -m "feat(scripts): spike reversibel vmbr1 wireless 4addr + rollback"
```

### Task 2: Jalankan spike di host (owner, sudo) — gerbang permanen

**Files:**
- Konsumsi: output Task 1; hasil di `~/ogpve-wifi-backup-*/spike-result.txt`

- [ ] **Step 1:** Owner jalankan `sudo apt install -y iw`, lalu `scripts/dev-vmbr1-wifi.sh preflight` (via sudo bila perlu baca detail phy). Expected: dukungan 4-address terdeteksi; bila tidak, berhenti — fallback desain B.
- [ ] **Step 2:** `sudo scripts/dev-vmbr1-wifi.sh spike` lalu `sudo scripts/dev-vmbr1-wifi.sh test-tap`. Expected PASS: `spike-result.txt` berisi `PASS`, lease `192.168.1.x` di netns, ping gateway berhasil. Expected FAIL: rollback otomatis mengembalikan IP host di `wlp1s0`; laporkan output untuk keputusan fallback B / isolasi `wpa_supplicant` manual.
- [ ] **Step 3:** Hanya bila PASS: `sudo OGPVE_CONFIRM_PERMANENT=1 scripts/dev-vmbr1-wifi.sh permanent`, verifikasi `iw dev wlp1s0 info` = `4addr: on` setelah reconnect, `ip -br addr` menunjukkan IP host di `vmbr1`.

### Task 3: Default bridge VM baru vmbr1 (setelah spike PASS)

**Files:**
- Modify: `web/src/views/VMsView.vue` (form `bridge: 'vmbr0'` → `'vmbr1'`; placeholder ikut bila hanya teks contoh)
- Modify: `internal/db/vm.go` (`insertNIC` fallback `""` → `"vmbr1"`)
- Modify: `internal/qemu/args.go` (`nicArgs` fallback `""` → `"vmbr1"`)
- Test: `internal/db/vm_test.go`, `internal/qemu/args_test.go` (kasus bridge kosong)

**Interfaces:**
- Consumes: `spike-result.txt` = `PASS` dari Task 2.
- Produces: VM baru tanpa bridge eksplisit tersimpan/ter-generate dengan `vmbr1`.

- [ ] **Step 1: Test gagal** — tambah/ubah assertion default kosong menjadi `vmbr1` di kedua test Go; Run: `go test ./internal/db/ ./internal/qemu/` Expected: FAIL (masih `vmbr0`).
- [ ] **Step 2: Implementasi** — ubah tiga titik default di atas; tidak menyentuh migrasi SQL maupun NIC VM lama.
- [ ] **Step 3: Verifikasi** — Run: `go test ./internal/db/ ./internal/qemu/ && make build-go` Expected: PASS; typecheck Vue lewat `make test` bila UI berubah (atau `vue-tsc` di `web/`).
- [ ] **Step 4: Commit** — `git add` tiga file sumber + test, pesan `feat(vm): default bridge VM baru vmbr1 (wireless host dev)`.
