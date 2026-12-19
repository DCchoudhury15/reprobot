// Package worker takes jobs from the store queue and runs them.
package worker

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/runner"
	"github.com/DCchoudhury15/reprobot/internal/sign"
	"github.com/DCchoudhury15/reprobot/internal/store"
)

// RunFunc checks one reproducer. runner.Run has this type.
type RunFunc func(ctx context.Context, o runner.Options) (*result.Result, error)

// Defaults for zero fields of Worker.
const (
	DefaultLease        = 5 * time.Minute
	DefaultPollInterval = time.Second
)

// listenRetry is the pause before the worker listens for new jobs again
// after its connection failed. Polling goes on in the meantime.
const listenRetry = 5 * time.Second

// storeTimeout bounds Complete and Fail calls, which still run after the
// worker context is cancelled.
const storeTimeout = 30 * time.Second

// Worker runs Concurrency loops. Each loop claims a job, runs it with Run,
// keeps the lease alive with a heartbeat every Lease/3, and stores the
// result (Complete) or the error (Fail). If the lease is lost, the run's
// context is cancelled and nothing is written.
//
// A loop that finds no job waits for the poll interval, or until the store
// announces a new job (Store.ListenJobs): a new report starts at once
// instead of on the next poll.
type Worker struct {
	Store        *store.Store
	Run          RunFunc
	ProjectsDir  string // holds <project>.yaml files
	CacheDir     string
	Concurrency  int           // default 1
	Parallel     int           // runner.Options.Parallel for every job
	Lease        time.Duration // default DefaultLease
	PollInterval time.Duration // wait when the queue is empty; default DefaultPollInterval
	ID           string        // lease owner prefix; default hostname-pid
	// SignKey, when set, signs every result; the envelope is stored with
	// it. Results are signed with their report id set, so a signed verdict
	// names the report it is for.
	SignKey ed25519.PrivateKey
	// Path finds the commits of a bisect; default runner.CommitPath.
	Path runner.PathFunc
	// Warm, when set, builds the fix commit of a fix check while the
	// report runs on its own commit (runner.Warm).
	Warm runner.WarmFunc

	wake wakeup
}

// wakeup lets idle loops wait until a new job is announced. A loop takes
// the channel before it looks for a job, so an announcement that comes
// while it looks is not missed.
type wakeup struct {
	mu sync.Mutex
	ch chan struct{}
}

// wait returns a channel that is closed at the next wake.
func (u *wakeup) wait() <-chan struct{} {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.ch == nil {
		u.ch = make(chan struct{})
	}
	return u.ch
}

// wake wakes every waiting loop.
func (u *wakeup) wake() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.ch != nil {
		close(u.ch)
		u.ch = nil
	}
}

// Serve runs the loops until ctx is cancelled and all of them have
// stopped. A job that is running when ctx is cancelled is cancelled too and
// recorded with Fail, so it is retried later.
func (w *Worker) Serve(ctx context.Context) error {
	if w.Store == nil || w.Run == nil {
		return errors.New("worker: Store and Run must be set")
	}
	if w.ProjectsDir == "" {
		return errors.New("worker: ProjectsDir must be set")
	}
	n := max(w.Concurrency, 1)
	id := w.ID
	if id == "" {
		host, _ := os.Hostname()
		id = fmt.Sprintf("%s-%d", host, os.Getpid())
	}
	var wg sync.WaitGroup
	wg.Go(func() { w.listen(ctx) })
	for i := range n {
		// Each loop has its own owner name, so leases of two loops in one
		// process never look the same.
		owner := fmt.Sprintf("%s/%d", id, i)
		wg.Go(func() { w.loop(ctx, owner) })
	}
	wg.Wait()
	return nil
}

// listen wakes the idle loops whenever the store announces a new job,
// until ctx ends. When the connection fails it says so and listens again
// after listenRetry; the loops keep polling meanwhile.
func (w *Worker) listen(ctx context.Context) {
	for {
		err := w.Store.ListenJobs(ctx, w.wake.wake)
		if ctx.Err() != nil {
			return
		}
		slog.Warn("listen for new jobs; polling only until it works again", "err", err, "retry", listenRetry)
		sleep(ctx, listenRetry)
	}
}

func (w *Worker) lease() time.Duration {
	if w.Lease > 0 {
		return w.Lease
	}
	return DefaultLease
}

func (w *Worker) pollInterval() time.Duration {
	if w.PollInterval > 0 {
		return w.PollInterval
	}
	return DefaultPollInterval
}

func (w *Worker) loop(ctx context.Context, owner string) {
	for ctx.Err() == nil {
		woken := w.wake.wait()
		job, err := w.Store.Claim(ctx, owner, w.lease())
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("claim job", "worker", owner, "err", err)
			}
			sleep(ctx, w.pollInterval())
			continue
		}
		if job == nil {
			idle(ctx, w.pollInterval(), woken)
			continue
		}
		w.process(ctx, owner, job)
	}
}

// idle waits for d, a wake, or the end of ctx.
func idle(ctx context.Context, d time.Duration, woken <-chan struct{}) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-woken:
	case <-t.C:
	}
}

func (w *Worker) process(ctx context.Context, owner string, job *store.Job) {
	log := slog.With("worker", owner, "job", job.ID, "report", job.ReportID, "attempt", job.Attempts)
	log.Info("job started")

	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		w.heartbeat(runCtx, cancel, owner, job.ID)
	}()

	opts := runner.Options{
		ProjectPath: filepath.Join(w.ProjectsDir, job.Project+".yaml"),
		ReproPath:   filepath.Join(job.Dir, "repro.yaml"),
		CacheDir:    w.CacheDir,
		Parallel:    w.Parallel,
	}
	stopWarm := func() {}
	if job.FixCommit != "" && w.Warm != nil {
		fo := opts
		fo.Commit = job.FixCommit
		stopWarm = w.Warm(runCtx, fo)
	}
	res, err := w.Run(runCtx, opts)
	// A fix check runs in the same job and lease. If the fix run fails,
	// the whole job is retried; the report run is cheap again thanks to
	// the build cache.
	var fix *result.FixCheck
	if err == nil && res != nil && job.FixCommit != "" {
		fix, err = runner.CheckFix(runCtx, w.Run, opts, res, job.FixCommit)
	}
	stopWarm()
	// A bisect also runs in the same job; the heartbeat keeps the lease
	// for as long as it takes. Builds are cached per commit, so a retry
	// runs again quickly up to where it stopped.
	var bisect *result.Bisect
	if err == nil && res != nil && job.GoodCommit != "" {
		path := w.Path
		if path == nil {
			path = runner.CommitPath
		}
		bisect, err = runner.Bisect(runCtx, w.Run, path, w.Warm, opts, res, job.GoodCommit)
	}
	leaseLost := errors.Is(context.Cause(runCtx), store.ErrLeaseLost)
	cancel(nil)
	<-hbDone
	if leaseLost {
		log.Warn("lease lost, result dropped")
		return
	}

	sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer scancel()
	switch {
	case err != nil:
		msg := err.Error()
		if ctx.Err() != nil {
			msg = "worker stopped during the run: " + msg
		}
		log.Warn("job failed", "err", msg)
		err = w.Store.Fail(sctx, job.ID, owner, msg)
	case res == nil:
		log.Warn("job failed", "err", "runner returned no result")
		err = w.Store.Fail(sctx, job.ID, owner, "runner returned no result")
	default:
		res.ReportID = job.ReportID.String()
		out := store.Outcome{Result: res, Fix: fix, Bisect: bisect}
		attrs := []any{"state", res.State}
		if fix != nil {
			fix.ReportID = res.ReportID
			if fix.FixRun != nil {
				fix.FixRun.ReportID = res.ReportID
			}
			attrs = append(attrs, "fix", fix.Fix)
		}
		if bisect != nil {
			bisect.ReportID = res.ReportID
			attrs = append(attrs, "bisect", bisect.Bisect)
		}
		log.Info("job done", attrs...)
		if out.Envelope, err = w.envelope(sign.PayloadType, res); err == nil && fix != nil {
			out.FixEnvelope, err = w.envelope(sign.FixPayloadType, fix)
		}
		if err == nil && bisect != nil {
			out.BisectEnvelope, err = w.envelope(sign.BisectPayloadType, bisect)
		}
		if err == nil {
			err = w.Store.CompleteJob(sctx, job.ID, owner, out)
		}
	}
	if err != nil {
		log.Error("store job outcome", "err", err)
	}
}

// envelope returns v signed as payloadType, or nil without a SignKey.
func (w *Worker) envelope(payloadType string, v any) ([]byte, error) {
	if w.SignKey == nil {
		return nil, nil
	}
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(sign.SignAs(w.SignKey, payloadType, payload))
}

// heartbeat extends the lease every Lease/3 until ctx ends. When the lease
// is lost it cancels the run with ErrLeaseLost as the cause.
func (w *Worker) heartbeat(ctx context.Context, cancel context.CancelCauseFunc, owner string, jobID int64) {
	t := time.NewTicker(w.lease() / 3)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		err := w.Store.Heartbeat(ctx, jobID, owner, w.lease())
		if errors.Is(err, store.ErrLeaseLost) {
			cancel(store.ErrLeaseLost)
			return
		}
		if err != nil && ctx.Err() == nil {
			slog.Warn("heartbeat", "worker", owner, "job", jobID, "err", err)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
