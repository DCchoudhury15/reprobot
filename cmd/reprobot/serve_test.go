package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DCchoudhury15/reprobot/internal/budget"
	"github.com/DCchoudhury15/reprobot/internal/runner"
	"github.com/DCchoudhury15/reprobot/internal/server"
)

func TestCheckAuthConfig(t *testing.T) {
	for _, c := range []struct {
		addr, tokens string
		noAuth, ok   bool
	}{
		{"127.0.0.1:8080", "", false, true},
		{"[::1]:8080", "", false, true},
		{"localhost:8080", "", false, true},
		{"0.0.0.0:8080", "", false, false},
		{":8080", "", false, false},
		{"10.0.0.5:8080", "", false, false},
		{"0.0.0.0:8080", "/etc/tokens", false, true},
		{"0.0.0.0:8080", "", true, true},
		{"127.0.0.1:8080", "/etc/tokens", true, false},
	} {
		err := checkAuthConfig(c.addr, c.tokens, c.noAuth)
		if (err == nil) != c.ok {
			t.Errorf("checkAuthConfig(%q, %q, %v) = %v, want ok %v", c.addr, c.tokens, c.noAuth, err, c.ok)
		}
	}
}

func TestTokenCmd(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := tokenCmd([]string{"alice"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	// The token is on the last stderr line, the file line on stdout.
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	token := lines[len(lines)-1]
	sum := sha256.Sum256([]byte(token))
	if want := "alice " + hex.EncodeToString(sum[:]) + "\n"; stdout.String() != want {
		t.Errorf("stdout %q, want %q", stdout.String(), want)
	}
	if strings.Contains(stdout.String(), token) {
		t.Error("the token itself went to stdout, so `>> tokens` would store it")
	}
	path := filepath.Join(t.TempDir(), "tokens")
	if err := os.WriteFile(path, stdout.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := server.LoadTokens(path); err != nil {
		t.Errorf("LoadTokens of the printed line: %v", err)
	}

	for _, args := range [][]string{nil, {"a", "b"}, {"-h"}, {"bad name"}} {
		stdout.Reset()
		if code := tokenCmd(args, &stdout, &bytes.Buffer{}); code != 2 || stdout.Len() != 0 {
			t.Errorf("tokenCmd(%q) = %d, stdout %q", args, code, stdout.String())
		}
	}
}

func TestWorkerJobs(t *testing.T) {
	for _, c := range []struct {
		flag  int
		cpus  float64
		memMB int
		want  int
	}{
		{0, 12, 13600, 6},   // 6 default-size containers fit
		{0, 64, 230000, 32}, // a big machine takes 32 jobs
		{0, 64, 16000, 7},   // memory for 7
		{0, 2, 4000, 2},     // never below 2
		{3, 64, 230000, 3},  // the flag wins
	} {
		if got := workerJobs(c.flag, budget.New(c.cpus, c.memMB)); got != c.want {
			t.Errorf("workerJobs(%d, %v CPUs, %d MB) = %d, want %d", c.flag, c.cpus, c.memMB, got, c.want)
		}
	}
}

func TestWorkerBudget(t *testing.T) {
	defer runner.SetBudget(nil)
	runner.SetBudget(budget.New(12, 13600))
	ctx := context.Background()
	for _, c := range []struct {
		cpus  float64
		memMB int
		wantC float64
		wantM int
	}{
		{0, 0, 12, 13600},   // the machine's
		{4, 0, 4, 13600},    // --cpus only
		{0, 8000, 12, 8000}, // --memory-mb only
		{32, 65536, 32, 65536},
	} {
		gc, gm := workerBudget(ctx, c.cpus, c.memMB).Size()
		if gc != c.wantC || gm != c.wantM {
			t.Errorf("workerBudget(%v, %d) = %v CPUs, %d MB; want %v, %d", c.cpus, c.memMB, gc, gm, c.wantC, c.wantM)
		}
	}
}
