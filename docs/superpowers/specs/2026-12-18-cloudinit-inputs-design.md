# Desain: Input Cloud-Init Lengkap pada Pembuatan VM

Tanggal: 2026-12-18
Status: menunggu approval pemilik repo

## Intent

Tab "Jaringan & Cloud-Init" pada modal Buat VM hari ini hanya mengisi
`packages` yang fungsional; `user`, `sshkeys`, `ipconfig`, dan `nameserver`
selalu dikirim sebagai string kosong. Akibatnya VM hasil instalasi ISO tidak
punya user login, kunci SSH, password, jaringan statis, atau DNS khusus
bawaan panel. Fitur ini menambah input nyata untuk: **user, kata sandi,
kunci publik SSH, konfigurasi jaringan, server DNS, dan domain DNS**.

## Keadaan sekarang

- Backend sudah menyimpan `user`, `sshkeys` (satu kunci per baris),
  `ipconfig`, `nameserver` (daftar IP DNS pisah koma/spasi), dan `packages`
  pada tabel `vm_cloudinit`, dan me-render-nya ke user-data/network-config
  (paket `internal/cloudinit`).
- Password dan DNS domain (search) **tidak ada** di skema DB maupun
  generator. `ipconfig` hari ini adalah YAML network-config mentah yang
  diteruskan apa adanya, atau `"dhcp"`.

## Pendekatan yang dipilih

### A. Backend terstruktur (dipilih)

Field UI terpisah; frontend merakit `ipconfig` menjadi string gaya Proxmox
`ip=<alamat>/<prefix>,gw=<gateway>` yang disimpan di kolom yang ada.
Backend mem-parsing format itu dan men-generate netplan v2 (termasuk
`search:` dari kolom baru `dns_domain`). Password mendapat kolom baru dan
dirender backend. Data tersimpan terbaca manusia dan bisa diaudit/diedit
API di kemudian hari. Harga: migrasi + perubahan generator + test.

### B. Frontend merakit YAML (ditolak)

UI menyusun YAML network-config lengkap ke kolom `ipconfig` mentah.
Lebih cepat, tetapi YAML mentah di DB sulit diedit ulang dari UI nanti dan
logika jaringan tersebar di frontend.

## Desain

### Frontend — tab "Jaringan & Cloud-Init" pada modal Buat VM

Field baru (semua opsional kecuali dinyatakan lain):

| Field | Kontrol | Nilai |
|---|---|---|
| User cloud-init | input teks | `cloudinit.user` |
| Kata sandi | input password (toggle tampil) | `cloudinit.password` |
| Kunci publik SSH | textarea, satu kunci per baris | `cloudinit.sshkeys` |
| Mode jaringan | select DHCP / Statis | menentukan `ipconfig` |
| IP + prefix (statis) | input, contoh `10.0.0.5/24` | bagian `ip=` |
| Gateway (statis) | input | bagian `gw=` (boleh kosong) |
| Server DNS | input teks, pisah koma/spasi | `cloudinit.nameserver` |
| Domain DNS | input teks, contoh `example.local` | `cloudinit.dns_domain` |
| Bridge, Firewall, Paket | sudah ada (paket menjadi textarea) | seperti sekarang |

Aturan perakitan payload:

- Mode statis: `ipconfig = "ip=<ip>,gw=<gw>"` (bagian `gw=` dihilangkan bila
  gateway kosong). Validasi ringan di frontend: mode statis wajib IP
  berisi `/`; bila tidak, SweetAlert error dan modal tetap terbuka.
- Mode DHCP: `ipconfig = "dhcp"`.
- Objek `cloudinit` hanya dikirim bila ada field cloud-init yang terisi
  (perilaku lama dipertahankan untuk kasus kosong).

### Backend — migrasi dan penyimpanan

- Migrasi `0021_cloudinit_password_dns.sql`:
  `ALTER TABLE vm_cloudinit ADD COLUMN password TEXT NOT NULL DEFAULT ''`
  dan `ADD COLUMN dns_domain TEXT NOT NULL DEFAULT ''`.
- `db.VMCloudInit` tambah `Password` dan `DNSDomain` (tag json
  `password`/`dns_domain`); semua INSERT/SELECT/UPSERT di `db/vm.go`
  diperbarui, termasuk salinan pada clone di `db/snapshot.go`.
- Backup/restore tidak perlu kode baru: metadata backup membawa struct
  `db.VMCloudInit` apa adanya, sehingga password dan domain ikut terbawa.

### Backend — rendering (`internal/cloudinit`)

- User-data: bila `password` terisi, tulis `password: <nilai>` dan
  `expire: false` pada user pertama, serta `ssh_pwauth: true` di tingkat
  atas agar login SSH dengan password diizinkan. Nilai disanitasi seperti
  field lain (baris baru dibuang; spasi di ujung kata sandi ikut terpotong —
  dicatat sebagai batasan sadar).
- Network-config, urutan keputusan:
  1. `ipconfig` berisi `=` → parse pasangan `k=v`; hasilkan netplan v2
     dengan match `e*`: `dhcp4` dari mode, `addresses: [ip]` dan
     `gateway4: gw` bila statis, `nameservers.addresses` dari
     `nameserver`, `nameservers.search: [dns_domain]` bila terisi.
     Pasangan tak dikenal diabaikan; tanpa `ip=` berarti DHCP.
  2. `ipconfig` non-kosong tanpa `=` → passthrough YAML seperti sekarang
     (kompatibilitas mundur untuk klien API lama).
  3. `ipconfig` kosong/`"dhcp"` → perilaku sekarang (DHCP polos tanpa
     berkas network-config bila nameserver kosong), ditambah: bila
     `dns_domain` terisi (sendiri atau bersama nameserver), tetap hasilkan
     network-config DHCP dengan `nameservers` sesuai isiannya.

### Keamanan

Password disimpan plaintext di SQLite dan disuntikkan ke ISO cloud-init
(sama seperti Proxmox). UI memberi catatan kecil di bawah field sandi.
Tidak ada hashing di sisi browser.

## Bukan tujuan

- Mengedit cloud-init dari panel detail VM setelah dibuat (endpoint update
  API sudah ada; UI menyusul sebagai fitur terpisah).
- Banyak user, editor YAML mentah, atau password ter-hash dari input.

## Verifikasi

- `internal/cloudinit`: test render untuk password (+`ssh_pwauth` +
  `expire`), `ipconfig` gaya `ip=...,gw=...` menjadi netplan statis
  lengkap dengan nameserver+search, DHCP+domain saja tetap menghasilkan
  network-config, dan passthrough YAML lama tidak berubah.
- `go test ./...` dan typecheck/build frontend.
- Uji live: buat VM uji lewat modal dengan user+kunci+sandi+statis+DNS,
  cek argumen/user-data, boot singkat, lalu hapus VM uji.

## Risiko

- Image guest tanpa cloud-init tidak akan memakai isian ini (perilaku
  existing, bukan regresi).
- Kata sandi dengan spasi di awal/akhir terpotong sanitasi YAML.
