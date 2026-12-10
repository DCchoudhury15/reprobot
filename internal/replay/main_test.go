package replay

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMainErrors(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(empty, []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		nil, // no -spec
		{"-spec", filepath.Join(dir, "missing.json")},
		{"-spec", bad},
		{"-spec", empty, "-files", dir}, // no servers
		{"-nope"},
	} {
		if got := Main(args); got != 1 {
			t.Errorf("Main(%q) = %d, want 1", args, got)
		}
	}
}
