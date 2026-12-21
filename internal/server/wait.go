package server

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/DCchoudhury15/reprobot/internal/store"
)

// MaxWait is the longest a request may wait for a report to finish
// (?wait=SECONDS). It stays under the server's write timeout of a minute.
const MaxWait = 50 * time.Second

// listenRetry is the pause before Listen tries again after its database
// connection failed.
const listenRetry = 5 * time.Second

// recheckEvery is how often a waiting request looks at its report while
// the server does not hear finished jobs from the database: before Listen
// runs, while it reconnects, or behind a pooler that drops notifications.
const recheckEvery = 2 * time.Second

// Listen hears finished jobs from the database and ends the waits for
// them, until ctx ends. Without it a waiting request looks at its report
// every two seconds instead. When ctx ends, every waiting request gets its
// report as it is then, and new requests do not wait, so a server that
// shuts down is not held up by them.
func (s *Server) Listen(ctx context.Context) {
	for {
		err := s.Store.ListenDone(ctx, func() { s.waits.setLive(true) }, s.waits.done)
		s.waits.setLive(false)
		if ctx.Err() != nil {
			s.waits.stop()
			return
		}
		slog.Warn("listen for finished jobs; waiting requests look every few seconds until it works again", "err", err, "retry", listenRetry)
		sleep(ctx, listenRetry)
	}
}

// waitParam reads ?wait=SECONDS: a whole number, at least 0. More than
// MaxWait waits MaxWait.
func waitParam(r *http.Request) (time.Duration, error) {
	raw := r.URL.Query().Get("wait")
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, badRequest("wait must be a whole number of seconds, 0 or more")
	}
	return min(time.Duration(n)*time.Second, MaxWait), nil
}

// finished reports whether a job in this state will not change any more.
func finished(state string) bool {
	return state != store.JobQueued && state != store.JobRunning
}

// ready reports whether a wait for v is over: its job is finished and its
// result is not waiting for the signer.
func ready(v *reportView) bool {
	return finished(v.State) && !v.SignPending
}

// waitReport is loadReport that first waits up to wait for the report's
// job to finish (and its result to be signed, with worker --sign-later). A report the caller may not read is nil at once, as in
// loadReport.
func (s *Server) waitReport(ctx context.Context, rawID string, wait time.Duration) (*reportView, error) {
	id, err := uuid.Parse(rawID)
	if wait <= 0 || err != nil || s.waits.isStopped() {
		return s.loadReport(ctx, rawID)
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		// Register first, so a job that finishes while the report loads
		// still ends this wait.
		ch, release := s.waits.add(id)
		v, err := s.loadReport(ctx, rawID)
		if err != nil || v == nil || ready(v) {
			release()
			return v, err
		}
		var recheck <-chan time.Time
		var t *time.Timer
		if !s.waits.isLive() {
			t = time.NewTimer(recheckEvery)
			recheck = t.C
		}
		expired := false
		select {
		case <-ctx.Done():
		case <-deadline.C:
			expired = true
		case <-ch:
		case <-recheck:
		}
		if t != nil {
			t.Stop()
		}
		release()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if expired || s.waits.isStopped() {
			return s.loadReport(ctx, rawID)
		}
	}
}

// waiters holds the requests that wait for reports to finish.
type waiters struct {
	mu      sync.Mutex
	m       map[uuid.UUID]*waitEntry
	live    bool // finished jobs are heard from the database
	stopped bool // the server shuts down: nobody waits any more
}

type waitEntry struct {
	ch chan struct{} // closed when the report's job finishes
	n  int           // requests waiting on ch
}

// add registers a wait for report id. ch is closed when its job finishes,
// or when every wait must look again. Call release when done waiting.
func (w *waiters) add(id uuid.UUID) (ch <-chan struct{}, release func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.m == nil {
		w.m = map[uuid.UUID]*waitEntry{}
	}
	e := w.m[id]
	if e == nil {
		e = &waitEntry{ch: make(chan struct{})}
		w.m[id] = e
	}
	e.n++
	var once sync.Once
	return e.ch, func() {
		once.Do(func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			if e.n--; e.n == 0 && w.m[id] == e {
				delete(w.m, id)
			}
		})
	}
}

// done ends the waits for report id.
func (w *waiters) done(id uuid.UUID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e := w.m[id]; e != nil {
		close(e.ch)
		delete(w.m, id)
	}
}

// setLive records whether finished jobs are heard. Either way every wait
// looks at its report again: one may have finished while nothing was
// heard, and without notifications the waits must look on their own.
func (w *waiters) setLive(live bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.live = live
	w.wakeAll()
}

// stop ends every wait, now and later.
func (w *waiters) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = true
	w.wakeAll()
}

// wakeAll ends the current waits. w.mu must be held.
func (w *waiters) wakeAll() {
	for id, e := range w.m {
		close(e.ch)
		delete(w.m, id)
	}
}

func (w *waiters) isLive() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.live
}

func (w *waiters) isStopped() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stopped
}

// waiting is the number of reports with waiting requests, for tests.
func (w *waiters) waiting() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.m)
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
