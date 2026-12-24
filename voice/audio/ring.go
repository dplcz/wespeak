package audio

import (
	"sync"
	"sync/atomic"
)

// Float32Ring is a lock-free Single-Producer Single-Consumer (SPSC) ring buffer for float32 PCM samples.
// One goroutine/OS thread calls Write exclusively while a second goroutine/OS thread calls Read exclusively.
// Steady-state Write and Read perform zero heap allocations and acquire zero mutexes.
type Float32Ring struct {
	buf  []float32
	mask uint64

	// Cache-line padding separates producer and consumer atomics to prevent false sharing.
	_    [56]byte
	head atomic.Uint64 // Next sample index to read (consumer-owned)
	_    [56]byte
	tail atomic.Uint64 // Next sample index to write (producer-owned)
	_    [56]byte

	overruns atomic.Uint64
}

// NewFloat32Ring creates a lock-free SPSC ring buffer whose capacity is rounded up to the next power of two.
func NewFloat32Ring(minCapacity int) *Float32Ring {
	if minCapacity < 64 {
		minCapacity = 64
	}
	capPow2 := 1
	for capPow2 < minCapacity {
		capPow2 <<= 1
	}
	return &Float32Ring{
		buf:  make([]float32, capPow2),
		mask: uint64(capPow2 - 1),
	}
}

// Cap returns the total sample capacity of the ring buffer.
func (r *Float32Ring) Cap() int {
	return len(r.buf)
}

// Available returns the number of samples currently readable.
func (r *Float32Ring) Available() int {
	t := r.tail.Load()
	h := r.head.Load()
	if t <= h {
		return 0
	}
	return int(t - h)
}

// Free returns the number of samples currently writable.
func (r *Float32Ring) Free() int {
	return len(r.buf) - r.Available()
}

// Overruns returns the total count of samples dropped because the ring was full during Write.
func (r *Float32Ring) Overruns() uint64 {
	return r.overruns.Load()
}

// Write appends as many samples from src as fit without blocking.
// Excess samples are dropped and counted in Overruns(). Producer-only.
func (r *Float32Ring) Write(src []float32) int {
	if len(src) == 0 {
		return 0
	}
	tail := r.tail.Load()
	head := r.head.Load()
	capU := uint64(len(r.buf))
	used := tail - head
	if used >= capU {
		r.overruns.Add(uint64(len(src)))
		return 0
	}
	free := int(capU - used)
	n := len(src)
	if n > free {
		r.overruns.Add(uint64(n - free))
		n = free
	}

	start := int(tail & r.mask)
	first := len(r.buf) - start
	if first > n {
		first = n
	}
	copy(r.buf[start:start+first], src[:first])
	if second := n - first; second > 0 {
		copy(r.buf[:second], src[first:n])
	}

	r.tail.Store(tail + uint64(n))
	return n
}

// WriteAll appends src only if the entire slice fits without blocking.
// Otherwise it writes nothing, counts len(src) in Overruns(), and returns false,
// avoiding mid-frame tears in frame-oriented playback queues. Producer-only.
func (r *Float32Ring) WriteAll(src []float32) bool {
	if len(src) == 0 {
		return true
	}
	tail := r.tail.Load()
	head := r.head.Load()
	capU := uint64(len(r.buf))
	used := tail - head
	if used >= capU || int(capU-used) < len(src) {
		r.overruns.Add(uint64(len(src)))
		return false
	}
	n := len(src)
	start := int(tail & r.mask)
	first := len(r.buf) - start
	if first > n {
		first = n
	}
	copy(r.buf[start:start+first], src[:first])
	if second := n - first; second > 0 {
		copy(r.buf[:second], src[first:n])
	}
	r.tail.Store(tail + uint64(n))
	return true
}

// WriteZeros writes count zero samples (silence) without allocating. Producer-only.
func (r *Float32Ring) WriteZeros(count int) int {
	if count <= 0 {
		return 0
	}
	tail := r.tail.Load()
	head := r.head.Load()
	capU := uint64(len(r.buf))
	used := tail - head
	if used >= capU {
		r.overruns.Add(uint64(count))
		return 0
	}
	free := int(capU - used)
	n := count
	if n > free {
		r.overruns.Add(uint64(n - free))
		n = free
	}

	start := int(tail & r.mask)
	first := len(r.buf) - start
	if first > n {
		first = n
	}
	clear(r.buf[start : start+first])
	if second := n - first; second > 0 {
		clear(r.buf[:second])
	}

	r.tail.Store(tail + uint64(n))
	return n
}

// Read copies up to len(dst) available samples into dst and advances the read head. Consumer-only.
func (r *Float32Ring) Read(dst []float32) int {
	if len(dst) == 0 {
		return 0
	}
	head := r.head.Load()
	tail := r.tail.Load()
	if tail <= head {
		return 0
	}
	avail := int(tail - head)
	n := len(dst)
	if n > avail {
		n = avail
	}

	start := int(head & r.mask)
	first := len(r.buf) - start
	if first > n {
		first = n
	}
	copy(dst[:first], r.buf[start:start+first])
	if second := n - first; second > 0 {
		copy(dst[first:n], r.buf[:second])
	}

	r.head.Store(head + uint64(n))
	return n
}

// Reset clears the ring buffer. Only safe when neither producer nor consumer is running concurrently.
func (r *Float32Ring) Reset() {
	r.head.Store(0)
	r.tail.Store(0)
}

// FramePool recycles fixed-length float32 PCM frame slices to reduce GC pressure across audio pipelines.
type FramePool struct {
	samples int
	pool    sync.Pool
}

// NewFramePool creates a FramePool serving slices of exact length samples.
func NewFramePool(samples int) *FramePool {
	fp := &FramePool{samples: samples}
	fp.pool.New = func() any {
		buf := make([]float32, samples)
		return &buf
	}
	return fp
}

// Get returns a zeroed float32 frame slice of length samples.
func (p *FramePool) Get() []float32 {
	bp := p.pool.Get().(*[]float32)
	s := *bp
	clear(s)
	return s
}

// Put returns a slice of matching length back to the pool.
func (p *FramePool) Put(buf []float32) {
	if cap(buf) < p.samples {
		return
	}
	b := buf[:p.samples]
	p.pool.Put(&b)
}
