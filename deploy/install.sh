#!/usr/bin/env bash
# Installer node OGPVE untuk Ubuntu Server 26.04 LTS (x86_64).
#
# Dua mode:
#   - Mode rilis (curl | bash, atau dijalankan di luar checkout repo): semua aset
#     (binary, unit systemd, daftar paket CVE) diunduh dari GitHub Releases
#     origrata/OGPVE dan diverifikasi SHA-256 SEBELUM perubahan sistem apa pun.
#       curl -fsSL https://github.com/origrata/OGPVE/releases/latest/download/install.sh | sudo bash
#   - Mode repo (dijalankan dari checkout repo ini): unit + daftar paket CVE lokal,
#     binary dari bin/ lokal bila ada; tanpa bin/ binary tetap diunduh dari rilis.
#     sudo ./deploy/install.sh
#
# Idempotent: menjalankan ulang aman (env yang ada tidak ditimpa, data tidak disentuh,
# service di-stop sebelum binary diganti agar upgrade mulus).
#   sudo ./deploy/install.sh
#   sudo ./deploy/install.sh --bridge-iface enp2s0f0    # buat vmbr0 dari NIC fisik
#   sudo ./deploy/install.sh --version v0.1.0           # pin versi rilis
#   ./deploy/install.sh --dry-run --force-os           # tanpa mengubah apa pun
set -euo pipefail

# ---------------------------------------------------------------- mode repo/rilis
# Di bawah `curl | bash` BASH_SOURCE tidak terdefinisi → guard :- wajib (set -u).
SCRIPT_SRC="${BASH_SOURCE[0]:-}"
SCRIPT_DIR=""
REPO_ROOT=""
REPO_MODE=0
if [[ -n "${SCRIPT_SRC}" ]]; then
  SCRIPT_DIR="$(cd "$(dirname "${SCRIPT_SRC}")" && pwd)"
  REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
  if [[ -d "${REPO_ROOT}/deploy/systemd" && -f "${REPO_ROOT}/scripts/cve/ogpve-packages.txt" ]]; then
    REPO_MODE=1
  fi
fi

DRY_RUN=0
FORCE_OS=0
SKIP_APT=0
ASSUME_YES=0
UNINSTALL=0
WITH_DOCKER=0
STORAGE_PATH="/var/lib/ogpve/storage"
API_LISTEN_DEFAULT="0.0.0.0:8006"
BRIDGE_NAME="vmbr0"
BRIDGE_IFACE=""
VERSION_PIN="${OGPVE_VERSION:-}"
WORK=""

usage() {
  cat <<'EOF'
OGPVE installer — node Ubuntu Server 26.04 LTS

  sudo ./deploy/install.sh [opsi]
  curl -fsSL https://github.com/origrata/OGPVE/releases/latest/download/install.sh | sudo bash [opsi via: sudo bash -s -- ...]

Opsi:
  --dry-run                 cetak semua aksi tanpa mengubah sistem
  --force-os                lanjut walau bukan Ubuntu 26.04 (hanya untuk uji)
  --skip-apt                jangan jalankan apt (paket sudah terpasang)
  --storage-path DIR        path storage pool default (default /var/lib/ogpve/storage)
  --api-listen ADDR         alamat dengar API (default 0.0.0.0:8006)
  --bridge NAME             nama bridge host (default vmbr0)
  --bridge-iface NIC        NIC fisik yang dijadikan port bridge via netplan
                            (WAJIB konfirmasi interaktif/env OGPVE_CONFIRM_BRIDGE=1;
                             peringatan: IP host pada NIC itu harus dipindah ke bridge)
  --admin-user NAME         username admin pertama (default admin)
  --version V               pin versi rilis yang dipasang (default: rilis terbaru;
                            env setara OGPVE_VERSION)
  --with-docker             instal Docker Engine (docker.io) + beri user ogpve akses
                            socket-nya (fitur container Docker; lihat catatan keamanan)
  --yes                     jawab ya untuk semua konfirmasi
  --uninstall               berhenti/nonaktifkan service & hapus unit+binary (data tetap)
  -h, --help                tampilkan bantuan ini

Env khusus:
  OGPVE_ADMIN_PASSWORD      password admin pertama (bila tidak diisi, API membuat
                            password acak dan mencetaknya sekali di log jurnal)
  OGPVE_VERSION             versi rilis yang dipasang (setara --version V)
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --dry-run) DRY_RUN=1 ;;
    --force-os) FORCE_OS=1 ;;
    --skip-apt) SKIP_APT=1 ;;
    --yes) ASSUME_YES=1 ;;
    --uninstall) UNINSTALL=1 ;;
    --storage-path) shift; STORAGE_PATH="${1:?--storage-path butuh nilai}" ;;
    --api-listen) shift; API_LISTEN_DEFAULT="${1:?--api-listen butuh nilai}" ;;
    --bridge) shift; BRIDGE_NAME="${1:?--bridge butuh nilai}" ;;
    --bridge-iface) shift; BRIDGE_IFACE="${1:?--bridge-iface butuh nilai}" ;;
    --admin-user) shift; ADMIN_USER_FLAG="${1:?--admin-user butuh nilai}" ;;
    --version) shift; VERSION_PIN="${1:?--version butuh nilai}" ;;
    --with-docker) WITH_DOCKER=1 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "opsi tidak dikenal: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done
ADMIN_USER_FLAG="${ADMIN_USER_FLAG:-admin}"
VERSION_PIN="${VERSION_PIN:-${OGPVE_VERSION:-}}"

# RELEASE_BASE bergantung pada VERSION_PIN yang sudah final (pasca-parsing) —
# dihitung DI SINI, bukan di atas skrip (bug: dihitung terlalu awal = selalu "latest").
RELEASE_REPO="origrata/OGPVE"
if [[ -n "${VERSION_PIN}" ]]; then
  RELEASE_BASE="https://github.com/${RELEASE_REPO}/releases/download/${VERSION_PIN}"
else
  RELEASE_BASE="https://github.com/${RELEASE_REPO}/releases/latest/download"
fi

run() {
  printf '+ %s\n' "$*"
  if [[ "${DRY_RUN}" -eq 1 ]]; then
    return 0
  fi
  "$@"
}

warn() { printf 'PERINGATAN: %s\n' "$*" >&2; }
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

confirm() {
  # $1 = pertanyaan. Mengembalikan 0 bila boleh lanjut.
  # Dibaca dari /dev/tty, BUKAN stdin: di bawah `curl | bash` stdin adalah badan
  # skrip — membacanya akan "memakan" baris skrip berikutnya.
  if [[ "${ASSUME_YES}" -eq 1 || "${OGPVE_CONFIRM_BRIDGE:-}" == "1" ]]; then
    return 0
  fi
  if [[ ! -e /dev/tty ]]; then
    return 1
  fi
  local ans
  read -r -p "$1 [y/N] " ans < /dev/tty || return 1
  [[ "${ans}" == "y" || "${ans}" == "Y" ]]
}

# ---------------------------------------------------------------- cek awal
if [[ -r /etc/os-release ]]; then
  # shellcheck disable=SC1091
  . /etc/os-release
fi
if [[ "${ID:-}" != "ubuntu" || "${VERSION_ID:-}" != "26.04" ]]; then
  msg="distro terdeteksi: ID=${ID:-?} VERSION_ID=${VERSION_ID:-?} — target resmi adalah Ubuntu 26.04 LTS"
  if [[ "${FORCE_OS}" -eq 1 || "${DRY_RUN}" -eq 1 ]]; then
    warn "${msg} (dilanjutkan karena --force-os/--dry-run)"
  else
    die "${msg}. Gunakan --force-os bila Anda yakin."
  fi
fi

if [[ "${EUID}" -ne 0 && "${DRY_RUN}" -eq 0 ]]; then
  die "installer harus dijalankan sebagai root: sudo $0 $*"
fi

# ---------------------------------------------------------------- uninstall
if [[ "${UNINSTALL}" -eq 1 ]]; then
  if ! confirm "Copot OGPVE dari node ini? Data & storage TIDAK dihapus. Lanjut?"; then
    echo "dibatalkan."
    exit 0
  fi
  run systemctl disable --now ogpve-api.service ogpve-agent.service
  run rm -f /etc/systemd/system/ogpve-api.service /etc/systemd/system/ogpve-agent.service
  run rm -f /usr/local/bin/ogpve-api /usr/local/bin/ogpve-agent
  run systemctl daemon-reload
  echo "Selesai. Data tetap di /var/lib/ogpve dan konfigurasi di /etc/ogpve."
  echo "Bridge ${BRIDGE_NAME} (bila dibuat installer) tidak diubah otomatis — hapus /etc/netplan/90-ogpve.yaml secara manual bila perlu."
  exit 0
fi

# ---------------------------------------------------------------- aset instalasi
# Sumber aset: mode repo memakai file lokal; yang tidak tersedia lokal diunduh dari
# GitHub Releases dan DIVERIFIKASI SHA-256 sebelum mutasi sistem pertama (binary
# yang korup/salah versi tidak pernah menyentuh sistem).
API_BIN=""
AGENT_BIN=""
API_UNIT=""
AGENT_UNIT=""
PKG_LIST=""
DOWNLOAD_ASSETS=()

if [[ "${REPO_MODE}" -eq 1 && -x "${REPO_ROOT}/bin/ogpve-api" && -x "${REPO_ROOT}/bin/ogpve-agent" ]]; then
  API_BIN="${REPO_ROOT}/bin/ogpve-api"
  AGENT_BIN="${REPO_ROOT}/bin/ogpve-agent"
else
  DOWNLOAD_ASSETS+=(ogpve-api-linux-amd64 ogpve-agent-linux-amd64)
fi

if [[ "${REPO_MODE}" -eq 1 ]]; then
  API_UNIT="${REPO_ROOT}/deploy/systemd/ogpve-api.service"
  AGENT_UNIT="${REPO_ROOT}/deploy/systemd/ogpve-agent.service"
  PKG_LIST="${REPO_ROOT}/scripts/cve/ogpve-packages.txt"
else
  DOWNLOAD_ASSETS+=(ogpve-api.service ogpve-agent.service ogpve-packages.txt)
fi

if [[ ${#DOWNLOAD_ASSETS[@]} -gt 0 ]]; then
  DOWNLOAD_ASSETS+=(sha256sums.txt)
  if [[ "${DRY_RUN}" -eq 1 ]]; then
    # Dry-run: cetak rencana unduh tanpa menyentuh jaringan/sistem.
    WORK="<tempdir>"
    for asset in "${DOWNLOAD_ASSETS[@]}"; do
      run curl -fsSL "${RELEASE_BASE}/${asset}" -o "${WORK}/${asset}"
    done
    run sha256sum -c --ignore-missing "${WORK}/sha256sums.txt"
  else
    # Cek arsitektur paling awal di jalur unduh nyata: aset rilis hanya amd64.
    # (Mode repo dengan bin/ lokal TIDAK melewati sini — build native arm64 valid.)
    if [[ "$(uname -m)" != "x86_64" ]]; then
      die "aset rilis amd64 saja; arsitektur ini $(uname -m) — jalankan dari checkout repo (mode repo) atau tunggu aset arm64"
    fi
    WORK="$(mktemp -d)"
    trap 'rm -rf "${WORK}"' EXIT
    for asset in "${DOWNLOAD_ASSETS[@]}"; do
      echo "Mengunduh ${RELEASE_BASE}/${asset} ..."
      curl -fsSL "${RELEASE_BASE}/${asset}" -o "${WORK}/${asset}" || die "unduh aset gagal: ${asset} — periksa koneksi dan versi (basis: ${RELEASE_BASE})"
    done
    # --ignore-missing: mode repo tanpa bin/ hanya mengunduh sebagian aset;
    # semua yang diunduh tetap diverifikasi penuh.
    (cd "${WORK}" && sha256sum -c --ignore-missing sha256sums.txt) || die "verifikasi SHA-256 aset rilis gagal — tidak ada perubahan sistem yang dilakukan"
  fi
fi

if [[ -z "${API_BIN}" ]]; then
  API_BIN="${WORK}/ogpve-api-linux-amd64"
  AGENT_BIN="${WORK}/ogpve-agent-linux-amd64"
fi
if [[ -z "${API_UNIT}" ]]; then
  API_UNIT="${WORK}/ogpve-api.service"
  AGENT_UNIT="${WORK}/ogpve-agent.service"
  PKG_LIST="${WORK}/ogpve-packages.txt"
fi

# ---------------------------------------------------------------- paket host
# Catatan resolute (26.04): 'qemu-kvm' kini HANYA paket virtual (tanpa kandidat
# instalasi) — pakai 'qemu-system-x86'. Biner qemu-bridge-helper
# (/usr/lib/qemu/qemu-bridge-helper) dibundel paket 'qemu-system-common'
# (dependensi qemu-system-x86); paket tersendiri 'qemu-bridge-helper' sudah tidak
# ada di arsip resolute. Diverifikasi live: E2E guest 26.04 + apt-cache policy.
PACKAGES=(
  qemu-system-x86 qemu-utils ovmf seabios
  genisoimage cloud-image-utils cpu-checker lxc lxc-templates
  bridge-utils iproute2 iptables nftables socat
  lvm2 thin-provisioning-tools nfs-common open-iscsi
  ca-certificates curl wget tar gzip xz-utils zstd
  apparmor-utils openssl ubuntu-advantage-tools
  # iw: mode 4-address (WDS) untuk bridge Wi-Fi dari UI (internal/hostnet).
  # iputils-ping: ping gateway pada uji veth-netns (TapDHCPTest).
  iw iputils-ping
  # network-manager + wpasupplicant: backend konfigurasi bridge dari UI
  # (nmcli) — di node server netplan renderer networkd tidak diubah
  # installer; NM terpasang agar interface Wi-Fi bisa dikelola NM.
  # isc-dhcp-client: dhclient, klien DHCP pertama untuk uji veth
  # TapDHCPTest (fallback busybox udhcpc bila dhclient absen).
  network-manager wpasupplicant isc-dhcp-client
)
if [[ "${SKIP_APT}" -eq 0 ]]; then
  run apt-get update
  run env DEBIAN_FRONTEND=noninteractive apt-get install -y "${PACKAGES[@]}"
  # Daemon NM harus jalan saat boot agar backend bridge UI tersedia;
  # enable saja (tanpa --now: jangan ganggu koneksi yang sedang berjalan).
  run systemctl enable NetworkManager.service || true
  if [[ "${WITH_DOCKER}" -eq 1 ]]; then
    run env DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io
    run systemctl enable --now docker
  fi
else
  echo "Melewati apt (--skip-apt)."
fi

# ---------------------------------------------------------------- user & direktori
if ! id ogpve >/dev/null 2>&1; then
  run useradd --system --home-dir /var/lib/ogpve --shell /usr/sbin/nologin ogpve
fi
run usermod -aG kvm ogpve
if [[ "${WITH_DOCKER}" -eq 1 ]]; then
  run usermod -aG docker ogpve
fi
# Rentang subuid/subgid untuk container unprivileged milik user ogpve (ADR-0001).
run bash -c "touch /etc/subuid /etc/subgid; grep -qx 'ogpve:100000:65536' /etc/subuid || echo 'ogpve:100000:65536' >> /etc/subuid; grep -qx 'ogpve:100000:65536' /etc/subgid || echo 'ogpve:100000:65536' >> /etc/subgid"
# Izin user ogpve memasang veth ke bridge pada mode unprivileged.
run bash -c "install -d -m 0755 /etc/lxc; touch /etc/lxc/lxc-usernet; grep -qx 'ogpve veth ${BRIDGE_NAME} 10' /etc/lxc/lxc-usernet || echo 'ogpve veth ${BRIDGE_NAME} 10' >> /etc/lxc/lxc-usernet"
# Konfigurasi default LXC user ogpve (idmap dari rentang subuid di atas).
if [[ "${DRY_RUN}" -eq 0 && -e /var/lib/ogpve/.config/lxc/default.conf ]]; then
  echo "Tetap memakai konfigurasi LXC user yang ada: /var/lib/ogpve/.config/lxc/default.conf"
else
  run install -d -o ogpve -g ogpve -m 0750 /var/lib/ogpve/.config/lxc
  printf '+ menulis /var/lib/ogpve/.config/lxc/default.conf (idmap 100000:65536)\n'
  if [[ "${DRY_RUN}" -eq 0 ]]; then
    printf 'lxc.include = /etc/lxc/default.conf\nlxc.idmap = u 0 100000 65536\nlxc.idmap = g 0 100000 65536\n' > /var/lib/ogpve/.config/lxc/default.conf
    chown ogpve:ogpve /var/lib/ogpve/.config/lxc/default.conf
    chmod 0644 /var/lib/ogpve/.config/lxc/default.conf
  fi
fi
run install -d -o ogpve -g ogpve -m 0750 /var/lib/ogpve
run install -d -o ogpve -g ogpve -m 0750 /var/lib/ogpve/data
run install -d -o ogpve -g ogpve -m 0750 "${STORAGE_PATH}"
for sub in iso import images backups template; do
  run install -d -o ogpve -g ogpve -m 0750 "${STORAGE_PATH}/${sub}"
done
run install -d -o root -g ogpve -m 0750 /etc/ogpve

# ---------------------------------------------------------------- binary & konfigurasi
# Upgrade safety: hentikan service lebih dulu agar binary yang sedang berjalan
# tidak diganti di bawah proses (ETXTBSY) dan tidak terjadi service campur versi.
if [[ -f /etc/systemd/system/ogpve-api.service || -f /etc/systemd/system/ogpve-agent.service ]]; then
  run systemctl stop ogpve-api.service ogpve-agent.service || true
fi
run install -D -m 0755 "${API_BIN}" /usr/local/bin/ogpve-api
run install -D -m 0755 "${AGENT_BIN}" /usr/local/bin/ogpve-agent
run install -D -m 0644 "${API_UNIT}" /etc/systemd/system/ogpve-api.service
run install -D -m 0644 "${AGENT_UNIT}" /etc/systemd/system/ogpve-agent.service
run install -D -m 0644 "${PKG_LIST}" /etc/ogpve/ogpve-packages.txt

write_env_if_absent() {
  local file="$1"; shift
  if [[ -e "${file}" ]]; then
    echo "Tetap memakai konfigurasi lama: ${file}"
    return 0
  fi
  printf '+ membuat %s\n' "${file}"
  if [[ "${DRY_RUN}" -eq 1 ]]; then
    printf '%s\n' "$@" | sed 's/^/  /'
    return 0
  fi
  printf '%s\n' "$@" > "${file}"
  chgrp ogpve "${file}"
  chmod 0640 "${file}"
}

API_ENV_LINES=(
  "OGPVE_API_LISTEN=${API_LISTEN_DEFAULT}"
  "OGPVE_DB_PATH=/var/lib/ogpve/data/ogpve.db"
  "OGPVE_AGENT_URL=http://127.0.0.1:8081"
  "OGPVE_ADMIN_USERNAME=${ADMIN_USER_FLAG}"
)
if [[ -n "${OGPVE_ADMIN_PASSWORD:-}" ]]; then
  API_ENV_LINES+=("OGPVE_ADMIN_PASSWORD=${OGPVE_ADMIN_PASSWORD}")
fi
# Kunci enkripsi MFA: digenerate sekali saat api.env pertama dibuat.
# KEHILANGAN KUNCI INI = rahasia TOTP yang sudah aktif tidak bisa didekripsi
# (user MFA terkunci sampai administrator menonaktifkan MFA mereka) — cadangkan api.env.
if [[ -n "${OGPVE_ENCRYPTION_KEY:-}" ]]; then
  API_ENV_LINES+=("OGPVE_ENCRYPTION_KEY=${OGPVE_ENCRYPTION_KEY}")
elif [[ "${DRY_RUN}" -eq 1 ]]; then
  API_ENV_LINES+=("OGPVE_ENCRYPTION_KEY=<digenerate-saat-install-asli>")
elif command -v openssl >/dev/null 2>&1; then
  API_ENV_LINES+=("OGPVE_ENCRYPTION_KEY=$(openssl rand -base64 32)")
else
  warn "openssl tidak ditemukan — OGPVE_ENCRYPTION_KEY tidak digenerate; enrollment MFA nonaktif sampai kunci diset manual."
fi
write_env_if_absent /etc/ogpve/api.env "${API_ENV_LINES[@]}"

write_env_if_absent /etc/ogpve/agent.env \
  "OGPVE_AGENT_LISTEN=127.0.0.1:8081" \
  "OGPVE_DB_PATH=/var/lib/ogpve/data/ogpve.db" \
  "OGPVE_QEMU_RUN_DIR=/run/ogpve/qemu" \
  "OGPVE_CVE_SCOPE=/etc/ogpve/ogpve-packages.txt"

# ---------------------------------------------------------------- bridge helper ACL
run install -d -m 0755 /etc/qemu
BRIDGE_CONF=/etc/qemu/bridge.conf
if [[ "${DRY_RUN}" -eq 0 && -f "${BRIDGE_CONF}" ]] && grep -qx "allow ${BRIDGE_NAME}" "${BRIDGE_CONF}"; then
  echo "ACL bridge sudah ada: ${BRIDGE_NAME}"
else
  run bash -c "grep -qx 'allow ${BRIDGE_NAME}' ${BRIDGE_CONF} 2>/dev/null || echo 'allow ${BRIDGE_NAME}' >> ${BRIDGE_CONF}"
fi

# ---------------------------------------------------------------- netplan bridge (opsional, berkonfirmasi)
NETPLAN_FILE=/etc/netplan/90-ogpve.yaml
if [[ -n "${BRIDGE_IFACE}" ]]; then
  echo
  echo "PERINGATAN: membuat bridge ${BRIDGE_NAME} dari NIC fisik ${BRIDGE_IFACE}."
  echo "Bila NIC itu membawa IP manajemen host, IP tersebut harus dipindah ke bridge"
  echo "agar host tetap terjangkau. Installer TIDAK memindahkan alamat IP secara otomatis."
  if confirm "Lanjutkan membuat ${NETPLAN_FILE} dan menjalankan 'netplan apply'?"; then
    if [[ "${DRY_RUN}" -eq 0 && -f "${NETPLAN_FILE}" ]]; then
      run cp -a "${NETPLAN_FILE}" "${NETPLAN_FILE}.bak.$(date +%Y%m%d%H%M%S)"
    fi
    printf '+ menulis %s (bridge %s dengan port %s)\n' "${NETPLAN_FILE}" "${BRIDGE_NAME}" "${BRIDGE_IFACE}"
    if [[ "${DRY_RUN}" -eq 0 ]]; then
      cat > "${NETPLAN_FILE}" <<EOF
network:
  version: 2
  renderer: networkd
  bridges:
    ${BRIDGE_NAME}:
      interfaces: [${BRIDGE_IFACE}]
      dhcp4: false
      dhcp6: false
EOF
      chmod 0600 "${NETPLAN_FILE}"
      run netplan generate
      run netplan apply
    fi
  else
    warn "pembuatan bridge dilewati. Buat manual nanti: bridge ${BRIDGE_NAME} kosong lebih dulu (installer tetap mengizinkan ACL di atas), lalu tambahkan port/IP dengan netplan."
  fi
else
  echo "Tanpa --bridge-iface: tidak menyentuh netplan. Guest mode bridge butuh bridge '${BRIDGE_NAME}' dari admin (mis. netplan), atau runtime akan memakai user-mode NAT dengan peringatan di log task."
fi

# ---------------------------------------------------------------- AppArmor (best-effort)
if [[ -d /etc/apparmor.d ]] && command -v aa-status >/dev/null 2>&1; then
  LOCAL_PROFILE=/etc/apparmor.d/local/usr.bin.qemu-system-x86_64
  printf '+ menulis override lokal AppArmor: %s\n' "${LOCAL_PROFILE}"
  if [[ "${DRY_RUN}" -eq 0 ]]; then
    install -d -m 0755 "$(dirname "${LOCAL_PROFILE}")"
    cat > "${LOCAL_PROFILE}" <<EOF
# Tambahan lokal OGPVE: izin tulis storage & runtime directory sendiri.
${STORAGE_PATH}/** rwk,
/var/lib/ogpve/** rwk,
/run/ogpve/** rwk,
EOF
    # Profil utama Ubuntu biasanya meng-include berkas local ini; bila belum, ingatkan.
    if ! grep -rq "local/usr.bin.qemu-system" /etc/apparmor.d/usr.bin.qemu-system-* 2>/dev/null; then
      warn "profil utama qemu-system tidak meng-include local/usr.bin.qemu-system-x86_64 — tambahkan include tersebut manual, atau VM dengan storage di ${STORAGE_PATH} mungkin ditolak AppArmor."
    fi
    run systemctl reload apparmor.service
  fi
else
  echo "AppArmor tidak terdeteksi berjalan — melewati override lokal."
fi

# ---------------------------------------------------------------- systemd & validasi
run systemctl daemon-reload
run systemctl enable ogpve-agent.service ogpve-api.service
run systemctl restart ogpve-agent.service
run systemctl restart ogpve-api.service

if [[ "${DRY_RUN}" -eq 0 ]]; then
  echo "Menunggu service sehat..."
  ok=0
  for _ in $(seq 1 30); do
    if curl -fsS "http://127.0.0.1:8081/health" >/dev/null 2>&1 && curl -fsS "http://127.0.0.1:$(echo "${API_LISTEN_DEFAULT}" | awk -F: '{print $NF}')/health" >/dev/null 2>&1; then
      ok=1
      break
    fi
    sleep 1
  done
  if [[ "${ok}" -ne 1 ]]; then
    warn "health-check belum hijau. Periksa: journalctl -u ogpve-agent -u ogpve-api --no-pager"
  fi
  if ! runuser -u ogpve -- test -rwx /dev/kvm 2>/dev/null; then
    warn "user ogpve belum bisa mengakses /dev/kvm (grup kvm?). Periksa: ls -l /dev/kvm; id ogpve"
  fi
  if command -v kvm-ok >/dev/null 2>&1; then
    kvm-ok || warn "kvm-ok melaporkan masalah virtualisasi (periksa BIOS/firmware & modul kvm)."
  fi
  if [[ "${WITH_DOCKER}" -eq 1 ]]; then
    if runuser -u ogpve -- docker version >/dev/null 2>&1; then
      echo "Docker aktif — user ogpve bisa mengakses socket."
    else
      warn "Docker terpasang tapi user ogpve belum bisa akses socket. Periksa: id ogpve; lalu: sudo systemctl restart ogpve-agent"
    fi
  fi
fi

# ---------------------------------------------------------------- catatan keamanan docker
if [[ "${WITH_DOCKER}" -eq 1 ]]; then
  cat >&2 <<'EOF'
CATATAN KEAMANAN: --with-docker menempatkan user ogpve di grup docker — setara root
di host ini (socket daemon Docker). Batasi siapa yang boleh menjalankan instalasi
dengan flag ini; tanpa flag tersebut Docker tidak disentuh.
EOF
fi

# ---------------------------------------------------------------- versi terpasang
echo "versi terpasang: ${VERSION_PIN:-latest (resolves ke rilis terbaru)}"
run ogpve-api -version || true
run ogpve-agent -version || true

cat <<EOF

OGPVE node terpasang.
  API:        http://<host>:$(echo "${API_LISTEN_DEFAULT}" | awk -F: '{print $NF}')  (di host ini: http://127.0.0.1:$(echo "${API_LISTEN_DEFAULT}" | awk -F: '{print $NF}'))
  Agent:      127.0.0.1:8081 (loopback node ini)
  Storage:    ${STORAGE_PATH} (tambah pool lain dari UI/API)
  Bridge:     ${BRIDGE_NAME} (ACL qemu-bridge-helper sudah dikonfigurasi)

Langkah berikutnya:
  1. Buka UI, login sebagai '${ADMIN_USER_FLAG}'. Bila password tidak di-set via env,
     API mencetak password acak sekali di log: journalctl -u ogpve-api | grep -i password
  2. Buat storage pool bila path default tidak dipakai, lalu unggah ISO/cloud-image.
  3. CVE host: jalankan pelacak dari repo (make cve-check) dan ubuntu-security-status.
EOF