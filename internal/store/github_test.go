package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/store"
	"github.com/DCchoudhury15/reprobot/internal/store/storetest"
)

var ghRef = store.GitHubRef{Installation: 52219614, Repo: "octo-org/tinyparse", GHSA: "GHSA-8f4m-hccc-8qph"}

// finishGitHubReport creates a GitHub report and completes its job.
func finishGitHubReport(t *testing.T, st *store.Store, ref store.GitHubRef, fix *result.FixCheck) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id, _, created, err := st.CreateReport(ctx, store.ReportInput{
		Project: "tinyparse", Dir: "/data/reports/" + ref.GHSA, IdempotencyKey: "github:" + ref.GHSA, GitHub: &ref,
	})
	if err != nil || !created {
		t.Fatalf("CreateReport: %v %v", created, err)
	}
	job, err := st.Claim(ctx, "w", time.Minute)
	if err != nil || job == nil || job.ReportID != id {
		t.Fatalf("Claim: %+v %v", job, err)
	}
	res := &result.Result{State: result.ReproducedAsClaimed, Reason: "crashed in 3 of 3 runs, as claimed", Crashed: 3}
	if err := st.CompleteJob(ctx, job.ID, "w", store.Outcome{Result: res, Fix: fix}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestGitHubCommentQueue(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()

	if c, err := st.ClaimGitHubComment(ctx, time.Minute); err != nil || c != nil {
		t.Fatalf("empty queue: %+v %v", c, err)
	}
	fix := &result.FixCheck{FixCommit: "v1.1", Fix: result.Fixed}
	id := finishGitHubReport(t, st, ghRef, fix)
	// A report that is not from GitHub, and a GitHub report still queued,
	// are never offered.
	newReport(t, st, "tinyparse")
	if _, _, _, err := st.CreateReport(ctx, store.ReportInput{
		Project: "tinyparse", Dir: "/d/queued", GitHub: &store.GitHubRef{Installation: 1, Repo: "a/b", GHSA: "GHSA-xxxx-xxxx-xxxx"},
	}); err != nil {
		t.Fatal(err)
	}
	c, err := st.ClaimGitHubComment(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %+v %v", c, err)
	}
	if c.ReportID != id || c.Ref != ghRef || c.Attempts != 1 || c.Result.State != result.ReproducedAsClaimed ||
		c.Fix == nil || c.Fix.Fix != result.Fixed {
		t.Errorf("claimed %+v", c)
	}
	// Held: nobody else gets it.
	if c2, err := st.ClaimGitHubComment(ctx, time.Minute); err != nil || c2 != nil {
		t.Errorf("held comment claimed again: %+v %v", c2, err)
	}

	// A failure makes it due again after the retry time.
	if err := st.GitHubCommentFailed(ctx, id, 0, "502 Bad Gateway"); err != nil {
		t.Fatal(err)
	}
	c, err = st.ClaimGitHubComment(ctx, time.Minute)
	if err != nil || c == nil || c.Attempts != 2 || c.Fix == nil {
		t.Fatalf("retry: %+v %v", c, err)
	}
	if got := count(t, st, "SELECT count(*) FROM reports WHERE github_comment_error = '502 Bad Gateway'"); got != 1 {
		t.Errorf("error not stored")
	}

	// Once posted it is done for good, even with its retry time passed.
	if err := st.GitHubCommented(ctx, id); err != nil {
		t.Fatal(err)
	}
	exec(t, st, "UPDATE reports SET github_comment_after = now() - interval '1 minute'")
	if c, err := st.ClaimGitHubComment(ctx, time.Minute); err != nil || c != nil {
		t.Errorf("posted comment offered again: %+v %v", c, err)
	}
}

func TestGitHubCommentGivesUp(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()
	id := finishGitHubReport(t, st, ghRef, nil)
	for i := 1; i <= store.MaxGitHubCommentAttempts; i++ {
		c, err := st.ClaimGitHubComment(ctx, time.Minute)
		if err != nil || c == nil || c.Attempts != i || c.Fix != nil {
			t.Fatalf("attempt %d: %+v %v", i, c, err)
		}
		if err := st.GitHubCommentFailed(ctx, id, 0, "down"); err != nil {
			t.Fatal(err)
		}
	}
	if c, err := st.ClaimGitHubComment(ctx, time.Minute); err != nil || c != nil {
		t.Errorf("offered after %d attempts: %+v %v", store.MaxGitHubCommentAttempts, c, err)
	}
	// Given up, it is no longer due, so it leaves the index of due
	// comments.
	if n := count(t, st, "SELECT count(*) FROM reports WHERE github_comment_after IS NOT NULL"); n != 0 {
		t.Errorf("%d comments still due after giving up", n)
	}
}

// Two notifiers never get the same comment.
func TestGitHubCommentClaimOnce(t *testing.T) {
	st := storetest.New(t)
	ctx := context.Background()
	refs := []store.GitHubRef{ghRef, {Installation: 1, Repo: "a/b", GHSA: "GHSA-xxxx-xxxx-xxxx"}, {Installation: 1, Repo: "a/b", GHSA: "GHSA-cccc-cccc-cccc"}}
	for _, r := range refs {
		finishGitHubReport(t, st, r, nil)
	}
	seen := make(chan uuid.UUID, 20)
	done := make(chan struct{})
	for range 6 {
		go func() {
			defer func() { done <- struct{}{} }()
			for {
				c, err := st.ClaimGitHubComment(ctx, time.Minute)
				if err != nil {
					t.Error(err)
					return
				}
				if c == nil {
					return
				}
				seen <- c.ReportID
			}
		}()
	}
	for range 6 {
		<-done
	}
	close(seen)
	got := map[uuid.UUID]int{}
	for id := range seen {
		got[id]++
	}
	if len(got) != 3 {
		t.Errorf("claimed %d reports, want 3", len(got))
	}
	for id, n := range got {
		if n != 1 {
			t.Errorf("report %s claimed %d times", id, n)
		}
	}
}

// The lookup of due comments must read a few pages however many reports
// there are. The old lookup joined the waiting reports to every result.
func TestGitHubCommentLookupReadsOnlyDueComments(t *testing.T) {
	st := storetest.New(t)
	// 30000 GitHub reports with their comment posted, 5000 whose job
	// failed for good (no result, never due), and 2 due now.
	exec(t, st, `INSERT INTO reports (project, dir, github_installation, github_repo, github_ghsa, github_commented_at)
		SELECT 'p', '/d', 1, 'o/r', 'GHSA-' || g, now() FROM generate_series(1, 30000) g`)
	exec(t, st, `INSERT INTO reports (project, dir, github_installation, github_repo, github_ghsa)
		SELECT 'p', '/d', 1, 'o/r', 'GHSA-f' || g FROM generate_series(1, 5000) g`)
	exec(t, st, `INSERT INTO reports (project, dir, github_installation, github_repo, github_ghsa, github_comment_after)
		SELECT 'p', '/d', 1, 'o/r', 'GHSA-d' || g, now() - g * interval '1 second' FROM generate_series(1, 2) g`)
	exec(t, st, `INSERT INTO results (report_id, state, result)
		SELECT id, 'NOT_REPRODUCED', '{}' FROM reports WHERE github_ghsa NOT LIKE 'GHSA-f%'`)
	exec(t, st, `ANALYZE reports`)
	exec(t, st, `ANALYZE results`)

	if n := planBlocks(t, st, store.ClaimCommentSQL, 60.0, store.MaxGitHubCommentAttempts); n > 60 {
		t.Errorf("claiming a comment read %d pages with 35000 GitHub reports and 2 due, want at most 60", n)
	}
	c, err := st.ClaimGitHubComment(context.Background(), time.Minute)
	if err != nil || c == nil || c.Ref.GHSA != "GHSA-d2" {
		t.Fatalf("Claim = %+v, %v; want GHSA-d2, due the longest", c, err)
	}
}

// Migration 0011 makes due the comments of reports that finished before
// it, keeps a retry time already set, and leaves out comments that are
// posted, given up, or whose job has not finished.
func TestGitHubDueMigration(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.MigrateTo(ctx, "0010_duplicate_lookup"); err != nil {
		t.Fatal(err)
	}
	exec(t, st, `INSERT INTO reports (id, project, dir, github_installation, github_repo, github_ghsa,
			github_comment_attempts, github_comment_after, github_commented_at) VALUES
		('00000000-0000-0000-0000-00000000000a', 'p', '/d', 1, 'o/r', 'GHSA-a', 0, NULL, NULL),
		('00000000-0000-0000-0000-00000000000b', 'p', '/d', 1, 'o/r', 'GHSA-b', 2, now() + interval '1 hour', NULL),
		('00000000-0000-0000-0000-00000000000c', 'p', '/d', 1, 'o/r', 'GHSA-c', 8, now() - interval '1 hour', NULL),
		('00000000-0000-0000-0000-00000000000d', 'p', '/d', 1, 'o/r', 'GHSA-d', 1, NULL, now()),
		('00000000-0000-0000-0000-00000000000e', 'p', '/d', 1, 'o/r', 'GHSA-e', 0, NULL, NULL),
		('00000000-0000-0000-0000-00000000000f', 'p', '/d', NULL, NULL, NULL, 0, NULL, NULL)`)
	exec(t, st, `INSERT INTO results (report_id, state, result, created_at)
		SELECT id, 'NOT_REPRODUCED', '{}', '2026-01-02T03:04:05Z' FROM reports WHERE id::text NOT LIKE '%e'`)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ id, want string }{
		{"a", "2026-01-02 03:04:05+00"}, // finished: due from when it finished
		{"b", "later"},                  // a retry time already set stays
		{"c", "none"},                   // out of attempts
		{"d", "none"},                   // posted
		{"e", "none"},                   // job not finished
		{"f", "none"},                   // not from GitHub
	} {
		var got string
		err := st.Pool().QueryRow(ctx, `
			SELECT CASE WHEN github_comment_after IS NULL THEN 'none'
				WHEN github_comment_after > now() THEN 'later'
				ELSE to_char(github_comment_after AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS') || '+00' END
			FROM reports WHERE id = $1`, "00000000-0000-0000-0000-00000000000"+c.id).Scan(&got)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("report %s: comment due %s, want %s", c.id, got, c.want)
		}
	}
	got, err := st.ClaimGitHubComment(ctx, time.Minute)
	if err != nil || got == nil || got.Ref.GHSA != "GHSA-a" {
		t.Errorf("Claim after migrating = %+v, %v; want GHSA-a", got, err)
	}
}
