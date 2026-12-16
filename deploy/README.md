# Deploy OGPVE ke node Ubuntu 26.04 LTS

## Installer (disarankan)

Di node **Ubuntu Server 26.04 LTS (x86_64)** yang sudah terpasang (± KVM aktif di BIOS):

```bash
make build                                              # bin/ogpve-api + ogpve-agent (+ UI ter-embed)
sudo ./deploy/install.sh                                # tanpa bridge fisik (guest mode bridge belum aktif)
# atau, bila satu NIC fisik boleh menjadi port bridge:
sudo ./deploy/install.sh --bridge-iface enp2s0f0        # konfirmasi interaktif dulu
```

Installer bersifat idempotent: memasang paket host (`qemu-kvm`, `qemu-utils`,
`qemu-bridge-helper`, `ovmf`, `genisoimage`, `lvm2`, `nfs-common`, …), membuat user sistem
`ogpve` (grup `kvm`), direktori `/var/lib/ogpve/{data,storage}` dan `/etc/ogpve`,
memasang binary ke `/usr/local/bin`, unit systemd `ogpve-agent` + `ogpve-api`
(API di `0.0.0.0:8006`, agent loopback `127.0.0.1:8081`), ACL `allow vmbr0` pada
`/etc/qemu/bridge.conf`, override lokal AppArmor untuk path storage/runtime OGPVE,
lalu enable + start service dan cek `/health` + akses `/dev/kvm` oleh user `ogpve`.

Login pertama: set `OGPVE_ADMIN_PASSWORD` di environment sebelum menjalankan installer
(ditulis ke `/etc/ogpve/api.env` mode 0640), atau biarkan kosong — API membuat password
acak dan mencetaknya **sekali** di log: `journalctl -u ogpve-api | grep -i password`.

MFA bersifat opt-in: installer meng-generate `OGPVE_ENCRYPTION_KEY` ke `api.env` sekali saja.
**Cadangkan file itu** — kehilangan kunci membuat secret TOTP user yang sudah aktif tidak
bisa didekripsi (administrator lalu menonaktifkan MFA mereka dari halaman Users).
MFA hanya bisa diaktifkan administrator untuk dirinya/user lain dari halaman Users & Roles.

Pratinjau tanpa mengubah apa pun (aman di mesin dev mana pun):

```bash
./deploy/install.sh --dry-run --force-os
```

Copot pemasangan (data & storage **tidak** dihapus): `sudo ./deploy/install.sh --uninstall`.

## Bridge jaringan (`vmbr0`)

Mode bridge guest hanya aktif bila **bridge ada dan `qemu-bridge-helper` terpasang**;
kalau tidak, agent memakai user-mode NAT untuk start itu dan mencatat peringatan di log task.

Membuat bridge dari NIC fisik mengubah topologi host: bila NIC tersebut memegang IP
manajemen, IP harus dipindah ke definisi bridge di netplan oleh operator — installer
tidak memindahkannya otomatis dan tidak akan lanjut tanpa konfirmasi
(interaktif, `--yes` hanya bila Anda memang yakin, atau `OGPVE_CONFIRM_BRIDGE=1`).
Berkas lama dicadangkan sebagai `90-ogpve.yaml.bak.<timestamp>`.

Unit agent sengaja `NoNewPrivileges=false`: `qemu-bridge-helper` adalah biner setuid
yang membuat tap pada bridge; hardening itu akan mematahkannya. Unit API tetap
`NoNewPrivileges=true`. Agent juga mendapat `AmbientCapabilities=CAP_NET_ADMIN` agar
bisa membuat tap deterministik (`tapv<vmid>i<idx>`) dan memasang aturan firewall
per-VM (iptables) tanpa berjalan sebagai root penuh.

## Manual (alternatif installer)

```bash
sudo apt update && sudo apt install -y qemu-kvm qemu-utils qemu-bridge-helper ovmf seabios \
  genisoimage cloud-image-utils cpu-checker lxc lxc-templates bridge-utils iproute2 iptables nftables socat \
  lvm2 thin-provisioning-tools nfs-common open-iscsi apparmor-utils
# Container unprivileged: alokasi subuid/subgid user ogpve + izin veth ke bridge
echo 'ogpve:100000:65536' | sudo tee -a /etc/subuid /etc/subgid
echo 'ogpve veth vmbr0 10' | sudo tee -a /etc/lxc/lxc-usernet
sudo useradd --system --home-dir /var/lib/ogpve --shell /usr/sbin/nologin ogpve
sudo usermod -aG kvm ogpve
sudo install -D -m 0755 bin/ogpve-api bin/ogpve-agent /usr/local/bin/
sudo install -D -m 0644 deploy/systemd/ogpve-*.service /etc/systemd/system/
# tulis /etc/ogpve/{api,agent}.env mengikuti contoh keluaran --dry-run installer
sudo systemctl daemon-reload && sudo systemctl enable --now ogpve-agent ogpve-api
```

## Path penting

| Path | Fungsi |
|---|---|
| `/usr/local/bin/ogpve-{api,agent}` | Binary |
| `/etc/ogpve/{api,agent}.env` | Konfigurasi proses (0640, jangan commit) |
| `/etc/ogpve/ogpve-packages.txt` | Daftar paket scope CVE untuk agent |
| `/var/lib/ogpve/data/ogpve.db` | Database SQLite bersama API+agent |
| `/var/lib/ogpve/storage` | Storage pool default (iso/import/images/backups/template/efi) |
| `/run/ogpve/qemu` | Pidfile, socket QMP, log QEMU (diurus systemd `RuntimeDirectory`) |
