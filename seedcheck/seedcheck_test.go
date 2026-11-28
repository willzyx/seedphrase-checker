package main

import (
	"bytes"
	"crypto/sha3"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if err := initWordlist(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Decoding helpers. The shipped binary only ever encodes addresses; decoding
// is needed here to read reference xprv/xpub strings and to sanity-check output.

func base58Decode(s string) ([]byte, error) {
	x, radix := new(big.Int), big.NewInt(58)
	for _, c := range s {
		d := strings.IndexRune(b58Alphabet, c)
		if d < 0 {
			return nil, errors.New("invalid base58 character")
		}
		x.Mul(x, radix)
		x.Add(x, big.NewInt(int64(d)))
	}
	zeros := 0
	for zeros < len(s) && s[zeros] == '1' {
		zeros++
	}
	return append(make([]byte, zeros), x.Bytes()...), nil
}

func base58CheckDecode(s string) ([]byte, error) {
	b, err := base58Decode(s)
	if err != nil {
		return nil, err
	}
	if len(b) < 4 {
		return nil, errors.New("base58check: too short")
	}
	payload, sum := b[:len(b)-4], b[len(b)-4:]
	if !bytes.Equal(sha256d(payload)[:4], sum) {
		return nil, errors.New("base58check: bad checksum")
	}
	return payload, nil
}

// addressKind reports whether s is a syntactically valid TRON or Solana address.
func addressKind(s string) string {
	if p, err := base58CheckDecode(s); err == nil && len(p) == 21 && p[0] == 0x41 {
		return "TRON"
	}
	if p, err := base58Decode(s); err == nil && len(p) == 32 {
		return "Solana"
	}
	return ""
}

func TestSelfTest(t *testing.T) {
	n, err := selfTest()
	if err != nil {
		t.Fatalf("after %d checks: %v", n, err)
	}
	if n != 5+len(ktAddresses) {
		t.Fatalf("ran %d checks", n)
	}
}

// Official BIP39 vectors (trezor/python-mnemonic vectors.json, passphrase "TREZOR").
func TestBIP39Vectors(t *testing.T) {
	var v map[string][][]string
	if err := json.Unmarshal([]byte(readFile(t, "bip39_vectors.json")), &v); err != nil {
		t.Fatal(err)
	}
	if len(v["english"]) < 24 {
		t.Fatalf("only %d vectors", len(v["english"]))
	}
	for _, vec := range v["english"] {
		mnemonic, wantSeed, wantXprv := vec[1], vec[2], vec[3]
		words := splitMnemonic(mnemonic)
		if err := checkMnemonic(words); err != nil {
			t.Errorf("%q: %v", mnemonic, err)
		}
		seed, err := bip39Seed(words, "TREZOR")
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(seed) != wantSeed {
			t.Errorf("%q: seed mismatch", mnemonic)
		}
		master, err := bip32Master(seed)
		if err != nil {
			t.Fatal(err)
		}
		checkXprv(t, mnemonic, master, wantXprv)
	}
}

func TestBIP39Rejects(t *testing.T) {
	good := splitMnemonic(ktMnemonic)
	if err := checkMnemonic(good); err != nil {
		t.Fatal(err)
	}
	// every single-word substitution must be caught unless it happens to
	// keep the 4-bit checksum; count that the vast majority are rejected
	rejected, total := 0, 0
	for pos := 0; pos < len(good); pos++ {
		for _, w := range []string{"zoo", "legal", "wrong", "ability", "satoshi"} {
			if w == good[pos] {
				continue
			}
			m := append([]string{}, good...)
			m[pos] = w
			total++
			if checkMnemonic(m) != nil {
				rejected++
			}
		}
	}
	if rejected < total*8/10 {
		t.Errorf("only %d of %d corrupted mnemonics rejected", rejected, total)
	}
	for _, bad := range []string{
		"",
		"abandon",
		strings.Repeat("abandon ", 12),           // bad checksum
		strings.Repeat("abandon ", 10) + "about", // 11 words
		strings.Repeat("abandon ", 11) + "about about", // 13 words
		strings.Repeat("abandon ", 11) + "abot",        // unknown word
	} {
		if checkMnemonic(splitMnemonic(bad)) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if got := unknownWords(splitMnemonic("abandon abot zoo zzz")); len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Errorf("unknownWords = %v", got)
	}
	// input normalisation: case and whitespace
	if err := checkMnemonic(splitMnemonic("  ABANDON abandon\tabandon abandon abandon abandon abandon abandon abandon abandon abandon  About \n")); err != nil {
		t.Error(err)
	}
}

func TestSuggest(t *testing.T) {
	for typo, want := range map[string]string{"abot": "about", "abaut": "about", "aboutt": "about", "baout": "about", "zo": "zoo"} {
		if got := suggestWords(typo); !strings.Contains(" "+strings.Join(got, " ")+" ", " "+want+" ") {
			t.Errorf("suggestWords(%q) = %v, want it to contain %q", typo, got, want)
		}
	}
}

func TestKeccak(t *testing.T) {
	for in, want := range map[string]string{
		"":    "c5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470",
		"abc": "4e03657aea45a94fc7d47ba826c8d667c0d1e6e33a64a036ec44f58fa12d6c45",
	} {
		if got := hex.EncodeToString(keccak256([]byte(in))); got != want {
			t.Errorf("keccak256(%q) = %s", in, got)
		}
	}
	// Same sponge with SHA-3 padding must agree with the standard library
	// for every length around the block boundaries.
	data := make([]byte, 600)
	for i := range data {
		data[i] = byte(i*7 + 3)
	}
	for n := 0; n <= len(data); n++ {
		w256 := sha3.Sum256(data[:n])
		if !bytes.Equal(keccakSponge(data[:n], 136, 0x06, 32), w256[:]) {
			t.Fatalf("sha3-256 mismatch at length %d", n)
		}
		w512 := sha3.Sum512(data[:n])
		if !bytes.Equal(keccakSponge(data[:n], 72, 0x06, 64), w512[:]) {
			t.Fatalf("sha3-512 mismatch at length %d", n)
		}
	}
}

func onCurve(p ecPoint) bool {
	lhs := new(big.Int).Mul(p.y, p.y)
	rhs := new(big.Int).Mul(p.x, p.x)
	rhs.Mul(rhs, p.x)
	rhs.Add(rhs, big.NewInt(7))
	return lhs.Mod(lhs, secpP).Cmp(rhs.Mod(rhs, secpP)) == 0
}

func TestSecp256k1(t *testing.T) {
	g := ecBaseMult(big.NewInt(1))
	if g.x.Cmp(secpGx) != 0 || g.y.Cmp(secpGy) != 0 {
		t.Fatal("1*G != G")
	}
	g2 := ecBaseMult(big.NewInt(2))
	if g2.x.Cmp(mustHex("C6047F9441ED7D6D3045406E95C07CD85C778E4B8CEF3CA7ABAC09B95C709EE5")) != 0 ||
		g2.y.Cmp(mustHex("1AE168FEA63DC339A3C58419466CEAEEF7F632653266D0E1236431A950CFE52A")) != 0 {
		t.Error("2*G mismatch")
	}
	if ecBaseMult(secpN).x != nil {
		t.Error("n*G is not the point at infinity")
	}
	neg := ecBaseMult(new(big.Int).Sub(secpN, big.NewInt(1)))
	if neg.x.Cmp(secpGx) != 0 || neg.y.Cmp(new(big.Int).Sub(secpP, secpGy)) != 0 {
		t.Error("(n-1)*G != -G")
	}
	// (a+b)G == aG + bG, and results stay on the curve
	k := big.NewInt(0x1234567)
	for i := 0; i < 40; i++ {
		k.Mul(k, k).Add(k, big.NewInt(int64(i))).Mod(k, secpN)
		a := new(big.Int).Rsh(k, 3)
		b := new(big.Int).Sub(k, a)
		p := ecBaseMult(k)
		sum := ecAdd(ecBaseMult(a), ecBaseMult(b))
		if !onCurve(p) || p.x.Cmp(sum.x) != 0 || p.y.Cmp(sum.y) != 0 {
			t.Fatalf("group law failed for k=%x", k)
		}
	}
}

func TestBase58(t *testing.T) {
	if got := base58Encode([]byte("Hello World!")); got != "2NEpo7TZRRrLZSi2U" {
		t.Errorf("base58Encode = %s", got)
	}
	for _, in := range [][]byte{{}, {0}, {0, 0, 1}, {0xff}, {0, 0xff, 0, 0xff}, bytes.Repeat([]byte{0xab}, 32)} {
		dec, err := base58Decode(base58Encode(in))
		if err != nil || !bytes.Equal(dec, in) {
			t.Errorf("base58 round trip failed for %x: %x %v", in, dec, err)
		}
		dec, err = base58CheckDecode(base58CheckEncode(in))
		if err != nil || !bytes.Equal(dec, in) {
			t.Errorf("base58check round trip failed for %x", in)
		}
	}
	if _, err := base58Decode("0OIl"); err == nil {
		t.Error("invalid characters accepted")
	}
	if _, err := base58CheckDecode("TAyDUYP5rcf56xFwrg8cU1qQwvnWpkeapN"); err == nil {
		t.Error("bad checksum accepted")
	}
}

// parsePath turns "m/44'/0/1" (or the BIP's "m/0<sub>H</sub>/1") into indices.
func parsePath(t *testing.T, path string) []uint32 {
	t.Helper()
	path = strings.ReplaceAll(strings.TrimSpace(path), "<sub>H</sub>", "'")
	parts := strings.Split(path, "/")
	if parts[0] != "m" {
		t.Fatalf("bad path %q", path)
	}
	var out []uint32
	for _, p := range parts[1:] {
		h := strings.HasSuffix(p, "'")
		n, err := strconv.ParseUint(strings.TrimSuffix(p, "'"), 10, 32)
		if err != nil {
			t.Fatalf("bad path %q: %v", path, err)
		}
		if h {
			n |= hardened
		}
		out = append(out, uint32(n))
	}
	return out
}

// checkXprv compares key and chain code with a serialized xprv string.
func checkXprv(t *testing.T, what string, k xprv, want string) {
	t.Helper()
	raw, err := base58CheckDecode(want)
	if err != nil || len(raw) != 78 {
		t.Fatalf("%s: cannot decode expected xprv: %v", what, err)
	}
	if !bytes.Equal(raw[13:45], k.chain) || raw[45] != 0 || !bytes.Equal(raw[46:], k.key) {
		t.Errorf("%s: xprv mismatch", what)
	}
}

// Official BIP32 test vectors, parsed from the BIP text itself.
func TestBIP32Vectors(t *testing.T) {
	var master xprv
	vectors, chains := 0, 0
	var cur xprv
	var curPath string
	for _, line := range strings.Split(readFile(t, "bip-0032.mediawiki"), "\n") {
		switch {
		case strings.HasPrefix(line, "Seed (hex): "):
			var err error
			if master, err = bip32Master(unhex(t, strings.TrimSpace(strings.TrimPrefix(line, "Seed (hex): ")))); err != nil {
				t.Fatal(err)
			}
			vectors++
		case strings.HasPrefix(line, "* Chain m"):
			curPath = strings.TrimPrefix(line, "* Chain ")
			var err error
			if cur, err = master.derive(parsePath(t, curPath)...); err != nil {
				t.Fatal(err)
			}
			chains++
		case strings.HasPrefix(line, "** ext prv: "):
			checkXprv(t, curPath, cur, strings.TrimSpace(strings.TrimPrefix(line, "** ext prv: ")))
		case strings.HasPrefix(line, "** ext pub: "):
			raw, err := base58CheckDecode(strings.TrimSpace(strings.TrimPrefix(line, "** ext pub: ")))
			if err != nil || len(raw) != 78 {
				t.Fatalf("%s: cannot decode xpub", curPath)
			}
			if !bytes.Equal(raw[13:45], cur.chain) || !bytes.Equal(raw[45:], cur.pub().compressed()) {
				t.Errorf("%s: xpub mismatch", curPath)
			}
		}
	}
	if vectors < 4 || chains < 16 {
		t.Fatalf("parsed only %d vectors / %d chains", vectors, chains)
	}
}

// Official SLIP-0010 ed25519 test vectors, parsed from the SLIP text.
func TestSLIP10Vectors(t *testing.T) {
	var master, cur edNode
	var curPath string
	in := false
	vectors, chains := 0, 0
	for _, line := range strings.Split(readFile(t, "slip-0010.md"), "\n") {
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "###"):
			in = strings.HasSuffix(trim, "for ed25519")
		case !in:
		case strings.HasPrefix(line, "Seed (hex): "):
			master = slip10Master(unhex(t, strings.TrimSpace(strings.TrimPrefix(line, "Seed (hex): "))))
			vectors++
		case strings.HasPrefix(line, "* Chain m"):
			curPath = strings.TrimPrefix(line, "* Chain ")
			var idx []uint32
			for _, i := range parsePath(t, curPath) {
				if i < hardened {
					t.Fatalf("non-hardened ed25519 path %s", curPath)
				}
				idx = append(idx, i&^hardened)
			}
			cur = master.derive(idx...)
			chains++
		case strings.HasPrefix(trim, "* chain code: "):
			if hex.EncodeToString(cur.chain) != strings.TrimPrefix(trim, "* chain code: ") {
				t.Errorf("%s: chain code mismatch", curPath)
			}
		case strings.HasPrefix(trim, "* private: "):
			if hex.EncodeToString(cur.key) != strings.TrimPrefix(trim, "* private: ") {
				t.Errorf("%s: private key mismatch", curPath)
			}
		case strings.HasPrefix(trim, "* public: "):
			if "00"+hex.EncodeToString(ed25519Pub(cur.key)) != strings.TrimPrefix(trim, "* public: ") {
				t.Errorf("%s: public key mismatch", curPath)
			}
		}
	}
	if vectors != 2 || chains < 10 {
		t.Fatalf("parsed only %d vectors / %d chains", vectors, chains)
	}
}

// Differential test against python bip_utils (scripts/gen-crosscheck.py):
// random mnemonics of every length with random ASCII passphrases.
func TestCrosscheck(t *testing.T) {
	var vectors []struct {
		Mnemonic   string
		Passphrase string
		Seed       string
		Addresses  map[string]string
	}
	if err := json.Unmarshal([]byte(readFile(t, "crosscheck.json")), &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) < 200 {
		t.Fatalf("only %d vectors", len(vectors))
	}
	compared := 0
	for _, v := range vectors {
		words := splitMnemonic(v.Mnemonic)
		if err := checkMnemonic(words); err != nil {
			t.Fatalf("%q: %v", v.Mnemonic, err)
		}
		seed, err := bip39Seed(words, v.Passphrase)
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(seed) != v.Seed {
			t.Fatalf("%q / %q: seed mismatch", v.Mnemonic, v.Passphrase)
		}
		entries, err := deriveAll(seed, 3)
		if err != nil {
			t.Fatal(err)
		}
		// one entry per distinct path: m/44'/195'/0'/0/0 belongs to both TRON schemes
		if len(entries) != len(v.Addresses) {
			t.Fatalf("derived %d addresses, reference has %d", len(entries), len(v.Addresses))
		}
		for _, e := range entries {
			if want := v.Addresses[e.path]; e.addr != want {
				t.Errorf("%q / %q %s: got %s, want %s", v.Mnemonic, v.Passphrase, e.path, e.addr, want)
			}
			if kind := addressKind(e.addr); kind != schemes[e.scheme].chain {
				t.Errorf("addressKind(%s) = %q", e.addr, kind)
			}
			compared++
		}
	}
	t.Logf("%d vectors, %d addresses compared", len(vectors), compared)
}

func TestDeriveAllShape(t *testing.T) {
	seed := unhex(t, ktSeed)
	entries, err := deriveAll(seed, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4*50+1 {
		t.Fatalf("got %d entries", len(entries))
	}
	seen := map[string]bool{}
	for i, e := range entries {
		if seen[e.addr] {
			t.Errorf("duplicate address %s", e.addr)
		}
		seen[e.addr] = true
		if i > 0 && e.scheme < entries[i-1].scheme {
			t.Error("entries not ordered by scheme")
		}
		if schemes[e.scheme].single != (e.path == schemes[e.scheme].pattern) {
			t.Errorf("scheme %d single flag inconsistent with path %s", e.scheme, e.path)
		}
	}
}

func TestHelpers(t *testing.T) {
	if got := group4("TAyDUYP5rcf56xFwrg8cU1qQwvnWpkeapM"); got != "TAyD UYP5 rcf5 6xFw rg8c U1qQ wvnW pkea pM" {
		t.Errorf("group4 = %q", got)
	}
	if group4("") != "" || group4("abcd") != "abcd" || group4("abcde") != "abcd e" {
		t.Error("group4 edge cases")
	}
	if printable("ok \x1b[D\xd0\xb6~") != "ok ?[D??~" {
		t.Errorf("printable = %q", printable("ok \x1b[D\xd0\xb6~"))
	}
	for addr, want := range map[string]string{
		"TAyDUYP5rcf56xFwrg8cU1qQwvnWpkeapM":           "TRON",
		"TAyDUYP5rcf56xFwrg8cU1qQwvnWpkeapN":           "",
		"7zSmbu6gKkb6HB7UDPtHYjwCWuBHU1D4TpNZFm4sndQe": "Solana",
		"7zSmbu6gKkb6HB7UDPtHYjwCWuBHU1D4TpNZFm4snd0e": "",
		"7zSmbu6gKkb6HB7UDPtHYjwCWuBHU1D4TpNZ":         "",
		"hello":                                        "",
	} {
		if got := addressKind(addr); got != want {
			t.Errorf("addressKind(%s) = %q, want %q", addr, got, want)
		}
	}
}
