# Desain: vmbr1 Wireless untuk VM Baru OGPVE (host dev ini)

Tanggal: 2026-12-23 · Status: disetujui owner (jalur A spike + default global `vmbr1` bila spike lolos)

## Intent & hasil yang diinginkan

Di host dev ini (`device`, elementary OS 8.1 / Ubuntu 24.04, NetworkManager),
buat bridge host `vmbr1` yang tersambung ke wireless `wlp1s0` (SSID aktif
`SHANUM_4G`, gateway router `192.168.1.1`) sehingga VM baru OGPVE otomatis
memakai `vmbr1` dan menerima IP `192.168.1.x` dari DHCP router — bukan NAT
user-mode. VM lama (101 `uji-api-vm`, 102 `ogpve-prod-sample`) tidak diubah.

## Fakta terverifikasi (host ini, 2026-12-23)

- `wlp1s0`: Intel Wireless-AC 9260, driver `iwlwifi` (kernel 7.0.0-31),
  IP `192.168.1.66/24` via NM (profil `SHANUM_4G`, BSSID `98:3F:A4:09:97:01`).
- `enp2s0f0`: DOWN, NO-CARRIER. Belum ada `vmbr0`/`vmbr1`.
- `iw` belum terpasang; NM 1.46.0 tidak punya properti 4addr yang terlihat —
  mode 4addr diatur lewat `iw dev wlp1s0 set 4addr on`.
- `qemu-bridge-helper` + `dnsmasq` terpasang; `/etc/qemu/bridge.conf` belum ada.
- OGPVE jalan manual dari checkout (`bin/`, `data/ogpve.db`), bukan systemd;
  saat desain dibuat proses API/agent tidak sedang jalan.
- Default NIC VM baru hardcode `vmbr0` di tiga tempat:
  `web/src/views/VMsView.vue` (form), `internal/db/vm.go` (`insertNIC`),
  `internal/qemu/args.go` (`nicArgs`).
- Sesi agen tidak punya sudo tanpa password — perubahan jaringan root harus
  dijalankan owner di terminal.

## Kendala fisika WiFi (mengapa ini spike, bukan langsung permanen)

Bridge kabel transparan di L2. WiFi infrastructure mode umumnya hanya
menerima frame dengan MAC yang terasosiasi (MAC host itu sendiri); AP
menolak frame dari MAC VM kecuali STA + AP sama-sama mendukung 4-address
(WDS). CPE/router `SHANUM_4G` belum diketahui mendukungnya — hanya tes
hidup yang bisa menjawab.

## Pendekatan yang dipertimbangkan

- **A. Bridge sungguhan `vmbr1`+`wlp1s0` 4addr/WDS (dipilih).** VM dapat IP
  LAN dari router persis permintaan owner. Syarat: driver & AP mendukung
  4addr. Risiko putus koneksi saat reconfig — dimitigasi rollback.
- **B. NAT `vmbr1` + DHCP host (`192.168.100.0/24`) + MASQUERADE ke wlp1s0
  (fallback).** Pasti jalan, tapi IP bukan dari router dan VM tak terjangkau
  langsung dari LAN.
- **C. Routed + proxy-ARP + DHCP-relay (tidak dipilih).** IP LAN tanpa WDS,
  tetapi kompleks dan rawan konflik routing host.

## Spike (reversibel, sebelum permanen)

1. Preflight tanpa putus koneksi: pasang `iw`, cek dukungan 4-address di
   `iw phy phy0 info`. Tidak mendukung → berhenti, fallback B.
2. Backup profil NM `SHANUM_4G` + berkas koneksinya ke
   `~/ogpve-wifi-backup-<timestamp>/`; simpan snapshot `ip addr`/`ip route`.
3. Disconnect `wlp1s0` → `iw dev wlp1s0 set 4addr on` → buat bridge NM
   `vmbr1` (IPv4 DHCP di bridge) → jadikan profil WiFi slave bridge →
   aktifkan bridge. Periksa `iw dev wlp1s0 info` masih `4addr: on` sesudah
   NM/wpa_supplicant connect; bila NM meresetnya, spike NM belum konklusif
   dan isolasi AP dilakukan dengan mode manual `wpa_supplicant`.
4. Bukti: tap uji di network-namespace sendiri di belakang `vmbr1`
   menjalankan DHCP dan harus memperoleh lease `192.168.1.x` dari
   `192.168.1.1`, lalu ping gateway/internet.
5. Rollback: hapus slave+bridge `vmbr1`, aktifkan lagi `SHANUM_4G`
   standalone. Otomatis bila langkah gagal / tak ada default route ±60 dtk.

## Bila spike lolos (permanen)

- Hook dispatcher NM `pre-up` untuk `set 4addr on` sebelum asosiasi.
- `allow vmbr1` di `/etc/qemu/bridge.conf` (agent non-root via
  `qemu-bridge-helper`); mode tap deterministik tetap butuh CAP_NET_ADMIN.
- Default NIC VM baru `vmbr0` → `vmbr1` di tiga titik di atas (global di
  kode, keputusan owner). Kolom DB `vm_nics.bridge DEFAULT 'vmbr0'` pada
  migrasi lama tidak diubah (insert selalu eksplisit dari `insertNIC`).
- Installer node produksi (`deploy/install.sh --bridge`, default `vmbr0`)
  tidak diubah dalam scope ini; node wired memakai `--bridge vmbr1`
  bila ingin selaras.

## Kriteria sukses spike

Driver melaporkan 4-address support; `4addr: on` bertahan setelah connect;
tap uji di belakang `vmbr1` memperoleh IP `192.168.1.x` dari router dan
terhubung ke internet; host tetap punya default route (via `vmbr1`).
