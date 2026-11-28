package main

import (
	"crypto/ed25519"
	"encoding/binary"
)

// edNode is a SLIP-0010 ed25519 node. Only hardened derivation exists for ed25519.
type edNode struct {
	key   []byte // 32-byte ed25519 seed (private key)
	chain []byte // 32 bytes
}

func slip10Master(seed []byte) edNode {
	i := hmacSHA512([]byte("ed25519 seed"), seed)
	return edNode{key: i[:32], chain: i[32:]}
}

// child derives hardened child i (pass the plain index; the hardened bit is added here).
func (n edNode) child(i uint32) edNode {
	data := make([]byte, 0, 37)
	data = append(data, 0)
	data = append(data, n.key...)
	data = binary.BigEndian.AppendUint32(data, i|hardened)
	out := hmacSHA512(n.chain, data)
	return edNode{key: out[:32], chain: out[32:]}
}

func (n edNode) derive(path ...uint32) edNode {
	for _, i := range path {
		n = n.child(i)
	}
	return n
}

// ed25519Pub returns the 32-byte public key for a 32-byte private seed.
func ed25519Pub(seed32 []byte) []byte {
	return ed25519.NewKeyFromSeed(seed32).Public().(ed25519.PublicKey)
}
