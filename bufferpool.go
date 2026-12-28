package bufferpool

import (
	"errors"
	"io"
	"sync"
	"sync/atomic"
)

const (
	// DefaultBufSize is the initial capacity of newly allocated buffers.
	DefaultBufSize = 2048
	// DefaultMaxBufSize is the largest capacity retained when a buffer is returned.
	DefaultMaxBufSize = 65536
)

var (
	// ErrNilPool is returned when a method is called on a nil *Pool.
	ErrNilPool = errors.New("bufferpool: nil pool")
	// ErrNilBuffer is returned when a method is called on a nil *Buffer.
	ErrNilBuffer = errors.New("bufferpool: nil buffer")
	// ErrInactiveBuffer is returned when a buffer is used after ReturnToPool.
	ErrInactiveBuffer = errors.New("bufferpool: inactive buffer")
)

// Options configures a Pool. Values <= 0 fall back to the package defaults.
// If MaxCap < InitCap after defaulting, MaxCap is clamped to InitCap.
type Options struct {
	InitCap int
	MaxCap  int
}

// Pool is an independent, concurrency-safe buffer pool.
type Pool struct {
	sp      sync.Pool
	initCap int
	maxCap  int
	inUse   atomic.Int64
	nextID  atomic.Uint64
}

// Buffer is a checked-out byte buffer owned by a Pool until ReturnToPool.
type Buffer struct {
	serial uint64
	data   []byte
	pool   *Pool
	used   atomic.Bool
}

var _ io.Writer = (*Buffer)(nil)

func normalizeOptions(opts Options) (initCap, maxCap int) {
	initCap = opts.InitCap
	if initCap <= 0 {
		initCap = DefaultBufSize
	}
	maxCap = opts.MaxCap
	if maxCap <= 0 {
		maxCap = DefaultMaxBufSize
	}
	if maxCap < initCap {
		maxCap = initCap
	}
	return initCap, maxCap
}

// New returns an independent Pool with default options.
func New() *Pool {
	return NewWithOptions(Options{})
}

// NewWithOptions returns an independent Pool with custom options.
func NewWithOptions(opts Options) *Pool {
	initCap, maxCap := normalizeOptions(opts)
	p := &Pool{
		initCap: initCap,
		maxCap:  maxCap,
	}
	p.sp.New = func() any {
		return &Buffer{
			serial: p.nextID.Add(1),
			data:   make([]byte, 0, p.initCap),
			pool:   p,
		}
	}
	return p
}

// Get checks out a Buffer from the pool.
func (p *Pool) Get() (*Buffer, error) {
	if p == nil {
		return nil, ErrNilPool
	}
	b := p.sp.Get().(*Buffer)
	b.pool = p
	b.used.Store(true)
	p.inUse.Add(1)
	return b, nil
}

// Count returns the number of currently checked-out buffers.
func (p *Pool) Count() int {
	if p == nil {
		return 0
	}
	return int(p.inUse.Load())
}

func (b *Buffer) checkActive() error {
	if b == nil {
		return ErrNilBuffer
	}
	if !b.used.Load() {
		return ErrInactiveBuffer
	}
	return nil
}

// Write appends p to the buffer and implements io.Writer.
func (b *Buffer) Write(p []byte) (int, error) {
	if err := b.checkActive(); err != nil {
		return 0, err
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

// Append appends p to the buffer.
func (b *Buffer) Append(p []byte) error {
	if err := b.checkActive(); err != nil {
		return err
	}
	b.data = append(b.data, p...)
	return nil
}

// Reset zeroes the buffer contents and sets its length to 0 while remaining checked out.
func (b *Buffer) Reset() error {
	if err := b.checkActive(); err != nil {
		return err
	}
	clear(b.data)
	b.data = b.data[:0]
	return nil
}

// Data returns a defensive copy of the buffer contents.
func (b *Buffer) Data() ([]byte, error) {
	if err := b.checkActive(); err != nil {
		return nil, err
	}
	out := make([]byte, len(b.data))
	copy(out, b.data)
	return out, nil
}

// Size returns the current length of the buffer.
func (b *Buffer) Size() (int, error) {
	if err := b.checkActive(); err != nil {
		return 0, err
	}
	return len(b.data), nil
}

// Cap returns the current capacity of the buffer.
func (b *Buffer) Cap() (int, error) {
	if err := b.checkActive(); err != nil {
		return 0, err
	}
	return cap(b.data), nil
}

// Copy checks out a new Buffer from the same pool and copies this buffer's contents into it.
func (b *Buffer) Copy() (*Buffer, error) {
	if err := b.checkActive(); err != nil {
		return nil, err
	}
	if b.pool == nil {
		return nil, ErrNilPool
	}
	dst, err := b.pool.Get()
	if err != nil {
		return nil, err
	}
	dst.data = append(dst.data, b.data...)
	return dst, nil
}

// ReturnToPool returns the buffer to its pool. A second or concurrent return
// yields ErrInactiveBuffer and does not decrement the in-use count again.
func (b *Buffer) ReturnToPool() error {
	if b == nil {
		return ErrNilBuffer
	}
	if !b.used.CompareAndSwap(true, false) {
		return ErrInactiveBuffer
	}
	p := b.pool
	if p == nil {
		return ErrNilPool
	}
	p.inUse.Add(-1)

	clear(b.data[:cap(b.data)])
	if cap(b.data) <= p.maxCap {
		b.data = b.data[:0]
		p.sp.Put(b)
		return nil
	}
	b.data = nil
	b.pool = nil
	return nil
}

// Serial returns the buffer's allocation serial, or 0 if b is nil.
func (b *Buffer) Serial() uint64 {
	if b == nil {
		return 0
	}
	return b.serial
}

// Used reports whether the buffer is currently checked out.
func (b *Buffer) Used() bool {
	if b == nil {
		return false
	}
	return b.used.Load()
}
