# Desain: Konfigurasi Bridge dari UI Panel (NM v1)

Tanggal: 2026-12-23 · Status: pendekatan disetujui owner (A: backend NM dulu)

## Intent

Halaman Network panel OGPVE dapat membuat dan menghapus bridge Linux
(pola Proxmox: beri nama bridge, pilih port fisik dari interface host yang
tersedia — Ethernet `eno*`/`enp*` di server atau Wi-Fi `wlp*` di host dev —
lalu Apply), dijalankan sebagai task agent yang teramati lognya dan
rollback otomatis bila gagal. Tujuannya jalur utama konfigurasi bridge
host dev ini (`vmbr1` + `wlp1s0`) berpindah dari script manual
`scripts/dev-vmbr1-wifi.sh` ke UI; script itu tetap ada sebagai diagnostik.

## Fakta terverifikasi

- Halaman Network saat ini read-only (`web/src/views/NetworksView.vue:111`
  footer: manajemen bridge di luar OGPVE). `GET /api/v1/networks`
  (`PrivSysAudit`) → agent `GET /v1/networks` menampilkan bridge + VLAN +
  VM pemakai (merge DB). Belum ada inventaris interface kandidat port.
- Pola mutasi OGPVE: API membuat task (202) → worker agent mengklaim →
  log/progress ke DB → UI Tasks. Contoh: `node.inventory.refresh`
  (`internal/api/api.go`, handler di `cmd/ogpve-agent/main.go`).
- Belum ada privilege jaringan; konvensi penamaan `VM.Allocate`,
  `User.Modify`, dst (`internal/authz/authz.go`). Administrator wildcard.
- Agent produksi: user `ogpve`, `AmbientCapabilities=CAP_NET_ADMIN`,
  `ProtectSystem=full`, tanpa hak polkit NM (`deploy/systemd/ogpve-agent.service`).
  Agent dev di host ini: user biasa `origrata` tanpa sudo tanpa password.
  Konsekuensi: `nmcli`/`iw` dari agent dapat ditolak polkit/kapabilitas —
  task harus mencatat error apa adanya, tidak menyembunyikan.
- Host dev: elementary OS 8.1 (Ubuntu 24.04), NM 1.46 memegang `wlp1s0`
  (Intel 9260, profil `SHANUM_4G` aktif, IP `192.168.1.66/24`); `enp2s0f0`
  DOWN/NO-CARRIER. `iw` belum terpasang (kandidat apt tersedia).
- Jalur spike manual yang sama sudah dirancang & script-nya ada
  (`scripts/dev-vmbr1-wifi.sh`: backup profil NM, `iw set 4addr on`,
  bridge NM `vmbr1`, uji tap-di-netns dapat lease router). Fitur UI
  mengangkat langkah yang sama ke Go (`internal/hostnet`) dengan runner
  yang bisa di-fake untuk unit test, pola `runNetCmd`/`CommandRunner` lama.

## Goals / Non-goals

**Goals v1**

1. Inventaris interface host di `GET /api/v1/networks`: semua interface
   non-loopback dengan nama, jenis (`ethernet`/`wireless`/`bridge`/lain),
   MAC, operstate, alamat IPv4, dan untuk wireless: SSID terhubung +
   nama profil NM aktif bila ada. Ditambah `backend`
   (`networkmanager`/`netplan`/`unknown`) dan bridge existing tetap seperti
   sekarang (kontrak lama tidak berubah bentuk).
2. UI halaman Network: tabel Interfaces, form **Buat Bridge** (nama
   `vmbr\d+`, dropdown port hanya interface ethernet/wireless yang bukan
   port bridge lain, checkbox VLAN-aware, IPv4 = DHCP tetap di v1),
   modal konfirmasi ringkasan + peringatan bila port memegang IP host,
   tombol **Hapus** per bridge (tertahan API bila VM masih memakai),
   status task terpantau sampai selesai/gagal lalu daftar dimuat ulang.
3. API: `POST /api/v1/networks/bridges` dan
   `DELETE /api/v1/networks/bridges/{name}` → 202 task
   `network.bridge.create` / `network.bridge.delete`, privilege baru
   `Network.Modify` (administrator saja; operator sengaja tidak).
4. Agent `internal/hostnet` (backend NM): preflight → buat koneksi bridge
   NM → port jadi slave → khusus Wi-Fi aktifkan 4addr + dispatcher NM
   persisten → verifikasi. Kegagalan sesudah mutasi = rollback profil
   standalone + alasan di log task.
5. Khusus Wi-Fi, task create hanya sukses bila tap uji di network-namespace
   sendiri di belakang bridge memperoleh lease DHCP router dan ping
   gateway — bukti AP meneruskan MAC asing (4addr/WDS), persis kriteria
   spike manual. Ethernet tidak mensyaratkan lease (port bisa tanpa DHCP).
6. Unit test untuk parsing inventaris, sekuens perintah NM/ethernet+Wi-Fi
   (fake runner), cabang gagal→rollback, guard hapus-bridge-dipakai-VM,
   dan penolakan privilege. Build Go + typecheck/build Vue hijau.

**Non-goals v1 (eksplisit)**

- Backend netplan/systemd-networkd untuk node Ubuntu 26.04 produksi.
  Di node non-NM, Apply menjawab error jelas "backend … belum didukung"
  dan daftar interface tetap tampil.
- IPv4 statis/gateway/DNS di form, IPv6, bond/VLAN trunking uplink,
  edit bridge yang sudah ada (hapus + buat ulang).
- Input SSID/password Wi-Fi baru: Wi-Fi v1 hanya memakai profil NM yang
  sudah ada & aktif pada interface itu. Password tidak pernah masuk
  params task/DB/log.
- Perizinan agent (polkit rule / unit khusus) agar agent non-root bisa
  `nmcli` di semua host. Bila live smoke menemui penolakan izin, itu
  dilaporkan apa adanya sebagai follow-up terpisah.
- Mengubah default bridge VM baru (`vmbr0`→`vmbr1`) — keputusan terpisah,
  tetap digerbang keberhasilan bridge Wi-Fi sungguhan (Task 3 rencana
  `2026-12-23-vmbr1-wireless-plan.md`).

## Pendekatan

- **A. Backend NM dulu dengan interface driver (dipilih owner).**
  Inventaris di semua node; konfigurasi aktual hanya NM. `internal/hostnet`
  mengekspos operasi tingkat tugas autentik (create/delete bridge) di
  atas runner perintah yang dapat di-fake; backend netplan dapat ditambah
  sebagai implementasi lain tanpa mengubah API/UI.
- **B. NM + netplan sekaligus (ditolak untuk v1).** Backend netplan tidak
  dapat diuji di host ini (tidak ada node 26.04); kesalahan netplan
  jarak jauh bisa memutus manajemen tanpa rollback UI yang teruji.
- **C. `ip link` ephemeral tanpa persistensi (ditolak).** Hilang saat
  reboot dan bertabrakan dengan NM yang tetap mengelola interface.

## Kontrak detail

### Agent — inventaris (`internal/nodeinfo/networks.go`, diperluas)

`NetworksInfo` ditambah `interfaces` + `backend`; bentuk `bridges` lama
tetap. Koleksi prinsip never-crash seperti sekarang (error → field kosong,
agent tidak mati):

- `ip -j link show` → ifname, operstate, address (MAC), kind bila ada.
- Jenis: `bridge` bila `linkinfo.info_kind == "bridge"`; `wireless` bila
  `/sys/class/net/<name>/phy80211` ada; `ethernet` bila device fisik
  (bukan virtual: tunai `device` symlink ke PCI/USB dst.); selain itu
  `other` (tap/docker/veth/dll. — tetap tampil, tidak bisa dipilih port).
- `ip -j addr show` → alamat IPv4 per interface (host/24 dsb.).
- Wireless terhubung: dari `nmcli -t -f DEVICE,TYPE,STATE,CONNECTION device`
  bila nmcli ada → nama profil aktif + SSID dari profil itu
  (`nmcli -t -f 802-11-wireless.ssid connection show <profil>`); kegagalan
  → kosong, bukan fatal. Backend: `networkmanager` bila `nmcli general
  status` melaporkan running; else `netplan` bila `/etc/netplan/*.yaml`
  ada; else `unknown`.
- Setiap interface juga melaporkan `bridge_port_of` (nama bridge yang
  memuatnya, dari data `bridge vlan show` yang sudah dikumpulkan) agar UI
  menonaktifkan port yang sudah dipakai.

### Agent — eksekusi (`internal/hostnet`, baru)

Runner dapat disuntik (pola `CommandRunner` hypervisor). Fungsi tingkat
task menerima logger `Logf(level, format, args)` dari task context.

`Create(ctx, req{Name, Port, VLANAware})`:

1. Preflight tanpa mutasi: nmcli ada & NM running (selain itu error
   "backend bukan NetworkManager — konfigurasi dari UI belum didukung");
   nama cocok `^vmbr[0-9]+$` dan belum ada bridge bernama itu; port ada
   di inventaris, jenis ethernet/wireless, belum port bridge lain;
   untuk wireless: `iw` ada, profil NM aktif pada port ada (bila tidak,
   error jelas), catat profil asli untuk rollback; untuk ethernet
   tanpa profil: boleh, slave dibuat baru bernama `<bridge>-<port>`.
2. Backup teks profil yang akan diubah ke log task (nama profil saja,
   tidak ada secret) — rollback mengandalkan modifikasi terbalik.
3. Wi-Fi: disconnect port, `iw dev <port> set 4addr on` (gagal → abort
   sebelum mutasi bridge).
4. Buat koneksi bridge NM (`ipv4.method auto`, `ipv6.method ignore`,
   `bridge.stp no`, `bridge.vlan-filtering` sesuai checkbox) dan
   jadikan profil port slave (`connection.master`/`.slave-type bridge`;
   profil baru khusus ethernet-tanpa-profil). Aktifkan bridge.
5. Verifikasi (poll ±60 dtk): bridge aktif; Wi-Fi wajib default route via
   bridge + `iw dev info` tetap `4addr: on` + uji tap-netns DHCP/ping
   gateway lolos; Ethernet cukup bridge aktif + port ter-slave (tanpa
   carrier/lease hanya warning di log, bukan gagal).
6. Sukses Wi-Fi: pasang dispatcher NM
   `/etc/NetworkManager/dispatcher.d/90-ogpve-wifi-4addr` (pre-up →
   `iw dev <port> set 4addr on`; berisi nama port, tanpa secret).
   `allow <bridge>` ditambahkan ke `/etc/qemu/bridge.conf` untuk
   bridge yang dibuat UI (agar agent non-root bisa QEMU bridge-helper),
   untuk semua port jenis.
7. Gagal kapan pun sesudah langkah 3: rollback — lepas slave, aktifkan
   ulang profil asli standalone, hapus koneksi bridge baru, verifikasi
   route kembali (best-effort, semua dicatat di log).

`Delete(ctx, req{Name})`:

1. Preflight: bridge adalah koneksi bridge NM (bukan netplan) dan tidak
   ada di daftar pemakaian VM (diperiksa juga di API, lihat bawah).
2. Lepas semua port slave-nya (aktifkan kembali profil aslinya bila ada),
   hapus koneksi bridge, cabut entri dispatcher bila port Wi-Fi-nya
   dirilis, hapus baris `allow` baru khusus di `bridge.conf` bila hanya
   dibuat untuk bridge ini. Log tiap langkah.

Izin: semua perintah via runner; kegagalan polkit/kapabilitas muncul
verbatim di log task (Output digabung, 2000 char pertama).

### API

- `GET /api/v1/networks` — kontrak diperluas (di atas), tetap
  `PrivSysAudit`, merge VM-usage sama seperti sekarang.
- `POST /api/v1/networks/bridges` — `requirePrivilege(Network.Modify)`.
  Body `{name, port, vlan_aware}` divalidasi bentuknya (nama regex,
  port string aman tanpa spasi/`/`, vlan_aware bool). Membuat task
  `network.bridge.create` params `{name, port, vlan_aware}` +
  `node_id` node lokal, balas 202 `{task_id}`. Body tidak dikenal → 400.
- `DELETE /api/v1/networks/bridges/{name}` — `Network.Modify`. Sebelum
  enqueue: bila `ListVMNICUsage` memuat nama itu → 409 dengan pesan
  berisi vmid VM pemakai. Nama tidak cocok regex → 400.
- Audit: ikuti mekanisme audit mutasi yang sudah ada di handler sejenis
  bila ada titik tunggalnya; minimal task itu sendiri tercatat di DB
  seperti mutasi lain.

### UI (`web/src/views/NetworksView.vue`, `web/src/api/client.ts`)

- Tipe: `InterfaceInfo`, `NetworksResponse` (+`interfaces`, `backend`),
  payload create bridge.
- Toolbar: tombol **Buat Bridge** (nonaktif bila `backend != networkmanager`
  dengan tooltip/alert "backend … belum didukung untuk konfigurasi UI"),
  Muat ulang tetap ada.
- Modal form: nama (default otomatis: `vmbr1` bila bebas, else `vmbr0`,
  else kosong untuk diisi), select port berlabel
  `wlp1s0 · Wi-Fi · SHANUM_4G` / `enp2s0f0 · Ethernet · link down`
  (port yang sudah jadi bridge port tampil disabled dengan keterangan),
  checkbox VLAN-aware, catatan DHCP. Submit → modal konfirmasi: ringkasan
  + peringatan merah khusus Wi-Fi (butuh 4addr/AP) dan bila port
  memegang alamat IPv4 host (IP pindah ke bridge).
- Setelah enqueue: tampilkan `task_id`, polling `GET /tasks/{id}` tiap
  2 dtk sampai terminal (maks ±90 dtk); sukses → muat ulang daftar +
  alert sukses; gagal → alert error berisi pesan task terakhir. Tombol
  Hapus per baris bridge melakukan POST DELETE yang sama.
- Akses UI: tombol form/hapus hanya dirender untuk role yang memiliki
  `Network.Modify` bila info role tersedia di pola halaman lain; bila
  tidak ada pola yang jelas, tombol tetap tampil dan API menolak 403
  yang ditampilkan sebagai error (builder menentukan dari pola Views
  yang sudah ada — keputusan builder, bukan owner).

## Risiko & mitigasi

- Agent tanpa izin NM/polkit → task gagal di preflight/langkah awal
  dengan error verbatim; tidak ada setengah mutasi karena rollback.
  Live smoke di host dev akan mengungkap ini; follow-up polkit terpisah.
- AP menolak MAC VM meski driver mendukung 4addr → uji tap-netns wajib
  pada create Wi-Fi; task FAIL + rollback, fallback desain NAT B tetap sisa.
- Bridge pada interface manajemen memutus panel → modal konfirmasi +
  rollback otomatis + host dev diakses lokal.
- `ProtectSystem=full` produksi membuat dispatcher/bridge.conf tak
  tertulis → tercatat di log sebagai kegagalan langkah itu (langkah
  dispatcher/ACL adalah bagian dari verifikasi, bukan diam-diam dilewati).

## Verifikasi

- Unit: inventaris (fixture `ip -j` ethernet up/down, wireless via sysfs
  tmp, bridge port mapping, nmcli absen → profil kosong), hostnet create
  ethernet sukses, create Wi-Fi sukses, Wi-Fi tanpa `iw`, `4addr` ditolak,
  tap-test gagal → urutan rollback, delete sukses, API 403/409/400.
- `go test ./...` terarah paket terkait + `gofmt`/`go vet` pola repo.
- Vue: `npm run build` (atau typecheck sesuai Makefile) hijau.
- Live smoke (host dev): rebuild agent+API, `GET /v1/networks` agent
  memuat `wlp1s0`/`enp2s0f0`; buat `vmbr1` via API/UI sebagai admin —
  lapor apa adanya bila polkit menolak (jangan klaim sukses).
