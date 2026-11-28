#!/usr/bin/env python3
"""Development-time only: generate reference vectors with an independent
implementation (bip_utils) for the Go differential test.

Run in a throwaway container, never on the offline image:
    docker run --rm -v "$PWD":/w -w /w python:3.12 sh -c \
        'pip -q install bip_utils==2.9.3 && python scripts/gen-crosscheck.py > seedcheck/testdata/crosscheck.json'
"""
import json
import random
import string

from bip_utils import (
    Bip32Slip10Ed25519, Bip32Slip10Secp256k1, Bip39MnemonicGenerator,
    Bip39SeedGenerator, Bip39WordsNum, SolAddrEncoder, TrxAddrEncoder,
)

N_INDEX = 3
rng = random.Random(20261128)  # deterministic passphrases; mnemonics use os entropy
PASS_CHARS = string.ascii_letters + string.digits + string.punctuation + " "


def tron(seed, path):
    k = Bip32Slip10Secp256k1.FromSeedAndPath(seed, path)
    return TrxAddrEncoder.EncodeKey(k.PublicKey().KeyObject())


def sol(seed, path):
    k = Bip32Slip10Ed25519.FromSeedAndPath(seed, path)
    return SolAddrEncoder.EncodeKey(k.PublicKey().KeyObject())


def sol_raw(seed):
    from bip_utils import Ed25519PrivateKey
    return SolAddrEncoder.EncodeKey(Ed25519PrivateKey.FromBytes(seed[:32]).PublicKey())


def vector(mnemonic, passphrase):
    seed = Bip39SeedGenerator(mnemonic).Generate(passphrase)
    addrs = {}
    for i in range(N_INDEX):
        for p in (f"m/44'/195'/0'/0/{i}", f"m/44'/195'/{i}'/0/0"):
            addrs[p] = tron(seed, p)
        for p in (f"m/44'/501'/{i}'/0'", f"m/44'/501'/{i}'"):
            addrs[p] = sol(seed, p)
    addrs["m/44'/501'"] = sol(seed, "m/44'/501'")
    addrs["seed[0:32]"] = sol_raw(seed)
    return {"mnemonic": mnemonic, "passphrase": passphrase,
            "seed": seed.hex(), "addresses": addrs}


vectors = [
    vector("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", ""),
    vector("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "TREZOR"),
]
sizes = [Bip39WordsNum.WORDS_NUM_12, Bip39WordsNum.WORDS_NUM_15, Bip39WordsNum.WORDS_NUM_18,
         Bip39WordsNum.WORDS_NUM_21, Bip39WordsNum.WORDS_NUM_24]
for n in range(200):
    m = str(Bip39MnemonicGenerator().FromWordsNumber(sizes[n % len(sizes)]))
    p = "" if n % 4 == 0 else "".join(rng.choice(PASS_CHARS) for _ in range(rng.randint(1, 40)))
    vectors.append(vector(m, p))

print(json.dumps(vectors, indent=1))
