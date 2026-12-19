// Package budget shares a machine's CPUs and memory between the containers
// one reprobot process starts.
//
// Every build and every run of a proof of concept asks the budget for its
// CPU and memory limits before its container starts, and gives them back
// when the container is gone. A request waits until it fits. Requests are
// served in the order they came, so a big build is never passed over again
// and again by small runs. With one budget for the whole process, a worker
// can take many jobs at the same time and still never asks the machine for
// more than it has: on a big machine it fills the machine, on a small one
// the jobs wait their turn instead of slowing each other into time limits.
package budget

import (
	"context"
	"math"
	"sync"
)

// Budget is a pool of CPUs and memory. Use New; it is safe for concurrent
// use.
type Budget struct {
	cpu int64 // size in thousandths of a CPU
	mb  int64

	mu      sync.Mutex
	freeCPU int64
	freeMB  int64
	queue   []*waiter
}

type waiter struct {
	cpu, mb int64
	ready   chan struct{} // closed when the request is granted
	granted bool
}

// New returns a budget of cpus CPUs and memMB megabytes. Sizes below a
// thousandth of a CPU or 1 MB are raised to that.
func New(cpus float64, memMB int) *Budget {
	c := max(milli(cpus), 1)
	m := max(int64(memMB), 1)
	return &Budget{cpu: c, mb: m, freeCPU: c, freeMB: m}
}

// Reserve is the memory a machine keeps for itself and for reprobot when
// its budget is sized from it: a tenth of the memory, at least 1 GB.
func Reserve(totalMB int) int {
	return max(1024, totalMB/10)
}

// ForMachine returns the budget for a machine with this many CPUs and this
// much memory: all of the CPUs, and the memory less Reserve. A tiny machine
// still gets at least 512 MB.
func ForMachine(cpus, totalMB int) *Budget {
	return New(float64(max(cpus, 1)), max(totalMB-Reserve(totalMB), 512))
}

// Size returns the CPUs and memory the budget holds in all.
func (b *Budget) Size() (cpus float64, memMB int) {
	return float64(b.cpu) / 1000, int(b.mb)
}

// Fits says how many containers with these limits the whole budget holds
// at the same time. It is at least 1, because a request bigger than the
// budget still runs, alone.
func (b *Budget) Fits(cpus float64, memMB int) int {
	c, m := b.clamp(cpus, memMB)
	n := int64(math.MaxInt32)
	if c > 0 {
		n = min(n, b.cpu/c)
	}
	if m > 0 {
		n = min(n, b.mb/m)
	}
	return int(max(n, 1))
}

// Acquire waits until cpus CPUs and memMB megabytes are free, then takes
// them. A request bigger than the whole budget is cut down to the whole
// budget, so it runs when nothing else does. Requests are served in the
// order they came. When ctx ends first, Acquire takes nothing and returns
// ctx's error. release gives the resources back; calling it again does
// nothing.
func (b *Budget) Acquire(ctx context.Context, cpus float64, memMB int) (release func(), err error) {
	c, m := b.clamp(cpus, memMB)
	b.mu.Lock()
	if len(b.queue) == 0 && c <= b.freeCPU && m <= b.freeMB {
		b.freeCPU -= c
		b.freeMB -= m
		b.mu.Unlock()
		return b.releaser(c, m), nil
	}
	w := &waiter{cpu: c, mb: m, ready: make(chan struct{})}
	b.queue = append(b.queue, w)
	b.mu.Unlock()

	select {
	case <-w.ready:
		return b.releaser(c, m), nil
	case <-ctx.Done():
	}
	b.mu.Lock()
	if w.granted {
		// Granted at the same moment ctx ended: give it straight back.
		b.mu.Unlock()
		b.give(c, m)
		return nil, ctx.Err()
	}
	for i, q := range b.queue {
		if q == w {
			b.queue = append(b.queue[:i], b.queue[i+1:]...)
			break
		}
	}
	// w may have been the first in line, holding up smaller requests that
	// fit now.
	b.grantLocked()
	b.mu.Unlock()
	return nil, ctx.Err()
}

// Waiting returns how many requests wait for resources.
func (b *Budget) Waiting() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.queue)
}

// Free returns the CPUs and memory not taken right now.
func (b *Budget) Free() (cpus float64, memMB int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return float64(b.freeCPU) / 1000, int(b.freeMB)
}

func (b *Budget) releaser(c, m int64) func() {
	var once sync.Once
	return func() { once.Do(func() { b.give(c, m) }) }
}

func (b *Budget) give(c, m int64) {
	b.mu.Lock()
	b.freeCPU += c
	b.freeMB += m
	b.grantLocked()
	b.mu.Unlock()
}

// grantLocked grants waiting requests in order, while the first one fits.
func (b *Budget) grantLocked() {
	for len(b.queue) > 0 {
		w := b.queue[0]
		if w.cpu > b.freeCPU || w.mb > b.freeMB {
			return
		}
		b.freeCPU -= w.cpu
		b.freeMB -= w.mb
		w.granted = true
		close(w.ready)
		b.queue[0] = nil
		b.queue = b.queue[1:]
	}
}

// clamp turns a request into budget units: negative values count as
// nothing, and nothing asks for more than the whole budget.
func (b *Budget) clamp(cpus float64, memMB int) (c, m int64) {
	return min(max(milli(cpus), 0), b.cpu), min(max(int64(memMB), 0), b.mb)
}

func milli(cpus float64) int64 {
	if math.IsNaN(cpus) || cpus <= 0 {
		return 0
	}
	if cpus > 1e9 {
		return 1e12
	}
	return int64(math.Ceil(cpus * 1000))
}
