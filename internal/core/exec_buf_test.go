package core

import (
	"bytes"
	"runtime"

	"testing"
)

// feed writes n bytes to l in the 32 KiB pieces os/exec copies a pipe in.
func feed(l *limitBuf, n int) {
	piece := bytes.Repeat([]byte("0123456789abcdef"), 2<<10)
	for n > 0 {
		k, _ := l.Write(piece[:min(n, len(piece))])
		n -= k
	}
}

// BenchmarkLimitBuf16M buffers a 16 MiB tracker export.
func BenchmarkLimitBuf16M(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		l := &limitBuf{max: 64<<20 + 1}
		feed(l, 16<<20)
		if n := len(l.bytes()); n != 16<<20 {
			b.Fatal(n)
		}
	}
}

// Buffering an export costs the output once in pieces and once joined, not the five times over that growing one
// slice did.
func TestLimitBufAllocatesALargeOutputAboutTwice(t *testing.T) {
	const size = 16 << 20
	var was, is runtime.MemStats
	runtime.ReadMemStats(&was)
	l := &limitBuf{max: 64<<20 + 1}
	feed(l, size)
	got := l.bytes()
	runtime.ReadMemStats(&is)
	if len(got) != size {
		t.Fatalf("kept %d bytes, want %d", len(got), size)
	}
	if n := is.TotalAlloc - was.TotalAlloc; n > size*5/2 {
		t.Errorf("buffering %d bytes allocated %d", size, n)
	}
}

// Whatever sizes the output arrives in, what is kept is its first max bytes in order, and total says when there was more.
func TestLimitBufKeepsExactlyTheFirstMaxBytes(t *testing.T) {
	src := make([]byte, 5<<20)
	for i := range src {
		src[i] = byte(i ^ i>>8 ^ i>>16)
	}
	for _, piece := range []int{1 << 10, 32 << 10, 3<<20 + 7} {
		for _, limit := range []int{1, 700, 1 << 20, 3<<20 + 1} {
			for _, n := range []int{0, limit - 1, limit, limit + 1, limit + 1<<20} {
				l := &limitBuf{max: limit}
				for p := src[:n]; len(p) > 0; {
					k := min(piece, len(p))
					if w, err := l.Write(p[:k]); w != k || err != nil {
						t.Fatalf("Write = %d, %v", w, err)
					}
					p = p[k:]
				}
				if got := l.bytes(); !bytes.Equal(got, src[:min(n, limit)]) || l.total != n {
					t.Fatalf("max %d, %d bytes in pieces of %d: kept %d, total %d", limit, n, piece, len(got), l.total)
				}
			}
		}
	}
}
