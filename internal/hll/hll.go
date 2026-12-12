// Package hll is a small HyperLogLog used to estimate unique visitors without storing
// addresses. Sketches of the same size merge by taking the larger register.
package hll

import (
	"math"
	"math/bits"
)

const (
	precision = 10
	// Size is the number of registers (and bytes) of a sketch.
	Size = 1 << precision
)

// Sketch is a HyperLogLog with 1024 registers (about 3% error).
type Sketch []byte

// New returns an empty sketch.
func New() Sketch { return make(Sketch, Size) }

func hash(b []byte) uint64 {
	h := uint64(14695981039346656037)
	for _, c := range b {
		h ^= uint64(c)
		h *= 1099511628211
	}
	// splitmix64 finalizer: FNV alone is too regular for short keys such as IPv4 addresses.
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	return h
}

// Add records one value.
func (s Sketch) Add(value []byte) {
	if len(s) != Size {
		return
	}
	h := hash(value)
	idx := h >> (64 - precision)
	rank := byte(bits.LeadingZeros64(h<<precision|1<<(precision-1))) + 1
	if rank > s[idx] {
		s[idx] = rank
	}
}

// Merge folds other into s.
func (s Sketch) Merge(other Sketch) {
	if len(s) != Size || len(other) != Size {
		return
	}
	for i, v := range other {
		if v > s[i] {
			s[i] = v
		}
	}
}

// Count estimates the number of distinct values added.
func (s Sketch) Count() uint64 {
	if len(s) != Size {
		return 0
	}
	sum := 0.0
	zeros := 0
	for _, v := range s {
		sum += 1 / float64(uint64(1)<<v)
		if v == 0 {
			zeros++
		}
	}
	m := float64(Size)
	alpha := 0.7213 / (1 + 1.079/m)
	est := alpha * m * m / sum
	if est <= 2.5*m && zeros > 0 {
		est = m * math.Log(m/float64(zeros))
	}
	return uint64(est + 0.5)
}
