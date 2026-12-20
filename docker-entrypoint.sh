#!/bin/sh
set -eu

mkdir -p /app/config \
  /app/storage/local-software-files \
  /app/storage/incoming \
  /app/storage/db \
  /app/storage/icons \
  /app/storage/cache/winget-pkgs \
  /app/storage/tmp

if [ ! -f /app/config/config.yaml ]; then
  umask 077
  cp /app/config.default.yaml /app/config/config.yaml
  chmod 0600 /app/config/config.yaml
fi

exec /app/softweb "$@"
