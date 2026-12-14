package runner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestSweep(t *testing.T) {
	cache := t.TempDir()
	now := time.Now()
	old := now.Add(-staleAge - time.Hour)
	recent := now.Add(-staleAge + time.Hour)
	entries := []struct {
		path  string
		dir   bool
		mtime time.Time
		gone  bool
	}{
		{"tmp/poc-1", true, old, true},
		{"tmp/out-1", true, old, true},
		{"tmp/poc-2", true, recent, false}, // a run may still use it
		{"builds/.tmp-abcd-1", true, old, true},
		{"builds/.tmp-abcd-2", true, recent, false},
		{"builds/abcdef", true, old, false}, // a cached build
		{"builds/abcdef.lock", false, old, false},
		{"bin/.reprobot-1", false, old, true},
		{"bin/.reprobot-watch-1", false, old, true},
		{"bin/reprobot-0123456789abcdef", false, old, false},
		{"bin/reprobot-watch", false, old, false},
		{"git/.clone-1", true, old, true},
		{"git/0123.git", true, old, false},
		{"git/0123.lock", false, old, false},
		{"tmp/other", true, old, false},
		{"trees/.tmp-1", true, old, true},
		{"trees/.tmp-2", true, recent, false},
		{"trees/abcd-0", true, old, false}, // a kept tree; prune handles it
	}
	for _, e := range entries {
		p := filepath.Join(cache, e.path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if e.dir {
			// A build can leave a read-only dir with files inside.
			if err := os.MkdirAll(filepath.Join(p, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(p, "sub", "f"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(p, "sub"), 0o555); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, e.mtime, e.mtime); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { removeTree(cache) })

	removed := sweep(cache, now)
	for _, e := range entries {
		p := filepath.Join(cache, e.path)
		_, err := os.Lstat(p)
		if gone := os.IsNotExist(err); gone != e.gone {
			t.Errorf("%s: removed %v, want %v", e.path, gone, e.gone)
		}
		if slices.Contains(removed, p) != e.gone {
			t.Errorf("%s: reported removed %v, want %v", e.path, !e.gone, e.gone)
		}
	}
}

func TestSweepOnce(t *testing.T) {
	cache := t.TempDir()
	p := filepath.Join(cache, "tmp", "out-x")
	mk := func() {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-2 * staleAge)
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	mk()
	sweepOnce(cache)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("first use did not sweep")
	}
	mk()
	sweepOnce(cache)
	if _, err := os.Stat(p); err != nil {
		t.Error("the second use swept again")
	}
}

func TestRunSweepsTheCache(t *testing.T) {
	f := newFake(t)
	p := filepath.Join(f.cacheDir, "builds", ".tmp-left-by-a-killed-build")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * staleAge)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	f.run(t)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("run did not sweep the cache dir")
	}
}
