package main

import "fmt"

// A scheme is one way wallets turn a BIP39 seed into a series of addresses.
type scheme struct {
	chain   string // "TRON" or "Solana"
	pattern string // derivation path with "i" as the running index
	note    string // which wallets use it
	single  bool   // true if the scheme yields exactly one address
}

var schemes = []scheme{
	{"TRON", "m/44'/195'/0'/0/i", "TronLink, Trust Wallet, Ledger: the usual one", false},
	{"TRON", "m/44'/195'/i'/0/0", "one account per index; i=0 is the address above", false},
	{"Solana", "m/44'/501'/i'/0'", "Phantom, Solflare, Backpack: the usual one", false},
	{"Solana", "m/44'/501'/i'", "Ledger Live, Trust Wallet", false},
	{"Solana", "m/44'/501'", "bip44 root, legacy import option in some wallets", true},
	{"Solana", "seed[0:32]", "no derivation: solana-keygen default", true},
}

// entry is one derived address.
type entry struct {
	scheme int // index into schemes
	index  int
	path   string
	addr   string
}

// tronAddress: keccak256(X||Y)[12:] with the 0x41 mainnet prefix, base58check.
func tronAddress(k xprv) string {
	h := keccak256(k.pub().uncompressedXY())
	return base58CheckEncode(append([]byte{0x41}, h[12:]...))
}

// solanaAddress: base58 of the ed25519 public key.
func solanaAddress(seed32 []byte) string {
	return base58Encode(ed25519Pub(seed32))
}

// deriveAll computes addresses for indices 0..n-1 under every scheme.
// The result is ordered by scheme, then index.
func deriveAll(seed []byte, n int) ([]entry, error) {
	var out []entry
	add := func(s, i int, path, addr string) {
		out = append(out, entry{scheme: s, index: i, path: path, addr: addr})
	}

	// TRON: BIP32 over secp256k1, coin type 195.
	master, err := bip32Master(seed)
	if err != nil {
		return nil, err
	}
	tron, err := master.derive(44|hardened, 195|hardened)
	if err != nil {
		return nil, err
	}
	ext, err := tron.derive(0|hardened, 0) // m/44'/195'/0'/0
	if err != nil {
		return nil, err
	}
	for i := 0; i < n; i++ {
		k, err := ext.child(uint32(i))
		if err != nil {
			return nil, err
		}
		add(0, i, fmt.Sprintf("m/44'/195'/0'/0/%d", i), tronAddress(k))
	}
	for i := 1; i < n; i++ { // i=0 would repeat m/44'/195'/0'/0/0
		k, err := tron.derive(uint32(i)|hardened, 0, 0)
		if err != nil {
			return nil, err
		}
		add(1, i, fmt.Sprintf("m/44'/195'/%d'/0/0", i), tronAddress(k))
	}

	// Solana: SLIP-0010 over ed25519, coin type 501.
	sol := slip10Master(seed).derive(44, 501)
	for i := 0; i < n; i++ {
		add(2, i, fmt.Sprintf("m/44'/501'/%d'/0'", i), solanaAddress(sol.derive(uint32(i), 0).key))
	}
	for i := 0; i < n; i++ {
		add(3, i, fmt.Sprintf("m/44'/501'/%d'", i), solanaAddress(sol.child(uint32(i)).key))
	}
	add(4, 0, "m/44'/501'", solanaAddress(sol.key))
	add(5, 0, "seed[0:32]", solanaAddress(seed[:32]))
	return out, nil
}
