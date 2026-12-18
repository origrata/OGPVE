# Desain: Import Cloud Image dengan Dukungan cloud-init

**Tanggal:** 2026-12-18
**Status:** disetujui lisan oleh pemilik repo ("lanjutkan sesuai rekomendasi keputusan anda") — sumber: upload manual saja; model disk: salinan per-VM.

## Intent & Why

Pengguna ingin mendaftarkan cloud image (qcow2/raw ala Ubuntu/Debian cloudimg) sebagai disk dasar VM tanpa melewati installer ISO, lalu cloud-init yang sudah ada (user, sandi, SSH key, jaringan, DNS) berlaku otomatis pada boot pertama. ISO installer lambat dan manual untuk provisioning otomatis; cloud image + seed NoCloud adalah jalur standar industri (Proxmox, dst).

## Goals

- Upload cloud image lewat UI Storage (berkas `.qcow2/.raw/.img`), tampil di daftar konten storage.
- "Buat VM" dapat memakai image impor sebagai sumber disk (bukan disk kosong baru).
- Cloud-init yang sudah ada berlaku pada boot pertama VM dari image impor (seed NoCloud dilampirkan saat start — mekanisme existing).
- Master impor dapat dipakai ulang untuk VM lain; hapus VM hanya menghapus salinannya.

## Non-goals

- Download image dari URL di dalam app.
- Konversi `.vmdk` (backend sudah menolak dengan pesan "butuh konversi qemu-img (menyusul)").
- Linked clone / qcow2 backing overlay; image container.

## Anti-goals

- Memakai berkas master impor langsung sebagai disk VM (penulisan bersama = korupsi; master terikat siklus hidup VM).
- Konversi format otomatis selain yang sudah didukung backend.

## Constraints (temuan recon 2026-12-18)

- Pipeline backend **sudah ada dan belum teruji**: `resolveSourceDisks` (`internal/api/vmactions.go:61`) menolak `source_file_id` non-import dan CD-ROM non-ISO; `detectImportFormat` membaca magic `QFI\xfb` (cloud image Ubuntu ber-ekstensi `.img` sebenarnya qcow2); `createOneDiskFile` menyalin master → `images/<vmid>/` via `vmimg.Copy`; `vmimg.VirtualSizeGib` dipakai untuk SizeGB qcow2 (berkas 403 MB ≠ virtual 3,5 GiB).
- Upload storage sudah menerima `kind=import` (`.qcow2/.raw/.img/.vmdk`) ke folder `import/` (`internal/api/storage.go` `validateUploadFilename`/`kindDir`), tapi UI Storages hanya meng-upload `.iso` (`accept=".iso"`, `uploadISO` di client) dan `listContent` tidak mem-filter kind.
- Modal Buat VM tidak punya opsi sumber disk selain "disk baru" (size+format manual) dan CD-ROM ISO.
- cloud-init generik: `prepareCloudInit` (`internal/hypervisor/manager.go:220`) melampirkan ISO NoCloud ke setiap VM saat start — tidak perlu mekanisme baru.
- Folder `import/` di storage aktif masih kosong; belum ada cloud image nyata di server.

## Approaches

1. **Salinan per-VM (dipilih).** `createOneDiskFile` sudah mengimplementasikan `vmimg.Copy` dari master ke `images/<vmid>/`. VM independen, master reusable, biaya disk = ukuran image × jumlah VM. Sederhana, robust, cocok dengan model disk existing (snapshot/backup/clone berjalan atas disk milik VM).
2. **Taut langsung tanpa salin.** Master dipakai sebagai base disk. Hemat tempat tapi penulisan bersama korupsi data dan master terikat VM pertama — ditolak (anti-goal).
3. **Template + clone/overlay ala Proxmox.** Konversi master lalu clone per VM atau backing file. Hemat tempat untuk overlay, tapi rantai backing tidak ditangani model disk/snapshot/backup app ini — rapuh, ditolak.

## Keputusan how (call saya, didelegasikan pemilik repo)

- Sumber image: **upload manual saja**; tanpa pipeline download URL.
- Model: **salinan per-VM** (approach 1).
- UI upload impor hanya menawarkan `.qcow2/.raw/.img`; `.vmdk` dibiarkan ditolak backend dengan pesan jelas (jangan janjikan di UI berkas yang tidak bisa dipakai).
- `client.ts`: generalisasi `uploadISO` → `uploadContent(storageId, file, kind)`; `listContent` menerima parameter `kind` opsional (backend sudah mendukung `?kind=`).
- StoragesView: tombol "Impor image" + daftar konten memberi badge kind (iso/import) supaya master impor terlihat; upload impor memakai jalur streaming yang sama (progres existing).
- VMsView modal Buat VM, tab Disk: pilihan "Sumber disk": **Disk baru** (default; perilaku sekarang) | **Image impor** (select berkas import dari storage terpilih; input ukuran+format disembunyikan karena backend menghitung format via magic/ekstensi dan SizeGB via `VirtualSizeGib`; submit mengirim `disks[0]` dengan `source_file_id` tanpa `size_gb`/`format`).
- Ukuran yang ditampilkan modal sebelum submit = `size_bytes` berkas; SizeGB virtual terlihat di baris disk setelah VM dibuat. Tanpa endpoint probe baru (permukaan API tetap kecil).
- Cloud-init: tab "Jaringan & Cloud-Init" berlaku sama untuk VM dari image impor; tidak ada perubahan mekanisme.
- Hapus VM: perilaku existing menghapus hanya `images/<vmid>/...`; master aman.
- Boot order/BIOS: tidak berubah dari modal existing (default `disk` + OVMF/SeaBIOS sesuai pilihan).

## Verifikasi

- **Backend (karakterisasi, harus hijau sebelum UI):** test HTTP-level di `internal/api/vm_test.go`: upload qcow2 nyata kecil (dibuat via qemu-img dalam test) + berkas `.img` bermagic qcow2 → buat VM dengan `source_file_id` → 201, berkas disk ada dengan isi tersalin, `SizeGB` = virtual GiB (qcow2), `disks[0].source_file_id` terisi; `.vmdk` → 400; `source_file_id` berkas kind=iso pada disk tulis → 400.
- **Live E2E (Playwright + QGA/QMP):** unduh cloud image Ubuntu noble qcow2 (~600 MB) ke storage via API (sekaligus uji upload nyata); UI: Storages menampilkan berkas impor; buat VM dari image impor dengan cloud-init (user `ubuntu`, sandi, SSH key); start; tunggu QGA `guest-ping`; `guest-exec` cek `cloud-init status`/`/etc/passwd` membuktikan seed diterapkan; screenshot konsol via QMP `screendump`; cleanup VM (master tetap).
- Typecheck/build frontend per task seperti house pattern.

## Left to builder

- Tata letak daftar konten dengan badge kind (kolom baru vs tab filter) — call builder.
- Apakah `listContent` dipanggil dengan filter kind per bagian UI — call builder (backend sudah mendukung).
- Urutan commit: karakterisasi backend dulu, lalu client.ts, StoragesView, VMsView, E2E.

## Size

Kecil-menengah: backend tanpa perubahan fungsional (hanya test yang mengunci perilaku existing); frontend dua layar; satu plan dengan ~5 task.