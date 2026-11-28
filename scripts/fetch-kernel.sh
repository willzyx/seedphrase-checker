#!/bin/sh
# Download the kernel tarball and verify it: PGP signature against pinned
# kernel.org release keys, then (if pinned) the sha256 from versions.env.
# The only build step that needs network access.
set -eu
cd "$(dirname "$0")/.."
. ./versions.env

mkdir -p dl
cd dl
major=${KERNEL_VERSION%%.*}
base="https://cdn.kernel.org/pub/linux/kernel/v${major}.x"
tar="linux-${KERNEL_VERSION}.tar"

if [ ! -f "$tar.xz" ]; then
    curl -fL --retry 3 -o "$tar.xz.part" "$base/$tar.xz"
    mv "$tar.xz.part" "$tar.xz"
fi
[ -f "$tar.sign" ] || curl -fsSL --retry 3 -o "$tar.sign" "$base/$tar.sign"

GNUPGHOME=$(mktemp -d)
export GNUPGHOME
trap 'rm -rf "$GNUPGHOME"' EXIT
gpg --batch --quiet --auto-key-locate clear,wkd --locate-keys \
    gregkh@kernel.org torvalds@kernel.org >/dev/null

# kernel.org signs the uncompressed tarball
xz -cd "$tar.xz" | gpg --batch --status-fd 3 --verify "$tar.sign" - 3>"$GNUPGHOME/status" 2>/dev/null || {
    echo "PGP verification FAILED" >&2; exit 1; }
fpr=$(awk '$2 == "VALIDSIG" { print $NF }' "$GNUPGHOME/status")
[ -n "$fpr" ] || { echo "no valid signature" >&2; exit 1; }
case " $KERNEL_PGP_FPRS " in
    *" $fpr "*) echo "PGP OK: signed by $fpr" ;;
    *) echo "signed by unexpected key $fpr" >&2; exit 1 ;;
esac

sum=$(sha256sum "$tar.xz" | cut -d' ' -f1)
if [ -n "${KERNEL_SHA256:-}" ]; then
    [ "$sum" = "$KERNEL_SHA256" ] || { echo "sha256 mismatch: $sum" >&2; exit 1; }
    echo "sha256 OK: $sum"
else
    echo "sha256 (not pinned yet): $sum"
fi
