// Package store keeps reports, the job queue and results in Postgres.
//
// Jobs are handed out with leases. A worker claims a job, extends the lease
// with Heartbeat while it runs, and ends with Complete or Fail. Complete,
// Fail and Heartbeat only work while the caller still owns the lease, so a
// worker whose lease expired and was taken over cannot write a result.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DCchoudhury15/reprobot/internal/result"
)

// Job states.
const (
	JobQueued  = "queued"
	JobRunning = "running"
	JobDone    = "done"
	JobFailed  = "failed"
)

var (
	// ErrLeaseLost means the job is not running under this worker's lease
	// any more (it expired and another worker took it, or it already ended).
	ErrLeaseLost = errors.New("store: lease lost")
	// ErrNotFound means there is no report with that id.
	ErrNotFound = errors.New("store: not found")
)

// RateLimitError means the owner already sent MaxPerHour reports in the
// last hour.
type RateLimitError struct {
	RetryAfter time.Duration // until the oldest of them leaves the window
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("store: too many reports, retry in %s", e.RetryAfter.Round(time.Second))
}

// rateLockClass is the first key of the per-owner advisory lock that makes
// the rate limit exact. Two-key advisory locks do not share keys with the
// one-key lock Migrate takes.
const rateLockClass int32 = 0x7262 // "rb"

// maxBackoff caps the wait before a failed job is tried again.
const maxBackoff = 5 * time.Minute

// maxErrorBytes caps the stored error text.
const maxErrorBytes = 4000

// Store is a Postgres-backed store. It is safe for concurrent use.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to Postgres and checks the connection. It does not run
// migrations; call Migrate for that.
func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

// Close closes all connections.
func (s *Store) Close() { s.pool.Close() }

// Ping checks that the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Pool returns the connection pool, for tests and admin tools.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// ReportInput is a new report. The files already sit in Dir.
type ReportInput struct {
	ID             uuid.UUID // uuid.Nil lets the database pick one
	Project        string
	Reporter       string // optional
	Owner          string // token that submitted it; optional
	IdempotencyKey string // optional, unique per Owner
	ReproHash      string // optional
	Dir            string // directory with repro.yaml and the reporter files
	// FixCommit, when set, asks for a fix check: the worker also runs the
	// report on this commit. Optional.
	FixCommit string
	// GoodCommit, when set, asks for a bisect: the worker also looks for
	// the first commit with the crash after this one. Optional.
	GoodCommit string
	// MaxPerHour, when above 0 and Owner is set, caps the reports Owner
	// may create in any hour. A repeat of an existing IdempotencyKey does
	// not count.
	MaxPerHour int
	// GitHub, when set, is the private vulnerability report this report
	// came from. Its verdict is then posted back as a comment.
	GitHub *GitHubRef
}

// GitHubRef names a repository security advisory.
type GitHubRef struct {
	Installation int64
	Repo         string // owner/name
	GHSA         string
}

// CreateReport stores a report and queues one job for it, in one
// transaction. If IdempotencyKey is set and a report with that key already
// exists for the same Owner, it returns the existing ids with created=false
// and writes nothing. Past MaxPerHour it returns a *RateLimitError.
func (s *Store) CreateReport(ctx context.Context, in ReportInput) (reportID uuid.UUID, jobID int64, created bool, err error) {
	var idArg any
	if in.ID != uuid.Nil {
		idArg = in.ID
	}
	var gh struct {
		installation any
		repo, ghsa   any
	}
	if in.GitHub != nil {
		gh.installation, gh.repo, gh.ghsa = in.GitHub.Installation, in.GitHub.Repo, in.GitHub.GHSA
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, 0, false, err
	}
	defer tx.Rollback(ctx)
	limited := in.Owner != "" && in.MaxPerHour > 0
	if limited {
		// Held until commit, so two requests of one owner count one after
		// the other and cannot both slip under the limit.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2))", rateLockClass, in.Owner); err != nil {
			return uuid.Nil, 0, false, err
		}
	}

	// ON CONFLICT DO NOTHING also covers two requests with the same key at
	// the same time: the second insert waits for the first transaction and
	// then inserts nothing.
	err = tx.QueryRow(ctx, `
		INSERT INTO reports (id, project, reporter, idempotency_key, repro_hash, dir, owner, fix_commit,
			github_installation, github_repo, github_ghsa, good_commit)
		VALUES (coalesce($1::uuid, gen_random_uuid()), $2, nullif($3, ''), nullif($4, ''), nullif($5, ''), $6, nullif($7, ''), nullif($8, ''),
			$9, $10, $11, nullif($12, ''))
		ON CONFLICT ((coalesce(owner, '')), idempotency_key) DO NOTHING
		RETURNING id`,
		idArg, in.Project, in.Reporter, in.IdempotencyKey, in.ReproHash, in.Dir, in.Owner, in.FixCommit,
		gh.installation, gh.repo, gh.ghsa, in.GoodCommit,
	).Scan(&reportID)
	if errors.Is(err, pgx.ErrNoRows) {
		tx.Rollback(ctx)
		err = s.pool.QueryRow(ctx, `
			SELECT r.id, j.id FROM reports r JOIN jobs j ON j.report_id = r.id
			WHERE r.idempotency_key = $1 AND coalesce(r.owner, '') = $2
			ORDER BY j.id LIMIT 1`, in.IdempotencyKey, in.Owner,
		).Scan(&reportID, &jobID)
		if err != nil {
			return uuid.Nil, 0, false, fmt.Errorf("find report by idempotency key: %w", err)
		}
		return reportID, jobID, false, nil
	}
	if err != nil {
		return uuid.Nil, 0, false, err
	}
	if limited {
		// The count includes the new report, which rollback removes.
		if err := recentLimit(ctx, tx, in.Owner, in.MaxPerHour+1); err != nil {
			return uuid.Nil, 0, false, err
		}
	}
	if err := tx.QueryRow(ctx,
		"INSERT INTO jobs (report_id) VALUES ($1) RETURNING id", reportID,
	).Scan(&jobID); err != nil {
		return uuid.Nil, 0, false, err
	}
	// Delivered at commit, so a woken worker finds the job.
	if _, err := tx.Exec(ctx, "SELECT pg_notify($1, '')", jobsChannel); err != nil {
		return uuid.Nil, 0, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, 0, false, err
	}
	return reportID, jobID, true, nil
}

// jobsChannel is the Postgres notification channel that hears of every
// new job.
const jobsChannel = "reprobot_jobs"

// doneChannel is the Postgres notification channel that hears of every
// finished job: done, or failed for good. The payload is the report id.
const doneChannel = "reprobot_done"

// ListenJobs calls wake each time a new job is queued, until ctx ends or
// the connection fails; it returns the reason. It uses a connection of its
// own, outside the pool, and calls wake once as soon as it listens, for
// jobs that came in before. Jobs that become runnable later (a retry after
// its backoff, an expired lease) are not announced: workers still poll for
// those.
func (s *Store) ListenJobs(ctx context.Context, wake func()) error {
	return s.listen(ctx, jobsChannel, wake, func(string) { wake() })
}

// ListenDone calls done with the report id each time a job finishes (done,
// or failed for good), until ctx ends or the connection fails; it returns
// the reason. It uses a connection of its own, outside the pool. It calls
// listening once as soon as it listens: a job may have finished before,
// so a caller checks again then what it waits for.
func (s *Store) ListenDone(ctx context.Context, listening func(), done func(reportID uuid.UUID)) error {
	return s.listen(ctx, doneChannel, listening, func(payload string) {
		if id, err := uuid.Parse(payload); err == nil {
			done(id)
		}
	})
}

// listen calls ready once it listens on channel, then got with the payload
// of each notification, until ctx ends or the connection fails.
func (s *Store) listen(ctx context.Context, channel string, ready func(), got func(payload string)) error {
	conn, err := pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		conn.Close(cctx)
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+channel); err != nil {
		return err
	}
	ready()
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		got(n.Payload)
	}
}

// notifyDone announces in tx that the job of reportID finished. Postgres
// delivers it at commit, so a listener that reads the report sees the
// outcome.
func notifyDone(ctx context.Context, tx pgx.Tx, reportID uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT pg_notify($1, $2)", doneChannel, reportID.String())
	return err
}

// Job is a claimed job.
type Job struct {
	ID             int64
	ReportID       uuid.UUID
	Project        string
	Dir            string
	FixCommit      string // empty when the report asks for no fix check
	GoodCommit     string // empty when the report asks for no bisect
	Attempts       int    // including this one
	MaxAttempts    int
	LeaseExpiresAt time.Time
}

// Claim leases the oldest runnable job to workerID: a queued job whose
// run_after has passed, or a running job whose lease expired. A job with an
// expired lease that already used all its attempts is marked failed instead.
// Claim returns nil, nil when there is no work.
func (s *Store) Claim(ctx context.Context, workerID string, lease time.Duration) (*Job, error) {
	if workerID == "" {
		return nil, errors.New("store: empty worker id")
	}
	if lease <= 0 {
		return nil, errors.New("store: lease must be positive")
	}
	for {
		job, again, err := s.claimOnce(ctx, workerID, lease)
		if err != nil || !again {
			return job, err
		}
	}
}

// claimSQL picks the oldest job that can run. The first condition matches
// the partial index jobs_active_id_idx, so the scan never reads finished
// jobs.
const claimSQL = `
		SELECT id, state, attempts, max_attempts FROM jobs
		WHERE state IN ('queued', 'running')
		  AND ((state = 'queued' AND run_after <= now())
		    OR (state = 'running' AND lease_expires_at < now()))
		ORDER BY id
		LIMIT 1
		FOR UPDATE SKIP LOCKED`

// claimOnce looks at one candidate job. again is true when it marked a job
// failed and the caller should look for another one.
func (s *Store) claimOnce(ctx context.Context, workerID string, lease time.Duration) (job *Job, again bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)

	var (
		id                    int64
		state                 string
		attempts, maxAttempts int
	)
	err = tx.QueryRow(ctx, claimSQL).Scan(&id, &state, &attempts, &maxAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	if state == JobRunning && attempts >= maxAttempts {
		var reportID uuid.UUID
		if err := tx.QueryRow(ctx, `
			UPDATE jobs SET state = 'failed',
				last_error = 'lease of ' || coalesce(lease_owner, '') || ' expired on the last attempt',
				lease_expires_at = NULL, updated_at = now()
			WHERE id = $1
			RETURNING report_id`, id).Scan(&reportID); err != nil {
			return nil, false, err
		}
		if err := notifyDone(ctx, tx, reportID); err != nil {
			return nil, false, err
		}
		return nil, true, tx.Commit(ctx)
	}

	j := &Job{}
	err = tx.QueryRow(ctx, `
		UPDATE jobs j SET
			last_error = CASE WHEN j.state = 'running'
				THEN 'lease of ' || coalesce(j.lease_owner, '') || ' expired'
				ELSE j.last_error END,
			state = 'running',
			attempts = j.attempts + 1,
			lease_owner = $2,
			lease_expires_at = now() + make_interval(secs => $3),
			updated_at = now()
		FROM reports r
		WHERE j.id = $1 AND r.id = j.report_id
		RETURNING j.id, j.report_id, r.project, r.dir, coalesce(r.fix_commit, ''), coalesce(r.good_commit, ''), j.attempts, j.max_attempts, j.lease_expires_at`,
		id, workerID, lease.Seconds(),
	).Scan(&j.ID, &j.ReportID, &j.Project, &j.Dir, &j.FixCommit, &j.GoodCommit, &j.Attempts, &j.MaxAttempts, &j.LeaseExpiresAt)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return j, false, nil
}

// Heartbeat extends the lease of a running job by lease from now. It returns
// ErrLeaseLost if workerID does not hold the lease any more.
func (s *Store) Heartbeat(ctx context.Context, jobID int64, workerID string, lease time.Duration) error {
	if lease <= 0 {
		return errors.New("store: lease must be positive")
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE jobs SET lease_expires_at = now() + make_interval(secs => $3), updated_at = now()
		WHERE id = $1 AND lease_owner = $2 AND state = 'running'`,
		jobID, workerID, lease.Seconds())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// Complete stores the result and marks the job done, in one transaction.
// It returns ErrLeaseLost and writes nothing if workerID does not hold the
// lease.
func (s *Store) Complete(ctx context.Context, jobID int64, workerID string, res *result.Result) error {
	return s.CompleteSigned(ctx, jobID, workerID, res, nil)
}

// CompleteSigned is Complete that also stores envelope, the signed result,
// byte for byte. A nil envelope stores none.
func (s *Store) CompleteSigned(ctx context.Context, jobID int64, workerID string, res *result.Result, envelope []byte) error {
	return s.CompleteJob(ctx, jobID, workerID, Outcome{Result: res, Envelope: envelope})
}

// Outcome is everything a finished job stores.
type Outcome struct {
	Result   *result.Result // required
	Envelope []byte         // the signed result; nil when not signed
	// Fix is the fix check, when the report asked for one.
	Fix         *result.FixCheck
	FixEnvelope []byte // the signed fix check; nil when not signed
	// Bisect is the bisect, when the report asked for one.
	Bisect         *result.Bisect
	BisectEnvelope []byte // the signed bisect; nil when not signed
	// Payload, FixPayload and BisectPayload are the exact JSON to sign,
	// left for SignPending (worker --sign-later) in place of the
	// envelopes. Payload nil means nothing is left to sign.
	Payload, FixPayload, BisectPayload []byte
}

// CompleteJob stores the outcome and marks the job done, in one
// transaction. It returns ErrLeaseLost and writes nothing if workerID does
// not hold the lease.
func (s *Store) CompleteJob(ctx context.Context, jobID int64, workerID string, out Outcome) error {
	res := out.Result
	if res == nil {
		return errors.New("store: nil result")
	}
	data, err := json.Marshal(res)
	if err != nil {
		return err
	}
	var fixState string
	var fixData any
	if out.Fix != nil {
		b, err := json.Marshal(out.Fix)
		if err != nil {
			return err
		}
		fixState, fixData = string(out.Fix.Fix), json.RawMessage(jsonbSafe(b))
	}
	var bisectState string
	var bisectData any
	if out.Bisect != nil {
		b, err := json.Marshal(out.Bisect)
		if err != nil {
			return err
		}
		bisectState, bisectData = string(out.Bisect.Bisect), json.RawMessage(jsonbSafe(b))
	}
	var signature, site string
	if res.Crash != nil {
		signature, site = res.Crash.Signature, res.Crash.Site
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var reportID uuid.UUID
	err = tx.QueryRow(ctx, `
		UPDATE jobs SET state = 'done', lease_expires_at = NULL, updated_at = now()
		WHERE id = $1 AND lease_owner = $2 AND state = 'running'
		RETURNING report_id`, jobID, workerID).Scan(&reportID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO results (report_id, state, signature, site, result, envelope, fix_state, fix, fix_envelope,
			bisect_state, bisect, bisect_envelope, project, owner, report_created_at,
			payload, fix_payload, bisect_payload)
		SELECT $1, $2, nullif($3, ''), nullif($4, ''), $5, $6, nullif($7, ''), $8, $9, nullif($10, ''), $11, $12,
			r.project, r.owner, r.created_at, $13, $14, $15
		FROM reports r WHERE r.id = $1`,
		reportID, string(res.State), cleanText(signature), cleanText(site), json.RawMessage(jsonbSafe(data)), envelopeArg(out.Envelope),
		fixState, fixData, envelopeArg(out.FixEnvelope),
		bisectState, bisectData, envelopeArg(out.BisectEnvelope),
		envelopeArg(out.Payload), envelopeArg(out.FixPayload), envelopeArg(out.BisectPayload),
	); err != nil {
		return err
	}
	// A report from GitHub now has a verdict to post (ClaimGitHubComment).
	if _, err := tx.Exec(ctx, `
		UPDATE reports SET github_comment_after = now()
		WHERE id = $1 AND github_ghsa IS NOT NULL AND github_commented_at IS NULL`, reportID); err != nil {
		return err
	}
	if err := notifyDone(ctx, tx, reportID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Fail records a failed attempt. If the job has attempts left it goes back
// to the queue after a backoff of 1s * 2^attempts (at most 5 minutes);
// otherwise it is marked failed. It returns ErrLeaseLost if workerID does
// not hold the lease.
func (s *Store) Fail(ctx context.Context, jobID int64, workerID string, errText string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var reportID uuid.UUID
	var state string
	err = tx.QueryRow(ctx, `
		UPDATE jobs SET
			state = CASE WHEN attempts < max_attempts THEN 'queued' ELSE 'failed' END,
			run_after = CASE WHEN attempts < max_attempts
				THEN now() + make_interval(secs => least(power(2::float8, attempts), $4))
				ELSE run_after END,
			last_error = $3,
			lease_owner = NULL,
			lease_expires_at = NULL,
			updated_at = now()
		WHERE id = $1 AND lease_owner = $2 AND state = 'running'
		RETURNING report_id, state`,
		jobID, workerID, truncate(cleanText(errText), maxErrorBytes), maxBackoff.Seconds(),
	).Scan(&reportID, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if state == JobFailed {
		if err := notifyDone(ctx, tx, reportID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// recentLimit returns a *RateLimitError when owner has at least limit
// reports from the last hour.
func recentLimit(ctx context.Context, q querier, owner string, limit int) error {
	var n int
	var retry float64
	err := q.QueryRow(ctx, `
		SELECT count(*), coalesce(extract(epoch FROM min(created_at) + interval '1 hour' - now()), 0)
		FROM reports WHERE owner = $1 AND created_at > now() - interval '1 hour'`, owner,
	).Scan(&n, &retry)
	if err != nil {
		return err
	}
	if n < limit {
		return nil
	}
	return &RateLimitError{RetryAfter: max(time.Duration(retry*float64(time.Second)), time.Second)}
}

// CheckRate returns a *RateLimitError when owner already has maxPerHour
// reports from the last hour. It is a cheap early check: CreateReport
// enforces the limit exactly.
func (s *Store) CheckRate(ctx context.Context, owner string, maxPerHour int) error {
	if owner == "" || maxPerHour <= 0 {
		return nil
	}
	return recentLimit(ctx, s.pool, owner, maxPerHour)
}

// Report is a report with the state of its job and its result, if any.
type Report struct {
	ID             uuid.UUID
	Project        string
	Reporter       string
	Owner          string // empty when submitted without a token
	ReproHash      string
	Dir            string
	CreatedAt      time.Time
	JobID          int64
	JobState       string
	Attempts       int
	MaxAttempts    int
	LastError      string
	Signature      string
	Site           string
	Result         *result.Result   // nil until the job is done
	Envelope       []byte           // the signed result; nil when not signed
	FixCommit      string           // empty when no fix check was asked for
	Fix            *result.FixCheck // nil until the job is done, or without FixCommit
	FixEnvelope    []byte           // the signed fix check; nil when not signed
	GoodCommit     string           // empty when no bisect was asked for
	Bisect         *result.Bisect   // nil until the job is done, or without GoodCommit
	BisectEnvelope []byte           // the signed bisect; nil when not signed
	SignPending    bool             // the result waits for SignPending to sign it
}

// GetReport returns one report. It returns ErrNotFound if there is none.
func (s *Store) GetReport(ctx context.Context, id uuid.UUID) (*Report, error) {
	r := &Report{}
	var raw, fixRaw, bisectRaw []byte
	var env, fixEnv, bisectEnv *string
	err := s.pool.QueryRow(ctx, `
		SELECT r.id, r.project, coalesce(r.reporter, ''), coalesce(r.owner, ''), coalesce(r.repro_hash, ''), r.dir, r.created_at,
			coalesce(r.fix_commit, ''), coalesce(r.good_commit, ''),
			coalesce(j.id, 0), coalesce(j.state, ''), coalesce(j.attempts, 0), coalesce(j.max_attempts, 0),
			coalesce(j.last_error, ''), coalesce(res.signature, ''), coalesce(res.site, ''), res.result, res.envelope,
			res.fix, res.fix_envelope, res.bisect, res.bisect_envelope, coalesce(res.payload IS NOT NULL, false)
		FROM reports r
		LEFT JOIN LATERAL (
			SELECT * FROM jobs WHERE jobs.report_id = r.id ORDER BY jobs.id DESC LIMIT 1
		) j ON true
		LEFT JOIN results res ON res.report_id = r.id
		WHERE r.id = $1`, id,
	).Scan(&r.ID, &r.Project, &r.Reporter, &r.Owner, &r.ReproHash, &r.Dir, &r.CreatedAt,
		&r.FixCommit, &r.GoodCommit,
		&r.JobID, &r.JobState, &r.Attempts, &r.MaxAttempts,
		&r.LastError, &r.Signature, &r.Site, &raw, &env, &fixRaw, &fixEnv, &bisectRaw, &bisectEnv, &r.SignPending)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if env != nil {
		r.Envelope = []byte(*env)
	}
	if raw != nil {
		r.Result = &result.Result{}
		if err := json.Unmarshal(raw, r.Result); err != nil {
			return nil, fmt.Errorf("decode result: %w", err)
		}
	}
	if fixEnv != nil {
		r.FixEnvelope = []byte(*fixEnv)
	}
	if fixRaw != nil {
		r.Fix = &result.FixCheck{}
		if err := json.Unmarshal(fixRaw, r.Fix); err != nil {
			return nil, fmt.Errorf("decode fix check: %w", err)
		}
	}
	if bisectEnv != nil {
		r.BisectEnvelope = []byte(*bisectEnv)
	}
	if bisectRaw != nil {
		r.Bisect = &result.Bisect{}
		if err := json.Unmarshal(bisectRaw, r.Bisect); err != nil {
			return nil, fmt.Errorf("decode bisect: %w", err)
		}
	}
	return r, nil
}

// maxDuplicates caps how many duplicates Duplicates returns.
const maxDuplicates = 100

// Duplicates returns other reports of the same project whose result has the
// same crash signature, oldest first, in two lists. dups crash on the same
// site, or one of the two has no site. related share the signature but
// crash on a different line: the same call path, maybe a different bug.
// An empty signature never matches. With onlyOwner set, only reports of
// that owner count. Each list holds at most maxDuplicates.
func (s *Store) Duplicates(ctx context.Context, project, signature, site string, excludeReportID uuid.UUID, onlyOwner *string) (dups, related []uuid.UUID, err error) {
	if signature == "" {
		return nil, nil, nil
	}
	sql, args := duplicatesSQL, []any{project, signature, excludeReportID, site, maxDuplicates}
	if onlyOwner != nil {
		sql, args = duplicatesByOwnerSQL, append(args, *onlyOwner)
	}
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var other bool
		if err := rows.Scan(&id, &other); err != nil {
			return nil, nil, err
		}
		if other {
			related = append(related, id)
		} else {
			dups = append(dups, id)
		}
	}
	return dups, related, rows.Err()
}

// duplicatesSQL gives the oldest reports of each list: other is false for
// duplicates and true for related reports. Both halves walk
// results_duplicates_idx in report order and stop at the limit, so the
// cost does not grow with the number of reports. duplicatesByOwnerSQL is
// the same for the reports of one owner ($6), on
// results_owner_duplicates_idx. They are two queries, not one with an
// optional owner, so that each keeps a plan that uses its index.
var (
	duplicatesSQL        = dupSQL("")
	duplicatesByOwnerSQL = dupSQL("AND owner = $6")
)

func dupSQL(ownerCond string) string {
	return `
		SELECT id, other FROM (
			(SELECT report_id AS id, false AS other, report_created_at AS at FROM results
			 WHERE project = $1 AND signature = $2 AND report_id <> $3 ` + ownerCond + `
			   AND NOT (nullif($4, '') IS NOT NULL AND site IS NOT NULL AND site <> $4)
			 ORDER BY report_created_at, report_id LIMIT $5)
			UNION ALL
			(SELECT report_id, true, report_created_at FROM results
			 WHERE project = $1 AND signature = $2 AND report_id <> $3 ` + ownerCond + `
			   AND nullif($4, '') IS NOT NULL AND site IS NOT NULL AND site <> $4
			 ORDER BY report_created_at, report_id LIMIT $5)
		) m
		ORDER BY other, at, id`
}

// cleanText makes s storable in a text column: valid UTF-8 without NUL.
func cleanText(s string) string {
	s = strings.ToValidUTF8(s, "�")
	return strings.ReplaceAll(s, "\x00", "�")
}

// truncate cuts s to at most n bytes without splitting a UTF-8 sequence.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func envelopeArg(env []byte) any {
	if env == nil {
		return nil
	}
	return string(env)
}

// jsonbSafe replaces the escape \u0000 in encoded JSON with �, because
// jsonb rejects NUL characters. Crash output can contain NUL bytes.
func jsonbSafe(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\u0000`)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			continue
		}
		// Every escape starts with a backslash; skip it as a unit so an
		// escaped backslash followed by "u0000" is left alone.
		if bytes.HasPrefix(b[i:], []byte(`\u0000`)) {
			out = append(out, `�`...)
			i += len(`\u0000`) - 1
			continue
		}
		out = append(out, b[i], b[i+1])
		i++
	}
	return out
}
