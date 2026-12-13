package runner

import (
	"context"
	"sync"

	"github.com/DCchoudhury15/reprobot/internal/sandbox"
)

// helperPool starts the helper containers of a check's runs ahead of
// time: a run takes a helper that is already starting or up, and the pool
// starts the next one right away, so a helper's start overlaps the run
// before it instead of coming in front of the next. It starts one helper
// per run, plus one for each run that is started again (see runOnce).
type helperPool struct {
	start func(ctx context.Context, s sandbox.Spec) (string, func(), error)
	spec  sandbox.Spec
	ctx   context.Context
	stop  context.CancelFunc
	ready chan startedHelper
	wg    sync.WaitGroup

	mu       sync.Mutex
	want     int // helpers the runs need, without restarts
	launched int
	taken    int
}

type startedHelper struct {
	name string
	stop func()
	err  error
}

// newHelperPool starts the first helpers: one for each run that goes at
// the same time, and one more.
func newHelperPool(ctx context.Context, start func(context.Context, sandbox.Spec) (string, func(), error), s sandbox.Spec, runs, par int) *helperPool {
	pctx, cancel := context.WithCancel(ctx)
	p := &helperPool{start: start, spec: s, ctx: pctx, stop: cancel, want: runs, ready: make(chan startedHelper)}
	p.mu.Lock()
	for range min(runs, max(par, 1)+1) {
		p.launch()
	}
	p.mu.Unlock()
	return p
}

// launch starts one helper in the background. p.mu is held.
func (p *helperPool) launch() {
	p.launched++
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		name, stop, err := p.start(p.ctx, p.spec)
		select {
		case p.ready <- startedHelper{name, stop, err}:
		case <-p.ctx.Done():
			if err == nil {
				stop()
			}
		}
	}()
}

// get returns a helper for one run; the run stops it. It starts another
// for a later run.
func (p *helperPool) get(ctx context.Context) (string, func(), error) {
	p.mu.Lock()
	if p.launched == p.taken {
		p.launch() // a run started again
	}
	p.taken++
	if p.launched < p.want {
		p.launch()
	}
	p.mu.Unlock()
	select {
	case h := <-p.ready:
		return h.name, h.stop, h.err
	case <-ctx.Done():
		return "", nil, ctx.Err()
	case <-p.ctx.Done():
		return "", nil, p.ctx.Err()
	}
}

// close stops the helpers no run took, and waits for those still
// starting.
func (p *helperPool) close() {
	p.stop()
	p.wg.Wait()
}
