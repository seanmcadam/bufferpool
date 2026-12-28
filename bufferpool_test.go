package bufferpool

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func mustGet(t *testing.T, p *Pool) *Buffer {
	t.Helper()
	b, err := p.Get()
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if b == nil {
		t.Fatal("Get returned nil buffer")
	}
	return b
}

func mustReturn(t *testing.T, b *Buffer) {
	t.Helper()
	if err := b.ReturnToPool(); err != nil {
		t.Fatalf("ReturnToPool: %v", err)
	}
}

func mustData(t *testing.T, b *Buffer) []byte {
	t.Helper()
	d, err := b.Data()
	if err != nil {
		t.Fatalf("Data: %v", err)
	}
	return d
}

func mustSize(t *testing.T, b *Buffer) int {
	t.Helper()
	n, err := b.Size()
	if err != nil {
		t.Fatalf("Size: %v", err)
	}
	return n
}

func mustCap(t *testing.T, b *Buffer) int {
	t.Helper()
	n, err := b.Cap()
	if err != nil {
		t.Fatalf("Cap: %v", err)
	}
	return n
}

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// AC-1: Isolated pools. New() returns distinct pools and starts no background goroutine.
func TestAC1_IsolatedPools(t *testing.T) {
	before := runtime.NumGoroutine()
	p1 := New()
	p2 := New()
	runtime.Gosched()
	after := runtime.NumGoroutine()
	if after > before {
		t.Fatalf("New leaked goroutines: before=%d after=%d", before, after)
	}
	if p1 == nil || p2 == nil {
		t.Fatal("New returned nil pool")
	}
	if p1 == p2 {
		t.Fatal("New returned the same pool instance")
	}

	b1 := mustGet(t, p1)
	if p1.Count() != 1 {
		t.Fatalf("p1.Count() = %d, want 1", p1.Count())
	}
	if p2.Count() != 0 {
		t.Fatalf("p2.Count() = %d, want 0 after Get on p1", p2.Count())
	}

	b2 := mustGet(t, p2)
	if p2.Count() != 1 {
		t.Fatalf("p2.Count() = %d, want 1", p2.Count())
	}

	mustReturn(t, b1)
	if p1.Count() != 0 {
		t.Fatalf("p1.Count() = %d, want 0 after return", p1.Count())
	}
	if p2.Count() != 1 {
		t.Fatalf("p2.Count() = %d, want 1; returning p1 buffer affected p2", p2.Count())
	}
	mustReturn(t, b2)

	p3 := NewWithOptions(Options{InitCap: 128, MaxCap: 256})
	if p3 == p1 || p3 == p2 {
		t.Fatal("NewWithOptions returned an existing pool")
	}
	b3 := mustGet(t, p3)
	if got := mustCap(t, b3); got < 128 {
		t.Fatalf("custom InitCap: Cap() = %d, want >= 128", got)
	}
	mustReturn(t, b3)

	pDefaulted := NewWithOptions(Options{InitCap: 0, MaxCap: -1})
	bd := mustGet(t, pDefaulted)
	if got := mustCap(t, bd); got < DefaultBufSize {
		t.Fatalf("non-positive options: Cap() = %d, want >= DefaultBufSize (%d)", got, DefaultBufSize)
	}
	mustReturn(t, bd)

	pClamped := NewWithOptions(Options{InitCap: 4096, MaxCap: 16})
	bc := mustGet(t, pClamped)
	if err := bc.Append(bytes.Repeat([]byte("a"), 4096)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if mustCap(t, bc) < 4096 {
		t.Fatalf("clamped MaxCap should be at least InitCap")
	}
	mustReturn(t, bc)
	if pClamped.Count() != 0 {
		t.Fatalf("clamped pool Count() = %d, want 0", pClamped.Count())
	}
}

// AC-2: Get / Write (io.Writer) / Append / Reset / Size / Cap / Copy / Data / ReturnToPool.
func TestAC2_BufferOperations(t *testing.T) {
	var _ io.Writer = (*Buffer)(nil)

	p := New()
	if p.Count() != 0 {
		t.Fatalf("Count() = %d, want 0 on new pool", p.Count())
	}

	b := mustGet(t, p)
	if !b.Used() {
		t.Fatal("Used() = false after Get")
	}
	if b.Serial() == 0 {
		t.Fatal("Serial() = 0 after Get, want monotonic id starting at 1")
	}
	if p.Count() != 1 {
		t.Fatalf("Count() = %d, want 1 after Get", p.Count())
	}
	if mustSize(t, b) != 0 {
		t.Fatalf("Size() = %d, want 0", mustSize(t, b))
	}
	if mustCap(t, b) < DefaultBufSize {
		t.Fatalf("Cap() = %d, want >= DefaultBufSize (%d)", mustCap(t, b), DefaultBufSize)
	}

	n, err := fmt.Fprintf(b, "hello %s", "world")
	if err != nil {
		t.Fatalf("fmt.Fprintf: %v", err)
	}
	if n != len("hello world") {
		t.Fatalf("fmt.Fprintf wrote %d bytes, want %d", n, len("hello world"))
	}
	if got := string(mustData(t, b)); got != "hello world" {
		t.Fatalf("Data() = %q, want %q", got, "hello world")
	}

	copied, err := io.Copy(b, strings.NewReader("!"))
	if err != nil {
		t.Fatalf("io.Copy: %v", err)
	}
	if copied != 1 {
		t.Fatalf("io.Copy wrote %d, want 1", copied)
	}
	if got := string(mustData(t, b)); got != "hello world!" {
		t.Fatalf("Data() after io.Copy = %q", got)
	}

	if err := b.Append([]byte(" more")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if got := string(mustData(t, b)); got != "hello world! more" {
		t.Fatalf("Data() after Append = %q", got)
	}
	if mustSize(t, b) != len("hello world! more") {
		t.Fatalf("Size() = %d, want %d", mustSize(t, b), len("hello world! more"))
	}

	if err := b.Reset(); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if !b.Used() {
		t.Fatal("Reset returned the buffer to the pool")
	}
	if mustSize(t, b) != 0 {
		t.Fatalf("Size() after Reset = %d, want 0", mustSize(t, b))
	}
	if p.Count() != 1 {
		t.Fatalf("Count() after Reset = %d, want 1", p.Count())
	}
	if got := mustData(t, b); len(got) != 0 {
		t.Fatalf("Data() after Reset = %q, want empty", got)
	}

	if err := b.Append([]byte("copy-me")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	clone, err := b.Copy()
	if err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if clone == b {
		t.Fatal("Copy returned the same buffer")
	}
	if p.Count() != 2 {
		t.Fatalf("Count() after Copy = %d, want 2", p.Count())
	}
	if got := string(mustData(t, clone)); got != "copy-me" {
		t.Fatalf("clone Data() = %q", got)
	}
	if err := clone.Append([]byte("-x")); err != nil {
		t.Fatalf("clone Append: %v", err)
	}
	if got := string(mustData(t, b)); got != "copy-me" {
		t.Fatalf("mutating clone changed original: %q", got)
	}

	serial := b.Serial()
	mustReturn(t, clone)
	mustReturn(t, b)
	if b.Used() {
		t.Fatal("Used() = true after ReturnToPool")
	}
	if p.Count() != 0 {
		t.Fatalf("Count() = %d, want 0 after returning both buffers", p.Count())
	}

	reused := mustGet(t, p)
	if reused.Serial() != serial && reused.Serial() != clone.Serial() {
		// Reuse is allowed but not required; serials of checked-out buffers must be non-zero.
		if reused.Serial() == 0 {
			t.Fatal("reused Serial() = 0")
		}
	}
	mustReturn(t, reused)
}

// AC-3: Data() returns a defensive copy that never aliases pooled memory.
func TestAC3_DataDefensiveCopy(t *testing.T) {
	p := New()
	b := mustGet(t, p)
	if err := b.Append([]byte("original")); err != nil {
		t.Fatalf("Append: %v", err)
	}

	held := mustData(t, b)
	if string(held) != "original" {
		t.Fatalf("Data() = %q, want original", held)
	}

	held[0] = 'X'
	if got := string(mustData(t, b)); got != "original" {
		t.Fatalf("mutating Data() copy changed buffer: %q", got)
	}

	mustReturn(t, b)

	reused := mustGet(t, p)
	if err := reused.Append([]byte("NEW-DATA")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if string(held) != "Xriginal" {
		t.Fatalf("held Data() bytes changed after return/reuse: %q", held)
	}
	if got := string(mustData(t, reused)); got != "NEW-DATA" {
		t.Fatalf("reused Data() = %q, want NEW-DATA", got)
	}
	mustReturn(t, reused)
}

// AC-4: Oversized buffer return (cap > MaxCap) zeroes backing storage and retires the buffer.
func TestAC4_OversizedReturn(t *testing.T) {
	p := New()
	b := mustGet(t, p)

	payload := bytes.Repeat([]byte("Z"), DefaultMaxBufSize+1)
	if err := b.Append(payload); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if mustCap(t, b) <= DefaultMaxBufSize {
		t.Fatalf("Cap() = %d, want > DefaultMaxBufSize (%d)", mustCap(t, b), DefaultMaxBufSize)
	}
	if p.Count() != 1 {
		t.Fatalf("Count() = %d, want 1", p.Count())
	}

	backing := b.data[:cap(b.data)]
	if allZero(backing) {
		t.Fatal("backing array already zero before return")
	}

	mustReturn(t, b)

	if !allZero(backing) {
		t.Fatal("oversized backing array was not fully zeroed on ReturnToPool")
	}
	if b.Used() {
		t.Fatal("Used() = true after oversized ReturnToPool")
	}
	if p.Count() != 0 {
		t.Fatalf("Count() = %d, want 0 after oversized return", p.Count())
	}

	err := b.ReturnToPool()
	if !errors.Is(err, ErrInactiveBuffer) {
		t.Fatalf("repeat ReturnToPool = %v, want ErrInactiveBuffer", err)
	}
	if p.Count() != 0 {
		t.Fatalf("Count() underflowed or changed on repeat return: %d", p.Count())
	}
}

// AC-5: Nil receivers, double-return, and post-return operations yield sentinel errors.
func TestAC5_SentinelErrors(t *testing.T) {
	var p *Pool
	if _, err := p.Get(); !errors.Is(err, ErrNilPool) {
		t.Fatalf("nil Pool Get = %v, want ErrNilPool", err)
	}
	if p.Count() != 0 {
		t.Fatalf("nil Pool Count() = %d, want 0", p.Count())
	}

	var b *Buffer
	if _, err := b.Write([]byte("x")); !errors.Is(err, ErrNilBuffer) {
		t.Fatalf("nil Buffer Write = %v, want ErrNilBuffer", err)
	}
	if err := b.Append([]byte("x")); !errors.Is(err, ErrNilBuffer) {
		t.Fatalf("nil Buffer Append = %v, want ErrNilBuffer", err)
	}
	if err := b.Reset(); !errors.Is(err, ErrNilBuffer) {
		t.Fatalf("nil Buffer Reset = %v, want ErrNilBuffer", err)
	}
	if _, err := b.Data(); !errors.Is(err, ErrNilBuffer) {
		t.Fatalf("nil Buffer Data = %v, want ErrNilBuffer", err)
	}
	if _, err := b.Size(); !errors.Is(err, ErrNilBuffer) {
		t.Fatalf("nil Buffer Size = %v, want ErrNilBuffer", err)
	}
	if _, err := b.Cap(); !errors.Is(err, ErrNilBuffer) {
		t.Fatalf("nil Buffer Cap = %v, want ErrNilBuffer", err)
	}
	if _, err := b.Copy(); !errors.Is(err, ErrNilBuffer) {
		t.Fatalf("nil Buffer Copy = %v, want ErrNilBuffer", err)
	}
	if err := b.ReturnToPool(); !errors.Is(err, ErrNilBuffer) {
		t.Fatalf("nil Buffer ReturnToPool = %v, want ErrNilBuffer", err)
	}
	if b.Serial() != 0 {
		t.Fatalf("nil Buffer Serial() = %d, want 0", b.Serial())
	}
	if b.Used() {
		t.Fatal("nil Buffer Used() = true, want false")
	}

	pool := New()
	live := mustGet(t, pool)
	if err := live.Append([]byte("live")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	mustReturn(t, live)

	if err := live.ReturnToPool(); !errors.Is(err, ErrInactiveBuffer) {
		t.Fatalf("double ReturnToPool = %v, want ErrInactiveBuffer", err)
	}
	if pool.Count() != 0 {
		t.Fatalf("Count() = %d after double return, want 0", pool.Count())
	}

	if _, err := live.Write([]byte("x")); !errors.Is(err, ErrInactiveBuffer) {
		t.Fatalf("post-return Write = %v, want ErrInactiveBuffer", err)
	}
	if err := live.Append([]byte("x")); !errors.Is(err, ErrInactiveBuffer) {
		t.Fatalf("post-return Append = %v, want ErrInactiveBuffer", err)
	}
	if err := live.Reset(); !errors.Is(err, ErrInactiveBuffer) {
		t.Fatalf("post-return Reset = %v, want ErrInactiveBuffer", err)
	}
	if _, err := live.Data(); !errors.Is(err, ErrInactiveBuffer) {
		t.Fatalf("post-return Data = %v, want ErrInactiveBuffer", err)
	}
	if _, err := live.Size(); !errors.Is(err, ErrInactiveBuffer) {
		t.Fatalf("post-return Size = %v, want ErrInactiveBuffer", err)
	}
	if _, err := live.Cap(); !errors.Is(err, ErrInactiveBuffer) {
		t.Fatalf("post-return Cap = %v, want ErrInactiveBuffer", err)
	}
	if _, err := live.Copy(); !errors.Is(err, ErrInactiveBuffer) {
		t.Fatalf("post-return Copy = %v, want ErrInactiveBuffer", err)
	}

	orphan := &Buffer{}
	orphan.used.Store(true)
	if _, err := orphan.Copy(); !errors.Is(err, ErrNilPool) {
		t.Fatalf("Copy with nil pool = %v, want ErrNilPool", err)
	}
}

// AC-6: Concurrent Get/Write/Data/Copy/ReturnToPool and double-return races under -race.
func TestAC6_ConcurrentStress(t *testing.T) {
	p := New()
	const goroutines = 16
	const iterations = 200

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func(id int) {
			defer wg.Done()
			payload := []byte(fmt.Sprintf("g-%d", id))
			for i := 0; i < iterations; i++ {
				b, err := p.Get()
				if err != nil {
					t.Errorf("Get: %v", err)
					return
				}
				if _, err := b.Write(payload); err != nil {
					t.Errorf("Write: %v", err)
					_ = b.ReturnToPool()
					return
				}
				data, err := b.Data()
				if err != nil {
					t.Errorf("Data: %v", err)
					_ = b.ReturnToPool()
					return
				}
				if !bytes.Equal(data, payload) {
					t.Errorf("Data() = %q, want %q", data, payload)
					_ = b.ReturnToPool()
					return
				}
				clone, err := b.Copy()
				if err != nil {
					t.Errorf("Copy: %v", err)
					_ = b.ReturnToPool()
					return
				}
				cloneData, err := clone.Data()
				if err != nil {
					t.Errorf("clone Data: %v", err)
					_ = clone.ReturnToPool()
					_ = b.ReturnToPool()
					return
				}
				if !bytes.Equal(cloneData, payload) {
					t.Errorf("clone Data() = %q, want %q", cloneData, payload)
				}
				if err := clone.ReturnToPool(); err != nil {
					t.Errorf("clone ReturnToPool: %v", err)
				}
				if err := b.ReturnToPool(); err != nil {
					t.Errorf("ReturnToPool: %v", err)
				}
			}
		}(g)
	}
	wg.Wait()

	if p.Count() != 0 {
		t.Fatalf("Count() = %d after stress, want 0", p.Count())
	}

	b := mustGet(t, p)
	if err := b.Append([]byte("race")); err != nil {
		t.Fatalf("Append: %v", err)
	}

	const returners = 32
	var successes atomic.Int64
	var inactive atomic.Int64
	wg.Add(returners)
	for i := 0; i < returners; i++ {
		go func() {
			defer wg.Done()
			err := b.ReturnToPool()
			switch {
			case err == nil:
				successes.Add(1)
			case errors.Is(err, ErrInactiveBuffer):
				inactive.Add(1)
			default:
				t.Errorf("concurrent ReturnToPool: %v", err)
			}
		}()
	}
	wg.Wait()

	if successes.Load() != 1 {
		t.Fatalf("successful concurrent returns = %d, want 1", successes.Load())
	}
	if inactive.Load() != returners-1 {
		t.Fatalf("inactive concurrent returns = %d, want %d", inactive.Load(), returners-1)
	}
	if p.Count() != 0 {
		t.Fatalf("Count() = %d after concurrent double-return, want 0", p.Count())
	}
	if b.Used() {
		t.Fatal("Used() = true after concurrent ReturnToPool")
	}
}
