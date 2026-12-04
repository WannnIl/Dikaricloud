#!/usr/bin/env bash
set -Eeuo pipefail

# ==============================================================================
# Dikaricloud — Installer Otomatis untuk Proxmox LXC / VM / Server Debian & Ubuntu
# Mendukung 2 mode:
#   1) docker  : Docker Compose container (isolasi bersih, update mudah)
#   2) systemd : Native Go binary + systemd unit (~20 MB RAM idle, tanpa Docker)
# ==============================================================================

GO_VERSION="1.27.4"
NODE_VERSION="22.14.0"

MODE="docker"
BIND_IP="127.0.0.1"
PORT="8080"
INSTALL_DIR="/opt/dikaricloud"
CONFIG_DIR=""
DATA_DIR="/mnt/dikaricloud-data"
DATA_ON_ROOTFS=0
ADMIN_USER="admin"
ADMIN_EMAIL="admin@dikaricloud.local"
ADMIN_PASS=""
ADMIN_PASS_FILE=""
TZ_NAME=""

UNATTENDED=0
ACTION="install" # install | update | status | uninstall

if [ -r /etc/timezone ]; then
  TZ_NAME="$(tr -d ' \t\r\n' < /etc/timezone || true)"
fi
TZ_NAME="${TZ_NAME:-Asia/Jakarta}"

# Warna output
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

info()  { echo "${C_CYAN}[INFO]${C_RESET} $*"; }
ok()    { echo "${C_GREEN}[OK]${C_RESET} $*"; }
warn()  { echo "${C_YELLOW}[WARN]${C_RESET} $*"; }
err()   { echo "${C_RED}[ERROR]${C_RESET} $*" >&2; }

on_err() {
  local line="$1"
  err "Instalasi berhenti karena error pada baris ${line}. Periksa pesan di atas."
}
trap 'on_err $LINENO' ERR

usage() {
  cat <<'EOF'
Dikaricloud Installer — Proxmox LXC / VM / Debian / Ubuntu

Penggunaan:
  sudo bash deploy/install.sh [OPSI]

Opsi Utama:
  --mode <docker|systemd>    Mode instalasi: docker (default) atau systemd (tanpa Docker)
  --port <port>              Port HTTP server (default: 8080)
  --bind-ip <alamat>         Alamat bind HTTP (default: 127.0.0.1; gunakan IP LAN untuk akses langsung)
  --install-dir <path>       Direktori aplikasi (default: /opt/dikaricloud)
  --config-dir <path>        Direktori SQLite WAL & secret (default: <install-dir>/config)
  --data-dir <path>          Direktori penyimpanan data/disk besar (default: /mnt/dikaricloud-data)
  --data-on-rootfs           Konfirmasi direktori data memakai filesystem sistem, termasuk instalasi lama
  --admin-user <username>    Username admin awal (default: admin)
  --admin-email <email>      Email admin awal (default: admin@dikaricloud.local)
  --admin-pass-file <path>   Baca password satu baris dari file privat atau /dev/stdin
  --admin-pass <password>    Password admin awal (kosong = buat acak otomatis)
  --tz <timezone>            Zona waktu, mis. Asia/Jakarta (default: sistem / Asia/Jakarta)
  -y, --unattended           Jalankan otomatis tanpa prompt interaktif

Operasi Pemeliharaan:
  --update                   Update aplikasi dari kode terbaru tanpa menghapus .env/database/file
  --status                   Cek status container/service, endpoint health, dan ruang disk
  --uninstall                Hentikan & hapus service/container (database & file user TETAP AMAN)
  -h, --help                 Tampilkan bantuan ini

Contoh:
  # Wizard interaktif:
  sudo bash deploy/install.sh

  # Otomatis pakai Docker Compose dengan bind-mount disk di /mnt/dikaricloud-data:
  sudo bash deploy/install.sh --unattended --mode docker --data-dir /mnt/dikaricloud-data

  # Otomatis mode Ultra-Ringan (Native systemd tanpa Docker):
  sudo bash deploy/install.sh --unattended --mode systemd --port 8080 --data-dir /mnt/dikaricloud-data

  # Update ke versi terbaru tanpa menghapus data:
  sudo bash deploy/install.sh --update
EOF
}

parse_args() {
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --mode)
        [ "$#" -ge 2 ] || { err "Flag --mode membutuhkan nilai (docker|systemd)"; exit 1; }
        MODE="$2"
        shift 2
        ;;
      --port)
        [ "$#" -ge 2 ] || { err "Flag --port membutuhkan nilai"; exit 1; }
        PORT="$2"
        shift 2
        ;;
      --bind-ip)
        [ "$#" -ge 2 ] || { err "Flag --bind-ip membutuhkan alamat IP (mis. 127.0.0.1 atau 0.0.0.0)"; exit 1; }
        BIND_IP="$2"
        shift 2
        ;;
      --admin-pass-file)
        [ "$#" -ge 2 ] || { err "Flag --admin-pass-file membutuhkan path file"; exit 1; }
        ADMIN_PASS_FILE="$2"
        shift 2
        ;;
      --install-dir)
        [ "$#" -ge 2 ] || { err "Flag --install-dir membutuhkan path"; exit 1; }
        INSTALL_DIR="$2"
        shift 2
        ;;
      --config-dir)
        [ "$#" -ge 2 ] || { err "Flag --config-dir membutuhkan path"; exit 1; }
        CONFIG_DIR="$2"
        shift 2
        ;;
      --data-dir)
        [ "$#" -ge 2 ] || { err "Flag --data-dir membutuhkan path"; exit 1; }
        DATA_DIR="$2"
        shift 2
        ;;
      --data-on-rootfs)
        DATA_ON_ROOTFS=1
        shift
        ;;
      --admin-user)
        [ "$#" -ge 2 ] || { err "Flag --admin-user membutuhkan nilai"; exit 1; }
        ADMIN_USER="$2"
        shift 2
        ;;
      --admin-email)
        [ "$#" -ge 2 ] || { err "Flag --admin-email membutuhkan nilai"; exit 1; }
        ADMIN_EMAIL="$2"
        shift 2
        ;;
      --admin-pass)
        [ "$#" -ge 2 ] || { err "Flag --admin-pass membutuhkan nilai"; exit 1; }
        ADMIN_PASS="$2"
        shift 2
        ;;
      --tz)
        [ "$#" -ge 2 ] || { err "Flag --tz membutuhkan nilai"; exit 1; }
        TZ_NAME="$2"
        shift 2
        ;;
      -y|--unattended)
        UNATTENDED=1
        shift
        ;;
      --update)
        ACTION="update"
        UNATTENDED=1
        shift
        ;;
      --status)
        ACTION="status"
        UNATTENDED=1
        shift
        ;;
      --uninstall)
        ACTION="uninstall"
        UNATTENDED=1
        shift
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        err "Argumen tidak dikenal: $1"
        usage
        exit 1
        ;;
    esac
  done
}

validate_inputs() {
  case "$MODE" in
    docker|systemd) ;;
    *)
      err "Nilai --mode tidak valid: '$MODE'. Gunakan 'docker' atau 'systemd'."
      exit 1
      ;;
  esac

  if ! [[ "$PORT" =~ ^[0-9]+$ ]] || [ "$PORT" -lt 1 ] || [ "$PORT" -gt 65535 ]; then
    err "Port tidak valid: '$PORT' (harus antara 1..65535)."
    exit 1
  fi
}

require_root_and_os() {
  if [ "${EUID:-$(id -u)}" -ne 0 ]; then
    err "Skrip ini harus dijalankan sebagai root. Gunakan: sudo bash deploy/install.sh"
    exit 1
  fi

  if [ ! -r /etc/os-release ]; then
    err "File /etc/os-release tidak ditemukan. OS tidak dikenali."
    exit 1
  fi

  # shellcheck disable=SC1091
  . /etc/os-release
  local id_lower like_lower
  id_lower="${ID:-}"
  like_lower="${ID_LIKE:-}"
  if [[ "$id_lower" != "debian" && "$id_lower" != "ubuntu" && "$like_lower" != *"debian"* && "$like_lower" != *"ubuntu"* ]]; then
    err "OS '$id_lower' belum didukung otomatis. Gunakan Debian 11/12/13 atau Ubuntu 22.04/24.04."
    exit 1
  fi
}

generate_secret() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -base64 32 | tr -d '\n'
  else
    od -An -N32 -tx1 /dev/urandom | tr -d ' \n'
  fi
}

read_env_value() {
  local file="$1"
  local key="$2"
  local default_val="${3:-}"
  if [ -r "$file" ]; then
    local val
    val="$(grep -E "^${key}=" "$file" | tail -n 1 | cut -d '=' -f2- || true)"
    val="${val%\"}"
    val="${val#\"}"
    val="${val%\'}"
    val="${val#\'}"
    if [ -n "$val" ]; then
      echo "$val"
      return 0
    fi
  fi
  echo "$default_val"
}

detect_existing_mode() {
  if [ -f /etc/systemd/system/dikaricloud.service ]; then
    echo "systemd"
  elif [ -f "${INSTALL_DIR}/docker-compose.yml" ] && command -v docker >/dev/null 2>&1; then
    echo "docker"
  else
    echo "$MODE"
  fi
}

interactive_wizard() {
  echo ""
  echo "${C_BOLD}================================================================${C_RESET}"
  echo "${C_BOLD}       Wizard Instalasi Dikaricloud (Personal Cloud Storage)      ${C_RESET}"
  echo "${C_BOLD}================================================================${C_RESET}"
  echo ""
  echo "Pilih mode instalasi:"
  echo "  1) Docker Compose ${C_GREEN}(Direkomendasikan — terisolasi, FFmpeg siap pakai)${C_RESET}"
  echo "  2) Native Systemd ${C_CYAN}(Ultra-Ringan ~20 MB RAM idle, tanpa Docker)${C_RESET}"
  local mode_choice
  read -r -p "Pilihan mode [1/2, default=1]: " mode_choice
  case "${mode_choice:-1}" in
    2|systemd) MODE="systemd" ;;
    *) MODE="docker" ;;
  esac

  local input_val
  read -r -p "Port HTTP aplikasi [${PORT}]: " input_val
  PORT="${input_val:-$PORT}"

  read -r -p "Alamat bind HTTP [${BIND_IP}]: " input_val
  BIND_IP="${input_val:-$BIND_IP}"

  read -r -p "Direktori aplikasi [${INSTALL_DIR}]: " input_val
  INSTALL_DIR="${input_val:-$INSTALL_DIR}"

  local default_cfg="${CONFIG_DIR:-$INSTALL_DIR/config}"
  read -r -p "Direktori database SQLite [${default_cfg}]: " input_val
  CONFIG_DIR="${input_val:-$default_cfg}"

  read -r -p "Direktori penyimpanan file / mount disk [${DATA_DIR}]: " input_val
  DATA_DIR="${input_val:-$DATA_DIR}"

  read -r -p "Zona waktu [${TZ_NAME}]: " input_val
  TZ_NAME="${input_val:-$TZ_NAME}"

  read -r -p "Username Admin awal [${ADMIN_USER}]: " input_val
  ADMIN_USER="${input_val:-$ADMIN_USER}"

  read -r -p "Email Admin awal [${ADMIN_EMAIL}]: " input_val
  ADMIN_EMAIL="${input_val:-$ADMIN_EMAIL}"

  read -r -s -p "Password Admin awal (minimal 8 karakter, kosong = buat acak): " input_val
  echo ""
  if [ -n "$input_val" ]; then
    ADMIN_PASS="$input_val"
  fi

  validate_inputs
}

ensure_dikaricloud_user() {
  if id -u dikaricloud >/dev/null 2>&1; then
    PUID="$(id -u dikaricloud)"
    PGID="$(id -g dikaricloud)"
    return 0
  fi

  # Gunakan UID/GID 1000 jika masih kosong (standar LXC Proxmox unprivileged -> 101000 di host)
  if ! getent group 1000 >/dev/null 2>&1 && ! getent group dikaricloud >/dev/null 2>&1; then
    groupadd -g 1000 dikaricloud
  elif ! getent group dikaricloud >/dev/null 2>&1; then
    groupadd -r dikaricloud
  fi

  local gid_dikaricloud
  gid_dikaricloud="$(getent group dikaricloud | cut -d: -f3)"

  if ! getent passwd 1000 >/dev/null 2>&1; then
    useradd -u 1000 -g "$gid_dikaricloud" -r -s /usr/sbin/nologin -d "$INSTALL_DIR" dikaricloud
  else
    useradd -g "$gid_dikaricloud" -r -s /usr/sbin/nologin -d "$INSTALL_DIR" dikaricloud
  fi

  PUID="$(id -u dikaricloud)"
  PGID="$(id -g dikaricloud)"
}

prepare_directories() {
  info "Menyiapkan direktori aplikasi, database, dan pool penyimpanan..."
  mkdir -p "$INSTALL_DIR" "$CONFIG_DIR"

  if ! mkdir -p "$DATA_DIR" "$DATA_DIR/users" "$DATA_DIR/uploads" "$DATA_DIR/thumbs" "$DATA_DIR/backups"; then
    err "Gagal membuat subdirektori di '$DATA_DIR' (Permission Denied)."
    echo ""
    echo "Jika memakai bind mount Proxmox, periksa pemetaan UID:GID ${PUID}:${PGID} ke host."
    echo "Lihat panduan Proxmox sebelum mengubah izin direktori sumber bind mount."
    exit 1
  fi

  chown -R "${PUID}:${PGID}" "$CONFIG_DIR"
  if ! chown "${PUID}:${PGID}" "$DATA_DIR" "$DATA_DIR/users" "$DATA_DIR/uploads" "$DATA_DIR/thumbs" "$DATA_DIR/backups"; then
    err "Gagal mengatur kepemilikan (chown ${PUID}:${PGID}) pada '$DATA_DIR'."
    echo ""
    echo "Jika memakai bind mount Proxmox, periksa pemetaan UID:GID ${PUID}:${PGID} ke host."
    echo "Lihat panduan Proxmox sebelum mengubah pemilik direktori sumber bind mount."
    exit 1
  fi
}

sync_repo_to_install_dir() {
  local src_real dst_real
  src_real="$(cd "$REPO_DIR" && pwd -P)"
  dst_real="$(cd "$INSTALL_DIR" && pwd -P)"

  if [ "$src_real" != "$dst_real" ]; then
    local storage
    local -a protected_paths=()
    if [[ "$ACTION" == update ]]; then
      for storage in "$CONFIG_DIR" "$DATA_DIR"; do
        case "$storage" in
          "$dst_real")
            err "Direktori penyimpanan sama dengan direktori kode. Jalankan --update dari direktori instalasi."
            return 1
            ;;
          "$dst_real/"*)
            protected_paths+=("--exclude=./${storage#"$dst_real/"}")
            ;;
        esac
      done
    fi
    info "Menyalin source code Dikaricloud ke ${INSTALL_DIR}..."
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
        --no-wildcards "${protected_paths[@]}" -cf - -C "$REPO_DIR" . | tar -xf - -C "$INSTALL_DIR"
  fi

  chmod +x "${INSTALL_DIR}/deploy/"*.sh
}

# Double quotes and escaped metacharacters work in both Compose and systemd EnvironmentFile.
quote_env_value() {
  local value="$1"
  value="${value//\\/\\\\}"
  value="${value//\"/\\\"}"
  value="${value//\$/\\\$}"
  printf '"%s"' "$value"
}

write_env_if_missing() {
  local env_file="${INSTALL_DIR}/.env"
  if [ -f "$env_file" ]; then
    info "File ${env_file} sudah ada — mempertahankan konfigurasi yang ada."
    BIND_IP="$(read_env_value "$env_file" "BIND_IP" "$BIND_IP")"
    PORT="$(read_env_value "$env_file" "HOST_PORT" "$PORT")"
    CONFIG_DIR="$(read_env_value "$env_file" "HOST_CONFIG_PATH" "$CONFIG_DIR")"
    DATA_DIR="$(read_env_value "$env_file" "HOST_DATA_PATH" "$DATA_DIR")"
    return 0
  fi

  if [ -n "$ADMIN_PASS_FILE" ]; then
    ADMIN_PASS="$(cat -- "$ADMIN_PASS_FILE")"
  fi
  local value
  for value in "$ADMIN_PASS" "$ADMIN_USER" "$ADMIN_EMAIL" "$INSTALL_DIR" "$CONFIG_DIR" "$DATA_DIR" "$TZ_NAME" "$BIND_IP"; do
    if [[ "$value" == *$'\n'* || "$value" == *$'\r'* ]]; then
      err "Nilai konfigurasi harus terdiri dari satu baris."
      exit 1
    fi
  done
  if [ -n "$ADMIN_PASS" ] && [ "${#ADMIN_PASS}" -lt 8 ]; then
    err "Password admin minimal 8 karakter."
    exit 1
  fi
  local app_secret
  app_secret="$(generate_secret)"

  info "Membuat konfigurasi produksi ${env_file}..."
  install -m 0600 /dev/null "$env_file"
  cat > "$env_file" <<EOF
# Konfigurasi Produksi Dikaricloud (dibuat otomatis oleh deploy/install.sh)
APP_ENV=production
TZ=${TZ_NAME}
BIND_IP=${BIND_IP}
HOST_PORT=${PORT}
PORT=${PORT}

PUID=${PUID}
PGID=${PGID}
CONTAINER_MEM_LIMIT=512m

HOST_CONFIG_PATH=${CONFIG_DIR}
HOST_DATA_PATH=${DATA_DIR}

INITIAL_ADMIN_USER=$(quote_env_value "$ADMIN_USER")
INITIAL_ADMIN_EMAIL=$(quote_env_value "$ADMIN_EMAIL")
INITIAL_ADMIN_PASSWORD=$(if [ -n "$ADMIN_PASS" ]; then quote_env_value "$ADMIN_PASS"; fi)
DEFAULT_USER_QUOTA_BYTES=0

APP_SECRET=$(quote_env_value "$app_secret")
SECURE_COOKIE=auto
SESSION_COOKIE_NAME=dikaricloud_session
SESSION_TTL_HOURS=168

TRUSTED_PROXIES=127.0.0.1,::1
CORS_ALLOWED_ORIGINS=

LOGIN_RATE_LIMIT_PER_MIN=8
SHARE_UNLOCK_RATE_LIMIT_PER_MIN=8

CHUNK_SIZE_BYTES=10485760
MAX_CHUNK_SIZE_BYTES=52428800
UPLOAD_SESSION_TTL_HOURS=24
TRASH_RETENTION_DAYS=30

THUMBNAIL_WORKERS=2
SMART_DEDUP_ENABLED=false
FFMPEG_ENABLED=true
FFMPEG_BIN=ffmpeg
EOF
  chmod 600 "$env_file"
}

apt_install_packages() {
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -qq
  apt-get install -y -qq "$@"
}

install_docker_if_needed() {
  if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    ok "Docker & Docker Compose sudah terpasang."
  else
    info "Menginstal Docker CE & Docker Compose Plugin..."
    apt_install_packages ca-certificates curl gnupg openssl

    # shellcheck disable=SC1091
    . /etc/os-release
    local os_id="${ID:-debian}"
    local codename="${VERSION_CODENAME:-bookworm}"

    install -m 0755 -d /etc/apt/keyrings
    curl -fsSL "https://download.docker.com/linux/${os_id}/gpg" -o /etc/apt/keyrings/docker.asc
    chmod a+r /etc/apt/keyrings/docker.asc
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/${os_id} ${codename} stable" > /etc/apt/sources.list.d/docker.list

    apt_install_packages docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
  fi

  if ! systemctl enable --now docker; then
    err "Gagal menjalankan service Docker."
    echo ""
    echo "${C_YELLOW}Jika Anda menjalankan ini di dalam Proxmox LXC:${C_RESET}"
    echo "Pastikan fitur 'nesting=1' dan 'keyctl=1' sudah aktif di Proxmox Host:"
    echo "  pct set <CTID> -features nesting=1,keyctl=1"
    echo "  pct reboot <CTID>"
    exit 1
  fi
}

deploy_docker_mode() {
  if [[ "$ACTION" == install ]]; then
    install_docker_if_needed
  fi

  local image configured_image versioned='^ghcr\.io/[a-z0-9._/-]+(:v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?|@sha256:[0-9a-f]{64})$'
  image="$(cd "$INSTALL_DIR" && docker compose config --images dikaricloud)" || return 1
  if [[ "$image" == ghcr.io/* ]]; then
    if [[ ! "$image" =~ $versioned ]]; then
      err "Pilih tag rilis GHCR seperti v0.1.0 atau digest sha256 untuk DIKARICLOUD_IMAGE."
      return 1
    fi
    info "Mengunduh image rilis Dikaricloud $image ..."
    (cd "$INSTALL_DIR" && docker compose pull dikaricloud) || return 1
  elif [[ "$ACTION" == update ]]; then
    info "Membangun image Docker Dikaricloud dari source..."
    (cd "$INSTALL_DIR" && docker compose build dikaricloud) || return 1
  else
    (cd "$INSTALL_DIR" && docker compose up -d --build)
    return
  fi

  if [[ "$ACTION" == update ]]; then
    check_update || return 1
  fi
  configured_image="$(cd "$INSTALL_DIR" && docker compose config --images dikaricloud)" || return 1
  if [[ "$configured_image" != "$image" ]]; then
    err "Image Compose berubah saat persiapan. Periksa konfigurasi dan jalankan ulang."
    return 1
  fi
  (cd "$INSTALL_DIR" && docker compose up -d --no-build --pull never dikaricloud)
}

version_ge() {
  # Membandingkan versi x.y >= a.b
  local cur="$1"
  local req="$2"
  [ "$(printf '%s\n%s\n' "$req" "$cur" | sort -V | head -n 1)" = "$req" ]
}

prepare_portable_toolchain() {
  local tmp_tc="$1"

  local arch go_arch node_arch
  arch="$(uname -m)"
  case "$arch" in
    x86_64|amd64)
      go_arch="amd64"
      node_arch="x64"
      ;;
    aarch64|arm64)
      go_arch="arm64"
      node_arch="arm64"
      ;;
    *)
      err "Arsitektur CPU '${arch}' tidak didukung oleh skrip native toolchain."
      exit 1
      ;;
  esac

  local need_go=1
  if command -v go >/dev/null 2>&1; then
    local cur_go
    cur_go="$(go version | awk '{print $3}' | sed 's/^go//')"
    if version_ge "$cur_go" "$GO_VERSION"; then
      need_go=0
      info "Menggunakan Go terpasang di sistem (${cur_go})."
    fi
  fi
  if [ "$need_go" -eq 1 ]; then
    info "Mengunduh Go ${GO_VERSION} sementara untuk kompilasi (dengan verifikasi SHA-256)..."
    local go_tar="go${GO_VERSION}.linux-${go_arch}.tar.gz"
    local go_sha
    command -v python3 >/dev/null || apt_install_packages python3
    curl --proto '=https' -fsSL "https://go.dev/dl/${go_tar}" -o "${tmp_tc}/${go_tar}"
    go_sha="$(curl --proto '=https' -fsSL 'https://go.dev/dl/?mode=json&include=all' |
      python3 -c 'import json, sys; print(next(f["sha256"] for r in json.load(sys.stdin) for f in r["files"] if f["filename"] == sys.argv[1]))' "$go_tar")"
    [[ "$go_sha" =~ ^[[:xdigit:]]{64}$ ]] || { err "Checksum Go tidak valid."; exit 1; }
    (cd "$tmp_tc" && printf '%s  %s\n' "$go_sha" "$go_tar" | sha256sum -c -)
    tar -C "$tmp_tc" -xzf "${tmp_tc}/${go_tar}"
    rm -f "${tmp_tc}/${go_tar}"
    export PATH="${tmp_tc}/go/bin:${PATH}"
  fi

  local need_node=1
  if command -v node >/dev/null 2>&1 && command -v npm >/dev/null 2>&1; then
    local cur_node
    cur_node="$(node -v | sed 's/^v//')"
    if version_ge "$cur_node" "20.0.0"; then
      need_node=0
      info "Menggunakan Node.js terpasang di sistem (${cur_node})."
    fi
  fi
  if [ "$need_node" -eq 1 ]; then
    info "Mengunduh Node.js v${NODE_VERSION} sementara untuk build frontend (dengan verifikasi SHA-256)..."
    local node_tar="node-v${NODE_VERSION}-linux-${node_arch}.tar.xz"
    local node_sha
    curl --proto '=https' -fsSL "https://nodejs.org/dist/v${NODE_VERSION}/${node_tar}" -o "${tmp_tc}/${node_tar}"
    node_sha="$(curl --proto '=https' -fsSL "https://nodejs.org/dist/v${NODE_VERSION}/SHASUMS256.txt" |
      awk -v file="$node_tar" '$2 == file { print $1 }')"
    [[ "$node_sha" =~ ^[[:xdigit:]]{64}$ ]] || { err "Checksum Node.js tidak valid."; exit 1; }
    (cd "$tmp_tc" && printf '%s  %s\n' "$node_sha" "$node_tar" | sha256sum -c -)
    tar -C "$tmp_tc" -xJf "${tmp_tc}/${node_tar}"
    rm -f "${tmp_tc}/${node_tar}"
    export PATH="${tmp_tc}/node-v${NODE_VERSION}-linux-${node_arch}/bin:${PATH}"
  fi

  export GOPATH="${tmp_tc}/gopath"
  export GOCACHE="${tmp_tc}/gocache"
  export NPM_CONFIG_CACHE="${tmp_tc}/npmcache"
}

deploy_systemd_mode() {
  info "Memasang paket runtime minimal (ffmpeg, ca-certificates, tzdata, curl, xz-utils)..."
  apt_install_packages ca-certificates curl ffmpeg tzdata openssl tar xz-utils

  local toolchain_dir
  toolchain_dir="$(mktemp -d)"
  prepare_portable_toolchain "$toolchain_dir"

  info "Membuild frontend React + Vite..."
  (
    cd "${INSTALL_DIR}/frontend"
    NODE_OPTIONS="--max-old-space-size=1024" npm ci --no-audit --no-fund
    NODE_OPTIONS="--max-old-space-size=1024" npm run build
  )

  info "Mengompilasi server dan klien sinkronisasi Windows..."
  mkdir -p "${INSTALL_DIR}/clients"
  (
    cd "${INSTALL_DIR}/backend"
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "${INSTALL_DIR}/clients/dikaricloud-sync.exe.new" ./cmd/dikaricloud-sync
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o "${INSTALL_DIR}/dikaricloud.new" ./cmd/server
  )
  if [[ "$ACTION" == update ]]; then
    check_update || return 1
  fi
  rm -rf "${INSTALL_DIR}/dist"
  cp -a "${INSTALL_DIR}/frontend/dist" "${INSTALL_DIR}/dist"
  rm -rf "${INSTALL_DIR}/frontend/node_modules" "${INSTALL_DIR}/frontend/dist"
  chmod 644 "${INSTALL_DIR}/clients/dikaricloud-sync.exe.new"
  mv -f "${INSTALL_DIR}/clients/dikaricloud-sync.exe.new" "${INSTALL_DIR}/clients/dikaricloud-sync.exe"
  chmod +x "${INSTALL_DIR}/dikaricloud.new"
  mv -f "${INSTALL_DIR}/dikaricloud.new" "${INSTALL_DIR}/dikaricloud"

  rm -rf -- "$toolchain_dir"
  chown root:root "$INSTALL_DIR"
  chmod 0755 "$INSTALL_DIR"
  find "${INSTALL_DIR}/dist" -type d -exec chmod 0755 {} +
  find "${INSTALL_DIR}/dist" -type f -exec chmod 0644 {} +
  chown -R root:root "${INSTALL_DIR}/dist" "${INSTALL_DIR}/dikaricloud"
  chmod 0755 "${INSTALL_DIR}/dikaricloud"
  chown root:"${PGID}" "${INSTALL_DIR}/.env"
  chmod 0640 "${INSTALL_DIR}/.env"

  info "Menulis unit /etc/systemd/system/dikaricloud.service..."
  cat > /etc/systemd/system/dikaricloud.service <<EOF
[Unit]
Description=Dikaricloud - Self-Hosted Personal Cloud Storage
After=network-online.target local-fs.target
Wants=network-online.target

[Service]
Type=simple
User=dikaricloud
Group=dikaricloud
WorkingDirectory=${INSTALL_DIR}
EnvironmentFile=${INSTALL_DIR}/.env
Environment=CONFIG_DIR=${CONFIG_DIR}
Environment=DATA_DIR=${DATA_DIR}
Environment=FRONTEND_DIST_DIR=${INSTALL_DIR}/dist
Environment=PORT=${PORT}
Environment=HOST=${BIND_IP}
ExecStart=${INSTALL_DIR}/dikaricloud
Restart=on-failure
RestartSec=5s
LimitNOFILE=65535

# Systemd Security Hardening
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=${CONFIG_DIR} ${DATA_DIR}

[Install]
WantedBy=multi-user.target
EOF

  systemctl daemon-reload
  systemctl enable dikaricloud
  systemctl restart dikaricloud
}

check_storage_mount() {
  case "$1" in
    /mnt|/mnt/*|/media|/media/*|/run/media|/run/media/*)
      local target
      if ! target="$(findmnt -n -o TARGET --target "$1")" || [[ -z "$target" ]]; then
        err "Mount penyimpanan belum dapat dikonfirmasi untuk '$1' (findmnt -T '$1')."
        return 1
      fi
      if [[ "$target" != / ]]; then
        return 0
      fi
      if [[ "${2:-}" == data ]]; then
        local rootfs_path
        rootfs_path="$(read_env_value "$INSTALL_DIR/.env" INSTALLER_ROOTFS_DATA_PATH)"
        if [[ "$DATA_ON_ROOTFS" == 1 || "$rootfs_path" == "$1" ]]; then
          return 0
        fi
      fi
      err "Mount penyimpanan belum aktif untuk '$1'. Pasang disknya sebelum --update (findmnt -T '$1')."
      return 1
      ;;
  esac
}

check_existing_storage() {
  if [[ ! -d "$CONFIG_DIR" || ! -d "$DATA_DIR" ]]; then
    err "Direktori database atau data tidak ditemukan: '$CONFIG_DIR', '$DATA_DIR'."
    return 1
  fi
  check_storage_mount "$CONFIG_DIR" config && check_storage_mount "$DATA_DIR" data || return 1
  CONFIG_DIR="$(realpath -e -- "$CONFIG_DIR")" && DATA_DIR="$(realpath -e -- "$DATA_DIR")" || return 1
  check_storage_mount "$CONFIG_DIR" config && check_storage_mount "$DATA_DIR" data || return 1

  local db="$CONFIG_DIR/dikaricloud.db"
  if [[ ! -f "$db" || ! -r "$db" || -L "$db" || "$(head -c 15 -- "$db" | tr -d '\0')" != "SQLite format 3" ]]; then
    err "Database SQLite yang ada tidak dapat dikonfirmasi di '$db'. Periksa lokasi /config dan cadangan Anda."
    return 1
  fi
}

check_docker_update() {
  local planned container actual host_id live_id
  if ! planned="$(cd "$INSTALL_DIR" && docker compose config --format json | python3 -c '
import json, sys

try:
    service = json.load(sys.stdin)["services"]["dikaricloud"]
    binds = {v["target"]: v["source"] for v in service["volumes"]
             if v["type"] == "bind" and not v.get("read_only")}
    env = service["environment"]
    port, = service["ports"]
    if (env["CONFIG_DIR"], env["DATA_DIR"], str(env["PORT"])) != ("/config", "/data", "8080"):
        raise ValueError
    if port["target"] != 8080 or port.get("protocol", "tcp") != "tcp":
        raise ValueError
    print(binds["/config"], binds["/data"], port.get("host_ip") or "0.0.0.0",
          int(port["published"]), sep="\n")
except (KeyError, ValueError, TypeError):
    sys.exit(1)
')"; then
    err "Gagal membaca konfigurasi efektif Compose. Periksa Docker Compose v2, python3, bind /config dan /data, serta port 8080/tcp."
    return 1
  fi
  local -a next current
  mapfile -t next <<< "$planned"
  if [[ "${#next[@]}" != 4 ]]; then
    err "Konfigurasi penyimpanan dan port Compose tidak valid."
    return 1
  fi
  CONFIG_DIR="${next[0]}"
  DATA_DIR="${next[1]}"
  BIND_IP="${next[2]#[}"
  BIND_IP="${BIND_IP%]}"
  PORT="${next[3]}"
  check_existing_storage || return 1

  if ! container="$(cd "$INSTALL_DIR" && docker compose ps -aq dikaricloud)" || [[ -z "$container" ]]; then
    err "Container Dikaricloud yang sudah ada tidak ditemukan. Periksa direktori, proyek Compose, dan status Docker."
    return 1
  fi
  local mount_fields='{{range .Mounts}}{{if and (eq .Type "bind") .RW}}{{if eq .Destination "/config"}}{{.Source}}{{end}}{{end}}{{end}}{{"\n"}}{{range .Mounts}}{{if and (eq .Type "bind") .RW}}{{if eq .Destination "/data"}}{{.Source}}{{end}}{{end}}{{end}}'
  local port_field='{{range index .HostConfig.PortBindings "8080/tcp"}}{{println .HostIp .HostPort}}{{end}}'
  actual="$(docker inspect --format "{{.State.Running}}{{\"\\n\"}}$mount_fields{{\"\\n\"}}$port_field" "$container")" || return 1
  mapfile -t current <<< "$actual"
  if [[ "${#current[@]}" != 4 || -z "${current[1]}" || -z "${current[2]}" ||
        "$(realpath -e -- "${current[1]}")" != "$CONFIG_DIR" || "$(realpath -e -- "${current[2]}")" != "$DATA_DIR" ]]; then
    err "Bind mount /config atau /data berbeda dari container lama. Periksa konfigurasi sebelum menggantinya."
    return 1
  fi
  local current_bind="${current[3]% *}"
  if [[ "${current_bind:-0.0.0.0}" != "$BIND_IP" || "${current[3]##* }" != "$PORT" ]]; then
    err "Alamat bind atau port Compose berubah dari container lama. Periksa juga upstream reverse proxy."
    return 1
  fi
  if [[ "${current[0]}" == true ]]; then
    host_id="$(stat -c '%d:%i' -- "$CONFIG_DIR/dikaricloud.db" "$DATA_DIR")" || return 1
    if ! live_id="$(docker exec "$container" stat -c '%d:%i' /config/dikaricloud.db /data)" || [[ "$host_id" != "$live_id" ]]; then
      err "Database atau mount /data di host berbeda dari yang terlihat di container. Periksa disk dan bind mount."
      return 1
    fi
  fi
}

check_systemd_update() {
  local env_file="$INSTALL_DIR/.env"
  CONFIG_DIR="$(read_env_value "$env_file" CONFIG_DIR "$(read_env_value "$env_file" HOST_CONFIG_PATH "$CONFIG_DIR")")"
  DATA_DIR="$(read_env_value "$env_file" DATA_DIR "$(read_env_value "$env_file" HOST_DATA_PATH "$DATA_DIR")")"
  BIND_IP="$(read_env_value "$env_file" HOST "$(read_env_value "$env_file" BIND_IP "$BIND_IP")")"
  PORT="$(read_env_value "$env_file" PORT "$(read_env_value "$env_file" HOST_PORT "$PORT")")"
  [[ "$CONFIG_DIR" = /* ]] || CONFIG_DIR="$INSTALL_DIR/$CONFIG_DIR"
  [[ "$DATA_DIR" = /* ]] || DATA_DIR="$INSTALL_DIR/$DATA_DIR"
  validate_inputs
  check_existing_storage || return 1

  local pid declaration setting active_config="" active_data=""
  local workdir="$INSTALL_DIR"
  local -a settings=()
  pid="$(systemctl show --property=MainPID --value dikaricloud.service)" || return 1
  if [[ "$pid" =~ ^[1-9][0-9]*$ && -r "/proc/$pid/environ" ]] &&
     mapfile -d '' -t settings 2>/dev/null < "/proc/$pid/environ"; then
    workdir="/proc/$pid/cwd"
  else
    # The installer writes explicit, single-value paths in the systemd unit.
    declaration="$(systemctl show --property=Environment --value dikaricloud.service)" || return 1
    read -r -a settings <<< "$declaration"
  fi
  for setting in "${settings[@]}"; do
    case "$setting" in
      CONFIG_DIR=*) active_config="${setting#*=}" ;;
      DATA_DIR=*) active_data="${setting#*=}" ;;
    esac
  done
  if [[ -z "$active_config" || -z "$active_data" ]] ||
     ! (cd "$workdir" && [[ "$(realpath -e -- "$active_config")" == "$CONFIG_DIR" &&
                             "$(realpath -e -- "$active_data")" == "$DATA_DIR" ]]); then
    err "Jalur database atau data berbeda dari service systemd yang terpasang."
    return 1
  fi
}

check_update() {
  if [[ ! -f "$INSTALL_DIR/.env" || ! -r "$INSTALL_DIR/.env" ]]; then
    err "Konfigurasi $INSTALL_DIR/.env tidak ditemukan atau tidak terbaca. Pulihkan konfigurasi instalasi sebelum --update."
    return 1
  fi
  if [[ "$MODE" == docker ]]; then
    check_docker_update
  else
    check_systemd_update
  fi
}

record_rootfs_data_path() {
  [[ "$DATA_ON_ROOTFS" == 1 ]] || return 0
  local target path
  path="$(realpath -e -- "$DATA_DIR")" || return 1
  if ! target="$(findmnt -n -o TARGET --target "$path")" || [[ "$target" != / ]]; then
    err "Opsi --data-on-rootfs memerlukan data pada filesystem sistem. Periksa '$path'."
    return 1
  fi
  local env_file="$INSTALL_DIR/.env"
  if [[ "$(read_env_value "$env_file" INSTALLER_ROOTFS_DATA_PATH)" != "$path" ]]; then
    printf '\nINSTALLER_ROOTFS_DATA_PATH=%s\n' "$(quote_env_value "$path")" >> "$env_file"
  fi
}

health_url() {
  local host="$BIND_IP"
  case "$host" in
    0.0.0.0) host=127.0.0.1 ;;
    "::"|"[::]") host="[::1]" ;;
    *:*) host="[${host#[}"; host="${host%]}]" ;;
  esac
  printf 'http://%s:%s/api/v1/health' "$host" "$PORT"
}

wait_for_health() {
  local url
  url="$(health_url)"
  info "Menunggu Dikaricloud siap di ${url} ..."
  local wait_seconds=30
  [[ "$ACTION" != update ]] || wait_seconds=600
  local deadline=$((SECONDS + wait_seconds))
  while (( SECONDS < deadline )); do
    if curl --max-time 2 -fsS "$url" >/dev/null 2>&1; then
      ok "Health check lulus!"
      return 0
    fi
    sleep 1
  done
  warn "Health check belum merespons setelah $wait_seconds detik. Periksa log service dan status migrasi database."
  return 1
}

show_status() {
  local env_file="${INSTALL_DIR}/.env"
  PORT="$(read_env_value "$env_file" "HOST_PORT" "$PORT")"
  DATA_DIR="$(read_env_value "$env_file" "HOST_DATA_PATH" "$DATA_DIR")"
  BIND_IP="$(read_env_value "$env_file" "BIND_IP" "$BIND_IP")"
  local detected_mode
  detected_mode="$(detect_existing_mode)"

  echo "${C_BOLD}=== Status Dikaricloud (Mode: ${detected_mode}) ===${C_RESET}"
  if [ "$detected_mode" = "systemd" ]; then
    systemctl --no-pager status dikaricloud || true
  else
    (cd "$INSTALL_DIR" && docker compose ps) || true
    local container endpoint
    container="$(cd "$INSTALL_DIR" && docker compose ps -aq dikaricloud)" || container=""
    if [[ -n "$container" ]]; then
      docker inspect --type container --format 'Image: {{.Config.Image}} ({{.Image}})
{{range .Mounts}}{{if or (eq .Destination "/config") (eq .Destination "/data")}}{{println .Source "->" .Destination}}{{end}}{{end}}' "$container" || true
      endpoint="$(cd "$INSTALL_DIR" && docker compose port dikaricloud 8080)" || endpoint=""
      if [[ -n "$endpoint" ]]; then
        echo "Alamat Docker aktif: $endpoint"
        BIND_IP="${endpoint%:*}"
        PORT="${endpoint##*:}"
        (cd "$INSTALL_DIR" && docker compose exec -T dikaricloud df -h /config /data) || true
      fi
    fi
  fi
  echo ""
  echo "Health API:"
  curl --max-time 5 -fsS "$(health_url)" || echo "Health API tidak merespons di port ${PORT}"
  echo ""
  if [[ "$detected_mode" == systemd && -d "$DATA_DIR" ]]; then
    echo "Kapasitas Pool Disk (${DATA_DIR}):"
    df -h "$DATA_DIR"
  fi
}

do_uninstall() {
  local detected_mode
  detected_mode="$(detect_existing_mode)"
  warn "Menghapus instalasi Dikaricloud (Mode: ${detected_mode}). Database & file pengguna TIDAK akan dihapus."

  if [ -f /etc/systemd/system/dikaricloud.service ]; then
    systemctl stop dikaricloud || true
    systemctl disable dikaricloud || true
    rm -f /etc/systemd/system/dikaricloud.service
    systemctl daemon-reload
    rm -f "${INSTALL_DIR}/clients/dikaricloud-sync.exe"
    rm -rf "${INSTALL_DIR}/dikaricloud" "${INSTALL_DIR}/dist"
  fi

  if [ -f "${INSTALL_DIR}/docker-compose.yml" ] && command -v docker >/dev/null 2>&1; then
    (cd "$INSTALL_DIR" && docker compose down --remove-orphans) || true
  fi

  ok "Service / container Dikaricloud telah dihapus."
  echo "Data Anda tetap aman di:"
  echo "  - Database & konfigurasi : ${CONFIG_DIR} & ${INSTALL_DIR}/.env"
  echo "  - File pengguna          : ${DATA_DIR}"
}

print_summary() {
  local lan_ip ts_ip
  lan_ip="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
  ts_ip="$(tailscale ip -4 2>/dev/null | head -n 1 || true)"

  echo ""
  echo "${C_GREEN}${C_BOLD}================================================================${C_RESET}"
  echo "${C_GREEN}${C_BOLD}             Dikaricloud Berhasil Dipasang & Berjalan!          ${C_RESET}"
  echo "${C_GREEN}${C_BOLD}================================================================${C_RESET}"
  echo "  Mode Instalasi  : ${MODE}"
  if [ "$BIND_IP" = "0.0.0.0" ] && [ -n "$lan_ip" ]; then
    echo "  Akses LAN       : http://${lan_ip}:${PORT}"
    if [ -n "$ts_ip" ]; then echo "  Akses Tailscale : http://${ts_ip}:${PORT}"; fi
  else
    local url
    url="$(health_url)"
    echo "  Akses HTTP      : ${url%/api/v1/health}"
  fi
  echo "  Config / DB     : ${CONFIG_DIR}"
  echo "  Pool Data Disk  : ${DATA_DIR}"
  echo "  File Env        : ${INSTALL_DIR}/.env"

  if [ "$ACTION" = "install" ]; then
    echo ""
    echo "  ${C_BOLD}Akun Admin Pertama (Simpan baik-baik!):${C_RESET}"
    echo "    Username : ${ADMIN_USER}"
    echo "    Email    : ${ADMIN_EMAIL}"
    if [ -f "${CONFIG_DIR}/initial_admin_password.txt" ]; then
      echo "    Password awal tersimpan di ${CONFIG_DIR}/initial_admin_password.txt (0600)."
    fi
  fi

  echo ""
  echo "  Perintah Bermanfaat:"
  if [ "$MODE" = "docker" ]; then
    printf '    Cek log       : cd %q && docker compose logs -f dikaricloud\n' "$INSTALL_DIR"
    printf '    Restart       : cd %q && docker compose restart\n' "$INSTALL_DIR"
  else
    echo "    Cek log       : journalctl -u dikaricloud -f"
    echo "    Restart       : systemctl restart dikaricloud"
  fi
  printf '    Cek status    : sudo bash %q --install-dir %q --status\n' "$INSTALL_DIR/deploy/install.sh" "$INSTALL_DIR"
  printf '    Update        : sudo bash %q --install-dir %q --update\n' "$INSTALL_DIR/deploy/install.sh" "$INSTALL_DIR"
  echo "${C_GREEN}${C_BOLD}================================================================${C_RESET}"
  echo ""
}

main() {
  parse_args "$@"
  if [[ "$ACTION" != install || "$UNATTENDED" -eq 1 ]]; then
    CONFIG_DIR="${CONFIG_DIR:-$INSTALL_DIR/config}"
  fi
  validate_inputs
  require_root_and_os

  SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

  if [ "$ACTION" = "status" ]; then
    show_status
    exit 0
  fi

  if [ "$ACTION" = "uninstall" ]; then
    do_uninstall
    exit 0
  fi

  if [ ! -f "${REPO_DIR}/Dockerfile" ] || [ ! -f "${REPO_DIR}/backend/go.mod" ] || [ ! -f "${REPO_DIR}/frontend/package.json" ]; then
    err "Source repository tidak lengkap di '${REPO_DIR}'. Jalankan skrip ini dari dalam folder repository Dikaricloud."
    exit 1
  fi

  if [ "$ACTION" = "update" ]; then
    MODE="$(detect_existing_mode)"
    info "Memperbarui instalasi Dikaricloud (Mode: ${MODE}) di ${INSTALL_DIR}..."
    check_update || return 1
    sync_repo_to_install_dir || return 1
    check_update || return 1
  else
    if [ "$UNATTENDED" -eq 0 ]; then
      interactive_wizard
    fi
    ensure_dikaricloud_user
    mkdir -p -- "$INSTALL_DIR"
    sync_repo_to_install_dir
    write_env_if_missing
    prepare_directories
  fi
  record_rootfs_data_path || return 1

  if [[ "$ACTION" == update && "$MODE" == systemd ]]; then
    ensure_dikaricloud_user
  fi

  if [ "$MODE" = "docker" ]; then
    deploy_docker_mode
  else
    deploy_systemd_mode
  fi

  wait_for_health
  if grep -q '^INITIAL_ADMIN_PASSWORD=.' "${INSTALL_DIR}/.env"; then
    sed -i 's/^INITIAL_ADMIN_PASSWORD=.*/INITIAL_ADMIN_PASSWORD=/' "${INSTALL_DIR}/.env"
    # Ganti environment proses/container yang masih memuat password bootstrap.
    if [ "$MODE" = "docker" ]; then
      (cd "$INSTALL_DIR" && docker compose up -d --no-build --pull never dikaricloud)
    else
      systemctl restart dikaricloud
    fi
    wait_for_health
  fi
  print_summary
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
