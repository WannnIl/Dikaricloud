#!/usr/bin/env bash
set -euo pipefail

source "$(dirname "${BASH_SOURCE[0]}")/proxmox-create-lxc.sh"

require_proxmox_host() { :; }
ensure_debian_template() { TMPL_VOLUME=fixture:vztmpl/debian.tar.zst; }
tar() { printf 'test archive\n'; }

pvesh() {
  [[ "$1 $2" == "get /cluster/nextid" ]] || return 1
  if [[ $# == 2 ]]; then
    [[ "${NEXT_ID:-}" ]] || return 1
    printf '%s\n' "$NEXT_ID"
  elif [[ "$3" == --vmid && "$4" != 218 ]]; then
    printf '%s\n' "$4"
  else
    return 1
  fi
}

pct() {
  case "$*" in
    'exec '*" -- sh -c "*) return 0 ;;
    'exec '*" -- hostname -I") printf '192.0.2.123\n'; return ;;
    'exec '*" -- realpath -m -- "*) printf '%s\n' "$7"; return ;;
    'exec '*" -- tar -xf - -C "*) cat >/dev/null ;;
  esac
  printf 'pct %s\n' "$*"
}

expect_failure() {
  local expected="$1" output
  shift
  if output=$(main "$@" 2>&1) || [[ "$output" != *"$expected"* || "$output" == *"pct create "* ]]; then
    printf 'Expected a validation failure containing %s, got: %s\n' "$expected" "$output" >&2
    exit 1
  fi
}

NEXT_ID= expect_failure "--ctid" -y
expect_failure "CTID" -y --ctid 0105
expect_failure "CTID" -y --ctid 218
expect_failure "--guest-data-dir" -y --ctid 287 --guest-data-dir /srv/data,ro=1
expect_failure "--install-dir" -y --ctid 287 --install-dir /srv/app/../other
expect_failure "terpisah" -y --ctid 287 --install-dir /srv/app --guest-data-dir /srv/app/data

fixture=$(mktemp -d)
trap 'rm -r -- "$fixture"' EXIT
mkdir "$fixture/hdd"
# Keep the parent directory present after the simulated disk disappears.
findmnt() {
  local column="$3"
  case "$column" in
    TARGET) printf '%s\n' "${mount_target:-/}" ;;
    OPTIONS) printf '%s\n' "${mount_options:-rw,relatime}" ;;
    UUID) printf '%s\n' fixture-uuid ;;
    SOURCE) printf '%s\n' fixture-device ;;
    *) return 1 ;;
  esac
}
chown() { :; }
mkdir() {
  # The permission flag has no role in these mount checks on Windows fixtures.
  if [[ "$1" == -m && -n "${MSYSTEM:-}" ]]; then shift 2; fi
  command mkdir "$@"
}
expect_failure "Mount" -y --ctid 287 --host-data-dir "$fixture/hdd/cloud"
[[ ! -e "$fixture/hdd/cloud" ]]
mount_target="$fixture/hdd" mount_options=ro expect_failure "baca-tulis" -y --ctid 287 --host-data-dir "$fixture/hdd/cloud"
[[ ! -e "$fixture/hdd/cloud" ]]
mount_target="$fixture/hdd" expect_failure "UUID" -y --ctid 287 --host-data-dir "$fixture/hdd/cloud" --host-data-uuid wrong
[[ ! -e "$fixture/hdd/cloud" ]]
(
  mount_target="$fixture/hdd"
  ensure_debian_template() { TMPL_VOLUME=fixture:vztmpl/debian.tar.zst; mount_target=/; }
  expect_failure "Mount" -y --ctid 287 --host-data-dir "$fixture/hdd/cloud"
)
rmdir -- "$fixture/hdd/cloud"

output=$(mount_target="$fixture/hdd" NEXT_ID=746 main -y --host-data-dir "$fixture/hdd/cloud" --host-data-mount "$fixture/hdd" --host-data-uuid fixture-uuid --guest-data-dir /srv/cloud-files --install-dir /opt/cloudbox)
[[ "$output" == *"pct create 746 "* ]]
[[ "$output" == *"pct set 746 -mp0 $fixture/hdd/cloud,mp=/srv/cloud-files,backup=0"* ]]
[[ "$output" == *"pct exec 746 -- tar -xf - -C /opt/cloudbox"* ]]
[[ "$output" == *"pct exec 746 -- bash /opt/cloudbox/deploy/install.sh "* ]]
[[ "$output" == *"--install-dir /opt/cloudbox --config-dir /opt/cloudbox/config --data-dir /srv/cloud-files"* ]]
[[ "$output" == *"pct exec 746 -- bash /opt/cloudbox/deploy/install.sh --install-dir /opt/cloudbox --status"* ]]

output=$(main -y --ctid 326)
[[ "$output" == *"pct create 326 "* ]]
[[ "$output" == *"--install-dir /opt/dikaricloud --config-dir /opt/dikaricloud/config --data-dir /var/lib/dikaricloud"* ]]
[[ "$output" != *"pct set 326 -mp0 "* ]]
[[ "$output" == *"--data-on-rootfs"* ]]
printf 'Tes provisioner Proxmox lulus.\n'
