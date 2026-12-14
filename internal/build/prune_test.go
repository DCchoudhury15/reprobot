package build

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/testutil"
)

// fakeEntry makes a finished build entry last used at t, with size bytes.
func fakeEntry(tb testing.TB, cache, key string, t time.Time, size int) string {
	tb.Helper()
	entry := filepath.Join(cache, "builds", key)
	if err := os.MkdirAll(filepath.Join(entry, "bin"), 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(entry, "bin", "prog"), make([]byte, size), 0o755); err != nil {
		tb.Fatal(err)
	}
	done := filepath.Join(entry, "done")
	if err := os.WriteFile(done, []byte(key+"\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.Chtimes(done, t, t); err != nil {
		tb.Fatal(err)
	}
	return entry
}

func TestPrune(t *testing.T) {
	cache := t.TempDir()
	now := time.Now()
	old := fakeEntry(t, cache, "old", now.Add(-40*24*time.Hour), 1000)
	older := fakeEntry(t, cache, "older", now.Add(-90*24*time.Hour), 10)
	recent := fakeEntry(t, cache, "recent", now.Add(-time.Hour), 10)
	locked := fakeEntry(t, cache, "locked", now.Add(-80*24*time.Hour), 10)
	// A dir without a done marker is a temp dir or a crash; sweeps handle it.
	if err := os.MkdirAll(filepath.Join(cache, "builds", "nomarker"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "builds", "old.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, ok := tryLock(filepath.Join(cache, "builds", "locked.lock"))
	if !ok {
		t.Fatal("lock")
	}
	defer unlock()
	cutoff := now.Add(-30 * 24 * time.Hour)

	// A dry run removes nothing and lists the same builds.
	dry, err := Prune(cache, cutoff, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(dry) != 3 || dry[0].Key != "older" || dry[1].Key != "locked" || dry[2].Key != "old" {
		t.Fatalf("dry run: %+v", dry)
	}
	for _, e := range []string{old, older, recent, locked} {
		if _, err := os.Stat(e); err != nil {
			t.Fatalf("dry run removed %s", e)
		}
	}

	got, err := Prune(cache, cutoff, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Key != "older" || got[1].Key != "old" || got[1].Bytes < 1000 {
		t.Fatalf("pruned %+v", got)
	}
	for e, gone := range map[string]bool{old: true, older: true, recent: false, locked: false, filepath.Join(cache, "builds", "nomarker"): false} {
		if _, err := os.Stat(e); os.IsNotExist(err) != gone {
			t.Errorf("%s: removed %v, want %v", filepath.Base(e), !gone, gone)
		}
	}
	if _, err := os.Stat(filepath.Join(cache, "builds", "old.lock")); err != nil {
		t.Error("the lock file was removed")
	}

	// No builds dir at all is not an error.
	if got, err := Prune(t.TempDir(), now, false); err != nil || len(got) != 0 {
		t.Errorf("empty cache: %v, %v", got, err)
	}
}

// fakeTree makes a kept build tree last used at t.
func fakeTree(tb testing.TB, cache, name string, t time.Time) string {
	tb.Helper()
	slot := filepath.Join(cache, "trees", name)
	if err := os.MkdirAll(filepath.Join(slot, "src"), 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slot, "src", "a.o"), make([]byte, 100), 0o644); err != nil {
		tb.Fatal(err)
	}
	commit := filepath.Join(slot, "commit")
	if err := os.WriteFile(commit, []byte("sha\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.Chtimes(commit, t, t); err != nil {
		tb.Fatal(err)
	}
	return slot
}

func TestPruneTrees(t *testing.T) {
	cache := t.TempDir()
	now := time.Now()
	build := fakeEntry(t, cache, "build", now.Add(-50*24*time.Hour), 10)
	oldTree := fakeTree(t, cache, "aaaa-0", now.Add(-40*24*time.Hour))
	newTree := fakeTree(t, cache, "aaaa-1", now.Add(-time.Hour))
	// Another profile's tree, while one of its builds holds its lock.
	busyTree := fakeTree(t, cache, "bbbb-0", now.Add(-60*24*time.Hour))
	unlock, ok := tryLock(filepath.Join(cache, "trees", "bbbb.lock"))
	if !ok {
		t.Fatal("lock")
	}
	defer unlock()
	// Taken trees and temp dirs have no commit file and are not pruned.
	if err := os.MkdirAll(filepath.Join(cache, "trees", ".tmp-1"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Prune(cache, now.Add(-30*24*time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Key != "build" || got[0].Tree || got[1].Key != "aaaa-0" || !got[1].Tree || got[1].Bytes < 100 {
		t.Fatalf("pruned %+v", got)
	}
	for p, gone := range map[string]bool{build: true, oldTree: true, newTree: false, busyTree: false} {
		if _, err := os.Stat(p); os.IsNotExist(err) != gone {
			t.Errorf("%s: removed %v, want %v", filepath.Base(p), !gone, gone)
		}
	}
}

// A cache hit marks the build as used, so Prune keeps builds in use.
func TestCacheHitMarksBuildUsed(t *testing.T) {
	requireDocker(t)
	b, runs := countingBuilder(t)
	f := testutil.NewTinyparseRepo(t)
	p := tinyparseProject(t, f.RepoDir)
	mirror, sha := resolve(t, b.CacheDir, f.RepoDir, f.Vuln)
	out, err := b.Build(context.Background(), p, "asan", sha, mirror)
	if err != nil {
		t.Fatal(err)
	}
	done := filepath.Join(b.CacheDir, "builds", out.Key, "done")
	long := time.Now().Add(-100 * 24 * time.Hour)
	if err := os.Chtimes(done, long, long); err != nil {
		t.Fatal(err)
	}
	hit, err := b.Build(context.Background(), p, "asan", sha, mirror)
	if err != nil || !hit.CacheHit || runs.Load() != 1 {
		t.Fatalf("second build: %+v, %v, %d builds", hit, err, runs.Load())
	}
	pruned, err := Prune(b.CacheDir, time.Now().Add(-time.Hour), false)
	if err != nil || len(pruned) != 0 {
		t.Fatalf("pruned a build that was just used: %+v, %v", pruned, err)
	}
	if st, err := os.Stat(done); err != nil || time.Since(st.ModTime()) > time.Minute {
		t.Errorf("done marker not marked used: %v", err)
	}

}
