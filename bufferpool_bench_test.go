package bufferpool

import (
	"testing"
)

var benchSizes = []struct {
	name string
	n    int
}{
	{name: "64B", n: 64},
	{name: "2KiB", n: 2048},
	{name: "128KiB", n: 128 * 1024},
}

func payload(n int) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(i)
	}
	return p
}

// AC-7: Compare bufferpool Get/Write/ReturnToPool against make([]byte, 0, cap)
// at 64B, 2KiB, and 128KiB (above the default 64KiB MaxCap).
func BenchmarkBufferPool(b *testing.B) {
	for _, sz := range benchSizes {
		sz := sz
		b.Run(sz.name, func(b *testing.B) {
			p := New()
			data := payload(sz.n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				buf, err := p.Get()
				if err != nil {
					b.Fatal(err)
				}
				if _, err := buf.Write(data); err != nil {
					b.Fatal(err)
				}
				if err := buf.ReturnToPool(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkMakeSlice(b *testing.B) {
	for _, sz := range benchSizes {
		sz := sz
		b.Run(sz.name, func(b *testing.B) {
			data := payload(sz.n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				buf := make([]byte, 0, sz.n)
				buf = append(buf, data...)
				if len(buf) != sz.n {
					b.Fatalf("len=%d", len(buf))
				}
			}
		})
	}
}

func BenchmarkBufferPoolParallel(b *testing.B) {
	for _, sz := range benchSizes {
		sz := sz
		b.Run(sz.name, func(b *testing.B) {
			p := New()
			data := payload(sz.n)
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					buf, err := p.Get()
					if err != nil {
						b.Fatal(err)
					}
					if _, err := buf.Write(data); err != nil {
						b.Fatal(err)
					}
					if err := buf.ReturnToPool(); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}

func BenchmarkMakeSliceParallel(b *testing.B) {
	for _, sz := range benchSizes {
		sz := sz
		b.Run(sz.name, func(b *testing.B) {
			data := payload(sz.n)
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					buf := make([]byte, 0, sz.n)
					buf = append(buf, data...)
					if len(buf) != sz.n {
						b.Fatalf("len=%d", len(buf))
					}
				}
			})
		})
	}
}
