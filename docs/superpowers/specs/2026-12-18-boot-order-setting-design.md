# Desain: Pengaturan Boot Order VM

Tanggal: 2026-12-18
Status: disetujui pemilik repo

## Intent

Boot order VM hari ini dihardcode frontend saat pembuatan (`disk`, atau
`cdrom;disk` bila ISO instalasi dipilih) dan hanya tampil sebagai teks
mentah di panel detail. Pengguna tidak bisa memilih urutan boot, misalnya
boot dari CD-ROM saja saat instalasi atau kembali ke disk setelah instalasi
selesai tanpa membuat VM baru. Fitur ini menambah pilihan boot order saat
pembuatan VM dan pengeditan langsung dari panel detail.

## Keadaan sekarang

- Backend sudah mendukung: kolom `vms.boot_order`, endpoint
  `PUT /api/v1/vms/{vmid}` menerima `boot_order` baru, dan generator QEMU
  memetakan token `disk|cdrom|network` (dan gaya lama `scsi0;ide2;net0`)
  menjadi huruf `-boot order=`.
- Frontend belum punya method client untuk update config, dan tidak ada
  kontrol boot order di mana pun.
- `validateVMConfig` saat ini hanya memeriksa panjang `boot_order` (≤64),
  sehingga string sampah dari API lolos dan diam-diam menghasilkan urutan
  boot kosong di QEMU.

## Pendekatan

### A. Select terstruktur (dipilih)

Dropdown berisi urutan yang sudah diformat sebagai label manusiawi:

| Label | Nilai `boot_order` | Huruf QEMU |
|---|---|---|
| Disk saja | `disk` | c |
| CD-ROM saja | `cdrom` | d |
| CD-ROM lalu Disk | `cdrom;disk` | dc |
| Disk lalu CD-ROM | `disk;cdrom` | cd |
| Network saja | `network` | n |

Dipilih karena sesuai token yang benar-benar dipahami generator, tidak
mungkin typo, dan nilai lama di luar daftar tetap bisa ditampilkan sebagai
opsi dinamis di panel detail.

### B. Input teks bebas (ditolak)

Pengguna mengetik string token sendiri. Fleksibel untuk urutan eksotis,
tetapi typo menghasilkan boot yang gagal diam-diam — kegagalan persis yang
sudah ada hari ini untuk pemanggil API mentah.

## Desain

### Frontend — modal Buat VM (tab Umum)

- Field baru "Boot order" (select di atas) di samping BIOS.
- Default mengikuti ISO: bila ISO instalasi dipilih dan pengguna belum
  menyentuh select, nilai efektif adalah `cdrom;disk`; tanpa ISO efektif
  `disk`. Begitu pengguna mengubah select, pilihan manualnya dipakai apa
  adanya (flag touched; reset setelah sukses bersama field lain).
- Payload create memakai nilai efektif, menggantikan logika hardcode
  sekarang (`bootOrder = 'cdrom;disk'` saat ISO ada).

### Frontend — panel detail VM

- Baris Boot pada deskripsi diganti select inline dengan opsi yang sama.
  Nilai tersimpan saat ini dipetakan ke opsi; nilai di luar daftar
  (mis. warisan `scsi0;net0`) ditampilkan sebagai opsi dinamis berlabel
  nilai itu sendiri.
- Saat diganti: panggil method client baru `updateVMConfig(vmid, payload)`
  (`PUT /api/v1/vms/{vmid}`) dengan konfigurasi penuh dari VM terpilih
  (nama, cores, memori, machine_type, bios, firewall) dan `boot_order`
  baru; `cloudinit` tidak dikirim sehingga tidak tersentuh.
- Sukses: toast "Boot order disimpan. Berlaku saat VM start berikutnya."
  lalu muat ulang detail. Gagal: toast error dan select kembali ke nilai
  tersimpan (muat ulang detail).

### Backend — validasi token

- `validateVMConfig` memvalidasi `boot_order` bila terisi: pisah dengan
  `;`/`,` , trim, huruf kecil; setiap token wajib salah satu dari
  `disk, cdrom, network, scsi0, ide0, ide2, sata0, virtio0, net0` atau
  satu huruf `c|d|n`. Di luar itu tolak 400. String kosong tetap lolos
  (DB mengisi default `disk`).

## Bukan tujuan

- Daftar perangkat boot bebas-urutan (drag & drop) atau pemilihan disk
  spesifik per perangkat.
- Menjadwalkan restart otomatis setelah perubahan.

## Verifikasi

- Backend: test unit `validateVMConfig` untuk token valid
  (`cdrom;disk`, `disk`, `network`, `scsi0;net0`) dan invalid (`floppy`,
  `disk;ngawur`, `a=b`, `disk;;cdrom`, `dc` — huruf ganda bukan token sah;
  lihat bagian Desain: satu huruf `c|d|n` per token).
- Frontend: typecheck/build; uji live Playwright — default modal mengikuti
  pilihan ISO, ubah manual dihormati, dan perubahan di panel detail
  tersimpan (diverifikasi GET detail) lalu dikembalikan seperti semula bila
  VM uji dipakai untuk itu.
