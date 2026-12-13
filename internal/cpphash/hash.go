// SPDX-License-Identifier: Apache-2.0 WITH LLVM-exception
// Go adaptation of the 64-bit libc++ string hash from the LLVM Project.
// The CityHash arithmetic is shared by contiguous and segmented input.
// See LICENSE.txt for attribution and license terms.

// Package cpphash reproduces the std::string hash used by the 64-bit
// little-endian Apple libc++ ABI v1 build of POLDAM.
package cpphash

import (
	"encoding/binary"
	"math/bits"
)

const (
	k0        uint64 = 0xc3a5c85c97cb3127
	k1        uint64 = 0xb492b66fbe98f273
	k2        uint64 = 0x9ae16a3b2f90404f
	k3        uint64 = 0xc949d7c7509e6557
	blockSize        = 64
)

// Sum64 returns the legacy libc++ string hash. All arithmetic wraps modulo 2^64.
func Sum64(data []byte) uint64 {
	n := len(data)
	switch {
	case n <= 16:
		return short(data)
	case n <= 32:
		a, b := word(data)*k1, word(data[8:])
		c, d := word(data[n-8:])*k2, word(data[n-16:])*k0
		return combine(right(a-b, 43)+right(c, 30)+d, a+right(b^k3, 20)-c+uint64(n))
	case n <= blockSize:
		back := data[n-32:]
		head := quarter(data, (uint64(n)+word(back[16:]))*k0, 0)
		tail := quarter(back, word(data[16:]), word(data[24:]))
		t := mix((head.lo+tail.hi)*k2 + (tail.lo+head.hi)*k0)
		return mix(t*k0+head.hi) * k2
	}
	st := start(data[n-blockSize:], uint64(n), word(data))
	for len(data) > blockSize {
		st.step(data[:blockSize])
		data = data[blockSize:]
	}
	return st.sum()
}

func word(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }

func right(v uint64, n int) uint64 { return bits.RotateLeft64(v, -n) }

func mix(v uint64) uint64 { return v ^ (v >> 47) }

func combine(a, b uint64) uint64 {
	const multiplier = 0x9ddfea08eb382d69
	return mix((mix((a^b)*multiplier)^b)*multiplier) * multiplier
}

func short(data []byte) uint64 {
	n := len(data)
	switch {
	case n == 0:
		return k2
	case n < 4:
		lo := uint64(data[0]) + uint64(data[n/2])<<8
		hi := uint64(n) + uint64(data[n-1])<<2
		return mix(lo*k2^hi*k3) * k2
	case n <= 8:
		// ABI v1 intentionally truncates the shift to 32 bits before widening.
		lo := binary.LittleEndian.Uint32(data) << 3
		hi := binary.LittleEndian.Uint32(data[n-4:])
		return combine(uint64(n)+uint64(lo), uint64(hi))
	default:
		tail := word(data[n-8:])
		return combine(word(data), right(tail+uint64(n), n)) ^ tail
	}
}

type pair struct{ lo, hi uint64 }

// quarter mixes four words with a seed added at either end.
func quarter(b []byte, left, last uint64) pair {
	a := word(b) + left
	ab := a + word(b[8:])
	abc := ab + word(b[16:])
	d := word(b[24:]) + last
	return pair{abc + d, right(a+d, 52) + right(a, 37) + right(ab, 7) + right(abc, 31)}
}

func weak(b []byte, left, rightSeed uint64) pair {
	first := word(b) + left
	prefix := first + word(b[8:]) + word(b[16:])
	last := word(b[24:])
	return pair{prefix + last, first + right(first+rightSeed+last, 21) + right(prefix, 44)}
}

type state struct {
	x, y, z uint64
	v, w    pair
}

// The tail seeds the state before the forward pass, even when the first
// and last 64-byte windows overlap.
func start(tail []byte, n, first uint64) state {
	x := word(tail[24:])
	y := word(tail[48:]) + word(tail[8:])
	z := combine(word(tail[16:])+n, word(tail[40:]))
	return state{x*k1 + first, y, z, weak(tail, n, z), weak(tail[32:], y+k1, x)}
}

func (s *state) step(block []byte) {
	a := right(s.x+s.y+s.v.lo+word(block[8:]), 37)*k1 ^ s.w.hi
	b := right(s.y+s.v.hi+word(block[48:]), 42)*k1 + s.v.lo + word(block[40:])
	c := right(s.z+s.w.lo, 33) * k1
	s.v = weak(block, s.v.hi*k1, a+s.w.lo)
	s.w = weak(block[32:], c+s.w.hi, b+word(block[16:]))
	s.x, s.y, s.z = c, b, a
}

func (s *state) sum() uint64 {
	return combine(combine(s.v.lo, s.w.lo)+mix(s.y)*k1+s.z, combine(s.v.hi, s.w.hi)+s.x)
}
