#!/bin/sh
# Optional: fetch Ventoy's boot files so that `make qemu-test` can also boot
# the image through a real Ventoy boot chain (emulated USB stick). Only data
# files are extracted; no Ventoy program runs on the host, and nothing from
# Ventoy ends up in the image.
set -eu
cd "$(dirname "$0")/.."
. ./versions.env

mkdir -p dl/ventoy
tgz="dl/ventoy-${VENTOY_VERSION}-linux.tar.gz"
[ -f "$tgz" ] || curl -fL --retry 3 -o "$tgz" \
    "https://github.com/ventoy/Ventoy/releases/download/v${VENTOY_VERSION}/ventoy-${VENTOY_VERSION}-linux.tar.gz"
echo "$VENTOY_SHA256  $tgz" | sha256sum -c -
p="./ventoy-${VENTOY_VERSION}"
tar -C dl/ventoy --strip-components=2 -xzf "$tgz" \
    "$p/boot/boot.img" "$p/boot/core.img.xz" "$p/ventoy/ventoy.disk.img.xz"
echo "Ventoy $VENTOY_VERSION boot files are in dl/ventoy"
