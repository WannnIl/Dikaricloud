#!/bin/sh
set -e

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"

if [ "$(id -u)" = "0" ]; then
    if [ "$(id -g dikaricloud)" != "$PGID" ]; then
        groupmod -o -g "$PGID" dikaricloud
    fi
    if [ "$(id -u dikaricloud)" != "$PUID" ]; then
        usermod -o -u "$PUID" dikaricloud
    fi

    mkdir -p /config /data/users /data/uploads /data/thumbs /data/backups
    chown dikaricloud:dikaricloud /config /data /data/users /data/uploads /data/thumbs /data/backups
    for file in /config/dikaricloud.db /config/dikaricloud.db-wal /config/dikaricloud.db-shm /config/.app_secret /config/initial_admin_credentials.txt /config/initial_admin_password.txt; do
        if [ -f "$file" ] && [ ! -L "$file" ]; then
            chown -h dikaricloud:dikaricloud "$file"
            chmod 0600 "$file"
        fi
    done

    exec su-exec dikaricloud:dikaricloud /app/dikaricloud "$@"
fi

exec /app/dikaricloud "$@"
