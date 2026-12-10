package watch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMainBadUsage(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		nil,
		{"-out", dir, "--", "true"},            // no code
		{"-code", "70", "--", "true"},          // no out dir
		{"-code", "70", "-out", dir},           // no command
		{"-code", "x", "-out", dir, "--", "a"}, // code not a number
		{"-nope", "-code", "70", "-out", dir, "--", "true"},
	} {
		if got := Main(args); got != 125 {
			t.Errorf("Main(%q) = %d, want 125", args, got)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("bad usage wrote %d files", len(entries))
	}
}

// A watcher that is not PID 1 could be killed by the program, so it says
// so in its verdict and does not run the program.
func TestMainNeedsPID1(t *testing.T) {
	if os.Getpid() == 1 {
		t.Skip("the test itself is PID 1")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	if got := Main([]string{"-code", "70", "-out", dir, "--", "/bin/sh", "-c", "touch " + marker}); got != 125 {
		t.Fatalf("Main = %d, want 125", got)
	}
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	var v Verdict
	if err := json.Unmarshal(b, &v); err != nil || v.Error != "reprobot-watch must run as PID 1" || v.SanitizerExit {
		t.Errorf("verdict %s, %v", b, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the program ran")
	}
}
