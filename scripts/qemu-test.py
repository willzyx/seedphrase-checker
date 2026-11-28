#!/usr/bin/env python3
"""End-to-end test of the shipped artifacts in QEMU.

Boots out/seedcheck.iso exactly as built (no network device), types on the
emulated keyboard through QMP, and asserts on the text that is actually on
the screen: read from VGA text memory under BIOS, and recognised glyph by
glyph from the framebuffer (using the kernel's own 8x16 console font) under
UEFI. A blank or garbled screen therefore fails the test.

  bios         SeaBIOS, PS/2 keyboard, VGA text console; full session.
  uefi         OVMF, USB keyboard only (i8042 disabled), firmware
               framebuffer; full session.
  initrd       Kernel booted directly with a hostile external initrd and
               command line; both must be ignored.
  ventoy-bios  \
  ventoy-uefi   } The same through a real Ventoy boot chain: a disk image laid
  ventoy-efi   /  out like a Ventoy USB stick (Ventoy's own boot code, FAT32
               data partition holding the ISO, or the bare .efi for
               ventoy-efi). Skipped unless Ventoy's boot files are in
               dl/ventoy (see README).

The Ventoy UEFI scenarios use the "ramfb" display: with QEMU's default Bochs
VGA, Ventoy's GRUB drives the card with its native video_bochs driver and
leaves it in a broken mode when it exits. That is an emulator artifact; on
real hardware (and with ramfb) GRUB uses the firmware's GOP, like any OS.
"""
import glob
import hashlib
import json
import lzma
import os
import re
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import time

TOP = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ISO = os.path.join(TOP, "out", "seedcheck.iso")
KERNEL = os.path.join(TOP, "out", "seedcheck.efi")
OUT = os.path.join(TOP, "out")
VENTOY = os.path.join(TOP, "dl", "ventoy")
KVM = os.access("/dev/kvm", os.R_OK | os.W_OK)
BOOT_TIMEOUT = 60 if KVM else 300

with open(os.path.join(TOP, "seedcheck", "testdata", "crosscheck.json")) as f:
    REF = next(v for v in json.load(f) if v["passphrase"] == "TREZOR")

PLAIN = {" ": "spc", "\n": "ret", "-": "minus", "=": "equal", "'": "apostrophe",
         ",": "comma", ".": "dot", "/": "slash", ";": "semicolon"}


def group4(s):
    return " ".join(s[i:i + 4] for i in range(0, len(s), 4))


def load_console_font():
    """8x16 console font from the kernel tree: {16 glyph bytes: character}."""
    src = glob.glob(os.path.join(TOP, "build", "linux-*", "lib", "fonts", "font_8x16.c"))
    if not src:
        raise RuntimeError("kernel sources not found under build/ (needed to read the framebuffer)")
    with open(src[0]) as f:
        body = f.read().split("fontdata_8x16 = {", 1)[1].split("} };", 1)[0]
    data = bytes(int(h, 16) for h in re.findall(r"0x([0-9a-fA-F]{2}),\s*/\* [01]{8} \*/", body))
    assert len(data) == 4096, len(data)
    return {data[c * 16:c * 16 + 16]: chr(c) for c in range(0x20, 0x7f)}


GLYPHS = None


class VM:
    def __init__(self, name, args, fb=False, display=("-vga", "std")):
        global GLYPHS
        if fb and GLYPHS is None:
            GLYPHS = load_console_font()
        self.name, self.fb = name, fb
        self.dir = tempfile.mkdtemp(prefix="qemu-" + name + "-")
        sock = os.path.join(self.dir, "qmp")
        cmd = ["qemu-system-x86_64", "-m", "512", "-smp", "2", "-nic", "none",
               "-display", "none", "-no-reboot",
               "-accel", "kvm" if KVM else "tcg",
               "-qmp", "unix:%s,server=on,wait=off" % sock] + list(display) + args
        self.proc = subprocess.Popen(cmd, stdin=subprocess.DEVNULL)
        for _ in range(100):
            if os.path.exists(sock):
                break
            time.sleep(0.1)
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.connect(sock)
        self.rfile = self.sock.makefile("r")
        self.rfile.readline()  # greeting
        self.qmp("qmp_capabilities")

    def qmp(self, execute, **arguments):
        msg = {"execute": execute}
        if arguments:
            msg["arguments"] = arguments
        self.sock.sendall(json.dumps(msg).encode() + b"\n")
        while True:
            line = self.rfile.readline()
            if not line:
                raise RuntimeError("QMP connection closed")
            reply = json.loads(line)
            if "return" in reply:
                return reply["return"]
            if "error" in reply:
                raise RuntimeError("QMP %s: %s" % (execute, reply["error"]))

    def key(self, qcode, shift=False):
        seq = [("shift", True)] if shift else []
        seq += [(qcode, True), (qcode, False)]
        if shift:
            seq.append(("shift", False))
        for code, down in seq:
            self.qmp("input-send-event", events=[
                {"type": "key", "data": {"down": down, "key": {"type": "qcode", "data": code}}}])
            time.sleep(0.012)

    def type(self, text):
        for ch in text:
            if ch in PLAIN:
                self.key(PLAIN[ch])
            elif ch.isupper():
                self.key(ch.lower(), shift=True)
            elif ch.isalnum():
                self.key(ch)
            else:
                raise ValueError("no key mapping for %r" % ch)
        time.sleep(0.3)

    def text(self):
        return self.fb_text() if self.fb else self.vga_text()

    def vga_text(self):
        """VGA text-mode screen contents (80x25), straight from video memory."""
        path = os.path.join(self.dir, "vga")
        self.qmp("pmemsave", val=0xb8000, size=4000, filename=path)
        with open(path, "rb") as f:
            raw = f.read()
        chars = raw[0::2].decode("cp437", "replace")
        return "\n".join(chars[r * 80:(r + 1) * 80].rstrip() for r in range(25))

    def fb_text(self):
        """Framebuffer console contents, recognised cell by cell (8x16 font)."""
        path = os.path.join(self.dir, "frame.ppm")
        self.qmp("screendump", filename=path)
        with open(path, "rb") as f:
            magic, size, _maxval, data = f.read().split(b"\n", 3)
        w, h = map(int, size.split())
        if magic != b"P6" or w < 640 or h < 400:
            return "<display is %dx%d: no usable framebuffer>" % (w, h)
        lines = []
        for r in range(h // 16):
            rows = []
            for y in range(16):
                px = data[(r * 16 + y) * w * 3:(r * 16 + y + 1) * w * 3]
                rows.append([1 if px[i] | px[i + 1] | px[i + 2] else 0 for i in range(0, w * 3, 3)]
                            if any(px) else None)
            if not any(rows):
                lines.append("")
                continue
            line = ""
            for c in range(w // 8):
                glyph = bytes(sum(row[c * 8 + x] << (7 - x) for x in range(8)) if row else 0 for row in rows)
                line += GLYPHS.get(glyph, "?")
            lines.append(line.rstrip())
        return "\n".join(lines).rstrip("\n")

    def screenshot(self, tag):
        path = os.path.join(OUT, "qemu-%s-%s.png" % (self.name, tag))
        self.qmp("screendump", filename=path, format="png")
        return path

    def frame(self):
        """Framebuffer as a list of chunk hashes, for change detection."""
        path = os.path.join(self.dir, "frame.ppm")
        self.qmp("screendump", filename=path)
        with open(path, "rb") as f:
            raw = f.read()
        return [hashlib.sha256(raw[i:i + 8192]).digest() for i in range(0, len(raw), 8192)]

    def wait_text(self, needle, timeout=15, absent=None):
        """Wait until needle is on screen (and `absent`, if given, is not)."""
        deadline = time.time() + timeout
        screen = ""
        while time.time() < deadline:
            screen = self.text()
            if needle in screen and (absent is None or absent not in screen):
                return screen
            time.sleep(0.25)
        raise AssertionError("[%s] timed out waiting for %r; screen was:\n%s" % (self.name, needle, screen))

    def press_until(self, keys, needle, tries=8):
        """Type `keys` until `needle` shows up. A USB keyboard takes a second
        or two to enumerate after boot; keystrokes before that are lost."""
        for _ in range(tries):
            self.type(keys)
            try:
                return self.wait_text(needle, 2.5)
            except AssertionError:
                pass
        raise AssertionError("[%s] no reaction to the keyboard; screen was:\n%s" % (self.name, self.text()))

    def wait_stable(self, settle=2.5, timeout=BOOT_TIMEOUT):
        """Wait until the framebuffer stops changing (for modes without text access)."""
        deadline = time.time() + timeout
        last, since = None, time.time()
        while time.time() < deadline:
            cur = self.frame()
            # a blinking text cursor touches only a couple of chunks
            same = last is not None and len(cur) == len(last) and \
                sum(a != b for a, b in zip(cur, last)) <= 4
            if not same:
                since = time.time()
            elif time.time() - since >= settle:
                return
            last = cur
            time.sleep(0.5)
        raise AssertionError("[%s] screen never settled" % self.name)

    def wait_poweroff(self, timeout=30):
        try:
            self.proc.wait(timeout)
        except subprocess.TimeoutExpired:
            raise AssertionError("[%s] machine did not power off" % self.name)

    def close(self):
        if self.proc.poll() is None:
            self.proc.kill()
            self.proc.wait()
        shutil.rmtree(self.dir, ignore_errors=True)


def expect(screen, *needles):
    for n in needles:
        if n not in screen:
            raise AssertionError("expected %r on screen:\n%s" % (n, screen))


def expect_clean_environment(screen):
    expect(screen, "Self-test       OK", "Initramfs       clean", "Network         none", "Storage         none")
    for bad in ("WARNING", "FAILED", "DEV MODE", "panic"):
        if bad in screen:
            raise AssertionError("unexpected %r on screen:\n%s" % (bad, screen))


def full_session(vm):
    """Everything a user can do, starting at the first screen."""
    a = REF["addresses"]
    expect_clean_environment(vm.wait_text("Press Enter to start", BOOT_TIMEOUT))
    vm.screenshot("1-boot")
    vm.press_until("\n", "Type the seed phrase")

    # typo -> rejected with a suggestion
    vm.type(REF["mnemonic"].replace("about", "abot") + "\n")
    expect(vm.wait_text("did you mean"), 'word #12 "abot" is not in the BIP39 wordlist', "about")
    vm.type("\n")
    vm.wait_text("Type the seed phrase", absent="did you mean")
    # wrong checksum -> rejected
    vm.type("abandon " * 11 + "abandon\n")
    vm.wait_text("checksum mismatch")
    vm.type("\n")
    vm.wait_text("Type the seed phrase", absent="checksum mismatch")

    vm.type(REF["mnemonic"] + "\n")
    vm.wait_text("12 words, checksum OK")
    vm.type(REF["passphrase"] + "\n")
    vm.wait_text("Passphrase: 6 characters")
    vm.screenshot("2-entry")
    vm.type("\n")

    screen = vm.wait_text("1=TRON", 30)
    expect(screen, *[group4(a["m/44'/195'/0'/0/%d" % i]) for i in range(3)])
    expect(screen, *[group4(a["m/44'/195'/%d'/0/0" % i]) for i in (1, 2)])
    if REF["mnemonic"].split()[-1] in screen or REF["passphrase"] in screen:
        raise AssertionError("secret still visible after derivation:\n" + screen)
    vm.screenshot("3-tron")

    vm.type("2\n")
    screen = vm.wait_text("seed[0:32]")
    expect(screen, "1=TRON")
    expect(screen, *[group4(a["m/44'/501'/%d'/0'" % i]) for i in range(3)])
    expect(screen, *[group4(a["m/44'/501'/%d'" % i]) for i in range(3)])
    expect(screen, group4(a["m/44'/501'"]), group4(a["seed[0:32]"]))
    vm.screenshot("4-solana")

    # an unknown menu key just redraws the current page
    vm.type("9\n")
    expect(vm.wait_text("seed[0:32]"), "1=TRON")

    # a second phrase in the same session: nothing of the first remains
    vm.type("3\n")
    vm.wait_text("Type the seed phrase", absent="1=TRON")
    vm.type("legal winner thank year wave sausage worth useful legal winner thank yellow\n\n\n")
    screen = vm.wait_text("1=TRON", 30)
    expect(screen, "Passphrase: none")
    if group4(a["m/44'/195'/0'/0/0"]) in screen:
        raise AssertionError("addresses of the previous phrase still shown")

    vm.type("0\n")
    vm.wait_poweroff()


def uefi_args(workdir):
    shutil.copy("/usr/share/OVMF/OVMF_VARS_4M.fd", os.path.join(workdir, "vars.fd"))
    return ["-machine", "q35,i8042=off",
            "-drive", "if=pflash,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd",
            "-drive", "if=pflash,format=raw,file=" + os.path.join(workdir, "vars.fd"),
            "-device", "qemu-xhci", "-device", "usb-kbd"]


def test_bios():
    vm = VM("bios", ["-cdrom", ISO])
    try:
        full_session(vm)
    finally:
        vm.close()


def test_uefi():
    d = tempfile.mkdtemp(prefix="ovmf-")
    vm = VM("uefi", uefi_args(d) + ["-cdrom", ISO], fb=True)
    try:
        full_session(vm)
    finally:
        vm.close()
        shutil.rmtree(d, ignore_errors=True)


def newc_cpio(files):
    """Minimal 'newc' cpio archive: {name: bytes}."""
    out = b""
    for ino, (name, data) in enumerate(list(files.items()) + [("TRAILER!!!", b"")], 1):
        mode = 0o100755 if name != "TRAILER!!!" else 0
        hdr = "070701" + "".join("%08X" % v for v in (
            ino, mode, 0, 0, 1, 0, len(data), 0, 0, 0, 0, len(name) + 1, 0))
        out += hdr.encode() + name.encode() + b"\0"
        out += b"\0" * (-len(out) % 4)
        out += data
        out += b"\0" * (-len(out) % 4)
    return out


def test_initrd():
    d = tempfile.mkdtemp(prefix="initrd-")
    evil = os.path.join(d, "evil.cpio")
    with open(evil, "wb") as f:
        f.write(newc_cpio({"evil-marker": b"x", "init": b"#!/nonexistent\n"}))
    vm = VM("initrd", ["-kernel", KERNEL, "-initrd", evil,
                       "-append", "rdinit=/evil-marker init=/evil-marker panic=1"])
    try:
        expect_clean_environment(vm.wait_text("Press Enter to start", BOOT_TIMEOUT))
        vm.screenshot("1-boot")
    finally:
        vm.close()
        shutil.rmtree(d, ignore_errors=True)


class Skip(Exception):
    pass


def make_ventoy_disk(path, payload, size_mb=256):
    """Lay out a disk image the way Ventoy2Disk.sh does for MBR (see
    tool/VentoyWorker.sh in the Ventoy release), without root: partition 1 is
    FAT32 written with mtools, partition 2 is Ventoy's 32 MB EFI image."""
    files = [os.path.join(VENTOY, f) for f in ("boot/boot.img", "boot/core.img.xz", "ventoy/ventoy.disk.img.xz")]
    if not all(os.path.exists(f) for f in files):
        raise Skip("Ventoy boot files not found in dl/ventoy")
    sectors = size_mb * 2048
    p1_start, p2_count = 2048, 65536
    p2_start = (sectors - p2_count) & ~7
    p1_count = p2_start - p1_start

    def part(flag, kind, start, count):
        return struct.pack("<B3sB3sII", flag, b"\xfe\xff\xff", kind, b"\xfe\xff\xff", start, count)

    with open(path, "wb") as f:
        f.truncate(sectors * 512)
        with open(files[0], "rb") as b:
            f.write(b.read(446))
        with open(files[1], "rb") as b:
            f.seek(512)
            f.write(lzma.decompress(b.read())[:2047 * 512])
        with open(files[2], "rb") as b:
            f.seek(p2_start * 512)
            f.write(lzma.decompress(b.read())[:p2_count * 512])
        f.seek(384)
        f.write(os.urandom(16))  # Ventoy disk UUID
        f.seek(440)
        f.write(os.urandom(4))   # MBR disk signature
        f.seek(446)
        f.write(part(0x80, 0x07, p1_start, p1_count) + part(0, 0xEF, p2_start, p2_count) + bytes(32) + b"\x55\xaa")
    img = "%s@@%d" % (path, p1_start * 512)
    env = dict(os.environ, MTOOLS_SKIP_CHECK="1")
    subprocess.check_call(["mformat", "-i", img, "-F", "-v", "Ventoy", "-T", str(p1_count),
                           "-h", "255", "-s", "63", "::"], env=env)
    subprocess.check_call(["mcopy", "-i", img, payload, "::" + os.path.basename(payload)], env=env)


def ventoy_session(name, payload, uefi):
    """Ventoy menu -> image -> seedcheck; then a short session."""
    d = tempfile.mkdtemp(prefix="ventoy-")
    vm = None
    try:
        disk = os.path.join(d, "stick.img")
        make_ventoy_disk(disk, payload)
        args = ["-drive", "file=%s,format=raw" % disk]
        if uefi:
            vm = VM(name, uefi_args(d) + args, fb=True, display=("-vga", "none", "-device", "ramfb"))
        else:
            vm = VM(name, args)
        time.sleep(3)
        vm.wait_stable()
        vm.screenshot("1-menu")
        # Enter on the image; Ventoy may then show a boot-mode submenu (Enter again)
        for _ in range(3):
            vm.type("\n")
            try:
                screen = vm.wait_text("Press Enter to start", 15)
                break
            except AssertionError:
                vm.screenshot("2-after-enter")
        else:
            raise AssertionError("seedcheck did not come up from the Ventoy menu; last screen:\n" + vm.text())
        expect_clean_environment(screen)
        vm.screenshot("3-boot")
        a = REF["addresses"]
        vm.press_until("\n", "Type the seed phrase")
        vm.type(REF["mnemonic"] + "\n" + REF["passphrase"] + "\n\n")
        expect(vm.wait_text("1=TRON", 30), *[group4(a["m/44'/195'/0'/0/%d" % i]) for i in range(3)])
        vm.screenshot("4-tron")
        vm.type("0\n")
        vm.wait_poweroff()
    finally:
        if vm:
            vm.close()
        shutil.rmtree(d, ignore_errors=True)


def test_ventoy_bios():
    ventoy_session("ventoy-bios", ISO, uefi=False)


def test_ventoy_uefi():
    ventoy_session("ventoy-uefi", ISO, uefi=True)


def test_ventoy_efi():
    ventoy_session("ventoy-efi", KERNEL, uefi=True)


def main():
    tests = {"bios": test_bios, "uefi": test_uefi, "initrd": test_initrd,
             "ventoy-bios": test_ventoy_bios, "ventoy-uefi": test_ventoy_uefi, "ventoy-efi": test_ventoy_efi}
    selected = sys.argv[1:] or list(tests)
    print("QEMU accel: %s" % ("kvm" if KVM else "tcg (slow)"))
    failed = False
    for name in selected:
        start = time.time()
        try:
            tests[name]()
            print("PASS  %-11s (%.0fs)" % (name, time.time() - start))
        except Skip as e:
            print("SKIP  %-11s %s" % (name, e))
        except Exception as e:  # report every scenario, then fail
            failed = True
            print("FAIL  %-11s %s" % (name, e))
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
