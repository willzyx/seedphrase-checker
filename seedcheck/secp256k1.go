package main

import "math/big"

// Minimal secp256k1 (y^2 = x^3 + 7 over F_p): only base-point multiplication,
// which is all that address derivation needs. Uses math/big and is not
// constant-time; acceptable on an offline, single-purpose machine.

func mustHex(s string) *big.Int {
	n, ok := new(big.Int).SetString(s, 16)
	if !ok {
		panic("bad hex constant")
	}
	return n
}

var (
	secpP  = mustHex("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEFFFFFC2F")
	secpN  = mustHex("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141")
	secpGx = mustHex("79BE667EF9DCBBAC55A06295CE870B07029BFCDB2DCE28D959F2815B16F81798")
	secpGy = mustHex("483ADA7726A3C4655DA4FBFC0E1108A8FD17B448A68554199C47D08FFB10D4B8")
)

// ecPoint is an affine point; x == nil is the point at infinity.
type ecPoint struct{ x, y *big.Int }

func ecAdd(p, q ecPoint) ecPoint {
	if p.x == nil {
		return q
	}
	if q.x == nil {
		return p
	}
	num, den := new(big.Int), new(big.Int)
	if p.x.Cmp(q.x) == 0 {
		if p.y.Cmp(q.y) != 0 || p.y.Sign() == 0 {
			return ecPoint{} // p + (-p)
		}
		num.Mul(p.x, p.x) // tangent slope: 3x^2 / 2y
		num.Mul(num, big.NewInt(3))
		den.Lsh(p.y, 1)
	} else {
		num.Sub(q.y, p.y) // chord slope: (y2-y1) / (x2-x1)
		den.Sub(q.x, p.x)
	}
	den.Mod(den, secpP)
	lam := num.Mul(num, den.ModInverse(den, secpP))
	lam.Mod(lam, secpP)

	x := new(big.Int).Mul(lam, lam)
	x.Sub(x, p.x)
	x.Sub(x, q.x)
	x.Mod(x, secpP)
	y := new(big.Int).Sub(p.x, x)
	y.Mul(y, lam)
	y.Sub(y, p.y)
	y.Mod(y, secpP)
	return ecPoint{x, y}
}

// ecBaseMult returns k*G (double-and-add, most significant bit first).
func ecBaseMult(k *big.Int) ecPoint {
	g := ecPoint{secpGx, secpGy}
	var r ecPoint
	for i := k.BitLen() - 1; i >= 0; i-- {
		r = ecAdd(r, r)
		if k.Bit(i) == 1 {
			r = ecAdd(r, g)
		}
	}
	return r
}

// compressed returns the 33-byte SEC1 encoding.
func (p ecPoint) compressed() []byte {
	out := make([]byte, 33)
	out[0] = 2 + byte(p.y.Bit(0))
	p.x.FillBytes(out[1:])
	return out
}

// uncompressedXY returns X||Y, 64 bytes (SEC1 uncompressed without the 0x04 prefix).
func (p ecPoint) uncompressedXY() []byte {
	out := make([]byte, 64)
	p.x.FillBytes(out[:32])
	p.y.FillBytes(out[32:])
	return out
}
