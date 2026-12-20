#!/usr/bin/env bash
# run-dev.sh — lifecycle OGPVE mode dev di host ini (start/stop/restart/status/logs).
#
# Runbook lengkap: docs/run-manual-host-dev.md. Script ini mengotomatiskan §5b
# (menjalankan detached) dan §6 (stop/restart aman).
#
# Keamanan VM: `stop`/`restart` hanya mengirim SIGTERM ke ogpve-api/ogpve-agent.
# Agent TIDAK membunuh VM saat berhenti — proses QEMU tetap hidup (reparent ke
# systemd --user) dan collector agent baru me-reattach via pidfile+QMP di run-dir
# (terverifikasi 2026-12-19, uptime VM 100 tersambung).
#
# Pemakaian:
#   scripts/run-dev.sh status            # pid, health, VM yang hidup
#   scripts/run-dev.sh start [--build]   # jalankan agent+api detached; --build = make build-go dulu
#   scripts/run-dev.sh stop              # SIGTERM gracefull; VM tetap hidup
#   scripts/run-dev.sh restart [--build] # stop + start
#   scripts/run-dev.sh logs              # tail -f kedua log
#
# Override env: OGPVE_DEV_API_PORT (8080), OGPVE_DEV_AGENT_PORT (8081),
#               OGPVE_DEV_LOG_DIR (/tmp/opencode).
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

API_PORT="${OGPVE_DEV_API_PORT:-8080}"
AGENT_PORT="${OGPVE_DEV_AGENT_PORT:-8081}"
LOG_DIR="${OGPVE_DEV_LOG_DIR:-/tmp/opencode}"
DB="data/ogpve.db"
RUN_DIR="/tmp/ogpve-qemu"
SCOPE="scripts/cve/ogpve-packages.txt"
API_BIN="bin/ogpve-api"
AGENT_BIN="bin/ogpve-agent"
API_LOG="$LOG_DIR/api.log"
AGENT_LOG="$LOG_DIR/agent.log"

say()  { printf '%s\n' "$*"; }
die()  { printf 'GAGAL: %s\n' "$*" >&2; exit 1; }
pids() { pgrep -f "$1" 2>/dev/null || true; }

api_pids()   { pids "bin/ogpve-api( |$)"; }
agent_pids() { pids "bin/ogpve-agent( |$)"; }

port_busy() { # port_busy <port> — true bila ada LISTENER (siapa pun)
  ss -tln 2>/dev/null | awk '{print $4}' | grep -qE "[:.]$1\$"
}

owner_of_port() { # tampilkan proses pemakai port (untuk pesan error)
  ss -tlnp 2>/dev/null | grep -E "[:.]$1\b" | head -1 || true
}

vms_running() { # daftar VM hidup dari pidfile run-dir (sumber kebenaran collector)
  local f pid id out=""
  for f in "$RUN_DIR"/*.pid; do
    [ -e "$f" ] || continue
    pid="$(cat "$f" 2>/dev/null || true)"
    id="$(basename "$f" .pid)"
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      out="$out $id"
    fi
  done
  [ -n "$out" ] && say "VM hidup    :$out (TETAP aman saat stop/restart)" \
               || say "VM hidup    : (tidak ada)"
}

wait_health() { # wait_health <port> <nama> [detik=10]
  local port="$1" nama="$2" batas="${3:-10}" i
  for ((i = 0; i < batas; i++)); do
    if curl -fsS -m 2 "http://127.0.0.1:$port/health" >/dev/null 2>&1; then
      say "  $nama : health OK (port $port)"
      return 0
    fi
    sleep 1
  done
  say "  $nama : TIDAK health setelah ${batas}d — cek log: tail -n 40 <log>"
  return 1
}

do_build() {
  say "== build (make build-go) =="
  make build-go
}

preflight() {
  [ -x "$API_BIN" ] && [ -x "$AGENT_BIN" ] || \
    die "binary belum ada/usang — jalankan: make build-go (atau start --build)"
  [ -f "$DB" ] || say "catatan: $DB belum ada — API akan membuat DB baru (admin di-seed; password acak dicetak sekali di log)"
  if ! test -r /dev/kvm || ! test -w /dev/kvm; then
    say "peringatan: /dev/kvm tidak rw — VM tanpa KVM; perbaiki: sudo setfacl -m u:$USER:rw /dev/kvm"
  fi
}

# docker_group_warn: socket docker ada tetapi sesi peluncur TANPA grup docker →
# agent (mewarisi grup sesi ini) tidak bisa mengakses daemon → docker_available
# false. Keanggotaan grup berlaku di login BARU; terminal lama mempertahankan
# set grup lama (jebakan pasca usermod).
# JANGAN sarankan 'sg docker': egid=130 mematikan setup idmap child LXC
# unprivileged (terbukti 2026-12-20: sg docker → lxc-create gagal 'Error
# setting up {g,u}id mappings'; sesi tanpa sg → idmap OK).
docker_group_warn() {
  if [ -e /var/run/docker.sock ] && ! id -nG 2>/dev/null | tr ' ' '\n' | grep -qx docker; then
    say "peringatan: /var/run/docker.sock ADA tetapi sesi ini TIDAK bergrup docker —"
    say "  agent tidak akan bisa akses daemon (docker_available false)."
    say "  solusi: buka sesi login BARU (SSH/terminal baru pasca usermod;"
    say "  verifikasi: id -nG | grep docker), jalankan ulang skrip ini dari sana."
    say "  JANGAN 'sg docker': egid docker mematikan idmap LXC unprivileged."
  fi
}

cmd_start() {
  local build="${1:-0}"
  local ra api
  ra="$(agent_pids)"; api="$(api_pids)"
  if [ -n "$ra$api" ]; then
    say "agent/api sudah jalan — tidak ada yang di-start ulang (pakai: restart)"
    say "  agent pid: ${ra:-—} · api pid: ${api:-—}"
    return 0
  fi
  port_busy "$AGENT_PORT" && die "port $AGENT_PORT dipakai proses lain: $(owner_of_port "$AGENT_PORT")"
  port_busy "$API_PORT"   && die "port $API_PORT dipakai proses lain: $(owner_of_port "$API_PORT")"
  [ "$build" = "1" ] && do_build
  preflight
  docker_group_warn
  mkdir -p "$LOG_DIR"
  say "== start (detached, log ke $LOG_DIR) =="
  setsid nohup "./$AGENT_BIN" -listen "127.0.0.1:$AGENT_PORT" -db "$DB" \
    -run-dir "$RUN_DIR" -scope-file "$SCOPE" >> "$AGENT_LOG" 2>&1 &
  setsid nohup "./$API_BIN" -listen "127.0.0.1:$API_PORT" -db "$DB" \
    -agent-url "http://127.0.0.1:$AGENT_PORT" >> "$API_LOG" 2>&1 &
  wait_health "$AGENT_PORT" "agent" || true
  wait_health "$API_PORT" "api" || true
  vms_running
  say "UI: http://127.0.0.1:$API_PORT/ — logs: scripts/run-dev.sh logs"
}

cmd_stop() {
  local ra api
  ra="$(agent_pids)"; api="$(api_pids)"
  if [ -z "$ra$api" ]; then
    say "agent/api tidak sedang jalan."
  else
    say "== stop (SIGTERM gracefull; VM tidak disentuh) =="
    [ -n "$api" ] && kill -TERM $api
    [ -n "$ra" ] && kill -TERM $ra
    local i
    for ((i = 0; i < 10; i++)); do
      [ -z "$(agent_pids)" ] && [ -z "$(api_pids)" ] && break
      sleep 1
    done
    local sisa
    sisa="$(agent_pids) $(api_pids)"
    if [ -n "${sisa// /}" ]; then
      say "peringatan: masih hidup setelah 10d: $sisa — cek log, bila perlu kill -KILL manual"
    else
      say "agent/api berhenti gracefull."
    fi
  fi
  vms_running
}

cmd_status() {
  local ra api
  ra="$(agent_pids)"; api="$(api_pids)"
  say "repo       : $REPO_ROOT ($(git rev-parse --short HEAD 2>/dev/null || echo '?'))"
  say "agent      : ${ra:-TIDAK JALAN} $( [ -n "$ra" ] && ps -o etime= -p "$ra" | tr -d ' ' )"
  say "api        : ${api:-TIDAK JALAN} $( [ -n "$api" ] && ps -o etime= -p "$api" | tr -d ' ' )"
  curl -fsS -m 2 "http://127.0.0.1:$AGENT_PORT/health" >/dev/null 2>&1 \
    && say "agent health : OK (:$AGENT_PORT)" || say "agent health : —"
  curl -fsS -m 2 "http://127.0.0.1:$API_PORT/health" >/dev/null 2>&1 \
    && say "api health   : OK (:$API_PORT)" || say "api health   : —"
  vms_running
  say "log        : $API_LOG · $AGENT_LOG"
}

cmd_logs() {
  mkdir -p "$LOG_DIR"
  touch "$API_LOG" "$AGENT_LOG"
  exec tail -n 40 -f "$API_LOG" "$AGENT_LOG"
}

usage() {
  sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'
  exit 2
}

cmd="${1:-}"; shift || true
build=0
for a in "$@"; do
  case "$a" in
    --build) build=1 ;;
    *) die "argumen tidak dikenal: $a (lihat usage)" ;;
  esac
done

case "$cmd" in
  start)   cmd_start "$build" ;;
  stop)    cmd_stop ;;
  restart) cmd_stop; cmd_start "$build" ;;
  status)  cmd_status ;;
  logs)    cmd_logs ;;
  ""|-h|--help|help) usage ;;
  *)       die "perintah tidak dikenal: $cmd (start|stop|restart|status|logs)" ;;
esac
