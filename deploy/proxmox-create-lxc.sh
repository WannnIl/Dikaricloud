#!/usr/bin/env bash
set -Eeuo pipefail

# ==============================================================================
# Dikaricloud — Provisioner Otomatis LXC Container di Host Proxmox VE (root@pve)
# Membuat LXC Debian 12 unprivileged dengan mapping UID/GID standar Proxmox,
# mendorong kode ke container, lalu menjalankan deploy/install.sh di dalamnya.
# ==============================================================================

CTID=""
CT_HOSTNAME="dikaricloud"
MODE="docker"
STORAGE="local-lvm"
TEMPLATE_STORAGE="local"
DISK_GB=""
RAM_MB=""
CORES="2"
BRIDGE="vmbr0"
IP_ADDR="dhcp"
GATEWAY=""
HOST_DATA_DIR=""
HOST_DATA_MOUNT=""
HOST_DATA_UUID=""
HOST_MOUNT_SIGNATURE=""
GUEST_DATA_DIR=""
INSTALL_DIR="/opt/dikaricloud"
PORT="8080"
ADMIN_USER="admin"
ADMIN_EMAIL="admin@dikaricloud.local"
ADMIN_PASS=""
ADMIN_PASS_FILE=""
TZ_NAME="Asia/Jakarta"
UNATTENDED=0

if [ -t 1 ]; then
  C_RESET=$'\033[0m'
  C_BOLD=$'\033[1m'
  C_GREEN=$'\033[32m'
  C_YELLOW=$'\033[33m'
  C_RED=$'\033[31m'
  C_CYAN=$'\033[36m'
else
  C_RESET=""
  C_BOLD=""
  C_GREEN=""
  C_YELLOW=""
  C_RED=""
  C_CYAN=""
fi

info()  { echo "${C_CYAN}[PVE-INFO]${C_RESET} $*"; }
ok()    { echo "${C_GREEN}[PVE-OK]${C_RESET} $*"; }
warn()  { echo "${C_YELLOW}[PVE-WARN]${C_RESET} $*"; }
err()   { echo "${C_RED}[PVE-ERROR]${C_RESET} $*" >&2; }

usage() {
  cat <<'EOF'
Dikaricloud Proxmox VE LXC Provisioner (Jalankan langsung di Shell Host Proxmox!)

Penggunaan:
  bash deploy/proxmox-create-lxc.sh [OPSI]

Opsi Container Proxmox:
  --ctid <id>                ID LXC Container (default: ID kosong berikutnya dari pvesh)
  --hostname <nama>          Hostname container (default: dikaricloud)
  --mode <docker|systemd>    Mode di dalam LXC: docker (default) atau systemd (~20MB RAM)
  --storage <nama>           Storage pool Proxmox untuk rootfs LXC (default: local-lvm)
  --template-storage <nama>  Storage pool untuk template LXC (default: local)
  --disk-gb <ukuran>         Ukuran root disk LXC dalam GB (default: 8 docker / 4 systemd)
  --ram-mb <ukuran>          RAM LXC dalam MB (default: 1536 docker / 1024 systemd)
  --cores <jumlah>           Jumlah vCPU core (default: 2)
  --bridge <vmbr>            Bridge jaringan Proxmox (default: vmbr0)
  --ip <dhcp|CIDR>           IP container, mis. dhcp atau 192.168.1.50/24 (default: dhcp)
  --gw <gateway>             Gateway IPv4 (wajib jika --ip menggunakan CIDR statis)
  --host-data-dir <path>     Direktori khusus Dikaricloud di host untuk bind-mount
  --host-data-mount <path>   Titik mount host yang harus aktif untuk direktori data
  --host-data-uuid <uuid>    UUID filesystem host yang diharapkan, jika tersedia
  --guest-data-dir <path>    Direktori data di LXC (default: /mnt/dikaricloud-data untuk bind, /var/lib/dikaricloud untuk disk LXC)

Opsi Aplikasi Dikaricloud:
  --install-dir <path>       Direktori kode dan konfigurasi di LXC (default: /opt/dikaricloud)
  --port <port>              Port HTTP Dikaricloud (default: 8080)
  --admin-user <username>    Username admin awal (default: admin)
  --admin-email <email>      Email admin awal (default: admin@dikaricloud.local)
  --admin-pass-file <path>   Baca password dari file privat di host
  --admin-pass <password>    Password admin awal (kosong = buat acak otomatis)
  --tz <timezone>            Zona waktu (default: Asia/Jakarta)
  -y, --unattended           Jalankan tanpa prompt interaktif
  -h, --help                 Tampilkan bantuan ini

Contoh:
  # Wizard interaktif di Proxmox Host:
  bash deploy/proxmox-create-lxc.sh

  # Provision otomatis dengan ID tersedia berikutnya dan jaringan DHCP:
  bash deploy/proxmox-create-lxc.sh -y --mode docker
EOF
}

parse_args() {
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --ctid)
        [[ $# -ge 2 && -n "$2" ]] || { err "Opsi --ctid membutuhkan ID."; exit 1; }
        CTID="$2"; shift 2 ;;
      --hostname) CT_HOSTNAME="$2"; shift 2 ;;
      --mode) MODE="$2"; shift 2 ;;
      --storage) STORAGE="$2"; shift 2 ;;
      --template-storage) TEMPLATE_STORAGE="$2"; shift 2 ;;
      --disk-gb) DISK_GB="$2"; shift 2 ;;
      --ram-mb) RAM_MB="$2"; shift 2 ;;
      --cores) CORES="$2"; shift 2 ;;
      --bridge) BRIDGE="$2"; shift 2 ;;
      --ip) IP_ADDR="$2"; shift 2 ;;
      --gw) GATEWAY="$2"; shift 2 ;;
      --host-data-dir) HOST_DATA_DIR="$2"; shift 2 ;;
      --host-data-mount)
        [[ $# -ge 2 && -n "$2" ]] || { err "Opsi --host-data-mount membutuhkan titik mount."; exit 1; }
        HOST_DATA_MOUNT="$2"; shift 2 ;;
      --host-data-uuid)
        [[ $# -ge 2 && -n "$2" ]] || { err "Opsi --host-data-uuid membutuhkan UUID filesystem."; exit 1; }
        HOST_DATA_UUID="$2"; shift 2 ;;
      --guest-data-dir)
        [[ $# -ge 2 && -n "$2" ]] || { err "Opsi --guest-data-dir membutuhkan direktori."; exit 1; }
        GUEST_DATA_DIR="$2"; shift 2 ;;
      --install-dir)
        [[ $# -ge 2 && -n "$2" ]] || { err "Opsi --install-dir membutuhkan direktori."; exit 1; }
        INSTALL_DIR="$2"; shift 2 ;;
      --port) PORT="$2"; shift 2 ;;
      --admin-user) ADMIN_USER="$2"; shift 2 ;;
      --admin-email) ADMIN_EMAIL="$2"; shift 2 ;;
      --admin-pass-file) ADMIN_PASS_FILE="$2"; shift 2 ;;
      --admin-pass) ADMIN_PASS="$2"; shift 2 ;;
      --tz) TZ_NAME="$2"; shift 2 ;;
      -y|--unattended) UNATTENDED=1; shift ;;
      -h|--help) usage; exit 0 ;;
      *) err "Argumen tidak dikenal: $1"; usage; exit 1 ;;
    esac
  done
}

apply_mode_defaults() {
  if [ "$MODE" != "docker" ] && [ "$MODE" != "systemd" ]; then
    err "Mode '$MODE' tidak valid. Pilih 'docker' atau 'systemd'."
    exit 1
  fi

  if [ -z "$DISK_GB" ]; then
    DISK_GB="$([ "$MODE" = "docker" ] && echo "8" || echo "4")"
  fi
  if [ -z "$RAM_MB" ]; then
    RAM_MB="$([ "$MODE" = "docker" ] && echo "1536" || echo "1024")"
  fi
}

require_proxmox_host() {
  if [ "${EUID:-$(id -u)}" -ne 0 ]; then
    err "Skrip ini harus dijalankan sebagai root di Node Proxmox VE."
    exit 1
  fi
  if ! command -v pct >/dev/null 2>&1 || ! command -v pveam >/dev/null 2>&1 || ! command -v pvesh >/dev/null 2>&1; then
    err "Perintah 'pct', 'pveam', atau 'pvesh' tidak ditemukan."
    echo "Skrip ini khusus dijalankan di Host Proxmox VE (node PVE)."
    echo "Jika Anda sudah berada DI DALAM LXC / VM Debian/Ubuntu, jalankan:"
    echo "  sudo bash deploy/install.sh"
    exit 1
  fi
}

interactive_prompt() {
  local def_ctid="$CTID" input_val
  if [[ -z "$def_ctid" ]]; then
    def_ctid="$(pvesh get /cluster/nextid 2>/dev/null)" || def_ctid=""
  fi

  echo ""
  echo "${C_BOLD}================================================================${C_RESET}"
  echo "${C_BOLD}     Proxmox VE LXC Provisioner — Dikaricloud Cloud Storage     ${C_RESET}"
  echo "${C_BOLD}================================================================${C_RESET}"
  echo ""

  read -r -p "ID LXC Container (CTID) [${def_ctid:-isi ID yang tersedia}]: " input_val
  CTID="${input_val:-$def_ctid}"

  read -r -p "Hostname Container [${CT_HOSTNAME}]: " input_val
  CT_HOSTNAME="${input_val:-$CT_HOSTNAME}"

  echo "Pilih mode di dalam LXC:"
  echo "  1) Docker Compose (Direkomendasikan)"
  echo "  2) Native Systemd (Ultra-Ringan ~20 MB RAM, tanpa Docker)"
  read -r -p "Pilihan [1/2, default=1]: " input_val
  case "${input_val:-1}" in
    2|systemd) MODE="systemd" ;;
    *) MODE="docker" ;;
  esac
  apply_mode_defaults

  read -r -p "Storage Pool Proxmox untuk RootFS [${STORAGE}]: " input_val
  STORAGE="${input_val:-$STORAGE}"

  read -r -p "Storage Pool untuk Template LXC [${TEMPLATE_STORAGE}]: " input_val
  TEMPLATE_STORAGE="${input_val:-$TEMPLATE_STORAGE}"

  read -r -p "Ukuran Root Disk GB [${DISK_GB}]: " input_val
  DISK_GB="${input_val:-$DISK_GB}"

  read -r -p "RAM Container MB [${RAM_MB}]: " input_val
  RAM_MB="${input_val:-$RAM_MB}"

  read -r -p "Jumlah CPU Cores [${CORES}]: " input_val
  CORES="${input_val:-$CORES}"

  read -r -p "Bridge Jaringan [${BRIDGE}]: " input_val
  BRIDGE="${input_val:-$BRIDGE}"

  read -r -p "Alamat IP LXC ('dhcp' atau CIDR mis. 192.168.1.50/24) [${IP_ADDR}]: " input_val
  IP_ADDR="${input_val:-$IP_ADDR}"

  if [ "$IP_ADDR" != "dhcp" ]; then
    read -r -p "Gateway IPv4 (mis. 192.168.1.1) [${GATEWAY}]: " input_val
    GATEWAY="${input_val:-$GATEWAY}"
  fi

  read -r -p "Direktori data di host Proxmox (kosong = pakai disk LXC): " input_val
  HOST_DATA_DIR="${input_val:-$HOST_DATA_DIR}"

  set_default_guest_data_dir
  read -r -p "Direktori data di LXC [${GUEST_DATA_DIR}]: " input_val
  GUEST_DATA_DIR="${input_val:-$GUEST_DATA_DIR}"

  read -r -p "Direktori instalasi di LXC [${INSTALL_DIR}]: " input_val
  INSTALL_DIR="${input_val:-$INSTALL_DIR}"

  read -r -p "Port HTTP Dikaricloud [${PORT}]: " input_val
  PORT="${input_val:-$PORT}"

  read -r -p "Username Admin awal [${ADMIN_USER}]: " input_val
  ADMIN_USER="${input_val:-$ADMIN_USER}"

  read -r -s -p "Password Admin awal (kosong = buat acak otomatis): " input_val
  echo ""
  if [ -n "$input_val" ]; then
    ADMIN_PASS="$input_val"
  fi
}

ensure_debian_template() {
  local existing
  existing="$(pveam list "$TEMPLATE_STORAGE" 2>/dev/null | awk '/debian-12-standard_/ {print $1}' | tail -n 1 || true)"
  if [ -n "$existing" ]; then
    # pveam list mengembalikan format "<storage>:vztmpl/<namafile>"
    TMPL_VOLUME="$existing"
    ok "Menggunakan template yang sudah ada: ${TMPL_VOLUME}"
    return 0
  fi

  info "Memperbarui katalog template Proxmox (pveam update)..."
  pveam update >/dev/null
  local tmpl_name
  tmpl_name="$(pveam available -section system | awk '/debian-12-standard_/ {print $2}' | tail -n 1)"
  if [ -z "$tmpl_name" ]; then
    err "Template debian-12-standard tidak ditemukan pada katalog pveam."
    exit 1
  fi

  info "Mengunduh template ${tmpl_name} ke storage '${TEMPLATE_STORAGE}'..."
  pveam download "$TEMPLATE_STORAGE" "$tmpl_name"
  TMPL_VOLUME="${TEMPLATE_STORAGE}:vztmpl/${tmpl_name}"
}

set_default_guest_data_dir() {
  if [[ -z "$GUEST_DATA_DIR" ]]; then
    if [[ -n "$HOST_DATA_DIR" ]]; then
      GUEST_DATA_DIR="/mnt/dikaricloud-data"
    else
      GUEST_DATA_DIR="/var/lib/dikaricloud"
    fi
  fi
}

check_host_data_mount() {
  local path="$1" target options uuid device signature expected_mount
  if ! target="$(findmnt -n -o TARGET -T "$path")" || [[ -z "$target" || "$target" == / ]]; then
    err "Mount data Proxmox belum aktif untuk '$path'. Pasang disk host sebelum provisioning."
    return 1
  fi
  if [[ -n "$HOST_DATA_MOUNT" ]]; then
    expected_mount="$(realpath -e -- "$HOST_DATA_MOUNT")" || return 1
    if [[ "$target" != "$expected_mount" ]]; then
      err "Mount data aktual '$target' berbeda dari '$expected_mount'."
      return 1
    fi
  fi
  if ! options="$(findmnt -n -o OPTIONS -T "$path")" || [[ ",$options," != *,rw,* ]]; then
    err "Mount data '$target' harus dalam mode baca-tulis."
    return 1
  fi
  uuid="$(findmnt -n -o UUID -T "$path")" || return 1
  device="$(findmnt -n -o SOURCE -T "$path")" || return 1
  if [[ -z "$device" ]]; then
    err "Sumber mount data '$target' tidak dapat dikonfirmasi."
    return 1
  fi
  if [[ -n "$HOST_DATA_UUID" && "$uuid" != "$HOST_DATA_UUID" ]]; then
    err "UUID filesystem mount '$target' berbeda dari UUID yang diharapkan."
    return 1
  fi
  signature="$target|$device|$uuid"
  if [[ -n "$HOST_MOUNT_SIGNATURE" && "$signature" != "$HOST_MOUNT_SIGNATURE" ]]; then
    err "Mount data '$target' berubah selama provisioning."
    return 1
  fi
  HOST_MOUNT_SIGNATURE="$signature"
}

prepare_host_data_dir() {
  local target normalized entry current owner mount_probe
  if [[ "$HOST_DATA_DIR" != /* || "$HOST_DATA_DIR" == *[,=:]* || "$HOST_DATA_DIR" =~ [[:cntrl:]] ]]; then
    err "Gunakan path absolut direktori khusus Dikaricloud tanpa karakter pemisah mount."
    return 1
  fi
  normalized="$(realpath -ms -- "$HOST_DATA_DIR")" || return 1
  target="$(realpath -m -- "$HOST_DATA_DIR")" || return 1
  if [[ "$target" != "$normalized" || "$target" == / || -L "$normalized" ]]; then
    err "Path data harus direktori khusus Dikaricloud tanpa symlink."
    return 1
  fi
  # Only the final directory may be new, and its parent must already exist.
  if [[ ! -d "$(dirname -- "$target")" ]]; then
    err "Direktori induk data belum tersedia. Periksa mount disk host."
    return 1
  fi
  mount_probe="$target"
  [[ -e "$mount_probe" ]] || mount_probe="$(dirname -- "$target")"
  check_host_data_mount "$mount_probe" || return 1
  if [[ ! -e "$target" ]]; then
    mkdir -m 0750 -- "$target" || return 1
    # Fresh unprivileged Proxmox CTs use the default mapping of guest UID/GID 1000.
    chown --no-dereference 101000:101000 -- "$target" || return 1
  else
    if [[ ! -d "$target" ]]; then
      err "Path data harus berupa direktori."
      return 1
    fi
    owner="$(stat -c '%u:%g' -- "$target")" || return 1
    current="$(find "$target" -mindepth 1 -maxdepth 1 -print -quit)" || return 1
    if [[ "$owner" != "101000:101000" || ( -n "$current" && ! -d "$target/users" ) ]]; then
      err "Gunakan direktori baru atau penyimpanan khusus Dikaricloud dengan UID:GID 101000:101000."
      return 1
    fi
    for entry in "$target"/* "$target"/.[!.]* "$target"/..?*; do
      [[ -e "$entry" || -L "$entry" ]] || continue
      case "${entry##*/}" in
        users|uploads|thumbs|backups|.moves)
          if [[ -d "$entry" && ! -L "$entry" ]]; then continue; fi
          ;;
      esac
      err "Direktori data memuat entri di luar struktur penyimpanan Dikaricloud."
      return 1
    done
  fi
  HOST_DATA_DIR="$target"
}

validate_guest_path() {
  local directory="$1" option="$2"
  if [[ ! "$directory" =~ ^(/[A-Za-z0-9_.-]+)+$ || "$directory/" == */./* || "$directory/" == */../* ]]; then
    err "Gunakan path absolut kanonis tanpa spasi atau pemisah mount untuk $option."
    return 1
  fi
}

main() {
  parse_args "$@"
  require_proxmox_host

  SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

  if [ ! -f "${REPO_DIR}/Dockerfile" ] || [ ! -f "${REPO_DIR}/deploy/install.sh" ]; then
    err "File proyek Dikaricloud tidak lengkap di '${REPO_DIR}'."
    exit 1
  fi

  if [ "$UNATTENDED" -eq 0 ]; then
    interactive_prompt
  else
    apply_mode_defaults
  fi

  if [[ -z "$CTID" ]]; then
    CTID="$(pvesh get /cluster/nextid)" || {
      err "ID berikutnya tidak dapat dibaca dari Proxmox. Tentukan --ctid yang tersedia."
      exit 1
    }
  fi
  if [[ ! "$CTID" =~ ^[1-9][0-9]{2,8}$ ]]; then
    err "CTID harus berupa angka 100 hingga 999999999."
    exit 1
  fi
  if ! pvesh get /cluster/nextid --vmid "$CTID" >/dev/null; then
    err "CTID $CTID tidak dapat dikonfirmasi tersedia di Proxmox."
    exit 1
  fi

  if [[ -z "$HOST_DATA_DIR" && ( -n "$HOST_DATA_MOUNT" || -n "$HOST_DATA_UUID" ) ]]; then
    err "Opsi mount atau UUID host memerlukan --host-data-dir."
    exit 1
  fi
  set_default_guest_data_dir
  validate_guest_path "$GUEST_DATA_DIR" --guest-data-dir || exit 1
  validate_guest_path "$INSTALL_DIR" --install-dir || exit 1
  if [[ "$GUEST_DATA_DIR" == "$INSTALL_DIR" || "$GUEST_DATA_DIR" == "$INSTALL_DIR/"* ||
        "$INSTALL_DIR" == "$GUEST_DATA_DIR/"* ]]; then
    err "Gunakan direktori data dan instalasi yang terpisah di LXC."
    exit 1
  fi

  if [ "$IP_ADDR" != "dhcp" ] && [ -z "$GATEWAY" ]; then
    err "Jika --ip menggunakan IP statis (${IP_ADDR}), Anda wajib mengisi --gw <gateway>."
    exit 1
  fi

  if [ -n "$HOST_DATA_DIR" ]; then
    prepare_host_data_dir || exit 1
  fi
  ensure_debian_template
  if [[ -n "$HOST_DATA_DIR" ]]; then
    check_host_data_mount "$HOST_DATA_DIR" || exit 1
  fi

  local net_spec
  if [ "$IP_ADDR" = "dhcp" ]; then
    net_spec="name=eth0,bridge=${BRIDGE},ip=dhcp"
  else
    net_spec="name=eth0,bridge=${BRIDGE},ip=${IP_ADDR},gw=${GATEWAY}"
  fi

  info "Membuat LXC Container CTID ${CTID} (${CT_HOSTNAME}, ${CORES} vCPU, ${RAM_MB} MB RAM, ${DISK_GB} GB rootfs)..."
  pct create "$CTID" "$TMPL_VOLUME" \
    --hostname "$CT_HOSTNAME" \
    --cores "$CORES" \
    --memory "$RAM_MB" \
    --swap 1024 \
    --rootfs "${STORAGE}:${DISK_GB}" \
    --net0 "$net_spec" \
    --unprivileged 1 \
    --features nesting=1,keyctl=1 \
    --onboot 0 \
    --start 0

  if [ -n "$HOST_DATA_DIR" ]; then
    check_host_data_mount "$HOST_DATA_DIR" || exit 1
    info "Menyiapkan bind mount '${HOST_DATA_DIR}' -> '${GUEST_DATA_DIR}' (UID 101000:101000)..."
    pct set "$CTID" -mp0 "${HOST_DATA_DIR},mp=${GUEST_DATA_DIR},backup=0"
    check_host_data_mount "$HOST_DATA_DIR" || exit 1
  fi

  info "Menyalakan LXC Container ${CTID}..."
  pct start "$CTID"

  info "Menunggu jaringan container siap..."
  local net_ready=0 i
  for i in $(seq 1 25); do
    if pct exec "$CTID" -- sh -c 'ip route 2>/dev/null | grep -q "^default"' >/dev/null 2>&1; then
      net_ready=1
      break
    fi
    sleep 1
  done
  if [ "$net_ready" -eq 0 ]; then
    warn "Default route belum terdeteksi setelah 25 detik — mencoba melanjutkan instalasi..."
  fi

  local guest_path
  for guest_path in "$INSTALL_DIR" "$GUEST_DATA_DIR"; do
    if [[ "$(pct exec "$CTID" -- realpath -m -- "$guest_path")" != "$guest_path" ]]; then
      err "Path '$guest_path' harus kanonis dan tanpa symlink di LXC."
      exit 1
    fi
  done

  if [[ -n "$HOST_DATA_DIR" ]]; then
    check_host_data_mount "$HOST_DATA_DIR" || exit 1
  fi

  info "Menyalin source code Dikaricloud ke ${INSTALL_DIR} di dalam LXC ${CTID}..."
  pct exec "$CTID" -- mkdir -p -- "$INSTALL_DIR"
  tar --exclude='.git' \
      --exclude='node_modules' \
      --exclude='frontend/node_modules' \
      --exclude='frontend/dist' \
      --exclude='backend/var' \
      --exclude='./config' \
      --exclude='./var' \
      --exclude='.app_secret' \
      --exclude='initial_admin_password.txt' \
      --exclude='initial_admin_credentials.txt' \
      --exclude='.initial-admin-password-*' \
      --exclude='.env' \
      -cf - -C "$REPO_DIR" . | pct exec "$CTID" -- tar -xf - -C "$INSTALL_DIR"

  info "Menjalankan installer Dikaricloud di dalam LXC ${CTID} (mode=${MODE})..."
  local ct_ip
  ct_ip="$(pct exec "$CTID" -- hostname -I | awk '{print $1}')"
  if [ -z "$ct_ip" ]; then err "Alamat LAN kontainer belum tersedia."; exit 1; fi
  local install_cmd=(
    bash "$INSTALL_DIR/deploy/install.sh"
    --unattended
    --mode "$MODE"
    --bind-ip "$ct_ip"
    --port "$PORT"
    --install-dir "$INSTALL_DIR"
    --config-dir "$INSTALL_DIR/config"
    --data-dir "$GUEST_DATA_DIR"
    --admin-user "$ADMIN_USER"
    --admin-email "$ADMIN_EMAIL"
    --tz "$TZ_NAME"
  )
  if [[ -z "$HOST_DATA_DIR" ]]; then
    install_cmd+=(--data-on-rootfs)
  fi
  if [ -n "$ADMIN_PASS_FILE" ]; then
    pct exec "$CTID" -- "${install_cmd[@]}" --admin-pass-file /dev/stdin < "$ADMIN_PASS_FILE"
  elif [ -n "$ADMIN_PASS" ]; then
    printf '%s\n' "$ADMIN_PASS" | pct exec "$CTID" -- "${install_cmd[@]}" --admin-pass-file /dev/stdin
  else
    pct exec "$CTID" -- "${install_cmd[@]}"
  fi
  pct set "$CTID" --onboot 1

  echo ""
  echo "${C_GREEN}${C_BOLD}================================================================${C_RESET}"
  echo "${C_GREEN}${C_BOLD}          Provisioning Proxmox LXC Selesai!                     ${C_RESET}"
  echo "${C_GREEN}${C_BOLD}================================================================${C_RESET}"
  echo "  CTID LXC         : ${CTID} (${CT_HOSTNAME})"
  echo "  Mode Aplikasi    : ${MODE}"
  if [ -n "$ct_ip" ]; then
    echo "  IP LXC & Web UI  : http://${ct_ip}:${PORT}"
  fi
  if [ -n "$HOST_DATA_DIR" ]; then
    echo "  Disk Bind-Mount  : ${HOST_DATA_DIR} -> ${GUEST_DATA_DIR}"
  else
    echo "  Data LXC         : ${GUEST_DATA_DIR}"
  fi
  echo "  Masuk Shell LXC  : pct enter ${CTID}"
  echo "  Cek Status       : pct exec ${CTID} -- bash ${INSTALL_DIR}/deploy/install.sh --install-dir ${INSTALL_DIR} --status"
  echo "${C_GREEN}${C_BOLD}================================================================${C_RESET}"
  echo ""
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
