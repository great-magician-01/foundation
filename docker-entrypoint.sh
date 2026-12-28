#!/bin/sh
set -eu

if [ "$(id -u)" = "0" ]; then
    mkdir -p /app/data/logs /app/data/uploads
    chown -R 10001:10001 /app/data
    exec gosu 10001:10001 /app/foundation "$@"
fi

exec /app/foundation "$@"
