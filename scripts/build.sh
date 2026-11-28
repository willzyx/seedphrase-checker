#!/bin/sh
# Build everything from verified, already-downloaded inputs. Runs inside the
# build container with networking disabled (see Makefile).
set -eu
cd "$(dirname "$0")/.."
TOP=$PWD
. ./versions.env

export SOURCE_DATE_EPOCH
export KBUILD_BUILD_TIMESTAMP="$(date -u -d "@$SOURCE_DATE_EPOCH")"
export KBUILD_BUILD_USER=seedcheck KBUILD_BUILD_HOST=offline
# Without this the kernel embeds a counter ("#2 SMP ...") that grows with every
# relink in build/kobj, so the hashes would depend on how often one has built.
export KBUILD_BUILD_VERSION=1
export LC_ALL=C TZ=UTC

SRC=$TOP/build/linux-$KERNEL_VERSION
OBJ=$TOP/build/kobj
TARBALL=$TOP/dl/linux-$KERNEL_VERSION.tar.xz
mkdir -p build out

echo "== seedcheck: test + build =="
(
    cd seedcheck
    test -z "$(gofmt -l .)"
    go vet ./...
    go test -count=1 ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 \
        go build -trimpath -ldflags='-s -w -buildid=' -o "$TOP/build/init" .
)
# the initramfs records the file's mtime; pin it so the image is reproducible
touch -d "@$SOURCE_DATE_EPOCH" build/init
file_static=$(od -An -tx1 -j16 -N2 build/init | tr -d ' ')
[ "$file_static" = "0200" ] || { echo "init is not a static ET_EXEC binary" >&2; exit 1; }

echo "== kernel $KERNEL_VERSION: sources =="
echo "$KERNEL_SHA256  $TARBALL" | sha256sum -c -
# The extracted tree is reused only if it was patched with exactly the current
# kernel/patches. Otherwise start over, object files included: a file that a
# dropped patch no longer touches gets its old timestamp back from the tarball,
# and make would keep the object compiled from the patched version.
patches_id=$(cat kernel/patches/*.patch | sha256sum | cut -d' ' -f1)
if [ "$(cat "$SRC/.seedcheck-patched" 2>/dev/null)" != "$patches_id" ]; then
    rm -rf "$SRC" "$OBJ"
    tar -C build -xf "$TARBALL"
    for p in kernel/patches/*.patch; do
        patch -d "$SRC" -p1 < "$p"
    done
    echo "$patches_id" > "$SRC/.seedcheck-patched"
fi

echo "== kernel: configure =="
kmake() { make -C "$SRC" O="$OBJ" ARCH=x86_64 "$@"; }
kmake -s tinyconfig
sed "s|@INIT@|$TOP/build/init|" kernel/initramfs.list > build/initramfs.list
{
    cat kernel/config.fragment
    echo "CONFIG_INITRAMFS_SOURCE=\"$TOP/build/initramfs.list\""
} > build/config.fragment
"$SRC/scripts/kconfig/merge_config.sh" -m -O "$OBJ" "$OBJ/.config" build/config.fragment >/dev/null
kmake -s olddefconfig

fail=0
while IFS= read -r line; do
    case "$line" in
    CONFIG_*=*)
        grep -qxF -- "$line" "$OBJ/.config" || { echo "config NOT applied: $line" >&2; fail=1; } ;;
    "# CONFIG_"*" is not set")
        sym=${line#\# }; sym=${sym% is not set}
        if grep -q "^$sym=" "$OBJ/.config"; then echo "config unexpectedly ON: $sym" >&2; fail=1; fi ;;
    esac
done < build/config.fragment
[ "$fail" = 0 ] || exit 1
# The fragment only covers what it names. The complete resulting config is
# pinned as well, so that an option a new kernel version turns on by default
# cannot slip in unnoticed: it has to show up as a reviewed change in git.
if ! diff -u kernel/config.expected "$OBJ/.config" > build/config.diff; then
    cat build/config.diff >&2
    echo "kernel config differs from kernel/config.expected (diff above)." >&2
    echo "Review it; if every change is intended: cp build/kobj/.config kernel/config.expected" >&2
    exit 1
fi
echo "config OK: $(grep -c '=y$' "$OBJ/.config") options enabled; NET, BLOCK, MODULES are off"

echo "== kernel: compile =="
kmake -s -j"$(nproc)" bzImage
cp "$OBJ/arch/x86/boot/bzImage" out/seedcheck.efi
cp "$OBJ/.config" out/kernel.config

echo "== ISO (BIOS + UEFI) =="
rm -rf build/iso
mkdir -p build/iso/boot/grub
cp out/seedcheck.efi build/iso/boot/seedcheck
cp boot/grub.cfg build/iso/boot/grub/grub.cfg
find build/iso -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
# grub-mkrescue stamps the current time into the ISO (volume UUID, FAT serial
# of the EFI image), so run it under a frozen clock to get identical bytes.
faketime -f "$(date -u -d "@$SOURCE_DATE_EPOCH" '+%Y-%m-%d %H:%M:%S')" \
  grub-mkrescue -o out/seedcheck.iso build/iso \
    --locales= --fonts= --themes= \
    --install-modules="linux normal iso9660 search configfile test all_video part_gpt part_msdos" \
    -- -volid SEEDCHECK -volume_date all_file_dates "=$SOURCE_DATE_EPOCH" >build/mkrescue.log 2>&1 || {
        cat build/mkrescue.log >&2; exit 1; }

(cd out && sha256sum seedcheck.iso seedcheck.efi kernel.config > SHA256SUMS && cat SHA256SUMS)
ls -l out/
