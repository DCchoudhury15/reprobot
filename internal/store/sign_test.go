package store_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/sign"
	"github.com/DCchoudhury15/reprobot/internal/store"
	"github.com/DCchoudhury15/reprobot/internal/store/storetest"
)

// finishWith creates a report and completes its job with out.
func finishWith(t *testing.T, st *store.Store, dir string, out store.Outcome) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id, _, _, err := st.CreateReport(ctx, store.ReportInput{Project: "p", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	job, err := st.Claim(ctx, "w", time.Minute)
	if err != nil || job == nil || job.ReportID != id {
		t.Fatalf("Claim = %+v, %v", job, err)
	}
	if out.Result == nil {
		out.Result = &result.Result{State: result.NotReproduced}
	}
	if err := st.CompleteJob(ctx, job.ID, "w", out); err != nil {
		t.Fatal(err)
	}
	return id
}

func report(t *testing.T, st *store.Store, id uuid.UUID) *store.Report {
	t.Helper()
	r, err := st.GetReport(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type signCall struct{ payloadType, payload string }

// recordingSigner signs by writing the payload type and payload into the
// envelope, and remembers each call.
type recordingSigner struct {
	mu    sync.Mutex
	calls []signCall
}

func (r *recordingSigner) sign(payloadType string, payload []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, signCall{payloadType, string(payload)})
	return []byte("env " + payloadType + " " + string(payload)), nil
}

func TestSignPendingSignsTheStoredBytes(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()
	// The escaped NUL would be rewritten in jsonb; in the payload it must
	// stay byte for byte, as must the key order and spacing.
	payload := `{"z":1, "a":"x\u0000y"}`
	later := finishWith(t, st, "/d/later", store.Outcome{
		Payload: []byte(payload), FixPayload: []byte(`{"fix":1}`), BisectPayload: []byte(`{"bisect":2}`),
	})
	now := finishWith(t, st, "/d/now", store.Outcome{Envelope: []byte(`signed by the worker`)})
	plain := finishWith(t, st, "/d/plain", store.Outcome{})

	if r := report(t, st, later); !r.SignPending || r.Envelope != nil || r.FixEnvelope != nil {
		t.Fatalf("before signing: pending %v, envelope %q, fix envelope %q", r.SignPending, r.Envelope, r.FixEnvelope)
	}
	if report(t, st, now).SignPending || report(t, st, plain).SignPending {
		t.Fatal("a result with no payload is pending")
	}

	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	listening := make(chan struct{})
	heard := make(chan uuid.UUID, 4)
	go st.ListenDone(lctx, func() { close(listening) }, func(id uuid.UUID) { heard <- id })
	<-listening

	var rs recordingSigner
	n, err := st.SignPending(ctx, 10, rs.sign)
	if err != nil || n != 1 {
		t.Fatalf("SignPending = %d, %v, want 1", n, err)
	}
	want := []signCall{
		{sign.PayloadType, payload},
		{sign.FixPayloadType, `{"fix":1}`},
		{sign.BisectPayloadType, `{"bisect":2}`},
	}
	if len(rs.calls) != len(want) {
		t.Fatalf("signed %d payloads, want %d: %q", len(rs.calls), len(want), rs.calls)
	}
	for i := range want {
		if rs.calls[i] != want[i] {
			t.Errorf("payload %d signed as %q, want %q", i, rs.calls[i], want[i])
		}
	}
	r := report(t, st, later)
	if r.SignPending {
		t.Error("still pending after signing")
	}
	if string(r.Envelope) != "env "+sign.PayloadType+" "+payload ||
		string(r.FixEnvelope) != "env "+sign.FixPayloadType+` {"fix":1}` ||
		string(r.BisectEnvelope) != "env "+sign.BisectPayloadType+` {"bisect":2}` {
		t.Errorf("stored envelopes %q, %q, %q", r.Envelope, r.FixEnvelope, r.BisectEnvelope)
	}
	if got := string(report(t, st, now).Envelope); got != "signed by the worker" {
		t.Errorf("worker's own envelope became %q", got)
	}
	if report(t, st, plain).Envelope != nil {
		t.Error("a result left unsigned on purpose got signed")
	}
	select {
	case id := <-heard:
		if id != later {
			t.Errorf("heard %s, want the signed report %s", id, later)
		}
	case <-time.After(5 * time.Second):
		t.Error("signing was not announced to waiting requests")
	}

	if n, err := st.SignPending(ctx, 10, rs.sign); n != 0 || err != nil || len(rs.calls) != 3 {
		t.Errorf("second SignPending = %d, %v after %d calls, want nothing more to sign", n, err, len(rs.calls))
	}
}

func TestSignPendingKeepsThePayloadWhenSigningFails(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()
	id := finishWith(t, st, "/d/x", store.Outcome{Payload: []byte(`{}`), FixPayload: []byte(`{"fix":1}`)})
	boom := errors.New("key unavailable")
	calls := 0
	// The result part signs, the fix part fails: nothing may be stored.
	_, err := st.SignPending(ctx, 10, func(payloadType string, payload []byte) ([]byte, error) {
		calls++
		if payloadType == sign.FixPayloadType {
			return nil, boom
		}
		return []byte("env"), nil
	})
	if !errors.Is(err, boom) || calls != 2 {
		t.Fatalf("SignPending = %v after %d calls, want the signing error after 2", err, calls)
	}
	if r := report(t, st, id); !r.SignPending || r.Envelope != nil {
		t.Errorf("after a failed signing: pending %v, envelope %q; want it left for the next try", r.SignPending, r.Envelope)
	}
}

func TestSignPendingSkipsResultsAnotherSignerHolds(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()
	finishWith(t, st, "/d/x", store.Outcome{Payload: []byte(`{}`)})

	inside, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		_, err := st.SignPending(ctx, 10, func(string, []byte) ([]byte, error) {
			close(inside)
			<-release
			return []byte("env"), nil
		})
		first <- err
	}()
	select {
	case <-inside:
	case err := <-first:
		t.Fatalf("first signer returned %v without signing anything", err)
	case <-time.After(10 * time.Second):
		t.Fatal("first signer never started signing")
	}
	// The first signer holds the row. A second one must skip it, not wait.
	sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var rs recordingSigner
	n, err := st.SignPending(sctx, 10, rs.sign)
	close(release)
	if err != nil || n != 0 {
		t.Errorf("second signer = %d, %v while the first holds the row, want 0 at once", n, err)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

// Looking for results to sign must not read the signed ones. Without the
// partial index Postgres reads the whole results table.
func TestSignPendingReadsOnlyUnsignedResults(t *testing.T) {
	st := storetest.New(t)
	exec(t, st, `INSERT INTO reports (project, dir) SELECT 'p', '/d/' || g FROM generate_series(1, 30000) g`)
	exec(t, st, `INSERT INTO results (report_id, state, result, envelope)
		SELECT id, 'NOT_REPRODUCED', '{}', 'env' FROM reports`)
	exec(t, st, `UPDATE results SET envelope = NULL, payload = '{}' WHERE report_id = (SELECT report_id FROM results LIMIT 1)`)
	exec(t, st, `ANALYZE results`)
	if n := planBlocks(t, st, store.SignPendingSQL, 100); n > 30 {
		t.Errorf("looking for unsigned results read %d pages among 30000 signed ones, want at most 30", n)
	}
	var rs recordingSigner
	if n, err := st.SignPending(context.Background(), 100, rs.sign); n != 1 || err != nil {
		t.Errorf("SignPending = %d, %v, want the one unsigned result", n, err)
	}
}
