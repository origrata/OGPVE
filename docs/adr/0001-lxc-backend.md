# ADR-0001: Backend kontainer = tools `lxc` (deb), bukan LXD (snap)

- Status: **Diterima** (2026-12-16, spike Fase 2)
- Konteks: OGPVE butuh LXC container lifecycle seperti PVE (create/start/stop/console/destroy)
  di samping VM. Diputuskan sebelum kode driver ditulis.

## Bukti spike (diverifikasi 2026-12-16)

| Fakta | Sumber |
|---|---|
| Ubuntu 26.04 (resolute) punya paket deb `lxc` **1:6.0.6-1ubuntu1** (universe) + `lxc-templates` 3.0.4.89 — CLI tradisional `lxc-create/-start/-attach/...` | packages.ubuntu.com / ubuntuupdates resolute |
| CVE LXC terbaru di resolute (USN-8826-1: CVE-2026-39402 dll.) fix-nya **hanya di pocket ESM** (`1:6.0.6-1ubuntu1+esm1`, Ubuntu Pro) | lists.ubuntu.com ubuntu-security-announce 2026-09-28 |
| LXD di Ubuntu hanya **snap** (`lxd-installer` / `snap install lxd`); Incus tersedia sebagai deb 6.0 di universe | dokumentasi Canonical & komunitas 2026 |
| Di host dev (elementary OS 8, kernel 7.0.0-31): `lxc-create -B dir -t download` (alpine 3.22) **berhasil** unprivileged; `lxc-start` **gagal** karena `kernel.apparmor_restrict_unprivileged_userns=1` (namespace AppArmor butuh `mac_admin`) dan mount sysfs di user-namespace ditolak | probe langsung, log lxc-start |
| Image server `images.linuxcontainers.org` melayani ubuntu/debian/alpine/amd64 termasuk rilis terbaru (alpine 3.23, ubuntu resolute) | output `lxc-create -t download --list` |

## Keputusan

1. **Driver memakai CLI deb `lxc` (6.0 di resolute)**, bukan daemon LXD dan bukan liblxc langsung:
   agent mengeksekusi `lxc-create/-start/-stop/-freeze/-unfreeze/-info/-destroy/-attach`
   sebagai task — selaras dengan model task & DB OGPVE yang sudah ada (M3), tanpa daemon root kedua.
2. **Tanpa LXD**: snap berarti channel auto-update di luar kendali rilis OGPVE, daemon root
   tersendiri, dan LXD mengelola storage/network sendiri yang bertabrakan dengan pool & bridge OGPVE.
   Incus (deb) dicatat sebagai alternatif masa depan bila kebutuhan berubah.
3. **Mode default unprivileged** (user-namespace, root di container = uid tak terpetakan di host):
   agent non-root di node produksi memakai subuid/subgid untuk user `ogpve`
   (dialokasikan installer) — container escape tidak otomatis menjadi root host.
   Mode system/privileged hanya bila operator memilih eksplisit.
4. **Rootfs di storage pool**: container dibuat langsung di
   `<storage>/containers/<ctid>/rootfs` — driver menulis config lengkap (termasuk
   `lxc.rootfs.path = dir:<pool>`) ke berkas sementara dan meneruskannya dengan `-f`
   pada `lxc-create`, dengan direktori rootfs pra-dibuat 0777. Terbukti bekerja di probe
   (create + destroy bersih). Jalur alternatif yang ditolak berdasarkan probe:
   `--dir.rootfs.path` tidak dikenal `lxc-create` 5.0/6.0, `--dir=DIR` gagal pemetaan gid
   untuk unprivileged, dan rename rootfs dari LXC-home gagal lintas-filesystem
   (EXDEV) bila pool di filesystem lain.
5. **Trade-off unprivileged yang diketahui** (terutama di luar Ubuntu 26.04): pada sebagian
   kernel, AppArmor namespace untuk container unprivileged tidak bisa dibuat user tak
   berprivilege; driver menulis `lxc.apparmor.profile = unconfined` **hanya** untuk
   container unprivileged dan mencatatnya di log task. Di node Ubuntu 26.04 dengan agent
   non-root ini adalah jalur standar yang didukung Ubuntu; bila kernel menolak, start
   gagal dengan log asli lxc (bukan disembunyikan) — terlihat di probe dev host.
6. **Jaringan**: veth ke bridge host hanya bila bridge benar-benar ada (`/sys/class/net/<bridge>`);
   selain itu `lxc.net.0.type = none` (container terisolasi, tetap bisa boot & console).
   User-mode NAT ala QEMU tidak ada padanannya di LXC — untuk dev tanpa bridge, container
   memang tanpa jaringan (perilaku ini dicatat di log task, bukan diam-diam).

## Konsekuensi

- Paket host bertambah: `lxc`, `lxc-templates` (installer + scope CVE `lxc`/`lxc-templates`;
  fix CVE-2026-39402 hanya ESM → node produksi yang butuh patch itu wajib Ubuntu Pro, persis
  pola pocket ESM yang sudah dicatat pelacak CVE untuk `slirp`).
- Batas v1: create dari template `download` (ubuntu/debian/alpine), start/stop/freeze/unfreeze,
  destroy, console attach via PTY+WebSocket. Snapshot/clone/backup container, privileged mode,
  dan rootfs di backing store non-dir menyusul sebagai iterasi berikutnya.
- Verifikasi live start container harus dilakukan di node Ubuntu 26.04 asli
  (`deploy/install.sh` lalu buat container dari UI); di host dev saat ini start
  unprivileged terbukti terblokir kebijakan kernel (bukti di atas), bukan oleh kode driver.
