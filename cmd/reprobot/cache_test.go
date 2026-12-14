package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseAge(t *testing.T) {
	for in, want := range map[string]time.Duration{"30d": 30 * 24 * time.Hour, "1d": 24 * time.Hour, "12h": 12 * time.Hour, "90m": 90 * time.Minute} {
		if got, err := parseAge(in); err != nil || got != want {
			t.Errorf("parseAge(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "0d", "-1d", "xd", "30", "0s", "-5h", "d"} {
		if _, err := parseAge(bad); err == nil {
			t.Errorf("parseAge(%q) gave no error", bad)
		}
	}
}

func TestCachePrune(t *testing.T) {
	cache := t.TempDir()
	now := time.Now()
	for key, age := range map[string]time.Duration{"aaaaaaaaaaaaaaaaaaaa": 40 * 24 * time.Hour, "bbbbbbbbbbbbbbbbbbbb": time.Hour} {
		entry := filepath.Join(cache, "builds", key)
		if err := os.MkdirAll(entry, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(entry, "prog"), make([]byte, 3<<20), 0o644); err != nil {
			t.Fatal(err)
		}
		done := filepath.Join(entry, "done")
		if err := os.WriteFile(done, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(done, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	tree := filepath.Join(cache, "trees", "cccccccccccccccccccc-0")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "commit"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(tree, "commit"), now.Add(-50*24*time.Hour), now.Add(-50*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := cacheCmd(args, &out, &errOut, now)
		return out.String(), errOut.String(), code
	}

	out, _, code := run("prune", "--cache", cache, "--dry-run")
	if code != 0 || !strings.Contains(out, "aaaaaaaaaaaaaaaa  last used") || strings.Contains(out, "bbbb") || !strings.Contains(out, "tree cccccccccccccccc  last used") || !strings.Contains(out, "would remove 1 builds and 1 build trees, 3.0 MB") {
		t.Fatalf("dry run: exit %d\n%s", code, out)
	}
	out, _, code = run("prune", "--cache", cache, "--unused-for", "2d")
	if code != 0 || !strings.Contains(out, "removed 1 builds and 1 build trees, 3.0 MB") {
		t.Fatalf("prune: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(cache, "builds", "aaaaaaaaaaaaaaaaaaaa")); !os.IsNotExist(err) {
		t.Error("the old build is still there")
	}
	out, _, _ = run("prune", "--cache", cache, "--unused-for", "30m")
	if !strings.Contains(out, "removed 1 builds") {
		t.Errorf("shorter age: %s", out)
	}

	for _, args := range [][]string{nil, {"clean"}, {"prune", "--unused-for", "soon"}, {"prune", "--cache", cache, "extra"}, {"prune", "--nope"}} {
		if _, errOut, code := run(args...); code != 2 || !strings.Contains(errOut, "usage: reprobot cache prune") {
			t.Errorf("%q: exit %d, stderr %q", args, code, errOut)
		}
	}
	if out, _, code := run("prune", "-h"); code != 0 || !strings.Contains(out, "usage") {
		t.Errorf("-h: exit %d", code)
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 2048: "2.0 KB", 5 << 20: "5.0 MB", 3 << 30: "3.0 GB"} {
		if got := size(n); got != want {
			t.Errorf("size(%d) = %q, want %q", n, got, want)
		}
	}
}
