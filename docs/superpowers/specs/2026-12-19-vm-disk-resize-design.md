# Desain: Resize Disk VM (Perbesar Ukuran)

**Tanggal:** 2026-12-19
**Status:** pendekatan disetujui pemilik repo (opsi A — per-disk, hanya membesar, VM berhenti)

## Intent & Why

Pengguna ingin mengatur ukuran disk VM setelah dibuat — contoh nyata: disk VM 100 saat ini 10 GB dan perlu menjadi 20 GB tanpa membuat ulang VM. Saat ini tidak ada jalur mengubah ukuran disk (hanya tambah/hapus disk). Resize adalah operasi provisioning standar; tanpa itu pengguna harus membuat VM baru atau mengutak-atik berkas disk manual di host.

## Goals

- Endpoint API mengubah `size_gb` satu disk VM ke nilai absolut yang lebih besar (mis. 20), dengan berkas fisik benar-benar diperbesar.
- UI panel detail VM: aksi "Ubah ukuran" per disk dengan input ukuran baru; hanya aktif saat VM berhenti.
- Kegagalan di tengah jalan tidak meninggalkan DB dan berkas tidak konsisten.

## Non-goals

- Menyusutkan disk (berisiko korupsi bila filesystem guest lebih besar dari ukuran baru).
- Resize online saat VM berjalan.
- Menumbuhkan partisi/filesystem di dalam guest secara otomatis (tetap manual via `growpart`/`resize2fs`/`xfs_growfs` di guest; UI memberi catatan).

## Anti-goals

- Mengubah ukuran saat QEMU memegang lock berkas (resize berkas in-use dapat gagal parsial atau korup).
- Mengubah `size_gb` di DB tanpa berkas fisik benar-benar berubah (drift ukuran tampak vs nyata).

## Constraints (temuan recon 2026-12-19)

- Endpoint disk existing: `POST /vms/{vmid}/disks` (tambah, sinkron di API) dan `DELETE /vms/{vmid}/disks/{diskId}` (hapus), privilege `PrivVMConfigDisk`. Tidak ada resize di mana pun.
- `vmimg` sudah punya `runQemuImg` (dipakai snapshot/convert) dan `Create` raw=sparse-truncate, qcow2=`qemu-img create`; belum ada `Resize`.
- `VMDisk.SizeGB` adalah int GiB yang ditampilkan panel detail; batas validasi existing 1..4096 GB (`validateVMConfig`).
- Path berkas disk: `diskPathFor(storagePath, vmid, filename)`; pembuatan berkas disk berjalan di proses API yang punya akses FS storage yang sama.

## Approaches

1. **Per-disk, grow-only, VM berhenti (dipilih).** `PUT /vms/{vmid}/disks/{diskId}` `{size_gb}`; guard: VM stopped, disk non-readonly, ukuran baru > lama (sama = no-op 200, lebih kecil = 400). Resize berkas dulu (`vmimg.Resize`), lalu update DB; gagal DB setelah berkas ter-resize → upaya rollback ukuran berkas lama (best-effort) + log.
2. **Resize online via QMP saat VM jalan.** Memerlukan `blockdev-resize` yang perilakunya beda per format/backend dan tetap menyisakan filesystem guest — kompleksitas dan risiko tidak sebanding untuk v1. Ditolak.
3. **Termasuk shrink.** `qemu-img resize` menerima ukuran lebih kecil, tetapi filesystem guest yang lebih besar dari ukuran baru berarti korupsi. Ditolak.

## Keputusan how (call saya, atas persetujuan pendekatan A)

- **Endpoint:** `PUT /api/v1/vms/{vmid}/disks/{diskId}`, privilege `PrivVMConfigDisk`, body `{"size_gb": <int>}`.
  - VM tidak ditemukan → 404 (pola `vmOr404`); disk tidak ada pada VM → 404 `disk_not_found`.
  - VM status != `stopped` → 409 `vm_not_stopped`, pesan `VM harus berhenti untuk mengubah ukuran disk`.
  - Disk readonly (CD-ROM) → 400 `disk readonly tidak bisa diubah ukurannya`.
  - `size_gb` di luar 1..4096 → 400 pesan validasi existing yang sama (`ukuran disk harus 1..4096 GB`).
  - Lebih kecil dari sekarang → 400 `ukuran baru harus lebih besar dari ukuran saat ini (<X> GB)`.
  - Sama dengan sekarang → 200 no-op mengembalikan disk apa adanya (idempotent).
  - Berkas gagal resize → 500 `disk_resize_failed` dengan pesan error; DB tidak berubah.
  - Sukses → 200 disk terbarui (JSON `VMDisk`).
- **`vmimg.Resize(path, format string, sizeGB int) error`:** qcow2 → `qemu-img resize <path> <sizeGB>G` (lewat `runQemuImg`); raw → buka berkas dan `Truncate(sizeGB<<30)`. Format lain → error.
- **`db.UpdateDiskSize(ctx, vmid, diskID, sizeGB)`:** `UPDATE vm_disks SET size_gb=? WHERE id=? AND vm_id=(internal id dari vmid)`; 0 rows → `ErrNotFound` pola existing.
- **UI:** panel detail menampilkan daftar disk per baris (sekarang satu baris teks gabungan) — untuk disk non-readonly tombol kecil "Ubah ukuran" yang membuka modal input angka (default = ukuran sekarang, suffix GB, catatan: VM harus berhenti dan filesystem di dalam guest perlu diperbesar manual). Tombol disabled bila VM tidak berhenti. Submit → `api.resizeDisk` → muat ulang detail VM → toast sukses; error → toast pesan API.
- **Klien:** `api.resizeDisk(vmid, diskId, sizeGb)` mengikuti pola `updateVMConfig`.

## Verifikasi

- **Unit `vmimg.Resize`:** raw 1G→2G (`Stat` size berubah; sparse tetap); qcow2 1G→2G (`VirtualSizeGib` berubah; skip bila qemu-img absen — pola existing).
- **HTTP:** buat VM disk 10G stopped → resize 20 → 200 + `size_gb==20` + ukuran berkas fisik 20G; resize 5 (shrink) → 400; resize 20 lagi → 200 no-op; resize disk CD-ROM (ISO) → 400; diskId hantu → 404; VM running → 409 (diatur lewat status DB dalam test bila harness memungkinkan, bila tidak: live E2E menutupinya dan unit guard diuji lewat handler dengan status yang disuntik).
- **Live E2E:** VM 100 (sistem terinstall 10G) → stop → UI panel detail: Ubah ukuran → 20 → assert detail 20 + `qemu-img info` virtual 20G → start → QGA `guest-ping` + `lsblk` menunjukkan vda 20G → cleanup bukan dilakukan (VM 100 tetap terinstall 20G untuk pengguna; partisi guest sengaja tetap 10G, dicatat di laporan).
- Typecheck/build frontend per task (pola repo).

## Left to builder

- Wording persis pesan (mengikuti gaya existing); pemetaan kode error.
- Urutan commit: vmimg.Resize → DB update → endpoint+test HTTP → UI → E2E.

## Size

Kecil: satu fungsi vmimg, satu method DB, satu endpoint, satu modal UI. Plan dengan ~4 task.