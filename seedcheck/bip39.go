package main

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/hex"
	"fmt"
	"strings"
)

// BIP39 English wordlist, byte-for-byte the file from bitcoin/bips.
//
//go:embed wordlist_english.txt
var wordlistRaw string

const wordlistSHA256 = "2f5eed53a4727b4bf8880d8f3f199efc90e58503646d9ff8eff3a2ed3b24dbda"

var (
	wordlist  []string
	wordIndex map[string]int
)

func initWordlist() error {
	sum := sha256.Sum256([]byte(wordlistRaw))
	if hex.EncodeToString(sum[:]) != wordlistSHA256 {
		return fmt.Errorf("wordlist sha256 mismatch")
	}
	wordlist = strings.Fields(wordlistRaw)
	if len(wordlist) != 2048 {
		return fmt.Errorf("wordlist has %d words, want 2048", len(wordlist))
	}
	wordIndex = make(map[string]int, len(wordlist))
	for i, w := range wordlist {
		wordIndex[w] = i
	}
	return nil
}

// splitMnemonic lowercases the input and splits it on whitespace.
func splitMnemonic(line string) []string {
	return strings.Fields(strings.ToLower(line))
}

// unknownWords returns the 0-based positions of words missing from the wordlist.
func unknownWords(words []string) []int {
	var bad []int
	for i, w := range words {
		if _, ok := wordIndex[w]; !ok {
			bad = append(bad, i)
		}
	}
	return bad
}

// checkMnemonic validates word count, wordlist membership and the checksum.
func checkMnemonic(words []string) error {
	n := len(words)
	switch n {
	case 12, 15, 18, 21, 24:
	default:
		return fmt.Errorf("got %d words, expected 12, 15, 18, 21 or 24", n)
	}
	if bad := unknownWords(words); len(bad) > 0 {
		return fmt.Errorf("%d word(s) are not in the BIP39 wordlist", len(bad))
	}
	// Each word is 11 bits: ENT bits of entropy followed by ENT/32 checksum bits.
	bits := make([]byte, (n*11+7)/8)
	for i, w := range words {
		idx := wordIndex[w]
		for b := 0; b < 11; b++ {
			if idx&(1<<(10-b)) != 0 {
				pos := i*11 + b
				bits[pos/8] |= 1 << (7 - pos%8)
			}
		}
	}
	entBytes := n * 11 * 32 / 33 / 8
	csBits := n * 11 / 33
	sum := sha256.Sum256(bits[:entBytes])
	mask := byte(0xff) << (8 - csBits)
	if bits[entBytes]&mask != sum[0]&mask {
		return fmt.Errorf("checksum mismatch (a word is wrong or words are out of order)")
	}
	return nil
}

// bip39Seed derives the 64-byte seed. Inputs are ASCII, so NFKD is the identity.
func bip39Seed(words []string, passphrase string) ([]byte, error) {
	return pbkdf2.Key(sha512.New, strings.Join(words, " "), []byte("mnemonic"+passphrase), 2048, 64)
}

// suggestWords returns wordlist entries one typo away from w
// (substitution, insertion, deletion or adjacent swap).
func suggestWords(w string) []string {
	var out []string
	for _, c := range wordlist {
		if within1(w, c) {
			out = append(out, c)
		}
	}
	if len(out) == 0 && len(w) >= 4 {
		for _, c := range wordlist {
			if strings.HasPrefix(c, w[:4]) {
				out = append(out, c)
			}
		}
	}
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func within1(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) != len(b) {
		return a[i:] == b[i+1:]
	}
	if i == len(a) || a[i+1:] == b[i+1:] {
		return true
	}
	return i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && a[i+2:] == b[i+2:]
}
