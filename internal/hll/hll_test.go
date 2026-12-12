package hll

import (
	"encoding/binary"
	"testing"
)

func TestCountAndMerge(t *testing.T) {
	for _, n := range []int{0, 1, 10, 500, 5000, 100000} {
		s := New()
		for i := 0; i < n; i++ {
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], uint32(i)+0x0a000000)
			s.Add(b[:])
			s.Add(b[:])
		}
		got := float64(s.Count())
		if n == 0 && got != 0 {
			t.Fatalf("empty sketch counted %v", got)
		}
		if n > 0 && (got < float64(n)*0.9 || got > float64(n)*1.1) {
			t.Errorf("n=%d estimate=%v outside 10%%", n, got)
		}
	}
	a, b := New(), New()
	for i := 0; i < 1000; i++ {
		var k [4]byte
		binary.BigEndian.PutUint32(k[:], uint32(i))
		if i < 600 {
			a.Add(k[:])
		}
		if i >= 400 {
			b.Add(k[:])
		}
	}
	a.Merge(b)
	if c := a.Count(); c < 900 || c > 1100 {
		t.Errorf("merged estimate %d, want about 1000", c)
	}
}
