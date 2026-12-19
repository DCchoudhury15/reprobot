package store_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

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
