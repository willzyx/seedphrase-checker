package main

import (
	"encoding/binary"
	"math/bits"
)

// Keccak-256 as used by Ethereum and TRON. The standard library only has
// SHA3-256, which is the same sponge with a different padding byte (0x06
// instead of 0x01); the tests check this sponge against crypto/sha3.

var keccakRC = [24]uint64{
	0x0000000000000001, 0x0000000000008082, 0x800000000000808a, 0x8000000080008000,
	0x000000000000808b, 0x0000000080000001, 0x8000000080008081, 0x8000000000008009,
	0x000000000000008a, 0x0000000000000088, 0x0000000080008009, 0x000000008000000a,
	0x000000008000808b, 0x800000000000008b, 0x8000000000008089, 0x8000000000008003,
	0x8000000000008002, 0x8000000000000080, 0x000000000000800a, 0x800000008000000a,
	0x8000000080008081, 0x8000000000008080, 0x0000000080000001, 0x8000000080008008,
}

var keccakRot = [24]int{1, 3, 6, 10, 15, 21, 28, 36, 45, 55, 2, 14, 27, 41, 56, 8, 25, 43, 62, 18, 39, 61, 20, 44}
var keccakPi = [24]int{10, 7, 11, 17, 18, 3, 5, 16, 8, 21, 24, 4, 15, 23, 19, 13, 12, 2, 20, 14, 22, 9, 6, 1}

func keccakF1600(st *[25]uint64) {
	var bc [5]uint64
	for round := 0; round < 24; round++ {
		// theta
		for i := 0; i < 5; i++ {
			bc[i] = st[i] ^ st[i+5] ^ st[i+10] ^ st[i+15] ^ st[i+20]
		}
		for i := 0; i < 5; i++ {
			t := bc[(i+4)%5] ^ bits.RotateLeft64(bc[(i+1)%5], 1)
			for j := 0; j < 25; j += 5 {
				st[j+i] ^= t
			}
		}
		// rho + pi
		t := st[1]
		for i := 0; i < 24; i++ {
			j := keccakPi[i]
			t, st[j] = st[j], bits.RotateLeft64(t, keccakRot[i])
		}
		// chi
		for j := 0; j < 25; j += 5 {
			copy(bc[:], st[j:j+5])
			for i := 0; i < 5; i++ {
				st[j+i] ^= ^bc[(i+1)%5] & bc[(i+2)%5]
			}
		}
		// iota
		st[0] ^= keccakRC[round]
	}
}

// keccakSponge absorbs data at the given rate (bytes), applies the domain
// padding byte and squeezes outLen <= rate bytes.
func keccakSponge(data []byte, rate int, pad byte, outLen int) []byte {
	var st [25]uint64
	absorb := func(block []byte) {
		for i := 0; i < rate/8; i++ {
			st[i] ^= binary.LittleEndian.Uint64(block[8*i:])
		}
		keccakF1600(&st)
	}
	for len(data) >= rate {
		absorb(data[:rate])
		data = data[rate:]
	}
	last := make([]byte, rate)
	copy(last, data)
	last[len(data)] ^= pad
	last[rate-1] ^= 0x80
	absorb(last)

	var out [200]byte
	for i, w := range st {
		binary.LittleEndian.PutUint64(out[8*i:], w)
	}
	return out[:outLen]
}

func keccak256(data []byte) []byte {
	return keccakSponge(data, 136, 0x01, 32)
}
