#!/bin/sh
set -e

mkdir -p /app/config \
  /app/storage/local-software-files \
  /app/storage/incoming \
  /app/storage/db \
  /app/storage/icons \
  /app/storage/cache/winget-pkgs

if [ ! -f /app/config/config.yaml ]; then
  cp /app/config.default.yaml /app/config/config.yaml
fi

exec /app/softweb "$@"

