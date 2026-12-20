package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/store"
	"github.com/DCchoudhury15/reprobot/internal/store/storetest"
)

// planBlocks runs EXPLAIN ANALYZE on sql in a transaction that is rolled
// back, and returns the pages the whole plan read (shared hit + read).
func planBlocks(t *testing.T, st *store.Store, sql string, args ...any) int {
	t.Helper()
	ctx := context.Background()
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var raw []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+sql, args...).Scan(&raw); err != nil {
		t.Fatalf("explain: %v", err)
	}
	var plans []struct {
		Plan struct {
			Hit  int `json:"Shared Hit Blocks"`
			Read int `json:"Shared Read Blocks"`
		} `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &plans); err != nil || len(plans) != 1 {
		t.Fatalf("explain output %s: %v", raw, err)
	}
	return plans[0].Plan.Hit + plans[0].Plan.Read
}

// A claim must not read the finished jobs in front of the queue. Without
// the partial index Postgres walks the primary key from the oldest job,
// and the pages it reads grow with every job that ever finished.
func TestClaimDoesNotReadFinishedJobs(t *testing.T) {
	st := storetest.New(t)
	exec(t, st, `INSERT INTO reports (project, dir) SELECT 'p', '/d/' || g FROM generate_series(1, 30000) g`)
	// The 20000 oldest jobs are done, the 10000 newest are queued.
	exec(t, st, `INSERT INTO jobs (report_id, state)
		SELECT id, CASE WHEN n <= 20000 THEN 'done' ELSE 'queued' END
		FROM (SELECT id, row_number() OVER (ORDER BY created_at, dir) AS n FROM reports) r ORDER BY n`)
	exec(t, st, `ANALYZE jobs`)

	if n := planBlocks(t, st, store.ClaimSQL); n > 50 {
		t.Errorf("claim read %d pages with 20000 finished jobs in front of the queue, want at most 50", n)
	}
	job, err := st.Claim(context.Background(), "w", time.Minute)
	if err != nil || job == nil {
		t.Fatalf("Claim = %v, %v", job, err)
	}
	if first := count(t, st, `SELECT min(id) FROM jobs WHERE state = 'queued' OR id = $1`, job.ID); job.ID != int64(first) {
		t.Errorf("claimed job %d, want the oldest queued job %d", job.ID, first)
	}
}

// The duplicate lookup must read about as many pages for a crash reported
// 20000 times as for one reported twice: it walks one index in report
// order and stops at the limit. The old lookup joined every match to its
// report and read the reports of the whole project.
func TestDuplicatesReadOnlyWhatTheyReturn(t *testing.T) {
	st := storetest.New(t)
	// 20000 reports of one crash in project p, on two lines, and 20000
	// reports of other crashes in project q.
	exec(t, st, `INSERT INTO reports (project, dir, created_at)
		SELECT CASE WHEN g % 2 = 0 THEN 'p' ELSE 'q' END, '/d/' || g, now() - interval '1 second' * (40000 - g)
		FROM generate_series(1, 40000) g`)
	exec(t, st, `INSERT INTO results (report_id, state, signature, site, result, project, owner, report_created_at)
		SELECT id, 'REPRODUCED_AS_CLAIMED', CASE WHEN project = 'p' THEN 'sig' ELSE md5(dir) END,
			CASE WHEN length(dir) % 2 = 0 THEN 'line-1' ELSE 'line-2' END, '{}', project, owner, created_at
		FROM reports`)
	exec(t, st, `ANALYZE reports`)
	exec(t, st, `ANALYZE results`)

	if n := planBlocks(t, st, store.DuplicatesSQL, "p", "sig", uuid.Nil, "line-1", 100); n > 100 {
		t.Errorf("duplicate lookup read %d pages for a crash with 20000 reports, want at most 100", n)
	}
	// A reporter sees only its own reports: alice has none of the 20000.
	if n := planBlocks(t, st, store.DuplicatesByOwnerSQL, "p", "sig", uuid.Nil, "line-1", 100, "alice"); n > 100 {
		t.Errorf("duplicate lookup for one owner read %d pages for a crash with 20000 reports by others, want at most 100", n)
	}
	dups, related, err := st.Duplicates(context.Background(), "p", "sig", "line-1", uuid.Nil, nil)
	if err != nil || len(dups) != 100 || len(related) != 100 {
		t.Fatalf("Duplicates = %d dups, %d related, %v; want 100 and 100", len(dups), len(related), err)
	}
}

// A new job is announced once it is committed. A repeat of an idempotency
// key queues nothing, so it announces nothing.
func TestListenJobsHearsNewJobs(t *testing.T) {
	st := storetest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	woken := make(chan struct{}, 10)
	done := make(chan error, 1)
	go func() { done <- st.ListenJobs(ctx, func() { woken <- struct{}{} }) }()
	expect := func(what string, want bool) {
		t.Helper()
		select {
		case <-woken:
			if !want {
				t.Errorf("%s: woken, want no wake", what)
			}
		case <-time.After(500 * time.Millisecond):
			if want {
				t.Errorf("%s: no wake within 500 ms", what)
			}
		}
	}
	expect("listening", true) // once at the start, for jobs queued before
	in := store.ReportInput{Project: "p", Dir: "/d", Owner: "alice", IdempotencyKey: "k"}
	if _, _, created, err := st.CreateReport(context.Background(), in); err != nil || !created {
		t.Fatalf("CreateReport = %v, %v", created, err)
	}
	expect("new job", true)
	if _, _, created, err := st.CreateReport(context.Background(), in); err != nil || created {
		t.Fatalf("repeat CreateReport = %v, %v", created, err)
	}
	expect("repeat of the same key", false)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ListenJobs after cancel = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenJobs did not return after cancel")
	}
}

func TestListenDoneHearsFinishedJobs(t *testing.T) {
	st := storetest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	listening := make(chan struct{}, 10)
	finished := make(chan uuid.UUID, 10)
	done := make(chan error, 1)
	go func() {
		done <- st.ListenDone(ctx, func() { listening <- struct{}{} }, func(id uuid.UUID) { finished <- id })
	}()
	select {
	case <-listening:
	case <-time.After(5 * time.Second):
		t.Fatal("ListenDone did not start listening")
	}
	expect := func(what string, want uuid.UUID) {
		t.Helper()
		select {
		case got := <-finished:
			if got != want {
				t.Errorf("%s: heard report %s, want %s", what, got, want)
			}
		case <-time.After(500 * time.Millisecond):
			if want != uuid.Nil {
				t.Errorf("%s: heard nothing within 500 ms", what)
			}
		}
	}
	bg := context.Background()

	a, _ := newReport(t, st, "p")
	job := claimEventually(t, st, "w", time.Minute)
	if err := st.Complete(bg, job.ID, "w", &result.Result{State: result.NotReproduced}); err != nil {
		t.Fatal(err)
	}
	expect("completed job", a)

	b, bJob := newReport(t, st, "p")
	claimEventually(t, st, "w", time.Minute)
	if err := st.Fail(bg, bJob, "w", "boom"); err != nil {
		t.Fatal(err)
	}
	expect("failed job with attempts left", uuid.Nil)
	exec(t, st, "UPDATE jobs SET run_after = now(), max_attempts = 2 WHERE id = $1", bJob)
	claimEventually(t, st, "w", time.Minute)
	if err := st.Fail(bg, bJob, "w", "boom"); err != nil {
		t.Fatal(err)
	}
	expect("job failed for good", b)

	c, cJob := newReport(t, st, "p")
	exec(t, st, "UPDATE jobs SET max_attempts = 1 WHERE id = $1", cJob)
	claimEventually(t, st, "w", 50*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	if j, err := st.Claim(bg, "w2", time.Minute); err != nil || j != nil {
		t.Fatalf("Claim = %+v, %v; want no work", j, err)
	}
	expect("lease expired on the last attempt", c)

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ListenDone after cancel = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenDone did not return after cancel")
	}
}
