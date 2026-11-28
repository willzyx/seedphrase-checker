# seedphrase-checker

A bootable image for checking a seed phrase offline: type a BIP39 phrase and its passphrase,
get the **TRON** and **Solana** addresses, compare them with the ones you expect. Everything
happens in RAM, on a machine that has nothing but a screen and a keyboard.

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
   ```

   If you see a red `WARNING` instead, do not type your phrase.
3. **Start with the test phrase** to make sure the keyboard and the screen behave:

   `abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about`

   | Passphrase | TRON `m/44'/195'/0'/0/0` | Solana `m/44'/501'/0'/0'` |
   |---|---|---|
   | empty | `TUEZSdKsoDHQMeZwihtdoBiN46zxhGWYdH` | `HAgk14JpMQLgt6rVgv7cBQFJWFto5Dqxi472uT3DKpqk` |
   | `TREZOR` | `TAyDUYP5rcf56xFwrg8cU1qQwvnWpkeapM` | `7zSmbu6gKkb6HB7UDPtHYjwCWuBHU1D4TpNZFm4sndQe` |

4. Menu item `3` starts over with a new phrase: now type the real one. Input is visible
   (a passphrase has no checksum, so a typo could not be noticed otherwise); the screen is
   cleared once you confirm.
5. The screen shows the TRON addresses in groups of four characters, the first 5 indices of
   every scheme; `2` shows the same for Solana, `1` goes back to TRON. Compare them with your
   address by eye.
6. Menu item `0` clears the screen and powers the machine off. Wait until it is fully off.

The keyboard layout is US only and the passphrase must be printable ASCII (otherwise the tool
asks you to type it again). Arrow keys do not work, Backspace does.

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
- **The whole image** ([scripts/qemu-test.py](scripts/qemu-test.py)): the finished ISO is booted
  in QEMU without a network card, a session is typed on the emulated keyboard, and the text is
  read back from the screen (from video memory under BIOS, by recognising framebuffer glyphs
  under UEFI) and compared with the reference. Scenarios: BIOS + PS/2; UEFI + USB keyboard only;
  the kernel with a hostile initrd and command line (both ignored); booting through a real
  Ventoy 1.1.18 in BIOS mode, in UEFI mode and as a bare `.efi` (`make fetch-ventoy`, then
  `make qemu-test`).
- **Self-test on start**: 11 known-answer checks before you type anything.

The image has not been run on real hardware, only in QEMU. That is why the test phrase step is
not optional.

## Limitations and threat model

**What the image does not cover:**

- Ventoy, GRUB and the UEFI/BIOS firmware run before the kernel and have to be trusted. To take
  Ventoy out of the chain, write the ISO to a separate stick
  (`dd if=out/seedcheck.iso of=/dev/sdX`); the image is a hybrid one. To take GRUB out as well,
  boot `seedcheck.efi` (UEFI only).
- The phrase is visible on the screen while you type it: cameras, windows, bystanders.
- Hardware keyloggers, compromised keyboard or PC firmware.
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
