#!/usr/bin/env bash
set -euo pipefail

guard_source="${BASH_SOURCE[0]}"

fail() {
  printf '[Dikaricloud] %s\n' "$*" >&2
  exit 1
}

check_storage() {
  local ct="$1" mountpoint="$2" data_dir="$3" expected_uuid="$4"
  local guest_path="${5-/mnt/dikaricloud-data}"
  local disk target uuid options extra resolved config line spec source_path count=0

  [[ "$ct" =~ ^[1-9][0-9]{2,8}$ ]] || fail "CTID Proxmox tidak valid."
  [[ "$mountpoint" =~ ^/[a-zA-Z0-9_./-]+$ && "$mountpoint" != / &&
     "$data_dir" =~ ^/[a-zA-Z0-9_./-]+$ &&
     ( "$data_dir" == "$mountpoint" || "$data_dir" == "$mountpoint/"* ) ]] ||
    fail "Gunakan path absolut tanpa spasi untuk titik mount HDD dan direktori data di dalamnya."
  [[ "$guest_path" =~ ^/[a-zA-Z0-9_./-]+$ && "$guest_path" != / &&
     "$(realpath -ms -- "$guest_path")" == "$guest_path" ]] ||
    fail "Gunakan path direktori guest absolut, kanonis, dan selain / untuk --guest-path."
  [[ "$expected_uuid" =~ ^[a-zA-Z0-9-]+$ ]] || fail "UUID filesystem tidak valid."

  disk=$(findmnt -rn --output TARGET,UUID,OPTIONS --target "$data_dir") ||
    fail "CT $ct tidak dapat dimulai. Periksa mount HDD $mountpoint."
  read -r target uuid options extra <<< "$disk"
  [[ "$disk" != *$'\n'* && "$target" == "$mountpoint" && -z "$extra" ]] ||
    fail "CT $ct tidak dapat dimulai. Mount $mountpoint tidak menaungi $data_dir."
  [[ "${uuid,,}" == "${expected_uuid,,}" ]] ||
    fail "CT $ct tidak dapat dimulai. UUID filesystem HDD tidak cocok pada $mountpoint."
  [[ ",$options," == *,rw,* ]] || fail "Mount HDD $mountpoint bersifat baca-saja."
  resolved=$(realpath -e -- "$data_dir") || fail "Direktori data $data_dir tidak tersedia."
  [[ -d "$data_dir" && "$resolved" == "$data_dir" ]] ||
    fail "Gunakan direktori data yang sudah ada dengan path kanonis tanpa symlink."

  config=$(pct config "$ct" --current 1) || fail "Konfigurasi CT $ct tidak dapat dibaca."
  while IFS= read -r line; do
    [[ "$line" =~ ^mp[0-9]+:[[:space:]]+(.*)$ ]] || continue
    spec="${BASH_REMATCH[1]}"
    [[ ",$spec," != *",mp=$guest_path/"* ]] ||
      fail "CT $ct memiliki bind mount tambahan di dalam $guest_path."
    [[ ",$spec," == *",mp=$guest_path,"* ]] || continue
    source_path="${spec%%,*}"
    [[ "${source_path#volume=}" == "$data_dir" && ",$spec," != *,ro=1,* ]] ||
      fail "CT $ct harus memiliki bind mount baca-tulis $data_dir ke $guest_path."
    count=$((count + 1))
  done <<< "$config"
  [[ "$count" == 1 ]] || fail "CT $ct memerlukan tepat satu bind mount ke $guest_path."
}

install_guard() {
  local ct="$1" mountpoint="$2" data_dir="$3" uuid="$4" storage="$5"
  local guest_path="${6-/mnt/dikaricloud-data}"
  local volume hook_path current digest initial_digest

  check_storage "$ct" "$mountpoint" "$data_dir" "$uuid" "$guest_path"
  [[ "$storage" =~ ^[a-zA-Z][a-zA-Z0-9_.-]*$ ]] || fail "ID storage snippets tidak valid."

  # Use the config digest so concurrent edits cannot replace an existing hook.
  for current in 1 0; do
    digest=$(pvesh get "/nodes/localhost/lxc/$ct/config" --current "$current" --output-format json |
      perl -MJSON::PP -0777 -ne 'my $c = decode_json($_); exit 1 if exists $c->{hookscript}; print $c->{digest} // "";') ||
      fail "CT $ct sudah memiliki hookscript atau konfigurasi tidak dapat dibaca."
    [[ "$digest" =~ ^[0-9a-f]{40}$ ]] || fail "Digest konfigurasi CT $ct tidak ditemukan."
    if [[ "$current" == 1 ]]; then
      initial_digest="$digest"
    else
      [[ "$digest" == "$initial_digest" ]] || fail "Konfigurasi CT $ct berubah. Jalankan ulang pemasangan."
    fi
  done

  volume="$storage:snippets/dikaricloud-storage-$ct.sh"
  hook_path=$(pvesm path "$volume") || fail "Aktifkan konten Snippets pada storage '$storage'."
  [[ "$hook_path" == /* && -d "$(dirname -- "$hook_path")" ]] ||
    fail "Direktori snippets tidak tersedia. Periksa storage '$storage'."
  [[ ! -e "$hook_path" && ! -L "$hook_path" ]] || fail "File hook sudah ada pada $hook_path."

  if ! (
    set -o noclobber
    umask 077
    {
      printf '#!/bin/bash\nset -euo pipefail\n'
      declare -f fail check_storage
      printf 'readonly guard_ct=%q guard_mount=%q guard_data=%q guard_uuid=%q guard_guest=%q\n' \
        "$ct" "$mountpoint" "$data_dir" "$uuid" "$guest_path"
      cat <<'EOF'
[[ "${2:-}" == pre-start ]] || exit 0
[[ "${1:-}" == "$guard_ct" ]] || fail "Hook ini hanya untuk CT $guard_ct."
check_storage "$guard_ct" "$guard_mount" "$guard_data" "$guard_uuid" "$guard_guest"
EOF
    } > "$hook_path"
  ); then
    fail "Gagal menulis hook di $hook_path."
  fi
  chmod 0755 -- "$hook_path" || fail "Gagal membuat hook dapat dijalankan di $hook_path."
  pct set "$ct" --digest "$digest" --hookscript "$volume" ||
    fail "Gagal memasang hook pada CT $ct. Periksa konfigurasi CT dan file $hook_path sebelum mencoba lagi."
  printf 'Proteksi HDD terpasang pada CT %s melalui %s.\n' "$ct" "$volume"
}

main() {
  local action="${1:-}" storage=local guest_path=/mnt/dikaricloud-data
  case "$action" in
    -h|--help)
      printf '%s\n' \
        'Jalankan di host Proxmox untuk LXC dengan bind mount data Dikaricloud.' \
        '  --check CTID MOUNT_HDD DIREKTORI_DATA UUID [--guest-path PATH]' \
        '  --install CTID MOUNT_HDD DIREKTORI_DATA UUID [STORAGE_SNIPPETS] [--guest-path PATH]' \
        '  Default guest path /mnt/dikaricloud-data dan storage snippets local.'
      return
      ;;
    --check|--install) shift ;;
    *) fail "Gunakan --help untuk melihat opsi proteksi HDD Proxmox." ;;
  esac

  [[ $# -ge 4 ]] || fail "Tentukan CTID, titik mount HDD, direktori data, dan UUID. Lihat --help."
  local ct="$1" mountpoint="$2" data_dir="$3" uuid="$4"
  shift 4
  if [[ "$action" == --install && $# -gt 0 && "$1" != --* ]]; then
    storage="$1"
    shift
  fi
  if [[ $# -eq 2 && "$1" == --guest-path ]]; then
    guest_path="$2"
    shift 2
  fi
  [[ $# -eq 0 ]] || fail "Opsi tambahan tidak valid. Lihat --help."

  if [[ "$action" == --check ]]; then
    check_storage "$ct" "$mountpoint" "$data_dir" "$uuid" "$guest_path"
    printf 'Mount dan konfigurasi penyimpanan CT %s sesuai untuk %s.\n' "$ct" "$guest_path"
  else
    [[ "$EUID" == 0 ]] || fail "Jalankan pemasangan sebagai root di host Proxmox."
    install_guard "$ct" "$mountpoint" "$data_dir" "$uuid" "$storage" "$guest_path"
  fi
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi

