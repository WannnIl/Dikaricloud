#!/usr/bin/env bash
set -Eeuo pipefail

source "$(dirname "$0")/install.sh"

fixture="$(mktemp -d)"
trap 'rm -r -- "$fixture"' EXIT
INSTALL_DIR="$fixture/installed"
mkdir -p "$INSTALL_DIR/config" "$INSTALL_DIR/data" "$INSTALL_DIR/alternate"

# A custom installation prefix must carry through maintenance commands and DB defaults.
(
  require_root_and_os() { :; }
  show_status() { [[ "$CONFIG_DIR" == "$INSTALL_DIR/config" ]]; }
  main --status --install-dir "$INSTALL_DIR"
)
(
  require_root_and_os() { :; }
  show_status() { [[ "$CONFIG_DIR" == "$INSTALL_DIR/alternate" ]]; }
  main --status --install-dir "$INSTALL_DIR" --config-dir "$INSTALL_DIR/alternate"
)
summary=$(print_summary)
grep -Fq -- "--install-dir $INSTALL_DIR --status" <<< "$summary"
grep -Fq -- "--install-dir $INSTALL_DIR --update" <<< "$summary"

expected_config="$INSTALL_DIR/config"
expected_data="$INSTALL_DIR/data"
current_config="$expected_config"
current_data="$expected_data"
expected_port=8090
running=true
live_mount_changed=false
printf 'SQLite format 3\0fixture\n' > "$expected_config/dikaricloud.db"

docker() {
  case "$*" in
    'compose config --format json')
      printf '{"services":{"dikaricloud":{"environment":{"CONFIG_DIR":"/config","DATA_DIR":"/data","PORT":"8080"},"volumes":[{"type":"bind","target":"/config","source":"%s"},{"type":"bind","target":"/data","source":"%s"}],"ports":[{"target":8080,"published":"%s","host_ip":"127.0.0.1"}]}}}\n' "$expected_config" "$expected_data" "$expected_port"
      ;;
    'compose config --images dikaricloud')
      printf '%s\n' "$expected_image"
      ;;
    'compose build dikaricloud'|'compose pull dikaricloud'|'compose up -d --no-build --pull never dikaricloud')
      printf '%s\n' "$*" >> "$docker_calls"
      ;;
    'compose ps')
      printf 'test-container running\n'
      ;;
    'compose port dikaricloud 8080')
      printf '127.0.0.1 8090\n' | tr ' ' ':'
      ;;
    'compose exec -T dikaricloud df -h /config /data')
      printf 'active filesystem fixture\n'
      ;;
    'inspect --type container --format '*)
      printf 'Image: dikaricloud:latest (sha256:test)\n%s -> /config\n%s -> /data\n' "$current_config" "$current_data"
      ;;
    'compose ps -aq dikaricloud')
      echo test-container
      ;;
    'inspect --format '*)
      printf '%s\n%s\n%s\n%s\n' "$running" "$current_config" "$current_data" '127.0.0.1 8090'
      ;;
    'exec test-container stat -c %d:%i /config/dikaricloud.db /data')
      if [[ "$live_mount_changed" == true ]]; then
        printf '42:1\n42:2\n'
      else
        stat -c '%d:%i' "$current_config/dikaricloud.db" "$current_data"
      fi
      ;;
    *) printf 'Unexpected Docker command: %s\n' "$*" >&2; return 1 ;;
  esac
}

findmnt() {
  printf '%s\n' "$mount_target"
}

expect_refusal() {
  local expected="$1"
  shift
  local output
  if output="$("$@" 2>&1)"; then
    printf 'Expected refusal containing %s\n' "$expected" >&2
    exit 1
  fi
  if ! grep -Fq -- "$expected" <<< "$output"; then
    printf 'Expected refusal containing %s, got:\n%s\n' "$expected" "$output" >&2
    exit 1
  fi
}

MODE=docker
expect_refusal '.env' check_update
(
  require_root_and_os() { :; }
  detect_existing_mode() { echo docker; }
  expect_refusal '.env' main --update --install-dir "$INSTALL_DIR"
)
[[ ! -e "$INSTALL_DIR/.env" && ! -e "$INSTALL_DIR/Dockerfile" ]]
touch "$INSTALL_DIR/.env"
check_update
[[ "$CONFIG_DIR" == "$expected_config" && "$DATA_DIR" == "$expected_data" && "$PORT" == 8090 ]]

expected_data="$INSTALL_DIR/alternate"
expect_refusal '/data' check_update
expected_data="$current_data"
expected_port=8080
expect_refusal 'port' check_update
expected_port=8090

mount_target=/
expect_refusal 'Mount' check_storage_mount /mnt/dikaricloud-data
expect_refusal 'Mount' check_storage_mount /mnt
mount_target=/mnt/dikaricloud-data
check_storage_mount /mnt/dikaricloud-data/users
(
  mount_target=/
  DATA_DIR=/mnt/dikaricloud-data
  DATA_ON_ROOTFS=1
  check_storage_mount "$DATA_DIR" data
  expect_refusal 'Mount' check_storage_mount "$DATA_DIR" config
  DATA_ON_ROOTFS=0
  printf 'INSTALLER_ROOTFS_DATA_PATH=/mnt/dikaricloud-data\n' > "$INSTALL_DIR/.env"
  check_storage_mount "$DATA_DIR" data
  expect_refusal 'Mount' check_storage_mount /mnt/other-data data
)

mv "$expected_config/dikaricloud.db" "$expected_config/previous.db"
expect_refusal 'dikaricloud.db' check_update
printf 'not a database\n' > "$expected_config/dikaricloud.db"
expect_refusal 'SQLite' check_update
mv -f "$expected_config/previous.db" "$expected_config/dikaricloud.db"

live_mount_changed=true
expect_refusal 'mount' check_update
running=false
check_update

# A published image is pulled, while an unconfigured install still builds locally.
ACTION=update
docker_calls="$fixture/docker-calls"
expected_image=dikaricloud:latest
deploy_docker_mode
test "$(cat "$docker_calls")" = "$(printf '%s\n' 'compose build dikaricloud' 'compose up -d --no-build --pull never dikaricloud')"
: > "$docker_calls"
expected_image=ghcr.io/example/dikaricloud:v0.1.0
deploy_docker_mode
test "$(cat "$docker_calls")" = "$(printf '%s\n' 'compose pull dikaricloud' 'compose up -d --no-build --pull never dikaricloud')"
: > "$docker_calls"
expected_image=ghcr.io/example/dikaricloud:latest
expect_refusal 'digest' deploy_docker_mode
[[ ! -s "$docker_calls" ]]

# The status path should report the live port and mounts even when .env has drifted.
(
  detect_existing_mode() { echo docker; }
  curl() { printf 'checked %s\n' "$*"; }
  printf 'HOST_PORT=8080\n' > "$INSTALL_DIR/.env"
  observed="$(show_status)"
  grep -Fq -- "127.0.0.1:8090/api/v1/health" <<< "$observed"
  grep -Fq -- "$current_data -> /data" <<< "$observed"
  grep -Fq 'active filesystem fixture' <<< "$observed"
)

MODE=systemd
systemctl() {
  case "$*" in
    'show --property=MainPID --value dikaricloud.service') echo 0 ;;
    'show --property=Environment --value dikaricloud.service')
      printf 'CONFIG_DIR=%s DATA_DIR=%s\n' "$expected_config" "$expected_data"
      ;;
    *) return 1 ;;
  esac
}
printf 'HOST_CONFIG_PATH=./config\nHOST_DATA_PATH=./data\n' > "$INSTALL_DIR/.env"
check_update
cp "$expected_config/dikaricloud.db" "$INSTALL_DIR/alternate/dikaricloud.db"
printf 'HOST_CONFIG_PATH=./alternate\nHOST_DATA_PATH=./data\n' > "$INSTALL_DIR/.env"
expect_refusal 'systemd' check_update

# A separate checkout must never overwrite storage under the install directory.
ACTION=update
REPO_DIR="$fixture/source"
CONFIG_DIR="$INSTALL_DIR/custom-config"
DATA_DIR="$INSTALL_DIR/custom-data"
mkdir -p "$REPO_DIR/deploy" "$REPO_DIR/custom-config" "$REPO_DIR/custom-data" "$CONFIG_DIR" "$DATA_DIR"
touch "$REPO_DIR/deploy/stub.sh"
chmod 0644 "$REPO_DIR/deploy/stub.sh"
printf old > "$CONFIG_DIR/dikaricloud.db"
printf old > "$DATA_DIR/sample"
printf new > "$REPO_DIR/custom-config/dikaricloud.db"
printf new > "$REPO_DIR/custom-data/sample"
sync_repo_to_install_dir
[[ ! -x "$INSTALL_DIR/deploy/stub.sh" ]]
[[ "$(cat "$CONFIG_DIR/dikaricloud.db")" == old && "$(cat "$DATA_DIR/sample")" == old ]]

printf 'Update preflight checks passed.\n'
