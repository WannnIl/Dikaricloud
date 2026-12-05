#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

fail() {
  printf 'Docker smoke: %s\n' "$*" >&2
  exit 1
}

if [[ $# != 2 ]]; then
  printf 'Usage: bash %s <local-legacy-image> <local-candidate-image>\n' "$0" >&2
  exit 2
fi
[[ $(uname -s) == Linux ]] || fail "This test needs Linux with a local Docker Engine."
legacy_image=$1
candidate_image=$2
repo=$(cd -- "$(dirname -- "$0")/.." && pwd -P)

# Keep bind mounts on this host, even if a remote Docker context is configured.
endpoint=${DOCKER_HOST:-}
if [[ -z "$endpoint" || -n "${DOCKER_CONTEXT:-}" ]]; then
  endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}' "$(docker context show)")
fi
[[ "$endpoint" == unix://* ]] || fail "Use a local Unix socket for this test."
docker compose version >/dev/null
for command in curl jq python3; do
  command -v "$command" >/dev/null || fail "Missing dependency: $command"
done
for image in "$legacy_image" "$candidate_image"; do
  [[ "$image" =~ ^[a-zA-Z0-9][a-zA-Z0-9_./:@-]*$ ]] || fail "Invalid image reference."
done
legacy_id=$(docker image inspect --format '{{.Id}}' "$legacy_image")
candidate_id=$(docker image inspect --format '{{.Id}}' "$candidate_image")
[[ "$legacy_id" != "$candidate_id" ]] || fail "Use distinct legacy and candidate images."

temp_parent=$(realpath -e -- "${TMPDIR:-/tmp}")
fixture=$(mktemp -d "$temp_parent/dikaricloud-smoke.XXXXXXXX")
project="dikaricloud-smoke-${fixture##*.}"
project=${project,,}

in_project() {
  local stage=$1 image=$2
  shift 2
  (
    cd -- "$fixture/$stage"
    unset HOST_CONFIG_PATH HOST_DATA_PATH HOST_PORT BIND_IP PUID PGID CONTAINER_MEM_LIMIT
    unset COMPOSE_PROFILES COMPOSE_DISABLE_ENV_FILE
    export COMPOSE_FILE="$PWD/docker-compose.yml:$PWD/docker-compose.override.yml"
    export COMPOSE_PROJECT_NAME="$project-$stage" COMPOSE_PATH_SEPARATOR=:
    export COMPOSE_ENV_FILES="$PWD/.env" DIKARICLOUD_SMOKE_IMAGE="$image"
    "$@"
  )
}

compose() {
  local stage=$1 image=$2
  shift 2
  in_project "$stage" "$image" docker compose "$@"
}

cleanup() {
  local result=$? keep=0 stage
  trap - EXIT
  for stage in active restore; do
    [[ -f "$fixture/$stage/.env" ]] || continue
    if ((result != 0)); then
      compose "$stage" "$legacy_image" logs --no-color dikaricloud >&2 || true
    fi
    if ! compose "$stage" "$legacy_image" down --timeout 30; then
      keep=1
    fi
  done
  if ((keep == 0)) && [[ $(realpath -e -- "$fixture") == "$fixture" && "$fixture" == "$temp_parent"/dikaricloud-smoke.* ]]; then
    rm -r -- "$fixture" || result=1
  else
    printf 'Could not clean up the Docker fixture at %s\n' "$fixture" >&2
    result=1
  fi
  exit "$result"
}
trap cleanup EXIT

for stage in active restore; do
  mkdir -p "$fixture/$stage/config" "$fixture/$stage/data"
  cp -- "$repo/docker-compose.yml" "$fixture/$stage/"
  cat > "$fixture/$stage/docker-compose.override.yml" <<'YAML'
services:
  dikaricloud:
    image: "${DIKARICLOUD_SMOKE_IMAGE}"
    container_name: "${COMPOSE_PROJECT_NAME}-dikaricloud"
YAML
done

pick_port() {
  python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'
}

port=$(pick_port)
uid=$(id -u)
gid=$(id -g)
if [[ "$uid" == 0 ]]; then
  uid=1000
  gid=1000
fi
cat > "$fixture/active/.env" <<EOF
APP_ENV=production
APP_SECRET=
INITIAL_ADMIN_USER=admin
INITIAL_ADMIN_EMAIL=admin@dikaricloud.test
INITIAL_ADMIN_PASSWORD=
SECURE_COOKIE=auto
HOST_CONFIG_PATH=./config
HOST_DATA_PATH=./data
BIND_IP=127.0.0.1
HOST_PORT=$port
PUID=$uid
PGID=$gid
EOF

api() {
  local origin=$1 jar=$2 path=$3
  shift 3
  curl --noproxy '*' --fail --silent --show-error --max-time 15 \
    --cookie "$jar" --cookie-jar "$jar" -H 'X-Requested-With: XMLHttpRequest' \
    "$@" "$origin/api/v1$path"
}

wait_ready() {
  local origin=$1
  for ((attempt=0; attempt<60; attempt++)); do
    if curl --noproxy '*' --fail --silent --max-time 2 "$origin/api/v1/health" |
      jq -e '.data.status == "ok"' >/dev/null; then
      return
    fi
    sleep 1
  done
  fail "Health endpoint did not come up at $origin."
}

assert_layout() {
  local stage=$1 image=$2 expected_id=$3 expected_port=$4 container mounts
  container=$(compose "$stage" "$image" ps -q dikaricloud)
  [[ $(docker inspect --format '{{.Image}}' "$container") == "$expected_id" ]] || fail "$stage: incorrect image."
  [[ $(compose "$stage" "$image" port dikaricloud 8080) == "127.0.0.1:$expected_port" ]] ||
    fail "$stage: incorrect published port."
  mounts=$(docker inspect --format '{{range .Mounts}}{{println .Type .Source .Destination}}{{end}}' "$container")
  grep -Fxq "bind $fixture/$stage/config /config" <<< "$mounts" || fail "$stage: incorrect /config bind."
  grep -Fxq "bind $fixture/$stage/data /data" <<< "$mounts" || fail "$stage: incorrect /data bind."
}

login() {
  local origin=$1 jar=$2
  api "$origin" "$jar" /auth/login -H 'Content-Type: application/json' \
    -d "$(jq -nc --arg password "$admin_password" '{identifier:"admin", password:$password}')" >/dev/null
}

verify_file_and_share() {
  local origin=$1 stage=$2 owner="$fixture/owner-$2.cookies" guest="$fixture/guest-$2.cookies"
  login "$origin" "$owner"
  api "$origin" "$owner" "/nodes/$node_id/download" -o "$fixture/owner-$stage.txt"
  cmp -- "$fixture/original.txt" "$fixture/owner-$stage.txt" || fail "$stage: authenticated download changed."
  api "$origin" "$guest" "/public/shares/$token" |
    jq -e '.data.requiresPassword == true' >/dev/null
  api "$origin" "$guest" "/public/shares/$token/unlock" -H 'Content-Type: application/json' \
    -d "$(jq -nc --arg password "$share_password" '{password:$password}')" >/dev/null
  api "$origin" "$guest" "/public/shares/$token/download" -o "$fixture/guest-$stage.txt"
  cmp -- "$fixture/original.txt" "$fixture/guest-$stage.txt" || fail "$stage: shared download changed."
}

inspect_password_schema() {
  python3 - "$1" "$share_id" "$2" <<'PY'
import pathlib
import sqlite3
import sys

path, share_id, expected = sys.argv[1:]
with sqlite3.connect(pathlib.Path(path).as_uri() + "?mode=ro", uri=True) as db:
    columns = {row[1] for row in db.execute("PRAGMA table_info(shares)")}
    migrated = db.execute(
        "SELECT 1 FROM schema_migrations WHERE version = '013_remove_share_password_ciphertext.sql'"
    ).fetchone()
    if expected == "legacy":
        assert migrated is None and "password_ciphertext" in columns, "expected the pre-013 schema"
        assert db.execute(
            "SELECT length(password_ciphertext) FROM shares WHERE id = ?", (share_id,)
        ).fetchone()[0] > 0, "legacy fixture has no reversible password"
    else:
        assert migrated and "password_ciphertext" not in columns, "migration 013 was not applied"
        applied = {row[0].split("_", 1)[0] for row in db.execute("SELECT version FROM schema_migrations")}
        assert {"014", "015", "016", "017", "018", "019", "020"} <= applied, "candidate storage migrations were not applied"

    password_hash, = db.execute("SELECT password_hash FROM shares WHERE id = ?", (share_id,)).fetchone()
    assert password_hash, "fixture lost its password hash"
    print(password_hash)
PY
}

origin="http://127.0.0.1:$port"
printf 'Starting the legacy image and creating synthetic data.\n'
compose active "$legacy_image" up -d --no-build --pull never dikaricloud
wait_ready "$origin"
assert_layout active "$legacy_image" "$legacy_id" "$port"

admin_password=$(< "$fixture/active/config/initial_admin_password.txt")
[[ -n "$admin_password" && -s "$fixture/active/config/.app_secret" ]] || fail "Legacy bootstrap files are missing."
share_password='DockerSmokeSharePass123'
owner="$fixture/seed.cookies"
login "$origin" "$owner"
printf 'Dikaricloud upgrade and restore fixture\n' > "$fixture/original.txt"
upload_id=$(api "$origin" "$owner" /uploads/init -H 'Content-Type: application/json' \
  -d "$(jq -nc --argjson size "$(wc -c < "$fixture/original.txt")" '{fileName:"upgrade-fixture.txt", totalSize:$size}')" |
  jq -er '.data.uploadId')
api "$origin" "$owner" "/uploads/$upload_id/chunks/0" -X PUT \
  -H 'Content-Type: application/octet-stream' --data-binary "@$fixture/original.txt" >/dev/null
node_id=$(api "$origin" "$owner" "/uploads/$upload_id/complete" -H 'Content-Type: application/json' -d '{}' |
  jq -er '.data.id')
share=$(api "$origin" "$owner" /shares -H 'Content-Type: application/json' \
  -d "$(jq -nc --arg node "$node_id" --arg password "$share_password" '{nodeId:$node, password:$password}')")
token=$(jq -er '.data.token' <<< "$share")
share_id=$(jq -er '.data.id' <<< "$share")
verify_file_and_share "$origin" legacy
db_path="$fixture/active/config/dikaricloud.db"
legacy_hash=$(inspect_password_schema "$db_path" legacy)

# Exercise the installer's real Compose preflight with this running container.
in_project active "$candidate_image" bash -c '
  source "$1"
  INSTALL_DIR=$PWD
  MODE=docker
  check_update
' bash "$repo/deploy/install.sh"

printf 'Taking a cold backup and upgrading the same instance.\n'
container=$(compose active "$legacy_image" ps -q dikaricloud)
compose active "$legacy_image" stop -t 60 dikaricloud
[[ $(docker inspect --format '{{.State.ExitCode}}' "$container") == 0 ]] || fail "Legacy instance did not stop cleanly."
backup="$fixture/backup"
mkdir -- "$backup"
cp -- "$fixture/active/.env" "$backup/.env"
printf '%s\n' "$legacy_id" > "$backup/image-id"
docker image save --output "$backup/image.tar" "$legacy_id"
tar --numeric-owner --sparse -C "$fixture/active/config" -cpf "$backup/config.tar" .
tar --numeric-owner --sparse -C "$fixture/active/data" -cpf "$backup/data.tar" .
(cd -- "$backup" && sha256sum .env image-id image.tar config.tar data.tar > SHA256SUMS)

compose active "$candidate_image" up -d --no-build --pull never dikaricloud
wait_ready "$origin"
assert_layout active "$candidate_image" "$candidate_id" "$port"
[[ $(inspect_password_schema "$db_path" upgraded) == "$legacy_hash" ]] || fail "Upgrade changed the original password hash."
verify_file_and_share "$origin" upgraded
manifest_revision=$(api "$origin" "$fixture/owner-upgraded.cookies" /nodes/sync-manifest |
  jq -er '.data.revision | strings | select(length > 0)')
api "$origin" "$fixture/owner-upgraded.cookies" /nodes/sync-manifest --get \
  --data-urlencode "knownRevision=$manifest_revision" |
  jq -e --arg revision "$manifest_revision" \
    '.data.unchanged == true and .data.revision == $revision and .data.items == []' >/dev/null
reveal_status=$(curl --noproxy '*' --silent --show-error --max-time 15 \
  --cookie "$fixture/owner-upgraded.cookies" --output /dev/null --write-out '%{http_code}' \
  "$origin/api/v1/shares/$share_id/password")
[[ "$reveal_status" == 404 ]] || fail "The upgraded image still serves the old password reveal route."
api "$origin" "$fixture/owner-upgraded.cookies" /devices/windows-amd64/download --head -o /dev/null
curl --noproxy '*' --fail --silent --show-error --max-time 15 --cookie "$fixture/guest-legacy.cookies" \
  "$origin/api/v1/public/shares/$token" |
  jq -e '.data.requiresPassword == false' >/dev/null

printf 'Restoring the backup into an isolated project with the matching image.\n'
(cd -- "$backup" && sha256sum -c SHA256SUMS)
tar -C "$fixture/restore/config" -xpf "$backup/config.tar"
tar -C "$fixture/restore/data" -xpf "$backup/data.tar"
cp -- "$backup/.env" "$fixture/restore/.env"
restore_port=$(pick_port)
sed -i -e "s/^HOST_PORT=.*/HOST_PORT=$restore_port/" "$fixture/restore/.env"
docker image load --input "$backup/image.tar" >/dev/null
restore_id=$(< "$backup/image-id")
[[ $(docker image inspect --format '{{.Id}}' "$legacy_image") == "$restore_id" ]] ||
  fail "Legacy image no longer matches the recorded backup image ID."
restore_origin="http://127.0.0.1:$restore_port"
compose restore "$legacy_image" up -d --no-build --pull never dikaricloud
wait_ready "$restore_origin"
assert_layout restore "$legacy_image" "$restore_id" "$restore_port"
[[ $(inspect_password_schema "$fixture/restore/config/dikaricloud.db" legacy) == "$legacy_hash" ]] ||
  fail "Restored database lost the original hash."
verify_file_and_share "$restore_origin" restored
api "$restore_origin" "$fixture/owner-restored.cookies" /nodes/sync-manifest --get \
  --data-urlencode "knownRevision=$manifest_revision" |
  jq -e --arg node "$node_id" 'any(.data.items[]; .id == $node)' >/dev/null
curl --noproxy '*' --fail --silent --show-error --max-time 15 --cookie "$fixture/guest-legacy.cookies" \
  "$restore_origin/api/v1/public/shares/$token" |
  jq -e '.data.requiresPassword == false' >/dev/null

printf 'Docker upgrade and restore smoke test passed.\n'

