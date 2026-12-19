package budget

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func mustAcquire(t *testing.T, b *Budget, cpus float64, mb int) func() {
	t.Helper()
	release, err := b.Acquire(context.Background(), cpus, mb)
	if err != nil {
		t.Fatalf("Acquire(%v, %d): %v", cpus, mb, err)
	}
	return release
}

// acquireLater starts Acquire in a goroutine and returns a channel that gets
// its release func once granted. It waits until the request is in line.
func acquireLater(t *testing.T, ctx context.Context, b *Budget, cpus float64, mb int) <-chan func() {
	t.Helper()
	before := b.Waiting()
	ch := make(chan func(), 1)
	go func() {
		release, err := b.Acquire(ctx, cpus, mb)
		if err == nil {
			ch <- release
		} else {
			close(ch)
		}
	}()
	waitFor(t, func() bool { return b.Waiting() > before || len(ch) > 0 })
	return ch
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in 5 s")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAcquireWaitsUntilItFits(t *testing.T) {
	b := New(4, 4096)
	r1 := mustAcquire(t, b, 2, 2048)
	r2 := mustAcquire(t, b, 2, 2048)
	if c, m := b.Free(); c != 0 || m != 0 {
		t.Fatalf("free = %v CPUs, %d MB; want nothing", c, m)
	}
	ch := acquireLater(t, context.Background(), b, 1, 1024)
	select {
	case <-ch:
		t.Fatal("granted while the budget was full")
	case <-time.After(20 * time.Millisecond):
	}
	r1()
	r3 := <-ch
	if c, m := b.Free(); c != 1 || m != 1024 {
		t.Errorf("free = %v CPUs, %d MB; want 1 and 1024", c, m)
	}
	r2()
	r3()
	if c, m := b.Free(); c != 4 || m != 4096 {
		t.Errorf("free after all releases = %v CPUs, %d MB; want 4 and 4096", c, m)
	}
}

// Memory alone must hold a request back, not only CPUs.
func TestMemoryHoldsBackOnItsOwn(t *testing.T) {
	b := New(16, 4096)
	r1 := mustAcquire(t, b, 1, 3000)
	ch := acquireLater(t, context.Background(), b, 1, 2000)
	select {
	case <-ch:
		t.Fatal("granted 2000 MB with 1096 MB free")
	case <-time.After(20 * time.Millisecond):
	}
	r1()
	(<-ch)()
}

// A big request first in line is not passed over by smaller ones that
// would fit, so it cannot wait forever.
func TestFirstComeFirstServed(t *testing.T) {
	b := New(4, 8192)
	r1 := mustAcquire(t, b, 2, 1024)
	big := acquireLater(t, context.Background(), b, 4, 1024)
	small := acquireLater(t, context.Background(), b, 1, 1024)
	select {
	case <-small:
		t.Fatal("a small request went before the big one in front of it")
	case <-big:
		t.Fatal("the big request was granted while 2 CPUs were taken")
	case <-time.After(20 * time.Millisecond):
	}
	r1()
	rb := <-big
	select {
	case <-small:
		t.Fatal("small granted while the big request holds every CPU")
	case <-time.After(20 * time.Millisecond):
	}
	rb()
	(<-small)()
}

func TestTooBigRunsAlone(t *testing.T) {
	b := New(2, 1024)
	if n := b.Fits(8, 8192); n != 1 {
		t.Errorf("Fits(too big) = %d, want 1", n)
	}
	r := mustAcquire(t, b, 8, 8192)
	if c, m := b.Free(); c != 0 || m != 0 {
		t.Errorf("free while a too big request runs = %v, %d; want nothing", c, m)
	}
	ch := acquireLater(t, context.Background(), b, 0.5, 10)
	r()
	(<-ch)()
	if c, m := b.Free(); c != 2 || m != 1024 {
		t.Errorf("free at the end = %v, %d", c, m)
	}
}

func TestCancelledWaitTakesNothing(t *testing.T) {
	b := New(2, 2048)
	r1 := mustAcquire(t, b, 2, 1024)
	ctx, cancel := context.WithCancel(context.Background())
	big := acquireLater(t, ctx, b, 2, 1024)
	small := acquireLater(t, context.Background(), b, 0, 512) // fits, but waits behind big
	if len(small) != 0 {
		t.Fatal("small went before the request in front of it")
	}
	cancel()
	if _, ok := <-big; ok {
		t.Fatal("cancelled request was granted")
	}
	// The cancelled request no longer holds up the one behind it.
	rs := <-small
	r1()
	rs()
	if c, m := b.Free(); c != 2 || m != 2048 || b.Waiting() != 0 {
		t.Errorf("after cancel: free %v, %d, waiting %d", c, m, b.Waiting())
	}
	// A wait that ends with its ctx returns the ctx error.
	r2 := mustAcquire(t, b, 2, 2048)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel2()
	if _, err := b.Acquire(ctx2, 1, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Acquire past its deadline = %v, want DeadlineExceeded", err)
	}
	r2()
}

func TestReleaseTwiceGivesBackOnce(t *testing.T) {
	b := New(2, 2048)
	r := mustAcquire(t, b, 1, 1024)
	r()
	r()
	if c, m := b.Free(); c != 2 || m != 2048 {
		t.Errorf("free = %v, %d after a double release; want 2 and 2048", c, m)
	}
}

func TestFits(t *testing.T) {
	for _, c := range []struct {
		cpus  float64
		mb    int
		reqC  float64
		reqMB int
		want  int
	}{
		{12, 13000, 2, 2048, 6},   // CPUs and memory both allow 6
		{64, 230000, 2, 2048, 32}, // a big machine: 32 by CPUs
		{64, 16000, 2, 2048, 7},   // memory for 7
		{4, 64000, 1.5, 512, 2},   // 4 / 1.5 rounds down
		{2, 1024, 4, 4096, 1},     // too big: still 1
	} {
		if got := New(c.cpus, c.mb).Fits(c.reqC, c.reqMB); got != c.want {
			t.Errorf("New(%v, %d).Fits(%v, %d) = %d, want %d", c.cpus, c.mb, c.reqC, c.reqMB, got, c.want)
		}
	}
	// A request for nothing always fits.
	if got := New(4, 4000).Fits(0, 0); got < 1000 {
		t.Errorf("Fits(0, 0) = %d, want a large number", got)
	}
}

func TestForMachine(t *testing.T) {
	for _, c := range []struct {
		cpus, total int
		wantC       float64
		wantMB      int
	}{
		{12, 15147, 12, 15147 - 1514},
		{64, 262144, 64, 262144 - 26214},
		{2, 4096, 2, 4096 - 1024}, // at least 1 GB kept
		{1, 1200, 1, 512},         // never below 512 MB
		{0, 0, 1, 512},
	} {
		gc, gm := ForMachine(c.cpus, c.total).Size()
		if gc != c.wantC || gm != c.wantMB {
			t.Errorf("ForMachine(%d, %d) = %v CPUs, %d MB; want %v, %d", c.cpus, c.total, gc, gm, c.wantC, c.wantMB)
		}
	}
}

// Many goroutines asking for random amounts never get more than the
// budget between them, and all of them finish.
func TestNeverOverTheBudget(t *testing.T) {
	b := New(6, 6000)
	var usedCPU, usedMB, peakCPU, peakMB atomic.Int64
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(uint64(i), 1))
			c := float64(r.IntN(4000)) / 1000 // 0 to 4 CPUs
			m := r.IntN(4000)
			ctx := context.Background()
			if i%7 == 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, time.Duration(r.IntN(3))*time.Millisecond)
				defer cancel()
			}
			release, err := b.Acquire(ctx, c, m)
			if err != nil {
				return
			}
			mc, mm := milli(c), int64(m)
			nc, nm := usedCPU.Add(mc), usedMB.Add(mm)
			for p := peakCPU.Load(); nc > p && !peakCPU.CompareAndSwap(p, nc); p = peakCPU.Load() {
			}
			for p := peakMB.Load(); nm > p && !peakMB.CompareAndSwap(p, nm); p = peakMB.Load() {
			}
			time.Sleep(time.Duration(r.IntN(300)) * time.Microsecond)
			usedCPU.Add(-mc)
			usedMB.Add(-mm)
			release()
		})
	}
	wg.Wait()
	if peakCPU.Load() > 6000 || peakMB.Load() > 6000 {
		t.Errorf("peak use %d milli CPUs, %d MB; budget is 6000 and 6000", peakCPU.Load(), peakMB.Load())
	}
	if c, m := b.Free(); c != 6 || m != 6000 || b.Waiting() != 0 {
		t.Errorf("at the end: free %v, %d, waiting %d", c, m, b.Waiting())
	}
}

// When a waiting request is granted at the same moment its ctx ends,
// Acquire may see either first. If it returns the ctx error it must give
// the grant back, or the budget shrinks for good.
func TestGrantedAsCancelledIsGivenBack(t *testing.T) {
	b := New(1, 1024)
	for range 500 {
		hold := mustAcquire(t, b, 1, 1024)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan func(), 1)
		go func() {
			r, err := b.Acquire(ctx, 1, 1024)
			if err != nil {
				r = func() {}
			}
			done <- r
		}()
		waitFor(t, func() bool { return b.Waiting() == 1 })
		cancel()
		hold() // grants the waiter, unless it already gave up
		(<-done)()
		if c, m := b.Free(); c != 1 || m != 1024 {
			t.Fatalf("free = %v CPUs, %d MB after a grant raced a cancel; want 1 and 1024", c, m)
		}
	}
}
