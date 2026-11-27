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
    if [ -f /config/dikaricloud.db ]; then
        chown dikaricloud:dikaricloud /config/dikaricloud.db* /config/.app_secret 2>/dev/null || true
    fi

    exec su-exec dikaricloud:dikaricloud /app/dikaricloud "$@"
fi

exec /app/dikaricloud "$@"
