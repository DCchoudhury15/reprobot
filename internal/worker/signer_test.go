package worker_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/runner"
	"github.com/DCchoudhury15/reprobot/internal/sign"
	"github.com/DCchoudhury15/reprobot/internal/store"
	"github.com/DCchoudhury15/reprobot/internal/store/storetest"
	"github.com/DCchoudhury15/reprobot/internal/worker"
)

// startSigner runs s until the test ends; stop ends it early.
func startSigner(t *testing.T, s *worker.Signer) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		if err := <-done; err != nil {
			t.Errorf("signer Serve: %v", err)
		}
	}
	t.Cleanup(stop)
	return stop
}

// checkSigned verifies the stored envelope of report id with pub and
// returns the signed result.
func checkSigned(t *testing.T, rep *store.Report, pub ed25519.PublicKey) result.Result {
	t.Helper()
	if rep.Envelope == nil {
		t.Fatal("no envelope stored")
	}
	env, err := sign.Decode(rep.Envelope)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := sign.Verify(env, pub)
	if err != nil {
		t.Fatalf("stored envelope does not verify: %v", err)
	}
	var got result.Result
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestSignLaterLeavesResultsForTheSigner(t *testing.T) {
	st := storetest.New(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// jsonb rewrites the NUL byte in the stored result; the signed result
	// must still have it, so the signer signs what the worker made.
	run := func(ctx context.Context, o runner.Options) (*result.Result, error) {
		return &result.Result{State: result.ReproducedAsClaimed, Runs: []result.RunOutcome{{Report: "bad\x00byte"}}}, nil
	}
	w := &worker.Worker{Store: st, Run: run, ProjectsDir: "/p", CacheDir: "/c",
		Lease: 10 * time.Second, PollInterval: 20 * time.Millisecond, SignLater: true}
	done := func(id uuid.UUID) *store.Report {
		t.Helper()
		waitFor(t, 10*time.Second, "job done", func() bool { return getReport(t, st, id).JobState == store.JobDone })
		return getReport(t, st, id)
	}

	first := newReport(t, st, "p", "/d/1")
	stopWorker := start(t, w)
	rep := done(first)
	if rep.Envelope != nil || !rep.SignPending {
		t.Fatalf("with SignLater the worker stored envelope %q, pending %v; want no envelope, pending", rep.Envelope, rep.SignPending)
	}

	// A long poll: the signer must sign what was left before it started
	// at once, and later results when it hears their jobs finish.
	startSigner(t, &worker.Signer{Store: st, Key: priv, PollInterval: time.Hour})
	waitFor(t, 10*time.Second, "first result signed", func() bool { return !getReport(t, st, first).SignPending })
	got := checkSigned(t, getReport(t, st, first), pub)
	if got.ReportID != first.String() || got.State != result.ReproducedAsClaimed || got.Runs[0].Report != "bad\x00byte" {
		t.Errorf("signed result: report %q state %s run report %q", got.ReportID, got.State, got.Runs[0].Report)
	}

	second := newReport(t, st, "p", "/d/2")
	done(second)
	waitFor(t, 10*time.Second, "second result signed", func() bool { return !getReport(t, st, second).SignPending })
	if got := checkSigned(t, getReport(t, st, second), pub); got.ReportID != second.String() {
		t.Errorf("second signed result names report %q", got.ReportID)
	}
	stopWorker()
}

func TestWorkerRefusesSignKeyWithSignLater(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	w := &worker.Worker{Store: storetest.New(t), Run: func(context.Context, runner.Options) (*result.Result, error) { return nil, nil },
		ProjectsDir: "/p", SignKey: priv, SignLater: true}
	// Without the check Serve would run until the context ends.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := w.Serve(ctx); err == nil {
		t.Error("Serve with SignKey and SignLater = nil, want an error")
	}
}

// fakeSignQueue counts SignPending calls and starts listening only when
// the test says so.
type fakeSignQueue struct {
	calls  chan struct{}
	listen chan struct{} // closed when ListenDone may start listening
}

func (f *fakeSignQueue) SignPending(ctx context.Context, limit int, signFn store.SignFunc) (int, error) {
	f.calls <- struct{}{}
	return 0, nil
}

func (f *fakeSignQueue) ListenDone(ctx context.Context, listening func(), done func(uuid.UUID)) error {
	select {
	case <-f.listen:
		listening()
	case <-ctx.Done():
		return ctx.Err()
	}
	<-ctx.Done()
	return ctx.Err()
}

// A job can finish after the signer's first look but before it listens;
// nobody announces it then. So the signer must look again once listening
// starts, not only at the next poll.
func TestSignerLooksAgainWhenListeningStarts(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSignQueue{calls: make(chan struct{}, 10), listen: make(chan struct{})}
	startSigner(t, &worker.Signer{Store: f, Key: priv, PollInterval: time.Hour})
	select {
	case <-f.calls:
	case <-time.After(5 * time.Second):
		t.Fatal("signer did not look at start")
	}
	close(f.listen)
	select {
	case <-f.calls:
	case <-time.After(5 * time.Second):
		t.Fatal("signer did not look again when listening started")
	}
}
