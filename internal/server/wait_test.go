package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/server"
	"github.com/DCchoudhury15/reprobot/internal/store"
)

// queued stores a report whose job waits in the queue.
func queued(t *testing.T, st *store.Store, owner string) uuid.UUID {
	t.Helper()
	id, _, _, err := st.CreateReport(context.Background(), store.ReportInput{Project: "tinyparse", Owner: owner, Dir: "/data/reports/x"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// complete runs the queued job of report id to the end.
func complete(t *testing.T, st *store.Store, id uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	job, err := st.Claim(ctx, "w", time.Minute)
	if err != nil || job == nil || job.ReportID != id {
		t.Fatalf("Claim = %+v, %v", job, err)
	}
	if err := st.Complete(ctx, job.ID, "w", &result.Result{State: result.NotReproduced}); err != nil {
		t.Fatal(err)
	}
}

type waited struct {
	code  int
	state string
	took  time.Duration
}

// getLater sends GET path in the background.
func (e *env) getLater(t *testing.T, token, path string) <-chan waited {
	t.Helper()
	out := make(chan waited, 1)
	go func() {
		start := time.Now()
		var code int
		var body []byte
		if token == "" {
			resp, b := e.get(t, path)
			code, body = resp.StatusCode, b
		} else {
			code, body = e.getAs(t, token, path)
		}
		w := waited{code: code, took: time.Since(start)}
		if code == http.StatusOK {
			w.state = decode[struct {
				State string `json:"state"`
			}](t, body).State
		}
		out <- w
	}()
	return out
}

func recv(t *testing.T, ch <-chan waited, within time.Duration) waited {
	t.Helper()
	select {
	case w := <-ch:
		return w
	case <-time.After(within):
		t.Fatalf("no response within %v", within)
		return waited{}
	}
}

// listening starts srv.Listen and waits until it hears the database.
// stop ends Listen.
func listening(t *testing.T, srv *server.Server) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Listen(ctx); close(done) }()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	waitUntil(t, "server listens", func() bool { return server.Live(srv) })
	return stop
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestWaitEndsWhenTheJobFinishes(t *testing.T) {
	var srv *server.Server
	e := newEnvWith(t, func(s *server.Server) { srv = s })
	listening(t, srv)
	id := queued(t, e.st, "")
	got := e.getLater(t, "", "/v1/reports/"+id.String()+"?wait=10")
	waitUntil(t, "the request waits", func() bool { return server.Waiting(srv) == 1 })
	finishedAt := time.Now()
	complete(t, e.st, id)
	w := recv(t, got, 15*time.Second)
	if w.code != http.StatusOK || w.state != store.JobDone {
		t.Fatalf("GET ?wait=10 = %d with state %q, want 200 done", w.code, w.state)
	}
	// The server hears the finished job; it does not wait for the
	// timeout or a recheck.
	if late := time.Since(finishedAt); late > 3*time.Second {
		t.Errorf("answered %v after the job finished, want at once", late)
	}
	if n := server.Waiting(srv); n != 0 {
		t.Errorf("%d reports still have waits after the answer", n)
	}
}

func TestWaitWithoutNotificationsLooksAgain(t *testing.T) {
	e := newEnv(t) // no Listen: the wait must look on its own
	id := queued(t, e.st, "")
	got := e.getLater(t, "", "/v1/reports/"+id.String()+"?wait=20")
	time.Sleep(200 * time.Millisecond)
	complete(t, e.st, id)
	w := recv(t, got, 10*time.Second)
	if w.code != http.StatusOK || w.state != store.JobDone || w.took > 5*time.Second {
		t.Errorf("GET ?wait=20 = %d with state %q after %v, want 200 done within a few seconds", w.code, w.state, w.took)
	}
}

func TestWaitEndsAtItsTime(t *testing.T) {
	var srv *server.Server
	e := newEnvWith(t, func(s *server.Server) { srv = s })
	listening(t, srv)
	id := queued(t, e.st, "")
	w := recv(t, e.getLater(t, "", "/v1/reports/"+id.String()+"?wait=1"), 10*time.Second)
	if w.code != http.StatusOK || w.state != store.JobQueued || w.took < 900*time.Millisecond || w.took > 5*time.Second {
		t.Errorf("GET ?wait=1 = %d with state %q after %v, want 200 queued after about 1 s", w.code, w.state, w.took)
	}
	// A finished report answers at once.
	complete(t, e.st, id)
	w = recv(t, e.getLater(t, "", "/v1/reports/"+id.String()+"?wait=30"), 10*time.Second)
	if w.code != http.StatusOK || w.state != store.JobDone || w.took > 3*time.Second {
		t.Errorf("GET ?wait=30 of a done report = %d with state %q after %v, want 200 done at once", w.code, w.state, w.took)
	}
}

func TestWaitOnlyForReadableReports(t *testing.T) {
	tokens, secret := tokensFile(t, "alice", "bob")
	var srv *server.Server
	e := newEnvWith(t, func(s *server.Server) { s.Tokens = tokens; srv = s })
	listening(t, srv)
	id := queued(t, e.st, "alice")
	path := "/v1/reports/" + id.String() + "?wait=30"
	// Another reporter's report is a 404 at once, the same as a report
	// that does not exist.
	for _, p := range []string{path, "/v1/reports/" + uuid.NewString() + "?wait=30"} {
		w := recv(t, e.getLater(t, secret["bob"], p), 10*time.Second)
		if w.code != http.StatusNotFound || w.took > 3*time.Second {
			t.Errorf("bob GET %s = %d after %v, want 404 at once", p, w.code, w.took)
		}
	}
	got := e.getLater(t, secret["alice"], path)
	waitUntil(t, "alice waits", func() bool { return server.Waiting(srv) == 1 })
	complete(t, e.st, id)
	if w := recv(t, got, 10*time.Second); w.code != http.StatusOK || w.state != store.JobDone {
		t.Errorf("alice GET ?wait=30 = %d with state %q, want 200 done", w.code, w.state)
	}
}

func TestWaitParam(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want time.Duration
		bad  bool
	}{
		{"", 0, false},
		{"0", 0, false},
		{"7", 7 * time.Second, false},
		{"50", 50 * time.Second, false},
		{"3600", server.MaxWait, false},
		{"-1", 0, true},
		{"1.5", 0, true},
		{"10s", 0, true},
	} {
		r := httptest.NewRequest("GET", "/v1/reports/x?wait="+c.raw, nil)
		if c.raw == "" {
			r = httptest.NewRequest("GET", "/v1/reports/x", nil)
		}
		got, err := server.WaitParam(r)
		if (err != nil) != c.bad || got != c.want {
			t.Errorf("wait=%q: %v, %v; want %v, error %v", c.raw, got, err, c.want, c.bad)
		}
	}
	e := newEnv(t)
	id := queued(t, e.st, "")
	if resp, _ := e.get(t, "/v1/reports/"+id.String()+"?wait=-1"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("GET ?wait=-1 = %d, want 400", resp.StatusCode)
	}
}

func TestWaitingClientThatLeavesIsForgotten(t *testing.T) {
	var srv *server.Server
	e := newEnvWith(t, func(s *server.Server) { srv = s })
	listening(t, srv)
	id := queued(t, e.st, "")
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", e.ts.URL+"/v1/reports/"+id.String()+"?wait=30", nil)
	errc := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		errc <- err
	}()
	waitUntil(t, "the request waits", func() bool { return server.Waiting(srv) == 1 })
	cancel()
	<-errc
	waitUntil(t, "the wait is dropped", func() bool { return server.Waiting(srv) == 0 })
}

func TestWaitEndsWhenTheServerStops(t *testing.T) {
	var srv *server.Server
	e := newEnvWith(t, func(s *server.Server) { srv = s })
	stop := listening(t, srv)
	id := queued(t, e.st, "")
	path := "/v1/reports/" + id.String() + "?wait=30"
	got := e.getLater(t, "", path)
	waitUntil(t, "the request waits", func() bool { return server.Waiting(srv) == 1 })
	stop()
	if w := recv(t, got, 10*time.Second); w.code != http.StatusOK || w.state != store.JobQueued || w.took > 5*time.Second {
		t.Errorf("waiting GET when the server stops = %d with state %q after %v, want 200 queued at once", w.code, w.state, w.took)
	}
	// Without the stop it would answer on the next recheck, 2 s later.
	if w := recv(t, e.getLater(t, "", path), 10*time.Second); w.code != http.StatusOK || w.took > 1500*time.Millisecond {
		t.Errorf("GET ?wait=30 after the server stopped = %d after %v, want an answer at once", w.code, w.took)
	}
}

func TestWaitAlsoWaitsForTheSignature(t *testing.T) {
	var srv *server.Server
	e := newEnvWith(t, func(s *server.Server) { srv = s })
	listening(t, srv)
	ctx := context.Background()
	id := queued(t, e.st, "")
	job, err := e.st.Claim(ctx, "w", time.Minute)
	if err != nil || job == nil {
		t.Fatalf("Claim = %+v, %v", job, err)
	}
	// The worker leaves the result for the signer (worker --sign-later).
	if err := e.st.CompleteJob(ctx, job.ID, "w", store.Outcome{
		Result: &result.Result{State: result.NotReproduced}, Payload: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	resp, body := e.get(t, "/v1/reports/"+id.String())
	v := decode[struct {
		State       string `json:"state"`
		Signed      bool   `json:"signed"`
		SignPending bool   `json:"sign_pending"`
	}](t, body)
	if resp.StatusCode != http.StatusOK || v.State != store.JobDone || v.Signed || !v.SignPending {
		t.Fatalf("GET = %d %+v, want done, not signed, sign_pending", resp.StatusCode, v)
	}

	got := e.getLater(t, "", "/v1/reports/"+id.String()+"?wait=10")
	waitUntil(t, "the request waits for the signature", func() bool { return server.Waiting(srv) == 1 })
	signedAt := time.Now()
	if n, err := e.st.SignPending(ctx, 10, func(string, []byte) ([]byte, error) { return []byte("env"), nil }); n != 1 || err != nil {
		t.Fatalf("SignPending = %d, %v", n, err)
	}
	w := recv(t, got, 15*time.Second)
	if w.code != http.StatusOK || w.state != store.JobDone {
		t.Fatalf("GET ?wait=10 = %d with state %q, want 200 done", w.code, w.state)
	}
	if late := time.Since(signedAt); late > 3*time.Second {
		t.Errorf("answered %v after the result was signed, want at once", late)
	}
	_, body = e.get(t, "/v1/reports/"+id.String())
	if v := decode[struct {
		Signed      bool `json:"signed"`
		SignPending bool `json:"sign_pending"`
	}](t, body); !v.Signed || v.SignPending {
		t.Errorf("after signing: signed %v, sign_pending %v", v.Signed, v.SignPending)
	}
}
