# seedphrase-checker

A bootable image for checking a seed phrase offline: enter a BIP39 phrase and its passphrase,
get the **TRON** and **Solana** addresses, compare them with the ones you expect. Everything
happens in RAM, on a machine that has nothing but a screen and a keyboard.

The secrets are never typed. The whole tool is driven with five keys, the arrows and Enter:
letters are selected on an on-screen keyboard that is rotated at random before every selection,
so a recording of the key presses alone is worthless (see
[The on-screen keyboard](#the-on-screen-keyboard)).

## What is in the image

A single file: a Linux kernel with a built-in root filesystem of two objects, `/dev/console`
and `/init`. `/init` is the tool itself (`seedcheck`, a static Go binary, the only process on
the machine). There is no shell, no busybox, no libc, no kernel modules.

| What is missing | How it is enforced |
|---|---|
| Network (Ethernet, Wi-Fi, Bluetooth) | `CONFIG_NET` is off: the kernel does not even have a `socket()` system call |
| Disks, USB sticks, filesystems | `CONFIG_BLOCK` is off: there is no block layer, nothing can be written anywhere |
| Loading foreign code | no modules; an initrd and a command line from the boot loader are ignored (`INITRAMFS_FORCE`, `CMDLINE_OVERRIDE`) |
| Writes to firmware NVRAM | no `efivarfs`, EFI runtime services are disabled (`efi=noruntime`) |
| Sound, serial port, swap, hibernation, core dumps | disabled in the config |

What is left: a console (VGA text or the firmware framebuffer) and a keyboard (PS/2 and USB HID).
The full list is in [kernel/config.fragment](kernel/config.fragment); the build fails if any line
of it did not take effect. The complete resulting kernel config is pinned in
[kernel/config.expected](kernel/config.expected) and the build fails if it differs, so an option
that a newer kernel turns on by default cannot slip in unnoticed. On every start the tool checks
its environment and shows the result on the first screen.

## How to use it

1. Copy `out/seedcheck.iso` to a Ventoy USB stick (boot it in normal mode).
   UEFI alternative without GRUB: `out/seedcheck.efi`, which Ventoy starts directly.
2. Boot from the stick. The first screen must show:

   ```
   Self-test       OK (11 known-answer checks)
   Initramfs       clean: only /init and /dev/console
   Kernel          Linux 6.18.65
   Network         none: kernel has no socket() system call
   Storage         none: kernel has no block layer, nothing can be written to disk
   Randomness      kernel CSPRNG ready
   ```

   If you see a red `WARNING` instead, do not enter your phrase.
3. **Start with the test phrase** to make sure the keyboard and the screen behave, and to get
   used to the on-screen keyboard:

   `abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about`

   | Passphrase | TRON `m/44'/195'/0'/0/0` | Solana `m/44'/501'/0'/0'` |
   |---|---|---|
   | empty | `TUEZSdKsoDHQMeZwihtdoBiN46zxhGWYdH` | `HAgk14JpMQLgt6rVgv7cBQFJWFto5Dqxi472uT3DKpqk` |
   | `TREZOR` | `TAyDUYP5rcf56xFwrg8cU1qQwvnWpkeapM` | `7zSmbu6gKkb6HB7UDPtHYjwCWuBHU1D4TpNZFm4sndQe` |

4. `New phrase` under the addresses starts over: now enter the real one.
5. The screen shows the TRON addresses in groups of four characters, the first 5 indices of
   every scheme; `Solana` shows the same for Solana, `TRON` goes back. Compare them with your
   address by eye, every group, not just the first and the last one.
6. `Power off` clears the screen and powers the machine off. Wait until it is fully off.

### Entering the phrase

Everything is done with the four arrow keys and Enter. No other key has any effect, and the
keyboard layout does not matter.

1. Select the number of words (12, 15, 18, 21 or 24).
2. The words are asked for **in a random order**: `Word #7`, then `Word #3`, and so on. Find
   that word in your backup.
3. For every word select its **first four letters** on the on-screen keyboard (a word of the
   BIP39 list is determined by them). For a three-letter word select the three letters and
   then `END`. `DEL` removes the last letter. A letter that no word continues with is refused
   on the spot.

   ```
   Word #7
   Letters:  a c _ _

       +-----------------------------------+
       |  r    s    t    u    v    w    x  |
       |  y    z   END  DEL   a    b    c  |
       |  d    e    f   [g]   h    i    j  |
       |  k    l    m    n    o    p    q  |
       +-----------------------------------+
   ```

   The letters stay in alphabetical order, but the row starts at a different letter after
   every selection: look for the letter each time.
4. The word is then shown in full: confirm it, enter it again, or start the phrase over. Once
   confirmed it disappears. **The phrase is never on the screen as a whole**, at most one
   word at a time, and there is no counter of the words entered so far.
5. After the last word the checksum is verified. If it does not match, a word is wrong or
   was entered under the wrong number; nothing is shown again and the phrase has to be
   entered from the start (in a new order).
6. The passphrase, if the wallet has one, is entered on a larger keyboard of the same kind:
   the 95 printable ASCII characters, `SP` for a space, `DEL`, `OK` when finished, `RST` to
   start over. Only the character selected last is shown, never the length. Afterwards the
   screen only says whether there is a passphrase (`Passphrase: yes` or `none`). A passphrase has
   no checksum: a wrong character gives different but plausible addresses.

A 12-word phrase takes 48 selections, a 24-word one 96: a few minutes.

### Which addresses are shown

| Chain | Path | Used by |
|---|---|---|
| TRON | `m/44'/195'/0'/0/i` | TronLink, Trust Wallet, Ledger: the usual one |
| TRON | `m/44'/195'/i'/0/0` | wallets with one account per index |
| Solana | `m/44'/501'/i'/0'` | Phantom, Solflare, Backpack: the usual one |
| Solana | `m/44'/501'/i'` | Ledger Live, Trust Wallet |
| Solana | `m/44'/501'` | bip44 root (legacy import) |
| Solana | `seed[0:32]` | `solana-keygen` without a derivation path |

If your address is in none of the rows, either the phrase or the passphrase is not the right one
(a passphrase has no checksum: any typo yields different but plausible addresses), or the wallet
uses another path or an index above 4. On Solana compare the address of the wallet itself, not
of a token account.

## Building

You need Docker and make. Everything is built inside one image with pinned versions
([versions.env](versions.env)).

```sh
make image        # toolchain image (Debian by digest + snapshot.debian.org, Go by sha256)
make fetch        # kernel sources: kernel.org PGP signature + pinned sha256
make build        # no network (--network none): tests, tool, kernel, ISO
make qemu-test    # boot the finished ISO in QEMU and check the text on the screen
```

The results are in `out/`: `seedcheck.iso`, `seedcheck.efi`, `kernel.config`, `SHA256SUMS`.

The build is bit-for-bit reproducible: `make build` gives the same hashes in `out/SHA256SUMS`
whether it starts from scratch or runs on top of an earlier build (checked by comparing a
from-scratch build of a clean copy with a rebuild over an existing `build/`). The kernel inside the
ISO (`/boot/seedcheck`) is identical to `seedcheck.efi`.

## How it was verified

- **Cryptography** (`make test`, also run at the start of `make build`): the official test
  vectors of BIP39 (Trezor), BIP32 and SLIP-0010, Keccak (plus the sponge checked against
  `crypto/sha3` for every input length); a differential test on 202 phrases (12 to 24 words,
  random ASCII passphrases) against an independent implementation, python `bip_utils`
  ([scripts/gen-crosscheck.py](scripts/gen-crosscheck.py)).
- **The user interface** (`make test`): a test "user" that sees nothing but the rendered screen
  enters every one of the 2048 words, and whole phrases of every length with passphrases full
  of punctuation, and gets the reference addresses. Checked along the way: for every symbol
  the mapping from rotation to cell is one-to-one (so its position is uniformly random);
  the random numbers have no modulo bias; never more than one word of the phrase, and never
  two characters of the passphrase, are on a screen; every screen fits 80x25; letters,
  digits and the escape sequences of other keys (function keys, Delete, paste) do nothing.
- **The whole image** ([scripts/qemu-test.py](scripts/qemu-test.py)): the finished ISO is booted
  in QEMU without a network card and used the way a person would use it: the test reads the
  on-screen keyboard off the screen (from video memory under BIOS, by recognising framebuffer
  glyphs under UEFI), presses the arrows that lead to the wanted cell on the emulated
  keyboard, and compares the addresses with the reference. It also checks the error paths
  (refused letters, a wrong checksum), that typing has no effect, that the word order and the
  keyboard rotation really change, and that nothing secret stays on the screen.
  Scenarios: BIOS + PS/2; UEFI + USB keyboard only;
  the kernel with a hostile initrd and command line (both ignored); booting through a real
  Ventoy 1.1.18 in BIOS mode, in UEFI mode and as a bare `.efi` (`make fetch-ventoy`, then
  `make qemu-test`).
- **Self-test on start**: 11 known-answer checks before you enter anything.

The image has not been run on real hardware, only in QEMU. That is why the test phrase step is
not optional.

## The on-screen keyboard

**What it is for.** A hardware keylogger (in the keyboard, in its cable, in the laptop's
keyboard controller) records key presses. With ordinary typing that is the whole phrase. Here
it records arrows and Enter, which mean nothing without the screen.

**Why the arrows reveal nothing.** The cells of the keyboard form a ring in a fixed order, and
before every single selection the ring is rotated by a uniformly random number of cells. The
symbol you are after is therefore equally likely to be in any cell, whatever the symbol is,
and so the path of the cursor is independent of it: no matter which way you move, straight or
around the edge. (Keeping the keyboard fixed and randomising only the cursor would not be
enough: "two rows down" would then say "bottom row".) Every word takes exactly four
selections, so their number says nothing either.

**Shuffled word order** is a second layer: even somebody who somehow learned all the words
would not know their positions (12! or 24! arrangements) without having seen the screen.

**The random numbers** come from the kernel generator (`getrandom`), which the kernel seeds
from the CPU (`RDRAND`/`RDSEED` where available) and from timing jitter. They are turned into
cell numbers by rejection sampling, without modulo bias. `getrandom` does not return before
the generator is seeded, and the first screen reports it as ready. A read error is not
expected on this kernel; if one ever happened, the Go runtime would abort the tool on the spot
rather than let it go on with bad random numbers: the machine stops with a kernel panic and
has to be switched off with the power button.

**What a key logger still learns:** how many words the phrase has, whether there is a
passphrase and how long it is, and that a correction was made. Not which letters.

**What it does not help against:** anything that sees the screen or the memory of the machine.
See below.

## Limitations and threat model

**What the image does not cover:**

- Ventoy, GRUB and the UEFI/BIOS firmware run before the kernel and have to be trusted. To take
  Ventoy out of the chain, write the ISO to a separate stick
  (`dd if=out/seedcheck.iso of=/dev/sdX`); the image is a hybrid one. To take GRUB out as well,
  boot `seedcheck.efi` (UEFI only).
- Cameras, windows, bystanders: every word is on the screen at the moment you confirm it, and
  the cursor shows which letter you select. Somebody who records the screen for the whole
  session has the phrase.
- Compromised PC firmware (UEFI, Intel ME and the like) can read the screen and the memory.
  The on-screen keyboard only takes the keyboard, its cable and its controller out of the
  picture.
- Data remaining in RAM: power the machine off completely afterwards, do not reboot.
  Ctrl+Alt+Del is disabled on purpose.
- The secp256k1 implementation uses `math/big` and is not constant-time. That does not matter
  for a one-off offline run, but the code is not meant to be used anywhere else.

**Hardware compatibility:**

- Secure Boot: the kernel is not signed. If it does not boot, disable Secure Boot in the
  firmware settings.
- Keyboard: built-in PS/2 (most laptops) and any USB HID keyboard, also behind a hub.
  Not supported: Bluetooth keyboards (by design), built-in keyboards of MacBooks from 2016 on
  and of Surface devices, keyboards behind a Thunderbolt dock. Plug in a plain USB keyboard.
  A USB keyboard is detected one or two seconds after start.
- Screen: there are no GPU drivers, the mode set by the firmware is used. On HiDPI screens the
  large 16x32 font is picked automatically.

## Layout

```
seedcheck/            the tool (Go, standard library only) and its tests; testdata/ holds reference vectors
kernel/               config fragment, expected full config, initramfs contents, Kconfig patch (one line)
boot/grub.cfg         boot loader config inside the ISO
scripts/              fetch-kernel.sh, build.sh, qemu-test.py, gen-crosscheck.py, fetch-ventoy.sh
versions.env          every pinned version and hash
```

Third-party data in `seedcheck/`, copied unmodified: the BIP39 wordlist and the BIP32 text
(bitcoin/bips), the BIP39 vectors (trezor/python-mnemonic; the file also carries vectors in
other languages, only the English ones are used), the SLIP-0010 text (satoshilabs/slips). The mnemonics in `testdata/crosscheck.json` were
generated at random for testing only; never use them.

The only kernel patch is in [kernel/patches/](kernel/patches/): it makes the `INITRAMFS_FORCE`
option selectable on x86 (the code already supports it, but Kconfig ties it to options of
other architectures).
