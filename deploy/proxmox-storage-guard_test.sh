#!/usr/bin/env bash
set -euo pipefail

source "$(dirname "${BASH_SOURCE[0]}")/proxmox-storage-guard.sh"

work="$(mktemp -d)"
[[ "$(realpath -e -- "$work")" == "$(realpath -e -- "${TMPDIR:-/tmp}")/"* ]]
trap 'rm -rf -- "$work"' EXIT
export TEST_MOUNT="$work/hdd" TEST_UUID="12345678-1234-1234-1234-123456789abc"
export TEST_DATA="$TEST_MOUNT/dikaricloud-data" TEST_HOOK="$work/hook.sh"
export TEST_MOUNT_STATE=ok TEST_BIND_STATE=ok TEST_ATTACH="$work/attach"
export TEST_CTID=104 TEST_SLOT=mp0 TEST_GUEST_PATH=/mnt/dikaricloud-data TEST_SNIPPETS=local
export TEST_VOLUME="$TEST_SNIPPETS:snippets/dikaricloud-storage-$TEST_CTID.sh"
mkdir -p "$TEST_DATA"

findmnt() {
  [[ "$#" == 5 && "$2" == --output && "$3" == TARGET,UUID,OPTIONS &&
     "$4" == --target && "$5" == "$TEST_DATA" ]] || return 1
  case "$TEST_MOUNT_STATE" in
    missing) printf '/ root-uuid rw\n' ;;
    wrong_uuid) printf '%s wrong-uuid rw\n' "$TEST_MOUNT" ;;
    nested) printf '%s %s rw\n' "$TEST_DATA" "$TEST_UUID" ;;
    readonly) printf '%s %s ro,relatime\n' "$TEST_MOUNT" "$TEST_UUID" ;;
    ok) printf '%s %s rw,relatime\n' "$TEST_MOUNT" "$TEST_UUID" ;;
    *) return 1 ;;
  esac
}
pct() {
  case "$1" in
    config)
      [[ "$2" == "$TEST_CTID" && "$3" == --current && "$4" == 1 ]] || return 1
      case "$TEST_BIND_STATE" in
        missing) printf 'hostname: test\n' ;;
        wrong) printf '%s: %s/incorrect,mp=%s\n' "$TEST_SLOT" "$TEST_MOUNT" "$TEST_GUEST_PATH" ;;
        readonly) printf '%s: %s,mp=%s,ro=1\n' "$TEST_SLOT" "$TEST_DATA" "$TEST_GUEST_PATH" ;;
        ok) printf '%s: %s,mp=%s,backup=0\n' "$TEST_SLOT" "$TEST_DATA" "$TEST_GUEST_PATH" ;;
        nested)
          printf '%s: %s,mp=%s,backup=0\n' "$TEST_SLOT" "$TEST_DATA" "$TEST_GUEST_PATH"
          printf 'mp8: %s,mp=%s/shadow\n' "$TEST_MOUNT" "$TEST_GUEST_PATH"
          ;;
        *) return 1 ;;
      esac
      ;;
    set)
      [[ "$2" == "$TEST_CTID" && "$3" == --digest && "$4" == 0123456789abcdef0123456789abcdef01234567 &&
         "$5" == --hookscript && "$6" == "$TEST_VOLUME" ]] || return 1
      printf '%s\n' "$6" > "$TEST_ATTACH"
      ;;
    *) return 1 ;;
  esac
}
pvesm() {
  [[ "$1" == path && "$2" == "$TEST_VOLUME" ]] || return 1
  printf '%s\n' "$TEST_HOOK"
}
pvesh() {
  [[ "$1" == get && "$2" == "/nodes/localhost/lxc/$TEST_CTID/config" && "$3" == --current &&
     "$5" == --output-format && "$6" == json ]] || return 1
  if [[ "${TEST_EXISTING_HOOK:-}" == "$4" ]]; then
    printf '{"hookscript":"local:snippets/other.sh","digest":"0123456789abcdef0123456789abcdef01234567"}\n'
  else
    printf '{"digest":"0123456789abcdef0123456789abcdef01234567"}\n'
  fi
}
export -f findmnt pct pvesm pvesh

expect_failure() {
  local needle="$1" output
  shift
  if output=$("$@" 2>&1) || [[ "${output,,}" != *"${needle,,}"* ]]; then
    printf 'Harus gagal dengan pesan %s, keluaran: %s\n' "$needle" "$output" >&2
    return 1
  fi
}

expect_failure "mount" env TEST_MOUNT_STATE=missing bash "$guard_source" --check 104 "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID"
bash "$guard_source" --check 104 "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID"
expect_failure "hookscript" env TEST_EXISTING_HOOK=1 bash -c 'source "$1"; install_guard 104 "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID" local' bash "$guard_source"
expect_failure "hookscript" env TEST_EXISTING_HOOK=0 bash -c 'source "$1"; install_guard 104 "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID" local' bash "$guard_source"
[[ ! -e "$TEST_HOOK" && ! -e "$TEST_ATTACH" ]]
install_guard 104 "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID" local
[[ -x "$TEST_HOOK" && "$(< "$TEST_ATTACH")" == local:snippets/dikaricloud-storage-104.sh ]]
expect_failure "sudah ada" install_guard 104 "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID" local

bash "$TEST_HOOK" 104 pre-start
env TEST_MOUNT_STATE=missing bash "$TEST_HOOK" 104 post-stop
expect_failure "CT 104" bash "$TEST_HOOK" 105 pre-start
expect_failure "mount" env TEST_MOUNT_STATE=missing bash "$TEST_HOOK" 104 pre-start
expect_failure "UUID" env TEST_MOUNT_STATE=wrong_uuid bash "$TEST_HOOK" 104 pre-start
expect_failure "mount" env TEST_MOUNT_STATE=nested bash "$TEST_HOOK" 104 pre-start
expect_failure "baca-saja" env TEST_MOUNT_STATE=readonly bash "$TEST_HOOK" 104 pre-start
expect_failure "bind mount" env TEST_BIND_STATE=missing bash "$TEST_HOOK" 104 pre-start
expect_failure "bind mount" env TEST_BIND_STATE=wrong bash "$TEST_HOOK" 104 pre-start
expect_failure "bind mount" env TEST_BIND_STATE=readonly bash "$TEST_HOOK" 104 pre-start

TEST_CTID=314
TEST_SLOT=mp7
TEST_GUEST_PATH=/srv/private-drive
TEST_SNIPPETS=custom-snippets
TEST_VOLUME="$TEST_SNIPPETS:snippets/dikaricloud-storage-$TEST_CTID.sh"
TEST_HOOK="$work/custom-hook.sh"
TEST_ATTACH="$work/custom-attach"
expect_failure "bind mount" bash "$guard_source" --check "$TEST_CTID" "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID"
bash "$guard_source" --check "$TEST_CTID" "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID" --guest-path "$TEST_GUEST_PATH"
expect_failure "direktori" bash "$guard_source" --check "$TEST_CTID" "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID" --guest-path /
expect_failure "direktori" bash "$guard_source" --check "$TEST_CTID" "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID" --guest-path /srv/../private-drive

# A dedicated HDD can be mounted and bound at its root.
TEST_DATA="$TEST_MOUNT"
install_guard "$TEST_CTID" "$TEST_MOUNT" "$TEST_DATA" "$TEST_UUID" "$TEST_SNIPPETS" "$TEST_GUEST_PATH"
[[ -x "$TEST_HOOK" && "$(< "$TEST_ATTACH")" == "$TEST_VOLUME" ]]
bash "$TEST_HOOK" "$TEST_CTID" pre-start
expect_failure "CT $TEST_CTID" bash "$TEST_HOOK" 104 pre-start
expect_failure "bind mount" env TEST_GUEST_PATH=/srv/another-drive bash "$TEST_HOOK" "$TEST_CTID" pre-start
expect_failure "bind mount tambahan" env TEST_BIND_STATE=nested bash "$TEST_HOOK" "$TEST_CTID" pre-start
printf 'Tes proteksi HDD Proxmox lulus.\n'

