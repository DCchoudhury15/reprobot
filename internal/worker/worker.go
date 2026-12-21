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

// Queue is the part of the store a worker uses. *store.Store is one.
type Queue interface {
	Claim(ctx context.Context, workerID string, lease time.Duration) (*store.Job, error)
	Heartbeat(ctx context.Context, jobID int64, workerID string, lease time.Duration) error
	CompleteJob(ctx context.Context, jobID int64, workerID string, out store.Outcome) error
	Fail(ctx context.Context, jobID int64, workerID string, errText string) error
	ListenJobs(ctx context.Context, wake func()) error
}

// Worker runs up to Concurrency jobs at the same time. For each job it
// runs Run, keeps the lease alive with a heartbeat every Lease/3, and
// stores the result (CompleteJob) or the error (Fail). If the lease is
// lost, the run's context is cancelled and nothing is written.
//
// One loop per worker claims the jobs, and only while a job slot is free.
// When the queue is empty it waits for the poll interval, or until the
// store announces a new job (Store.ListenJobs): a new report starts at once
// instead of on the next poll. So an idle worker asks the database once
// per poll interval however many slots it has, and a new job wakes one
// claim per worker, not one per slot.
type Worker struct {
	Store        Queue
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
	// SignLater stores the exact JSON of every result for a Signer to sign
	// instead, so the key does not have to be on the machine that runs
	// reports. Not with SignKey.
	SignLater bool
	// Path finds the commits of a bisect; default runner.CommitPath.
	Path runner.PathFunc
	// Warm, when set, builds the fix commit of a fix check while the
	// report runs on its own commit (runner.Warm).
	Warm runner.WarmFunc

	wake wakeup
}

// wakeup lets the claiming loop wait until a new job is announced. It
// takes the channel before it looks for a job, so an announcement that
// comes while it looks is not missed.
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

// wake ends the current wait.
func (u *wakeup) wake() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.ch != nil {
		close(u.ch)
		u.ch = nil
	}
}

// Serve claims and runs jobs until ctx is cancelled and every running job
// has stopped. A job that is running when ctx is cancelled is cancelled too and
// recorded with Fail, so it is retried later.
func (w *Worker) Serve(ctx context.Context) error {
	if w.Store == nil || w.Run == nil {
		return errors.New("worker: Store and Run must be set")
	}
	if w.ProjectsDir == "" {
		return errors.New("worker: ProjectsDir must be set")
	}
	if w.SignKey != nil && w.SignLater {
		return errors.New("worker: SignKey and SignLater do not go together")
	}
	n := max(w.Concurrency, 1)
	id := w.ID
	if id == "" {
		host, _ := os.Hostname()
		id = fmt.Sprintf("%s-%d", host, os.Getpid())
	}
	// free holds the numbers of the free job slots. Each slot has its own
	// lease owner name, so the leases of two jobs in one process never
	// look the same.
	free := make(chan int, n)
	for i := range n {
		free <- i
	}
	var wg sync.WaitGroup
	wg.Go(func() { w.listen(ctx) })
	for {
		var slot int
		select {
		case <-ctx.Done():
		case slot = <-free:
		}
		if ctx.Err() != nil {
			break
		}
		owner := fmt.Sprintf("%s/%d", id, slot)
		job := w.next(ctx, owner)
		if job == nil {
			break
		}
		wg.Go(func() {
			defer func() { free <- slot }()
			w.process(ctx, owner, job)
		})
	}
	wg.Wait()
	return nil
}

// listen wakes the claiming loop whenever the store announces a new job,
// until ctx ends. When the connection fails it says so and listens again
// after listenRetry; the loop keeps polling meanwhile.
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

// next claims a job for owner. It waits while the queue is empty and
// returns nil only when ctx ends.
func (w *Worker) next(ctx context.Context, owner string) *store.Job {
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
		if job != nil {
			return job
		}
		idle(ctx, w.pollInterval(), woken)
	}
	return nil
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
		if err = w.seal(&out); err == nil {
			err = w.Store.CompleteJob(sctx, job.ID, owner, out)
		}
	}
	if err != nil {
		log.Error("store job outcome", "err", err)
	}
}

// seal signs every part of out with SignKey or, with SignLater, leaves
// the exact JSON of each part for the signer (store.SignPending).
func (w *Worker) seal(out *store.Outcome) error {
	var err error
	if out.Envelope, out.Payload, err = w.signed(sign.PayloadType, out.Result); err != nil {
		return err
	}
	if out.Fix != nil {
		if out.FixEnvelope, out.FixPayload, err = w.signed(sign.FixPayloadType, out.Fix); err != nil {
			return err
		}
	}
	if out.Bisect != nil {
		if out.BisectEnvelope, out.BisectPayload, err = w.signed(sign.BisectPayloadType, out.Bisect); err != nil {
			return err
		}
	}
	return nil
}

// signed returns v signed as payloadType with SignKey, or with SignLater
// the JSON to sign; nothing without either.
func (w *Worker) signed(payloadType string, v any) (envelope, payload []byte, err error) {
	if w.SignKey == nil && !w.SignLater {
		return nil, nil, nil
	}
	if payload, err = json.Marshal(v); err != nil {
		return nil, nil, err
	}
	if w.SignLater {
		return nil, payload, nil
	}
	envelope, err = json.Marshal(sign.SignAs(w.SignKey, payloadType, payload))
	return envelope, nil, err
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
