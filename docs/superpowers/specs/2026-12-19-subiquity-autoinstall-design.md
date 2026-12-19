# Desain: Autoinstall Subiquity dari Seed Cloud-Init

**Tanggal:** 2026-12-19
**Status:** pendekatan disetujui pemilik repo (opsi A — minimal dari field existing)

## Intent & Why

Install Ubuntu dari ISO di VM 100 tidak bisa dilanjutkan secara interaktif: TUI subiquity (snap, Ubuntu 22.04) crash-loop karena bug upstream (`installprogress.py` `message.split(":")` → `ValueError`), yang membuat layar console berkedip antara getty dan layar welcome tiap beberapa detik. Autoinstall memotong TUI dari jalur kritis: konfigurasi install diberikan lewat seed NoCloud yang sudah dilampirkan OGPVE, dan subiquity menjalankannya tanpa pengawasan. Ini juga jalur install ISO standar untuk provisioning massal.

## Goals

- Toggle "Autoinstall" pada konfigurasi cloud-init VM; bila aktif, user-data memuat blok `autoinstall` versi 1 yang diturunkan dari field existing (hostname, user, sandi ter-hash, SSH keys, packages).
- VM yang di-boot dari ISO (atau cloud image yang menjalankan subiquity) terinstall dari seed tersebut; boot berikutnya normal dari disk terinstall.

**Keterbatasan diketahui (hasil E2E 2026-12-19, direvisi dari goal awal "tanpa intervensi"):** subiquity tetap meminta konfirmasi satu kali (*"Continue with autoinstall? (yes|no)"*) kecuali token `autoinstall` ada di kernel command line ISO — OGPVE tidak mengontrol grub ISO pada boot El Torito, jadi satu tekanan tombol di console masih diperlukan. Tanpa token itu pula, boot berikutnya dengan boot order `cdrom;disk` akan mengulang installer: operator harus mengubah boot order ke disk-only (atau mencabut ISO) setelah install selesai. Guided subiquity memasang ke disk terbesar yang terpasang.
- Tanpa perubahan perilaku bila toggle mati (default).

## Non-goals

- Editor autoinstall penuh (layout storage pilihan, network eksplisit per-antarmuka, late-commands, dsb.).
- Autoinstall untuk distro non-Ubuntu.
- Mengubah mekanisme seed NoCloud yang ada (label `cidata`, format file) — hanya menambah blok `autoinstall` pada `user-data`.

## Anti-goals

- Menyimpan sandi plaintext tambahan di tempat baru (hash SHA512-crypt adalah yang ditulis ke seed; sandi plaintext mengikuti pola existing di DB `vm_cloudinit.password`).
- Mengandalkan TUI: keberhasilan install tidak boleh bergantung pada proses TUI tidak crash (server subiquity yang menjalankan install; bila TUI crash-loop, install server-side tetap lanjut sampai selesai dan reboot).

## Constraints (temuan recon 2026-12-19)

- `RenderUserData` (`internal/cloudinit/cloudinit.go`) adalah fungsi string murni dari `Config{Hostname, User, Password, SSHKeys, IPConfig, Nameserver, DNSDomain, Packages}`; seed digenerate saat start oleh `prepareCloudInit` (`internal/hypervisor/manager.go`) ke ISO berlabel `cidata` (NoCloud) yang dilampirkan sebagai virtio-blk — terbukti dibaca cloud-init guest pada E2E cloud image sebelumnya.
- Subiquity membaca blok `autoinstall:` dari user-data cloud-init seed (`version: 1` wajib; `identity` {hostname, username, password-hash}; `ssh` {install-server, authorized-keys}; `packages`). Tanpa bagian `storage`, subiquity memakai layout guided default (LVM pada disk terbesar). Tanpa bagian `network`, konfigurasi jaringan live diteruskan.
- `golang.org/x/crypto` v0.62 sudah di `go.mod` — SHA512-crypt tersedia (`golang.org/x/crypto/sha512crypt`) untuk hash sandi `$6$…` yang diminta subiquity.
- `VMCloudInit` tersimpan di tabel `vm_cloudinit` dengan migrasi SQL bernomor (`internal/db/migrations/`); update cloud-init lewat `UpdateVMConfig` hanya bila `CloudInit != nil`.
- Bukti insiden: TUI subiquity 22.04 exit 1 berulang (`restart counter 363+`), traceback `installprogress.py line 124: context, text = message.split(":")`; server subiquity tetap hidup (`state: WAITING` via `/run/subiquity/socket`).

## Approaches

1. **Autoinstall minimal dari field existing (dipilih).** Satu boolean baru `autoinstall` pada `VMCloudInit` + `Config`; `RenderUserData` menambahkan blok dari field yang sudah ada; hash dihitung pemanggil (`prepareCloudInit`) lewat helper `cloudinit.HashPassword`. Storage/network default subiquity.
2. **Editor autoinstall penuh.** Field form baru untuk storage/network/late-commands yang dipetakan 1:1 ke skema subiquity. Paling fleksibel, permukaan besar dan rawan salah pemetaan perangkat (nama antarmuka/disk prediktif). Ditunda sampai kebutuhan nyata muncul.
3. **Kernel cmdline `ds=nocloud` untuk autoinstall.** Membutuhkan kontrol grub ISO yang tidak dimiliki OGPVE untuk boot El Torito. Ditolak.

## Keputusan how (call saya, atas persetujuan pendekatan A)

- **Skema:** tambah kolom `autoinstall INTEGER NOT NULL DEFAULT 0` pada `vm_cloudinit` (migrasi baru `0022_cloudinit_autoinstall.sql`); field `Autoinstall bool \`json:"autoinstall,omitempty"\`` pada `db.VMCloudInit` dan `cloudinit.Config`. Semua query baca/tulis cloud-init menyertakan kolom ini.
- **Validasi API:** `autoinstall=true` mensyaratkan `user` non-kosong (di `validateVMConfig`, sejajar aturan password-butuh-user): pesan `autoinstall membutuhkan user cloud-init`.
- **Render:** bila `cfg.Autoinstall && cfg.User != ""`, tambahkan di akhir user-data:
  ```yaml
  autoinstall:
    version: 1
    identity:
      hostname: <hostname atau vm-<vmid>>
      username: <user>
      password: <PasswordHash>        # hanya bila hash tersedia
    ssh:                               # hanya bila ada kunci
      install-server: true
      authorized-keys:
        - <kunci…>
    packages:                          # hanya bila ada paket
      - <paket…>
  ```
  Semua nilai skalar melalui `sanitizeYAMLValue` existing; hash `$6$…` dikutip aman.
- **Hashing:** `cloudinit.HashPassword(plaintext) (string, error)` memakai `sha512crypt` (x/crypto) dengan salt acak. `prepareCloudInit` mengisinya ke `cfg.PasswordHash` bila sandi ada; `RenderUserData` tetap murni (tidak error). Gagal hash → blok identity tanpa password (subiquity menolak identitas tanpa sandi? maka blok autoinstall hanya ditulis bila user non-kosong; baris password hanya bila `PasswordHash != ""` — perilaku didokumentasikan di test).
- **UI:** satu `n-switch` "Autoinstall (install dari ISO tanpa pengawasan)" di tab Jaringan & Cloud-Init modal Buat VM; payload `cloudinit.autoinstall`. Tidak ada form edit cloud-init di panel detail (cloud-init hanya ditetapkan saat buat VM dan lewat API), jadi tidak ada permukaan UI lain.
- **Boot normal tidak terpengaruh:** cloud-init pada sistem terinstall/cloud image mengabaikan kunci `autoinstall` tak dikenal.

## Verifikasi

- **Unit (RED→GREEN):** `RenderUserData` dengan autoinstall aktif menghasilkan blok terstruktur benar (hostname default `vm-<id>`, username, hash verbatim, authorized-keys, packages); nonaktif → tidak ada blok `autoinstall` (kesetaraan byte dengan perilaku sebelum perubahan untuk konfigurasi sama); autoinstall tanpa user → blok tidak ditulis. `HashPassword` menghasilkan format `$6$` dan terverifikasi `sha512crypt` (bandingkan lewat `Verify` x/crypto atau parse prefix + `openssl passwd -6 -verify` bila tersedia di test — call builder, preferensi: verifikasi murni x/crypto).
- **HTTP:** create VM dengan `cloudinit.autoinstall=true` tanpa user → 400; dengan user → 201 dan `GET detail` menunjukkan `autoinstall: true` tersimpan; VM lama tanpa field → false.
- **Live E2E (VM 100):** set cloud-init VM 100 (user `ubuntu`, sandi uji, `autoinstall: true`) via API; restart VM; tunggu QGA `guest-ping` (poll ≤ 20 mnt; bila installer kehabisan memori pada 1024 MB, naikkan `memory_mb` ke 2048 via API sebagai bagian dari langkah uji dan catat); verifikasi guest: `systemctl is-system-running` operasional, user `ubuntu` ada, hostname cocok; screendump prompt login; kedipan TUI boleh terjadi selama install tetapi install harus selesai sampai reboot ke sistem terinstall.
- Typecheck/build frontend per task (pola repo).

## Left to builder

- Urutan commit: migrasi+DB → render+hash → API validasi → UI → E2E.

## Size

Kecil: satu kolom, satu blok render, satu toggle UI. Plan dengan ~5 task.