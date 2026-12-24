# API Pembuatan VM — OGPVE

Dokumentasi endpoint pembuatan VM (`POST /api/v1/vms`) beserta alur
pendukungnya: login, daftar storage/konten untuk `source_file_id`, start VM
via task, dan membaca info IP guest. Semua contoh memakai host dev
(`http://127.0.0.1:8080`); di node produksi ganti dengan base URL node
(installer default API di port `8006`).

- Pembuatan VM bersifat **sinkron**: API membuat baris VM + berkas disk
  fisik dalam request yang sama, lalu membalas `201` dengan detail VM.
  Status awal VM selalu **`stopped`** — menjalankan VM adalah operasi
  terpisah berupa task (`POST /api/v1/vms/{vmid}/actions/start` → `202`).
- VMID dialokasikan server mulai dari **100** (`max(vmid)+1`; VMID bekas
  dapat terpakai ulang bila VM nomor tertinggi dihapus).

## Autentikasi & privilege

| Hal | Ketentuan |
|---|---|
| Login | `POST /api/v1/auth/login` body `{"username":"...","password":"..."}` → cookie sesi. Alternatif: API token per-user (`Authorization: Bearer …`), tunduk RBAC yang sama. |
| Privilege create | **`VM.Allocate`** (administrator & operator; viewer ditolak) |
| Tanpa sesi | `401 unauthorized` — “sesi tidak valid atau kedaluwarsa” |
| Privilege kurang | `403 forbidden` — pesan menyebut privilege yang dibutuhkan |

```bash
BASE=http://127.0.0.1:8080
curl -s -c cookies.txt -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"<password>"}' $BASE/api/v1/auth/login
```

## Prasyarat

| Kebutuhan | Cara mendapatkan |
|---|---|
| `storage_id` disk | `GET /api/v1/storages` — hanya pool tipe `dir` yang didukung untuk disk VM |
| `source_file_id` (ISO / cloud image) | `GET /api/v1/storages/{id}/content` → daftar berkas (`kind: "iso"` untuk CD-ROM, `kind: "import"` untuk cloud image). Berkas masuk lewat upload/import URL di UI atau `POST /api/v1/storages/{id}/upload` |
| Bridge LAN (opsional) | Bridge harus **sudah ada di host** (halaman **Network** panel) agar guest mendapat IP LAN. Bila bridge bernama di NIC tidak ada di host, runtime start jatuh ke jaringan user-mode (NAT SLiRP, guest `10.0.2.15`) dengan peringatan di log task |

```bash
curl -s -b cookies.txt $BASE/api/v1/storages
curl -s -b cookies.txt "$BASE/api/v1/storages/1/content"
```

## Endpoint utama

```
POST /api/v1/vms
```

### Body request

Objek JSON (`NewVM`). Field **wajib**: `name`, `cores`, `memory_mb`.
Disk wajib bila ingin VM bisa boot; VM tanpa disk sah dibuat (tidak akan boot).

| Field | Tipe | Wajib | Validasi / arti |
|---|---|---|---|
| `name` | string | ya | Pola `^[A-Za-z0-9][A-Za-z0-9._-]*$`, unik per instance (duplikat → `409`) |
| `node_id` | string | tidak | Hostname node tujuan; kosong = lokal. Node harus ada & enabled; storage yang terikat node lain ditolak |
| `cores` | int | ya | 1..128 |
| `memory_mb` | int | ya | 128..2097152 |
| `machine_type` | string | tidak | `q35` \| `pc` \| `virt` (kosong = default runtime) |
| `bios` | string | tidak | `seabios` \| `ovmf` (kosong = default runtime) |
| `boot_order` | string | tidak | Maks 64 char; token dipisah `;` atau `,`: `disk`, `cdrom`, `network`, `scsi0`, `ide0`, `ide2`, `sata0`, `virtio0`, `net0`, `c`, `d`, `n`. Contoh: `"cdrom;disk"` |
| `firewall_enabled` | bool | tidak | Aktifkan firewall per-VM (aturan diatur via endpoint firewall terpisah) |
| `disks` | array | tidak* | Lihat tabel Disk |
| `nics` | array | tidak | Lihat tabel NIC |
| `cloudinit` | object | tidak | Lihat tabel Cloud-init |

#### Disk (`disks[]`)

| Field | Tipe | Wajib | Validasi / arti |
|---|---|---|---|
| `storage_id` | int | ya | `> 0`, harus ada dan bertipe `dir` |
| `bus` | string | tidak | `virtio` (default) \| `scsi` \| `ide` |
| `size_gb` | int | ya | 1..4096. Untuk disk **salinan impor** nilai ini diabaikan (ukuran sumber yang dipakai), tetapi field tetap divalidasi |
| `format` | string | tidak | `qcow2` (default) \| `raw`. Untuk impor tanpa format, format dideteksi dari magic bytes berkas sumber |
| `cache` | string | tidak | Mode cache QEMU, mis. `"none"` |
| `filename` | string | tidak | Kosong = dihitung server `disk-<bus><posisi>.<format>` (posisi per bus mulai 0). Terisi hanya untuk CD-ROM ISO |
| `readonly` | bool | tidak | `true` untuk CD-ROM ISO |
| `source_file_id` | int | tidak | ID berkas dari daftar konten storage. Dua perilaku: **(a)** disk biasa → berkas **disalin** menjadi isi awal disk (wajib `kind: "import"`); **(b)** `bus:"ide"` + `readonly:true` → **ditautkan langsung** sebagai CD-ROM (wajib `kind: "iso"`, storage mengikuti pemilik ISO, format dipaksa `raw`) |

#### NIC (`nics[]`)

| Field | Tipe | Wajib | Validasi / arti |
|---|---|---|---|
| `model` | string | tidak | Model virtio-net, mis. `"virtio-net-pci"` (default bila kosong) |
| `bridge` | string | tidak | Nama bridge host, pola `^[A-Za-z0-9][A-Za-z0-9_.-]*$` (mis. `vmbr0`, `vmbr1`). Kosong = `vmbr0` |
| `vlan_tag` | int | tidak | 0..4094; meneruskan VLAN 802.1Q dari bridge VLAN-aware |
| `mac` | string | tidak | Format `aa:bb:cc:dd:ee:ff`; kosong = digenerate QEMU |
| `hostfwd` | string | tidak | `"hostport:guestport[,…]"`, port 1..65535. **Hanya berarti di mode user (SLiRP)** — bind `127.0.0.1` host; diabaikan pada mode bridge/tap |

#### Cloud-init (`cloudinit`)

Objek boleh absen untuk disk kosong/manual. Bila ada, berlaku validasi:
`password` terisi mewajibkan `user`; `autoinstall: true` mewajibkan `user`.

| Field | Tipe | Arti |
|---|---|---|
| `user` | string | User pertama yang dibuat cloud-init (sudo tanpa password) |
| `password` | string | Kata sandi user pertama (plaintext, seperti Proxmox). Mengaktifkan `ssh_pwauth` bila terisi bersama `user` |
| `sshkeys` | string | Kunci publik SSH, satu kunci per baris |
| `ipconfig` | string | `"dhcp"` (default), gaya Proxmox `"ip=192.168.1.50/24,gw=192.168.1.1"`, atau YAML network-config mentah. DHCP polos sengaja tidak menimpa network-config bawaan image |
| `nameserver` | string | Daftar IP DNS, pisah koma/spasi |
| `dns_domain` | string | Domain pencarian DNS |
| `packages` | string | Paket apt yang dipasang cloud-init, satu paket per baris |
| `autoinstall` | bool | Blok autoinstall subiquity untuk install ISO tanpa pengawasan |

> **Default penting — VM dari image impor:** bila minimal satu disk bukan
> CD-ROM berasal dari berkas impor (`source_file_id` + bus ≠ `ide`), server
> menjamin `qemu-guest-agent` ada di daftar `packages` cloud-init: bila
> `cloudinit` absen, dibuatkan default `{ipconfig: "dhcp",
> packages: "qemu-guest-agent"}`; bila cloud-init eksplisit belum memuat
> paket itu, paket ditambahkan. Tanpa agent, info IP/hostname/OS guest
> tidak bisa dibaca panel. Disk kosong baru & CD-ROM ISO tidak terkena
> default ini.

## Contoh request

### 1) Disk kosong baru

```bash
curl -s -b cookies.txt -H 'Content-Type: application/json' \
  -d '{
    "name": "vm-baru",
    "cores": 1,
    "memory_mb": 2048,
    "bios": "seabios",
    "boot_order": "disk",
    "disks": [{"storage_id": 1, "bus": "virtio", "size_gb": 8, "format": "qcow2"}],
    "nics": [{"bridge": "vmbr0"}]
  }' $BASE/api/v1/vms
```

### 2) Cloud image impor (paling umum)

`source_file_id` menunjuk cloud image hasil import. Tanpa objek
`cloudinit`, default guest-agent pada catatan di atas yang berlaku:

```bash
curl -s -b cookies.txt -H 'Content-Type: application/json' \
  -d '{
    "name": "vm-cloud",
    "cores": 2,
    "memory_mb": 2048,
    "machine_type": "q35",
    "bios": "seabios",
    "boot_order": "disk",
    "disks": [{"storage_id": 1, "bus": "virtio", "size_gb": 4, "format": "qcow2",
               "cache": "none", "source_file_id": 5}],
    "nics": [{"model": "virtio-net-pci", "bridge": "vmbr1"}]
  }' $BASE/api/v1/vms
```

Dengan cloud-init eksplisit (user + kunci SSH sendiri):

```bash
curl -s -b cookies.txt -H 'Content-Type: application/json' \
  -d '{
    "name": "vm-cloud",
    "cores": 2,
    "memory_mb": 2048,
    "disks": [{"storage_id": 1, "bus": "virtio", "size_gb": 4, "format": "qcow2",
               "source_file_id": 5}],
    "nics": [{"bridge": "vmbr1"}],
    "cloudinit": {
      "user": "ubuntu",
      "sshkeys": "ssh-ed25519 AAAA...",
      "ipconfig": "dhcp",
      "packages": "qemu-guest-agent"
    }
  }' $BASE/api/v1/vms
```

### 3) Install dari ISO (CD-ROM + autoinstall)

```bash
curl -s -b cookies.txt -H 'Content-Type: application/json' \
  -d '{
    "name": "vm-iso",
    "cores": 2,
    "memory_mb": 4096,
    "bios": "ovmf",
    "boot_order": "cdrom;disk",
    "disks": [
      {"storage_id": 1, "bus": "virtio", "size_gb": 20, "format": "qcow2"},
      {"storage_id": 1, "bus": "ide", "size_gb": 1, "format": "raw",
       "readonly": true, "source_file_id": 4}
    ],
    "nics": [{"bridge": "vmbr0"}],
    "cloudinit": {
      "user": "ubuntu",
      "password": "password-anda-yang-kuat",
      "autoinstall": true,
      "ipconfig": "dhcp",
      "packages": "qemu-guest-agent"
    }
  }' $BASE/api/v1/vms
```

`source_file_id: 4` pada contoh di atas adalah ID konten `kind: "iso"`;
`storage_id` pada disk CD-ROM akan mengikuti pemilik berkas ISO secara
otomatis di server.

## Respons `201` (ringkas)

```json
{
  "vm": {
    "id": 37,
    "vmid": 100,
    "name": "vm-cloud",
    "node_id": "",
    "status": "stopped",
    "cores": 2,
    "memory_mb": 2048,
    "machine_type": "q35",
    "bios": "seabios",
    "boot_order": "disk",
    "template": false,
    "firewall_enabled": false,
    "user_id": 1,
    "created_at": "2026-12-23 08:41:39",
    "updated_at": "2026-12-23 08:41:39"
  },
  "disks": [
    {
      "id": 50,
      "vm_id": 37,
      "storage_id": 1,
      "bus": "virtio",
      "position": 0,
      "size_gb": 4,
      "format": "qcow2",
      "filename": "disk-virtio0.qcow2",
      "cache": "none",
      "readonly": false,
      "source_file_id": 5
    }
  ],
  "nics": [
    {"id": 38, "vm_id": 37, "model": "virtio-net-pci", "bridge": "vmbr1", "mac": ""}
  ],
  "cloudinit": {
    "vm_id": 37,
    "user": "",
    "password": "",
    "sshkeys": "",
    "ipconfig": "dhcp",
    "nameserver": "",
    "dns_domain": "",
    "packages": "qemu-guest-agent"
  }
}
```

Berkas disk fisik dibuat pada saat request ini, di
`<path storage>/images/<vmid>/<filename>` — untuk image impor, isi
salinan mengikuti ukuran virtual berkas sumber asal. Pembuatan gagal di
tengah jalan membuat VM **di-rollback penuh** (baris DB dan berkas yang
sudah terlanjur dibuat dihapus).

## Setelah dibuat: start & cek IP guest

Pembuatan tidak menjalankan VM. Jalankan via task:

```bash
# Enqueue start → 202 + task
curl -s -b cookies.txt -X POST $BASE/api/v1/vms/100/actions/start

# Pantau task sampai status success/error/cancelled
curl -s -b cookies.txt $BASE/api/v1/tasks/<task_id>
curl -s -b cookies.txt $BASE/api/v1/tasks/<task_id>/log
```

Detailnya tersedia di `GET /api/v1/vms/{vmid}`. Info IP dibaca dari
`qemu-guest-agent` di dalam guest (di-cache collector agent):

```bash
curl -s -b cookies.txt $BASE/api/v1/vms/100/guest-info
```

```json
{
  "vmid": 100,
  "available": true,
  "hostname": "vm-cloud",
  "os_name": "Ubuntu 24.04.5 LTS",
  "updated_at": "2026-12-23 08:45:00",
  "interfaces": [
    {"name": "lo", "mac": "00:00:00:00:00:00", "ips": []},
    {"name": "enp0s4", "mac": "52:54:00:12:34:56",
     "ips": ["192.168.1.9", "fe80::5054:ff:fe12:3456"]}
  ]
}
```

Bila `available: false`, guest-agent tidak merespons (belum terpasang/
belum jalan di guest) — IP guest akan tampil “(guest-agent belum
merespons)” di panel. Pada mode jaringan user (bridge tidak ada di host),
alamat guest adalah `10.0.2.15` khas SLiRP.

## Daftar error

Format error seluruh API: `{"error":{"code":"…","message":"…"}}`.

| Status | `code` | Kapan terjadi |
|---|---|---|
| 400 | `bad_request` | Body JSON tidak valid; validasi field (nama/cores/memori/bios/machine/boot_order/disk/NIC); `storage_id` tidak ditemukan; `source_file_id` tidak ditemukan atau `kind` berkas tidak cocok (ISO wajib `kind: "iso"`, salinan impor wajib `kind: "import"`); `node_id` tidak ditemukan / node nonaktif; sandi cloud-init tanpa user; autoinstall tanpa user |
| 400 | `unsupported_type` | Storage tujuan disk bukan tipe `dir` |
| 400 | `storage_node_mismatch` | Storage terikat node lain sedangkan VM memilih node berbeda |
| 401 | `unauthorized` | Sesi/API token tidak valid atau kedaluwarsa |
| 403 | `forbidden` | Role tidak memiliki `VM.Allocate` pada path ini |
| 409 | `already_exists` | `name` VM sudah dipakai |
| 500 | `disk_create_failed` | Gagal membuat berkas disk fisik di storage (VM sudah di-rollback) |
| 500 | `internal` | Gagal membaca/membuat data (lihat log server) |

## Catatan

- Request create **sinkron**: menyalin cloud image besar atau membuat
  disk besar membutuhkan waktu — beri timeout klien yang memadai.
- Mengubah NIC/disk VM yang sudah jadi memakai endpoint terpisah
  (`POST`/`DELETE /api/v1/vms/{vmid}/nics[/{nicId}]`, disk, dst.);
  mengubah konfigurasi dasar + cloud-init lewat `PUT /api/v1/vms/{vmid}`.
- Menghapus VM yang masih running ditolak API (hentikan dulu), agar
  proses QEMU tidak menjadi yatim.
