#!/usr/bin/env python3
"""End-to-end test of the shipped artifacts in QEMU.

Boots out/seedcheck.iso exactly as built (no network device), presses keys on
the emulated keyboard through QMP, and asserts on the text that is actually
on the screen: read from VGA text memory under BIOS, and recognised glyph by
glyph from the framebuffer (using the kernel's own 8x16 console font) under
UEFI. A blank or garbled screen therefore fails the test.

seedcheck is driven with the arrow keys and Enter only, and its on-screen
keyboard is rotated at random before every selection. The test therefore
works like a person (or like someone recording the screen): it reads the
keyboard off the screen, finds the cursor and the wanted symbol, and sends
the arrows that lead there.

  bios         SeaBIOS, PS/2 keyboard, VGA text console; full session plus
               the error paths (rejected letters, wrong checksum, a second
               phrase) and the checks that nothing secret stays on screen.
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
ONE_BIT = b"0" + b"1" * 255  # pixel channel value -> "is lit", as an ASCII binary digit

CELL = 5  # width of one cell of the on-screen keyboard
GRID_EDGE = re.compile(r"^ {4}\+-+\+$")
WORD_NO = re.compile(r"^Word #(\d+)$", re.M)
ROW_MENU = "Left/Right + Enter:"


def read_grid(screen):
    """The on-screen keyboard as (rows of labels, (cursor row, cursor column)),
    or None if it is not on the screen in one consistent piece."""
    lines = screen.split("\n")
    edges = [i for i, l in enumerate(lines) if GRID_EDGE.match(l)]
    if len(edges) != 2:
        return None
    rows, cur = [], None
    for l in lines[edges[0] + 1:edges[1]]:
        if not (l.startswith("    |") and l.endswith("|")) or (len(l) - 6) % CELL:
            return None
        row = []
        for i in range(5, len(l) - 1, CELL):
            c = l[i:i + CELL].strip()
            if len(c) >= 3 and c[0] == "[" and c[-1] == "]":
                if cur:
                    return None
                cur, c = (len(rows), len(row)), c[1:-1]
            if not c:
                return None
            row.append(c)
        rows.append(row)
    if not rows or cur is None or len({len(r) for r in rows}) != 1:
        return None
    return rows, cur


def moves(cur, target, n, fwd, back):
    """Arrow presses from cur to target on a ring of n: the shorter way round,
    across the edge of the grid when that is shorter."""
    d = (target - cur) % n
    return [fwd] * d if d <= n // 2 else [back] * (n - d)


def word_labels(word):
    """What is selected for a word: its first 4 letters, or 3 letters and END."""
    return list(word[:4]) if len(word) >= 4 else list(word) + ["END"]


class VM:
    def __init__(self, name, args, fb=False, display=("-vga", "std")):
        global GLYPHS
        if fb and GLYPHS is None:
            GLYPHS = load_console_font()
        self.name, self.fb = name, fb
        self.on_screen = None  # called with every settled screen (see settled)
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

    def press(self, *qcodes):
        for q in qcodes:
            self.key(q)
        time.sleep(0.05)

    def text(self):
        return self.fb_text() if self.fb else self.vga_text()

    def settled(self, timeout=15):
        """The screen once it has stopped changing: two equal reads in a row,
        so that a half-drawn screen is never acted upon."""
        deadline = time.time() + timeout
        prev = self.text()
        while time.time() < deadline:
            time.sleep(0.05)
            cur = self.text()
            if cur == prev:
                if self.on_screen:
                    self.on_screen(cur)
                return cur
            prev = cur
        raise AssertionError("[%s] the screen keeps changing:\n%s" % (self.name, prev))

    def wait_change(self, before, timeout=30):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if self.text() != before:
                return
            time.sleep(0.05)
        raise AssertionError("[%s] the key had no effect; screen is still:\n%s" % (self.name, before))

    def pick(self, label):
        """Select a cell of the on-screen keyboard; returns the keyboard as it
        was shown (rows of labels)."""
        for _ in range(8):
            screen = self.settled()
            grid = read_grid(screen)
            if grid is None:
                raise AssertionError("[%s] no on-screen keyboard (wanted %r):\n%s" % (self.name, label, screen))
            rows, (r, c) = grid
            at = [(i, j) for i, row in enumerate(rows) for j, l in enumerate(row) if l == label]
            if len(at) != 1:
                raise AssertionError("[%s] %r is on the keyboard %d times:\n%s" % (self.name, label, len(at), screen))
            tr, tc = at[0]
            if (tr, tc) == (r, c):
                self.press("ret")
                self.wait_change(screen)
                return rows
            self.press(*moves(r, tr, len(rows), "down", "up"), *moves(c, tc, len(rows[0]), "right", "left"))
        raise AssertionError("[%s] the cursor does not follow the arrows:\n%s" % (self.name, self.text()))

    def choose(self, sub, wait=True):
        """Select the option of a vertical list that contains sub."""
        for _ in range(8):
            screen = self.settled()
            lines = screen.split("\n")
            sel = [i for i, l in enumerate(lines) if l.startswith("  > ")]
            if len(sel) != 1:
                raise AssertionError("[%s] no list on screen (wanted %r):\n%s" % (self.name, sub, screen))
            lo = hi = sel[0]
            while lo > 0 and lines[lo - 1].strip():
                lo -= 1
            while hi + 1 < len(lines) and lines[hi + 1].strip():
                hi += 1
            target = [i for i in range(lo, hi + 1) if sub in lines[i]]
            if len(target) != 1:
                raise AssertionError("[%s] no single option %r:\n%s" % (self.name, sub, screen))
            d = target[0] - sel[0]
            if d == 0:
                self.press("ret")
                if wait:
                    self.wait_change(screen)
                return
            self.press(*(["down"] * d if d > 0 else ["up"] * -d))
        raise AssertionError("[%s] the list does not follow the arrows:\n%s" % (self.name, self.text()))

    def choose_row(self, label, wait=True):
        """Select an option of the one-line list under the addresses."""
        for _ in range(8):
            screen = self.settled()
            line = [l for l in screen.split("\n") if l.startswith(ROW_MENU)]
            if len(line) != 1:
                raise AssertionError("[%s] no one-line list (wanted %r):\n%s" % (self.name, label, screen))
            items = re.split(r" {2,}", line[0][len(ROW_MENU):].strip())
            sel = [i for i, it in enumerate(items) if it.startswith("[")]
            names = [it.strip("[]") for it in items]
            if len(sel) != 1 or names.count(label) != 1:
                raise AssertionError("[%s] cannot find %r in %r" % (self.name, label, items))
            d = names.index(label) - sel[0]
            if d == 0:
                self.press("ret")
                if wait:
                    self.wait_change(screen)
                return
            self.press(*(["right"] * d if d > 0 else ["left"] * -d))
        raise AssertionError("[%s] the list does not follow the arrows:\n%s" % (self.name, self.text()))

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
        # One ASCII binary digit per pixel ("lit in any channel"), then per
        # scan line one byte per character cell; all of it in C.
        lit = (int.from_bytes(data[0:w * h * 3:3], "big") | int.from_bytes(data[1:w * h * 3:3], "big")
               | int.from_bytes(data[2:w * h * 3:3], "big")).to_bytes(w * h, "big").translate(ONE_BIT)
        cols = w // 8
        lines = []
        for r in range(h // 16):
            scan = [int(lit[y * w:y * w + cols * 8], 2).to_bytes(cols, "big") for y in range(r * 16, r * 16 + 16)]
            if not any(any(s) for s in scan):
                lines.append("")
                continue
            lines.append("".join(GLYPHS.get(bytes(cell), "?") for cell in zip(*scan)).rstrip())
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

    def press_until(self, qcode, needle, tries=8):
        """Press a key until `needle` shows up. A USB keyboard takes a second
        or two to enumerate after boot; keystrokes before that are lost."""
        for _ in range(tries):
            self.press(qcode)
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
    expect(screen, "Self-test       OK", "Initramfs       clean", "Network         none", "Storage         none",
           "Randomness      kernel CSPRNG ready")
    for bad in ("WARNING", "FAILED", "DEV MODE", "panic"):
        if bad in screen:
            raise AssertionError("unexpected %r on screen:\n%s" % (bad, screen))


def enter_phrase(vm, words, shot=None):
    """From the "how many words" list to the end of the last word. Returns
    the order in which the words were asked for and the set of keyboard
    rotations seen (as the top row of the keyboard)."""
    vm.choose("%d words" % len(words))
    order, rotations = [], set()
    for i in range(len(words)):
        screen = vm.settled()
        m = WORD_NO.search(screen)
        if not m or "entered" in screen:
            raise AssertionError("expected to be asked for a word, without a progress counter:\n" + screen)
        n = int(m.group(1))
        order.append(n)
        for label in word_labels(words[n - 1]):
            rotations.add("".join(vm.pick(label)[0]))
            if shot:
                vm.screenshot(shot)
                shot = None
        expect(vm.wait_text("Is this word #%d of your backup?" % n), "    " + words[n - 1])
        vm.choose("Yes")
    if sorted(order) != list(range(1, len(words) + 1)):
        raise AssertionError("words asked for: %r" % order)
    return order, rotations


def enter_passphrase(vm, passphrase, shot=None):
    vm.wait_text("Does this wallet use a BIP39 passphrase")
    if not passphrase:
        vm.choose("No passphrase")
        return
    vm.choose("Yes, enter it")
    for i, ch in enumerate(passphrase):
        vm.pick("SP" if ch == " " else ch)
        screen = vm.settled()
        expect(screen, "Last character selected:  " + ("SP" if ch == " " else ch))
        if "characters" in screen:
            raise AssertionError("the length of the passphrase is shown:\n" + screen)
        if shot and i == 2:
            vm.screenshot(shot)
    vm.pick("OK")


def start(vm):
    """First screen -> the "how many words" list."""
    expect_clean_environment(vm.wait_text("Press Enter to start", BOOT_TIMEOUT))
    vm.screenshot("1-boot")
    vm.press_until("ret", "How many words")


def full_session(vm, thorough=False):
    """Everything a user can do, starting at the first screen."""
    a = REF["addresses"]
    words = REF["mnemonic"].split()
    start(vm)

    if thorough:
        # Typing does nothing at all: no echo, no effect.
        before = vm.settled()
        vm.type("abandon about 12 q")
        if vm.settled() != before:
            raise AssertionError("typing changed the screen:\n" + vm.text())

        # A letter no word continues with is refused; DEL removes a letter.
        vm.choose("12 words")
        n = int(WORD_NO.search(vm.settled()).group(1))
        vm.pick("q")
        vm.pick("x")
        expect(vm.settled(), 'No BIP39 word starts with "qx"', "Letters:  q _ _ _")
        vm.pick("END")
        expect(vm.settled(), "END is only for a complete 3-letter word", "Letters:  q _ _ _")
        vm.pick("DEL")
        expect(vm.settled(), "Letters:  _ _ _ _")
        for label in word_labels("act"):
            vm.pick(label)
        expect(vm.wait_text("Is this word #%d of your backup?" % n), "    act")
        vm.choose("No, enter word")
        expect(vm.settled(), "Letters:  _ _ _ _")
        for label in word_labels("zoo"):
            vm.pick(label)
        vm.wait_text("Is this word #%d" % n)
        vm.choose("Start over")
        vm.wait_text("How many words")

        # A phrase with a wrong checksum: nothing is shown, back to the start.
        wrong_order, _ = enter_phrase(vm, ["abandon"] * 12)
        screen = vm.wait_text("The checksum does not match")
        if "abandon" in screen:
            raise AssertionError("a word is shown after a checksum mismatch:\n" + screen)
        vm.press("ret")
        vm.wait_text("How many words")

    order, rotations = enter_phrase(vm, words, shot="2-word")
    if thorough:
        if order == wrong_order or order == sorted(order):
            raise AssertionError("word order is not random: %r, then %r" % (wrong_order, order))
        if len(rotations) < 12:
            raise AssertionError("only %d keyboard rotations in 48 selections" % len(rotations))

    # Of the passphrase only the last character is ever on screen.
    p = REF["passphrase"]

    def no_passphrase(screen):
        for i in range(len(p) - 1):
            if p[i:i + 2] in screen:
                raise AssertionError("two characters of the passphrase on one screen:\n" + screen)
    vm.on_screen = no_passphrase
    enter_passphrase(vm, p, shot="3-passphrase")
    screen = vm.wait_text("Passphrase: yes.")
    if "character" in screen:
        raise AssertionError("the length of the passphrase is shown:\n" + screen)
    vm.choose("Derive addresses")
    vm.on_screen = None

    screen = vm.wait_text(ROW_MENU, 60)
    expect(screen, "TRON addresses", "[TRON]")
    expect(screen, *[group4(a["m/44'/195'/0'/0/%d" % i]) for i in range(3)])
    expect(screen, *[group4(a["m/44'/195'/%d'/0/0" % i]) for i in (1, 2)])
    if words[-1] in screen or p in screen:
        raise AssertionError("secret still visible after derivation:\n" + screen)
    vm.screenshot("4-tron")

    vm.choose_row("Solana")
    screen = vm.wait_text("seed[0:32]")
    expect(screen, "Solana addresses", "[Solana]")
    expect(screen, *[group4(a["m/44'/501'/%d'/0'" % i]) for i in range(3)])
    expect(screen, *[group4(a["m/44'/501'/%d'" % i]) for i in range(3)])
    expect(screen, group4(a["m/44'/501'"]), group4(a["seed[0:32]"]))
    vm.screenshot("5-solana")

    if thorough:
        # A second phrase in the same session. While it is entered, never more
        # than one of its words is on the screen, and nothing of the first
        # phrase remains afterwards.
        second = "legal winner thank year wave sausage worth useful legal winner thank yellow".split()

        def one_word_at_most(screen):
            seen = set(re.findall(r"[a-z]+", screen)) & set(second)
            if len(seen) > 1:
                raise AssertionError("%d words of the phrase on one screen:\n%s" % (len(seen), screen))
        vm.choose_row("New phrase")
        vm.wait_text("How many words")
        vm.on_screen = one_word_at_most
        enter_phrase(vm, second)
        enter_passphrase(vm, "")
        vm.on_screen = None
        vm.wait_text("Passphrase: none.")
        vm.choose("Derive addresses")
        screen = vm.wait_text(ROW_MENU, 60)
        if group4(a["m/44'/195'/0'/0/0"]) in screen:
            raise AssertionError("addresses of the previous phrase still shown")

    vm.choose_row("Power off", wait=False)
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
        full_session(vm, thorough=True)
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
        vm.press_until("ret", "How many words")
        enter_phrase(vm, REF["mnemonic"].split())
        enter_passphrase(vm, REF["passphrase"])
        vm.wait_text("Passphrase: yes.")
        vm.choose("Derive addresses")
        expect(vm.wait_text(ROW_MENU, 60), *[group4(a["m/44'/195'/0'/0/%d" % i]) for i in range(3)])
        vm.screenshot("4-tron")
        vm.choose_row("Power off", wait=False)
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
