package runner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/sandbox"
)

// startedCount waits until log has started n helpers.
func startedCount(t *testing.T, h *helperLog, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.mu.Lock()
		got := len(h.started)
		h.mu.Unlock()
		if got == n {
			return
		}
		if got > n || time.Now().After(deadline) {
			t.Fatalf("%d helpers started, want %d", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestHelperPoolStartsAhead(t *testing.T) {
	ctx := context.Background()
	h := &helperLog{live: map[string]bool{}}
	p := newHelperPool(ctx, h.start, sandbox.Spec{Image: "helper"}, 3, 1)
	// Before any run asks: the first run's helper and the next one.
	startedCount(t, h, 2)
	_, stop1, err := p.get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// While run 1 goes, run 3's helper starts too: one per run, no more.
	startedCount(t, h, 3)
	stop1()
	for range 2 {
		_, stop, err := p.get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		stop()
	}
	startedCount(t, h, 3)
	// A run started again gets one more.
	_, stop, err := p.get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stop()
	startedCount(t, h, 4)
	p.close()
	if len(h.live) != 0 {
		t.Errorf("helpers still up: %v", h.live)
	}
	for _, s := range h.specs {
		if s.Image != "helper" {
			t.Errorf("helper spec %+v", s)
		}
	}
}

// Helpers no run took are stopped by close, also those that finish
// starting after close was called.
func TestHelperPoolCloseStopsUntaken(t *testing.T) {
	h := &helperLog{live: map[string]bool{}}
	slow := func(ctx context.Context, s sandbox.Spec) (string, func(), error) {
		time.Sleep(20 * time.Millisecond)
		return h.start(ctx, s)
	}
	p := newHelperPool(context.Background(), slow, sandbox.Spec{}, 5, 2)
	_, stop, err := p.get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p.close()
	h.mu.Lock()
	live := len(h.live)
	h.mu.Unlock()
	if live != 1 {
		t.Errorf("%d helpers up after close, want only the one a run took", live)
	}
	stop()
	if len(h.live) != 0 {
		t.Errorf("helpers still up: %v", h.live)
	}
}

func TestHelperPoolErrors(t *testing.T) {
	failing := func(context.Context, sandbox.Spec) (string, func(), error) {
		return "", nil, errors.New("no READY")
	}
	p := newHelperPool(context.Background(), failing, sandbox.Spec{}, 2, 1)
	if _, _, err := p.get(context.Background()); err == nil || err.Error() != "no READY" {
		t.Errorf("got %v", err)
	}
	p.close()

	// A cancelled run does not wait for a helper.
	blocked := func(ctx context.Context, _ sandbox.Spec) (string, func(), error) {
		<-ctx.Done()
		return "", nil, ctx.Err()
	}
	p = newHelperPool(context.Background(), blocked, sandbox.Spec{}, 2, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := p.get(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	p.close()
}
