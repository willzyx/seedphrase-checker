package main

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"math/big"
)

const hardened = 0x80000000

func hmacSHA512(key, data []byte) []byte {
	m := hmac.New(sha512.New, key)
	m.Write(data)
	return m.Sum(nil)
}

// xprv is a BIP32 extended private key on secp256k1.
type xprv struct {
	key   []byte // 32 bytes
	chain []byte // 32 bytes
}

var errBIP32 = errors.New("bip32: invalid key at this index (astronomically unlikely)")

func bip32Master(seed []byte) (xprv, error) {
	i := hmacSHA512([]byte("Bitcoin seed"), seed)
	k := new(big.Int).SetBytes(i[:32])
	if k.Sign() == 0 || k.Cmp(secpN) >= 0 {
		return xprv{}, errBIP32
	}
	return xprv{key: i[:32], chain: i[32:]}, nil
}

func (k xprv) pub() ecPoint {
	return ecBaseMult(new(big.Int).SetBytes(k.key))
}

// child implements CKDpriv; index >= hardened selects a hardened child.
func (k xprv) child(index uint32) (xprv, error) {
	data := make([]byte, 0, 37)
	if index >= hardened {
		data = append(data, 0)
		data = append(data, k.key...)
	} else {
		data = append(data, k.pub().compressed()...)
	}
	data = binary.BigEndian.AppendUint32(data, index)
	i := hmacSHA512(k.chain, data)

	il := new(big.Int).SetBytes(i[:32])
	if il.Cmp(secpN) >= 0 {
		return xprv{}, errBIP32
	}
	il.Add(il, new(big.Int).SetBytes(k.key))
	il.Mod(il, secpN)
	if il.Sign() == 0 {
		return xprv{}, errBIP32
	}
	return xprv{key: il.FillBytes(make([]byte, 32)), chain: i[32:]}, nil
}

func (k xprv) derive(path ...uint32) (xprv, error) {
	var err error
	for _, idx := range path {
		if k, err = k.child(idx); err != nil {
			return xprv{}, err
		}
	}
	return k, nil
}
