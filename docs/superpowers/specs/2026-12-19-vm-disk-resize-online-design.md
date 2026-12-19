# Desain: Resize Disk Online (VM Running)

**Tanggal:** 2026-12-19
**Status:** pendekatan disetujui pemilik repo (opsi A — host-side online grow via task agent)

## Intent & Why

Resize disk saat ini hanya bisa saat VM berhenti. Untuk VM produksi yang tidak boleh mati, memperbesar disk harus bisa online: host menumbuhkan ukuran virtual disk lewat QMP `block_resize`, kernel guest langsung melihat kapasitas baru (terbukti di QEMU 8.2.2 host ini: virtio0 20G→21G online, guest langsung membaca 22548578304 byte) — filesystem di dalam guest tetap diperbesar manual oleh operator (pola standar Proxmox).

## Goals

- `PUT /vms/{vmid}/disks/{diskId}` saat VM `running`/`paused` mengantrekan task `vm.disk.resize` yang menumbuhkan disk via QMP dan memperbarui DB; respons `202` + task.
- Jalur stopped tetap sinkron seperti sekarang (berkas dulu, DB CAS) — perilaku existing tidak berubah.
- Guard yang sama berlaku di kedua jalur: grow-only, non-readonly, rentang 1..4096, CAS terhadap ukuran lama, field `size_gb` DB hanya berubah setelah ukuran aktual berubah.

## Non-goals

- Otomatisasi filesystem guest (`growpart`/`pvresize`/`resize2fs` via QGA) — tindak lanjut terpisah bila dibutuhkan (opsi B).
- Shrink online.
- Resize disk CD-ROM atau disk yang tidak terpasang di QEMU mana pun.

## Anti-goals

- Resize berkas fisik dari proses API saat QEMU memegang lock (jalur CLI `qemu-img resize` memang gagal aman, tetapi resize harus lewat pemilik QMP: agent).
- Drift DB↔aktual: DB hanya berubah setelah QMP melaporkan ukuran baru (diverifikasi `query-block`), atau diselaraskan ke aktual bila rollback gagal.

## Constraints (temuan recon + bukti empiris 2026-12-19)

- QEMU host 8.2.2: `blockdev-resize` **tidak ada**; perintah yang ada adalah `block_resize {device, size}` (device name dari `query-block`, mis. `drive-virtio0`). Terbukti berhasil online pada disk qcow2 virtio yang sedang dipakai; `query-block` sesudahnya melaporkan virtual-size baru; kernel guest langsung melihat ukuran baru tanpa rescan manual.
- `qemu-img resize` dari host atas berkas yang sedang dibuka QEMU gagal lock (`Failed to get shared "write" lock`) — jalur stopped tetap satu-satunya jalur CLI.
- Task agent: handler terdaftar di `Manager.Handlers()`; resource key `vm:<vmid>` sudah dipakai power/clone/snapshot (indeks unik parsial pada task aktif) sehingga resize online ter-serialisasi terhadap start/stop/clone secara alami.
- `QMPClient.Execute(ctx, command, args)` generik tersedia (`internal/hypervisor/qmp.go`).
- Endpoint resize sekarang (plan vm-disk-resize) menolak non-`stopped` dengan 409 — perilaku itu berubah khusus untuk `running`/`paused` menjadi antrean task; status lain (transisi) tetap 409.

## Approaches

1. **Task agent online grow (dipilih).** Endpoint: stopped → jalur berkas sinkron existing; running/paused → validasi awal yang sama (rentang, readonly, shrink vs DB) lalu antrekan `vm.disk.resize` (202). Handler agent: muat detail, cari disk, sambung QMP, cari device name lewat `query-block` (cocokkan filename absolut), baca ukuran aktual, self-heal DB bila drift, `block_resize` ke ukuran baru, verifikasi `query-block`, `UpdateDiskSize` CAS, log. Gagal setelah QMP sukses → coba `block_resize` balik; gagal rollback → selaraskan DB ke aktual (pola sama dengan jalur stopped).
2. **Grow filesystem otomatis via QGA dalam task yang sama.** Setelah host grow, agent menjalankan `growpart`/`pvresize`/`lvextend`/`resize2fs` di guest. Mode gagal baru (guest tanpa QGA, layout tak dikenal, xfs vs ext4) — tindak lanjut terpisah. Ditolak untuk v1.
3. **Tetap stopped-only + dokumentasi manual QMP.** Tanpa kode; operator mengetik perintah QMP manual. Ditolak — fitur ini yang diminta.

## Keputusan how (call saya, atas persetujuan pendekatan A)

- **Endpoint:** `PUT /api/v1/vms/{vmid}/disks/{diskId}` perilaku bercabang pada status teramati saat validasi awal:
  - `stopped` → jalur sinkron existing (200).
  - `running`/`paused` → validasi rentang/readonly/shrink-vs-DB di endpoint, lalu `enqueueTask` tipe `vm.disk.resize` dengan resource key `vm:<vmid>` → `202` task. Bentrok kunci aktif (mis. start sedang antre) → 409 dari `ErrTaskLocked` existing.
  - Status lain → 409 `vm_not_stopped` seperti sekarang.
  - Tipe task **tidak** ditambahkan ke `allowedTaskTypes` generik (pola sama dengan `storage.import-url`): hanya endpoint khusus yang boleh mengantrekan; handler memvalidasi ulang params dari DB.
- **Handler agent** `handleDiskResize` di `Manager.Handlers()`:
  - Params `{vmid, disk_id, size_gb}`; muat detail via Store; disk tidak ada/readonly → error task.
  - Sambung QMP (`DialQMP(m.SocketPath(vmid))`); `query-block` → temukan device dengan filename absolut `diskPathFor(storagePath, vmid, filename)`; tidak ketemu → error `disk tidak terpasang di QEMU`.
  - Baca `virtual-size` aktual; bila berbeda dari DB, CAS-heal DB ke aktual (log) lalu pakai aktual sebagai ukuran lama.
  - Tolak shrink terhadap aktual (error task), sama-ukuran → sukses no-op.
  - `block_resize {device, size: sizeGB<<30}`; verifikasi `query-block` melaporkan ukuran baru; `UpdateDiskSize` CAS; gagal sesudah QMP sukses → rollback `block_resize` ke lama; gagal rollback → selaraskan DB ke aktual, log error keras, task sukses-with-peringatan? **Keputusan:** task error dengan pesan memuat keadaan akhir (DB diselaraskan) — operator melihatnya di halaman Tasks; DB dan berkas tetap sinkron.
  - `tc.Progress`: 10 (mulai) → 50 (QMP ok) → 100.
- **UI:** tombol "Ubah ukuran" aktif juga saat running/paused (catatan modal menyesuaikan: running → "berjalan di background, filesystem di dalam guest perlu diperbesar manual setelah ukuran host berubah"; stopped → teks sekarang). Submit saat running: terima `202`, tampilkan progres task (polling `getTask` 2 dtk seperti pola import URL), toast akhir sesuai status task, muat ulang detail saat selesai.
- **Klien:** `resizeDisk` mengembalikan diskriminan hasil — builder membuat tipe respons union sederhana (`VMDisk` vs `Task`) berdasarkan status HTTP.

## Verifikasi

- **Unit/HTTP (RED→GREEN):** endpoint dengan VM `running` (status disetel via store seperti test resize existing) → 202 + task `vm.disk.resize` terantre dengan params benar; shrink saat running → 400 sebelum antrean; CD-ROM running → 400; task aktif dengan kunci sama → 409.
- **Handler (fake QMP):** pola fake server QMP existing di hypervisor tests — `query-block` fixture dengan device+fielname, `block_resize` perekam argumen; assert: sukses→DB CAS terpicu, drift→heal dulu, shrink-vs-aktual→error tanpa block_resize, device tak ditemukan→error.
- **Live E2E:** VM 100 running (disk 21G) → UI ubah ke 22G → task selesai sukses → detail DB 22 → QGA `blockdev --getsize64 /dev/vda` = 22G → screendump tidak crash; resize saat stopped tetap jalur lama (regresi cepat via API). VM dibiarkan running setelahnya.
- Typecheck/build frontend per task (pola repo).

## Left to builder

- Wording pesan (mengikuti gaya existing).
- Apakah respons 202 menyertakan `Location`/task apa adanya (ikut pola task lain).
- Urutan commit: handler+fake test → endpoint cabang+HTTP test → UI → E2E.

## Size

Kecil-menengah: satu handler agent, satu cabang endpoint, polling UI kecil. Plan dengan ~4 task.