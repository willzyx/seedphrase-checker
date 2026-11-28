package main

import (
	"encoding/hex"
	"fmt"
)

// Known-answer tests run on every start, before any secret is typed. They
// catch a miscompiled binary or faulty hardware. The expected addresses were
// produced by an independent implementation (python bip_utils).

const (
	ktMnemonic   = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	ktPassphrase = "TREZOR"
	ktSeed       = "c55257c360c07c72029aebc1b53c05ed0362ada38ead3e3e9efa3708e53495531f09a6987599d18264c1e1c92f2cf141630c7a3c4ab7c81b2f001698e7463b04"
	ktKeccak     = "c5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470" // keccak256("")
)

var ktAddresses = map[string]string{
	"m/44'/195'/0'/0/1": "TFYaFtDHPwqLuo64eh4CYJiwHT7UivRmst",
	"m/44'/195'/1'/0/0": "TBKNc8UZM3paQiJaEgfqVDx24pzDQkEokT",
	"m/44'/501'/1'/0'":  "8CW93AFYFKj2rKZRq3YjLesb4XbgtAiq8k2FgfruVZL5",
	"m/44'/501'/1'":     "H6PLX3nyfZA2VM5nd1j11djKTNyLgDhG2uuw6xBpwWBR",
	"m/44'/501'":        "BwwLFb2UdANxF9FUtE56vVEnyScBYrbijgyJBrBRjMkW",
	"seed[0:32]":        "6UChi37U4BGomEQR665JZNjTM2PiHcUmBCD3e7TD366v",
}

// selfTest returns the number of checks passed, or the first failure.
func selfTest() (int, error) {
	n := 0
	if err := initWordlist(); err != nil {
		return n, err
	}
	n++

	if hex.EncodeToString(keccak256(nil)) != ktKeccak {
		return n, fmt.Errorf("keccak256 known answer mismatch")
	}
	n++

	words := splitMnemonic(ktMnemonic)
	if err := checkMnemonic(words); err != nil {
		return n, fmt.Errorf("valid mnemonic rejected: %v", err)
	}
	n++
	bad := append([]string{}, words...)
	bad[11] = "abandon"
	if checkMnemonic(bad) == nil {
		return n, fmt.Errorf("mnemonic with a bad checksum accepted")
	}
	n++

	seed, err := bip39Seed(words, ktPassphrase)
	if err != nil {
		return n, err
	}
	if hex.EncodeToString(seed) != ktSeed {
		return n, fmt.Errorf("BIP39 seed known answer mismatch")
	}
	n++

	entries, err := deriveAll(seed, 2)
	if err != nil {
		return n, err
	}
	got := map[string]string{}
	for _, e := range entries {
		got[e.path] = e.addr
	}
	for path, want := range ktAddresses {
		if got[path] != want {
			return n, fmt.Errorf("address known answer mismatch at %s", path)
		}
		n++
	}
	return n, nil
}
