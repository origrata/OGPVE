#!/usr/bin/env bash
# dev-vmbr1-wifi.sh — spike REVERSIBEL vmbr1 + wireless untuk host dev ini.
#
# Tujuan: membuktikan apakah bridge Linux "vmbr1" yang port uplink-nya
# wlp1s0 (mode managed, 4-address/WDS) bisa meneruskan DHCP router
# (192.168.1.1) ke tap/VM di belakang bridge — yaitu VM mendapat IP LAN
# sungguhan dari router, bukan NAT.
#
# Desain: docs/superpowers/specs/2026-12-23-vmbr1-wireless-design.md
# Rencana: docs/superpowers/plans/2026-12-23-vmbr1-wireless-plan.md
#
# KEAMANAN OPERASI:
#   - Semua perubahan jaringan butuh root; subcommand mutasi menolak
#     jalan tanpa sudo SEBELUM mutasi pertama.
#   - "spike" selalu membuat backup profil NM lebih dulu dan otomatis
#     rollback bila verifikasi gagal (tidak ada default route via vmbr1
#     dalam 30x2 dtk, atau 4addr mati setelah NM connect).
#   - Hanya "test-tap" yang boleh menulis PASS ke spike-result.txt:
#     tap uji di netns sendiri harus dapat lease 192.168.1.x dari router
#     lewat bridge. "permanent" menolak jalan tanpa PASS + env konfirmasi.
#   - VM OGPVE lama tidak disentuh script ini sama sekali.
#
# Pakai:
#   scripts/dev-vmbr1-wifi.sh [--dry-run] preflight
#   sudo scripts/dev-vmbr1-wifi.sh spike       # backup + aktifkan vmbr1 sementara
#   sudo scripts/dev-vmbr1-wifi.sh test-tap    # bukti DHCP router via bridge
#   sudo OGPVE_CONFIRM_PERMANENT=1 scripts/dev-vmbr1-wifi.sh permanent
#   sudo scripts/dev-vmbr1-wifi.sh rollback    # kembalikan SHANUM_4G standalone
#
# Prasyarat: iw (sudo apt install -y iw). DHCP client uji: dhclient bila
# ada, selain itu busybox udhcpc (sudah ada di host ini).

set -uo pipefail

IFACE="wlp1s0"
PHY="phy0"
CONN="SHANUM_4G"
BRIDGE="vmbr1"
TAP="ogtest0"
HOSTEND="oghost0"
NETNS="ogtest"
ROUTER="192.168.1.1"
BACKUP_DIR=""

# Deteksi profil Wi-Fi aktif + gateway default saat ini: SSID/gateway bisa
# berganti antar lokasi (mis. SHANUM_4G di rumah, BICAM di kantor) —
# jangan hardcode satu lokasi.
detected_conn="$(nmcli -t -f GENERAL.CONNECTION device show "${IFACE}" 2>/dev/null | cut -d: -f2- | head -n 1)"
if [[ -n "${detected_conn}" ]]; then
  CONN="${detected_conn}"
fi
detected_gw="$(ip route show default 2>/dev/null | awk '{for (i = 1; i <= NF; i++) if ($i == "via") { print $(i + 1); exit }}')"
if [[ -n "${detected_gw}" ]]; then
  ROUTER="${detected_gw}"
fi

DRY_RUN=0
CMD=""
for arg in "$@"; do
  case "${arg}" in
    --dry-run) DRY_RUN=1 ;;
    -h|--help) CMD="help" ;;
    *)
      if [[ -n "${CMD}" ]]; then
        printf 'ERROR: argumen tidak dikenal: %s\n' "${arg}" >&2
        exit 2
      fi
      CMD="${arg}"
      ;;
  esac
done

usage() {
  cat <<'EOF'
Pakai: scripts/dev-vmbr1-wifi.sh [--dry-run] <preflight|backup|spike|test-tap|permanent|rollback>

  preflight   cek iw + info phy/wifi (tanpa mengubah apa pun)
  backup      simpan profil NM + snapshot ip ke ~/ogpve-wifi-backup-<timestamp>/
  spike       backup, set 4addr on, buat vmbr1 (NM), profil Wi-Fi aktif jadi slave;
              otomatis rollback bila verifikasi gagal
  test-tap    tap uji di netns di belakang vmbr1 harus dapat DHCP dari router
  permanent   dispatcher 4addr + allow vmbr1 di qemu bridge.conf
              (wajib OGPVE_CONFIRM_PERMANENT=1 dan hasil test-tap PASS)
  rollback    hapus vmbr1, profil Wi-Fi aktif kembali standalone di wlp1s0

--dry-run     cetak semua perintah tanpa mengeksekusi mutasi
EOF
}

warn() { printf 'PERINGATAN: %s\n' "$*" >&2; }
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

# run menjalankan perintah (atau mencetaknya pada --dry-run).
run() {
  printf '+ %s\n' "$*"
  if [[ "${DRY_RUN}" -eq 1 ]]; then
    return 0
  fi
  "$@"
}

# cap menjalankan perintah capture-output (read-only check).
cap() {
  if [[ "${DRY_RUN}" -eq 1 ]]; then
    printf '[dry-run] %s\n' "$*"
    return 0
  fi
  "$@" 2>&1
}

require_root() {
  if [[ "${DRY_RUN}" -eq 0 && "${EUID}" -ne 0 ]]; then
    die "subcommand '${CMD}' butuh root dan menolak jalan tanpa sudo: sudo $0 ${CMD}"
  fi
}

latest_backup() {
  ls -td "${HOME}"/ogpve-wifi-backup-* 2>/dev/null | head -n 1
}

write_result() {
  local text="$1"
  local dir="${BACKUP_DIR:-}"
  if [[ -z "${dir}" ]]; then
    dir="$(latest_backup)"
  fi
  printf 'hasil spike: %s (backup: %s)\n' "${text}" "${dir:-?}"
  if [[ "${DRY_RUN}" -eq 1 || -z "${dir}" ]]; then
    return 0
  fi
  printf '%s\n' "${text}" > "${dir}/spike-result.txt"
}

do_preflight() {
  local missing=0
  if ! command -v iw >/dev/null 2>&1; then
    warn "iw belum terpasang — jalankan: sudo apt install -y iw"
    missing=1
  fi
  if ! command -v dhclient >/dev/null 2>&1; then
    if command -v busybox >/dev/null 2>&1; then
      echo "dhclient tidak ada — uji DHCP memakai busybox udhcpc."
    else
      warn "tidak ada dhclient/udhcpc — pasang: sudo apt install -y isc-dhcp-client"
      missing=1
    fi
  fi

  local phy_out=""
  phy_out="$(cap iw phy "${PHY}" info)"
  printf '%s\n' "${phy_out}"
  if printf '%s' "${phy_out}" | grep -Eq '4-address|4addr'; then
    echo "phy info MENAMPILKAN dukungan 4-address."
  else
    warn "string 4-address tidak tampil di phy info (format iw/driver beragam) — dukungan dibuktikan pada langkah spike lewat 'iw dev ${IFACE} set 4addr on'."
  fi

  cap nmcli -t -f NAME,DEVICE,TYPE connection show --active
  cap iw dev "${IFACE}" info

  if [[ "${missing}" -ne 0 && "${DRY_RUN}" -eq 0 ]]; then
    die "prasyarat belum lengkap (lihat PERINGATAN di atas) — belum ada yang diubah."
  fi
  echo "preflight selesai — tidak ada perubahan yang dilakukan."
}

do_backup() {
  BACKUP_DIR="${HOME}/ogpve-wifi-backup-$(date +%Y%m%d%H%M%S)"
  run mkdir -p "${BACKUP_DIR}"
  if [[ "${DRY_RUN}" -eq 1 ]]; then
    run bash -c "nmcli connection show '${CONN}' > '${BACKUP_DIR}/nm-${CONN}.txt'"
    run bash -c "ip -br addr > '${BACKUP_DIR}/ip-addr.txt'; ip route > '${BACKUP_DIR}/ip-route.txt'"
    run bash -c "cp -a /etc/NetworkManager/system-connections '${BACKUP_DIR}/nm-system-connections'"
    echo "backup (dry-run): ${BACKUP_DIR}"
    return 0
  fi
  mkdir -p "${BACKUP_DIR}" || die "tidak bisa membuat ${BACKUP_DIR}"
  nmcli connection show "${CONN}" > "${BACKUP_DIR}/nm-${CONN}.txt" 2>/dev/null \
    || warn "gagal menyimpan profil ${CONN} (lanjut, snapshot ip tetap disimpan)"
  ip -br addr > "${BACKUP_DIR}/ip-addr.txt" 2>/dev/null || true
  ip route > "${BACKUP_DIR}/ip-route.txt" 2>/dev/null || true
  if [[ -d /etc/NetworkManager/system-connections ]]; then
    cp -a /etc/NetworkManager/system-connections "${BACKUP_DIR}/nm-system-connections" 2>/dev/null \
      || warn "tidak bisa menyalin system-connections (izin?) — profil teks di nm-${CONN}.txt tetap ada"
  fi
  echo "backup tersimpan di: ${BACKUP_DIR}"
  echo "JANGAN bagikan/commit direktori ini (bisa memuat secret koneksi)."
}

do_rollback() {
  require_root
  echo "== rollback: kembalikan ${CONN} standalone di ${IFACE} =="
  run nmcli connection delete "${BRIDGE}"
  run nmcli connection modify "${CONN}" connection.master "" connection.slave-type ""
  run nmcli device disconnect "${IFACE}"
  run nmcli connection up "${CONN}"
  cap ip -br addr show "${IFACE}"
  cap ip route
  echo "rollback selesai — periksa IP host di ${IFACE} dan default route di atas."
}

fouraddr_on() {
  # $1 = output "iw dev <iface> info"; sukses bila memuat "4addr: on"
  printf '%s' "$1" | grep -Eq '4addr:[[:space:]]*on'
}

do_spike() {
  require_root
  if [[ "${DRY_RUN}" -eq 0 ]] && ! command -v iw >/dev/null 2>&1; then
    die "iw tidak ditemukan — jalankan preflight dulu: sudo apt install -y iw"
  fi

  do_backup

  run nmcli device disconnect "${IFACE}"

  if ! run iw dev "${IFACE}" set 4addr on; then
    warn "driver menolak 'set 4addr on' — AP/driver host ini tidak mendukung WDS bridging; rollback."
    write_result "FAIL-DRIVER set 4addr on ditolak driver/AP"
    do_rollback
    exit 1
  fi
  if [[ "${DRY_RUN}" -eq 0 ]]; then
    if ! fouraddr_on "$(iw dev "${IFACE}" info 2>/dev/null)"; then
      warn "'4addr: on' tidak terkonfirmasi sesudah set — rollback."
      write_result "FAIL-DRIVER 4addr on tidak terkonfirmasi setelah set"
      do_rollback
      exit 1
    fi
  fi

  # Bridge NM: IP host pindah ke bridge (DHCP dari router lewat wlp1s0).
  if [[ "${DRY_RUN}" -eq 0 ]] && nmcli connection show "${BRIDGE}" >/dev/null 2>&1; then
    run nmcli connection modify "${BRIDGE}" ipv4.method auto ipv6.method ignore bridge.stp no
  else
    run nmcli connection add type bridge ifname "${BRIDGE}" con-name "${BRIDGE}" \
      ipv4.method auto ipv6.method ignore bridge.stp no
  fi
  run nmcli connection modify "${CONN}" connection.master "${BRIDGE}" connection.slave-type bridge
  run nmcli connection up "${BRIDGE}"

  if [[ "${DRY_RUN}" -eq 1 ]]; then
    run bash -c "poll 30x2 dtk: default route via ${BRIDGE} DAN iw dev ${IFACE} info tetap '4addr: on'"
    write_result "DRY-RUN spike (belum ada yang dijalankan)"
    return 0
  fi

  local fail_reason="FAIL-NOROUTE default route via ${BRIDGE} tidak muncul dalam 60 dtk"
  local i info_out
  for i in $(seq 1 30); do
    info_out="$(iw dev "${IFACE}" info 2>/dev/null || true)"
    if ip route 2>/dev/null | grep -Eq "^default .*dev ${BRIDGE}([[:space:]]|$)"; then
      if fouraddr_on "${info_out}"; then
        write_result "SPIKE-ACTIVE bridge ${BRIDGE} aktif, 4addr on, default route via ${BRIDGE} (lanjut: sudo $0 test-tap)"
        echo "spike aktif. Langkah bukti: sudo $0 test-tap"
        return 0
      fi
      fail_reason="FAIL-NMRESET NM/wpa_supplicant mereset 4addr ke off sesudah connect (spike NM belum konklusif — kandidat isolasi manual wpa_supplicant)"
    fi
    sleep 2
  done
  warn "${fail_reason} — rollback otomatis."
  write_result "${fail_reason}"
  do_rollback
  exit 1
}

cleanup_testtap() {
  # Veth (BUKAN tap): tap tanpa proses pembuka membuang frame sehingga
  # DHCP tidak pernah mencapai bridge — veth meneruskan antar-kernel.
  # Hapus netns dulu (ujung netns ikut hilang), baru ujung host.
  run ip netns delete "${NETNS}" 2>/dev/null
  run ip link delete "${HOSTEND}" 2>/dev/null
  run ip link delete "${TAP}" 2>/dev/null
  return 0
}

do_test_tap() {
  require_root
  if [[ "${DRY_RUN}" -eq 0 ]] && ! ip link show "${BRIDGE}" >/dev/null 2>&1; then
    die "bridge ${BRIDGE} belum ada/aktif — jalankan spike dulu: sudo $0 spike"
  fi

  cleanup_testtap
  run ip link add "${TAP}" type veth peer name "${HOSTEND}"
  run ip link set "${HOSTEND}" master "${BRIDGE}"
  run ip link set "${HOSTEND}" up
  run ip netns add "${NETNS}"
  run ip link set "${TAP}" netns "${NETNS}"
  run ip netns exec "${NETNS}" ip link set "${TAP}" up

  local dhcp_cmd=""
  if command -v dhclient >/dev/null 2>&1; then
    dhcp_cmd="dhclient -1 -v ${TAP}"
  elif command -v busybox >/dev/null 2>&1; then
    dhcp_cmd="busybox udhcpc -i ${TAP} -n -q -t 10 -T 3"
  else
    cleanup_testtap
    die "tidak ada dhclient/udhcpc untuk uji — sudo apt install -y isc-dhcp-client"
  fi
  local dhcp_out=""
  local dhcp_rc=0
  if [[ "${DRY_RUN}" -eq 1 ]]; then
    # shellcheck disable=SC2086
    run timeout 40 ip netns exec "${NETNS}" ${dhcp_cmd}
    dhcp_rc=$?
  else
    # shellcheck disable=SC2086
    dhcp_out="$(timeout 40 ip netns exec "${NETNS}" ${dhcp_cmd} 2>&1)"
    dhcp_rc=$?
    printf '%s\n' "${dhcp_out}"
  fi

  # busybox udhcpc bisa tidak memasang alamat/route bila script down-nya
  # absen: ambil IP lease dari output/addr lalu pasang manual agar ping
  # ke gateway bermakna (bukti DHCP-nya tetap dari kliennya sendiri).
  local lease_ip=""
  local lease=""
  if [[ "${DRY_RUN}" -eq 0 ]]; then
    lease_ip="$(ip netns exec "${NETNS}" ip -4 -o addr show "${TAP}" 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -n 1)"
    if [[ -z "${lease_ip}" ]] && printf '%s' "${dhcp_out}" | grep -Eq 'lease of ([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+)'; then
      lease_ip="$(printf '%s' "${dhcp_out}" | sed -n 's/.*lease of \([0-9.]*\) obtained.*/\1/p' | head -n 1)"
    fi
    if [[ -n "${lease_ip}" ]]; then
      run ip netns exec "${NETNS}" ip addr replace "${lease_ip}/24" dev "${TAP}"
      run ip netns exec "${NETNS}" ip route replace default via "${ROUTER}" dev "${TAP}"
    fi
    lease="${lease_ip}"
  fi

  cap ip netns exec "${NETNS}" ip -br addr show "${TAP}"
  run ip netns exec "${NETNS}" ping -c 2 -W 3 "${ROUTER}"
  local ping_rc=$?

  cleanup_testtap

  if [[ "${DRY_RUN}" -eq 1 ]]; then
    echo "[dry-run] test-tap selesai dicetak (PASS hanya bila lease ${ROUTER%.*}.* dan ping gateway berhasil di run nyata)."
    return 0
  fi

  local gw_prefix="${ROUTER%.*}"
  if [[ "${dhcp_rc}" -eq 0 && "${ping_rc}" -eq 0 ]] && printf '%s' "${lease}" | grep -Eq "$(printf '%s' "${gw_prefix}" | sed 's/\./\\./g')\.[0-9]+"; then
    write_result "PASS tap ${TAP} dapat lease dari router lewat ${BRIDGE}: ${lease}; ping ${ROUTER} OK (lanjut OGPVE_CONFIRM_PERMANENT=1 $0 permanent)"
    echo "TEST-TAP PASS — AP/driver mendukung 4addr. Permanenkan dengan:"
    echo "  sudo OGPVE_CONFIRM_PERMANENT=1 $0 permanent"
    return 0
  fi

  write_result "FAIL-TAPDHCP lease=${lease:-<kosong>} dhcp_rc=${dhcp_rc} ping_rc=${ping_rc} (AP kemungkinan menolak MAC asing/WDS tidak didukung)"
  warn "TEST-TAP GAGAL — bridge dibiarkan aktif untuk inspeksi; kembalikan dengan: sudo $0 rollback"
  exit 1
}

do_permanent() {
  require_root
  if [[ "${OGPVE_CONFIRM_PERMANENT:-}" != "1" ]]; then
    if [[ "${DRY_RUN}" -eq 1 ]]; then
      warn "[dry-run] permanent nyata menolak tanpa OGPVE_CONFIRM_PERMANENT=1"
    else
      die "permanent menolak jalan tanpa OGPVE_CONFIRM_PERMANENT=1 (dan test-tap PASS lebih dulu)"
    fi
  fi

  local latest result=""
  latest="$(latest_backup)"
  if [[ -n "${latest}" && -f "${latest}/spike-result.txt" ]]; then
    result="$(head -n 1 "${latest}/spike-result.txt")"
  fi
  case "${result}" in
    PASS*) : ;;
    *)
      if [[ "${DRY_RUN}" -eq 1 ]]; then
        warn "[dry-run] permanent nyata menolak tanpa spike-result.txt berisi PASS (terbaca: '${result:-<kosong>}')"
      else
        die "permanent menolak: spike-result.txt terbaru belum PASS (terbaca: '${result:-<kosong>}') — jalankan test-tap dulu"
      fi
      ;;
  esac

  echo "== permanent: hook 4addr + ACL qemu bridge =="
  run install -d -m 0755 /etc/NetworkManager/dispatcher.d
  if [[ "${DRY_RUN}" -eq 1 ]]; then
    printf '+ cat > /etc/NetworkManager/dispatcher.d/90-ogpve-vmbr1-4addr <<EOF ... iw dev %s set 4addr on ... EOF\n' "${IFACE}"
  else
    cat > /etc/NetworkManager/dispatcher.d/90-ogpve-vmbr1-4addr <<EOF
#!/bin/sh
# OGPVE host dev: bridge ${BRIDGE} butuh mode 4-address (WDS) di ${IFACE}
# SEBELUM asosiasi. Dipasang oleh scripts/dev-vmbr1-wifi.sh permanent.
if [ "\$1" = "${IFACE}" ] && [ "\$2" = "pre-up" ]; then
  /usr/sbin/iw dev ${IFACE} set 4addr on >/dev/null 2>&1 || true
fi
EOF
    chmod 0755 /etc/NetworkManager/dispatcher.d/90-ogpve-vmbr1-4addr
  fi

  run install -d -m 0755 /etc/qemu
  run bash -c "grep -qx 'allow ${BRIDGE}' /etc/qemu/bridge.conf 2>/dev/null || echo 'allow ${BRIDGE}' >> /etc/qemu/bridge.conf"

  # Siklus down/up memicu dispatcher pre-up; verifikasi 4addr bertahan.
  run nmcli connection down "${BRIDGE}"
  run nmcli connection up "${BRIDGE}"
  cap iw dev "${IFACE}" info
  cap ip -br addr
  cap ip route
  echo "permanent selesai — verifikasi manual: 'iw dev ${IFACE} info' harus '4addr: on' dan default route via ${BRIDGE}."
}

case "${CMD}" in
  help|-h|--help|"") usage ;;
  preflight) do_preflight ;;
  backup) require_root; do_backup ;;
  spike) do_spike ;;
  test-tap) do_test_tap ;;
  permanent) do_permanent ;;
  rollback) do_rollback ;;
  *) printf 'ERROR: subcommand tidak dikenal: %s\n' "${CMD}" >&2; usage >&2; exit 2 ;;
esac
