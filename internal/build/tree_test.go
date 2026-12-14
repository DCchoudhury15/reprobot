package build

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/spec"
	"github.com/DCchoudhury15/reprobot/internal/testutil"
)

// rebuildProfile is the asan profile with a rebuild command that fails
// unless it runs in the tree of an earlier build, so a rebuild that
// silently started clean cannot pass for one.
func rebuildProfile() spec.Profile {
	return spec.Profile{
		Build:   asanBuild,
		Rebuild: "test -f tinyparse && " + asanBuild,
		Outputs: []string{"tinyparse"},
		Env:     map[string]string{"ASAN_OPTIONS": "detect_leaks=0:symbolize=1"},
	}
}

func treeCommits(t *testing.T, cacheDir string) []string {
	t.Helper()
	var out []string
	m, _ := filepath.Glob(filepath.Join(cacheDir, "trees", "*", "commit"))
	for _, p := range m {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.TrimSpace(string(b)))
	}
	return out
}

func TestRebuild(t *testing.T) {
	requireDocker(t)
	t.Parallel()
	f := testutil.NewTinyparseRepo(t)
	b, runs := countingBuilder(t)
	p := tinyparseProject(t, f.RepoDir)
	p.Profiles["asan"] = rebuildProfile()
	mirror, vuln := resolve(t, b.CacheDir, f.RepoDir, f.Vuln)
	_, fix := resolve(t, b.CacheDir, f.RepoDir, f.Fix)
	_, revert := resolve(t, b.CacheDir, f.RepoDir, f.Revert)
	ctx := context.Background()

	// The first build has no tree to start from.
	vulnOut, err := b.Build(ctx, p, "asan", vuln, mirror)
	if err != nil {
		t.Fatalf("%v\n%s", err, vulnOut.LogTail)
	}
	if vulnOut.RebuiltFrom != "" || runs.Load() != 1 {
		t.Fatalf("first build: RebuiltFrom %q after %d runs", vulnOut.RebuiltFrom, runs.Load())
	}
	if got := treeCommits(t, b.CacheDir); len(got) != 1 || got[0] != vuln {
		t.Fatalf("kept trees %v, want [vuln]", got)
	}

	// The fix starts from the vuln tree, in one container, and is the fix.
	fixOut, err := b.Build(ctx, p, "asan", fix, mirror)
	if err != nil {
		t.Fatalf("%v\n%s", err, fixOut.LogTail)
	}
	if fixOut.RebuiltFrom != vuln || runs.Load() != 2 {
		t.Fatalf("fix build: RebuiltFrom %q after %d runs, want vuln after 2", fixOut.RebuiltFrom, runs.Load())
	}
	if res := runTinyparse(t, fixOut.BinDir); res.ExitCode != 1 || strings.Contains(res.Stderr, "Sanitizer") {
		t.Fatalf("rebuilt fix run: %+v", res)
	}
	if res := runTinyparse(t, vulnOut.BinDir); !strings.Contains(res.Stderr, "heap-buffer-overflow") {
		t.Fatalf("vuln run after the rebuild: %+v", res)
	}
	if got := treeCommits(t, b.CacheDir); len(got) != 1 || got[0] != fix {
		t.Fatalf("kept trees %v, want [fix]", got)
	}

	// A cache hit still says where the build came from.
	again, err := b.Build(ctx, p, "asan", fix, mirror)
	if err != nil || !again.CacheHit || again.RebuiltFrom != vuln {
		t.Fatalf("cache hit: %+v, %v", again, err)
	}

	// The revert has the vuln source again: it starts from the fix tree,
	// the only one kept, and crashes.
	revOut, err := b.Build(ctx, p, "asan", revert, mirror)
	if err != nil {
		t.Fatalf("%v\n%s", err, revOut.LogTail)
	}
	if revOut.RebuiltFrom != fix {
		t.Fatalf("revert RebuiltFrom %q, want fix", revOut.RebuiltFrom)
	}
	if res := runTinyparse(t, revOut.BinDir); !strings.Contains(res.Stderr, "heap-buffer-overflow") {
		t.Fatalf("rebuilt revert run: %+v", res)
	}
	assertNoTempEntries(t, b.CacheDir)
}

// A failed rebuild is not trusted: the commit is built again from a clean
// tree, and only that result counts.
func TestRebuildFailureBuildsClean(t *testing.T) {
	requireDocker(t)
	t.Parallel()
	f := testutil.NewTinyparseRepo(t)
	b, runs := countingBuilder(t)
	b.FailureTTL = time.Minute
	p := tinyparseProject(t, f.RepoDir)
	prof := rebuildProfile()
	prof.Rebuild = "echo stale-tree >&2; exit 7"
	p.Profiles["asan"] = prof
	mirror, vuln := resolve(t, b.CacheDir, f.RepoDir, f.Vuln)
	_, fix := resolve(t, b.CacheDir, f.RepoDir, f.Fix)
	ctx := context.Background()
	if _, err := b.Build(ctx, p, "asan", vuln, mirror); err != nil {
		t.Fatal(err)
	}
	out, err := b.Build(ctx, p, "asan", fix, mirror)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.LogTail)
	}
	if out.RebuiltFrom != "" || runs.Load() != 3 {
		t.Fatalf("RebuiltFrom %q after %d runs, want a clean build after 3", out.RebuiltFrom, runs.Load())
	}
	if strings.Contains(out.LogTail, "stale-tree") {
		t.Errorf("LogTail is from the failed rebuild: %q", out.LogTail)
	}
	if res := runTinyparse(t, out.BinDir); res.ExitCode != 1 || strings.Contains(res.Stderr, "Sanitizer") {
		t.Fatalf("fix run: %+v", res)
	}
	if got := treeCommits(t, b.CacheDir); len(got) != 1 || got[0] != fix {
		t.Fatalf("kept trees %v, want the clean fix tree", got)
	}

	// When the clean build fails too, that failure is the answer, and it
	// is remembered like any other.
	p.Profiles["asan"] = spec.Profile{Build: "exit 9", Rebuild: "exit 8", Outputs: []string{"tinyparse"}}
	if _, err := b.Build(ctx, p, "asan", vuln, mirror); !errors.Is(err, ErrBuildFailed) || !strings.Contains(err.Error(), "exit code 9") {
		t.Fatalf("clean failure: %v", err)
	}
	n := runs.Load()
	if _, err := b.Build(ctx, p, "asan", vuln, mirror); !errors.Is(err, ErrBuildFailed) || runs.Load() != n {
		t.Fatalf("second try: %v after %d runs, want no new run", err, runs.Load()-n)
	}
}

// A rebuild that copied some outputs and then failed leaves nothing behind
// for the clean build to trip over.
func TestRebuildFailureAfterSomeOutputs(t *testing.T) {
	requireDocker(t)
	t.Parallel()
	f := testutil.NewTinyparseRepo(t)
	b, runs := countingBuilder(t)
	p := tinyparseProject(t, f.RepoDir)
	prof := rebuildProfile()
	prof.Outputs = []string{"tinyparse", "Makefile"}
	prof.Rebuild = "rm Makefile"
	p.Profiles["asan"] = prof
	mirror, vuln := resolve(t, b.CacheDir, f.RepoDir, f.Vuln)
	_, fix := resolve(t, b.CacheDir, f.RepoDir, f.Fix)
	ctx := context.Background()
	if _, err := b.Build(ctx, p, "asan", vuln, mirror); err != nil {
		t.Fatal(err)
	}
	out, err := b.Build(ctx, p, "asan", fix, mirror)
	if err != nil || out.RebuiltFrom != "" || runs.Load() != 3 {
		t.Fatalf("fix: %v, RebuiltFrom %q after %d runs\n%s", err, out.RebuiltFrom, runs.Load(), out.LogTail)
	}
	if res := runTinyparse(t, out.BinDir); res.ExitCode != 1 || strings.Contains(res.Stderr, "Sanitizer") {
		t.Fatalf("fix run: %+v", res)
	}
}

// A kept tree that cannot be updated is dropped and the build starts clean.
func TestFromTreeUpdateFails(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	mirror, vuln := resolve(t, cache, f.RepoDir, f.Vuln)
	_, fix := resolve(t, cache, f.RepoDir, f.Fix)
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "src")
	// tinyparse.c changes in the fix. Here it is a directory with a
	// read-only one inside, which Update cannot remove.
	stuck := filepath.Join(src, "tinyparse.c", "ro")
	if err := os.MkdirAll(stuck, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stuck, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stuck, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := keepTree(ctx, cache, "k", vuln, src); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "src")
	from, err := (&Builder{}).fromTree(ctx, cache, "k", mirror, fix, dst)
	if err != nil || from != "" {
		t.Fatalf("fromTree = %q, %v; want a clean start", from, err)
	}
	if _, err := os.Lstat(dst); err == nil {
		t.Error("the half updated tree is still there")
	}
	if n := len(treeSlots(filepath.Join(cache, "trees"), "k")); n != 0 {
		t.Errorf("%d trees kept", n)
	}
}

// keepTree and takeTree, without Docker: trees are plain directories.
func TestKeepAndTakeTree(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	mirror, vuln := resolve(t, cache, f.RepoDir, f.Vuln)
	_, fix := resolve(t, cache, f.RepoDir, f.Fix)
	_, revert := resolve(t, cache, f.RepoDir, f.Revert)
	ctx := context.Background()
	const tkey = "k"

	keep := func(sha, mark string, age time.Duration) {
		t.Helper()
		src := filepath.Join(t.TempDir(), "src")
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "mark"), []byte(mark), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := keepTree(ctx, cache, tkey, sha, src); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(src); err == nil {
			t.Fatal("keepTree left src in place")
		}
		// Age the tree just kept, so the least recently used is known.
		for _, slot := range treeSlots(filepath.Join(cache, "trees"), tkey) {
			c := filepath.Join(slot, "commit")
			if b, _ := os.ReadFile(filepath.Join(slot, "src", "mark")); string(b) == mark {
				when := time.Now().Add(-age)
				if err := os.Chtimes(c, when, when); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	take := func(sha string) (from, mark string) {
		t.Helper()
		dst := filepath.Join(t.TempDir(), "src")
		from, err := takeTree(ctx, cache, tkey, mirror, sha, dst)
		if err != nil {
			t.Fatal(err)
		}
		if from == "" {
			return "", ""
		}
		b, err := os.ReadFile(filepath.Join(dst, "mark"))
		if err != nil {
			t.Fatal(err)
		}
		return from, string(b)
	}

	if from, _ := take(vuln); from != "" {
		t.Fatalf("take from nothing = %q", from)
	}
	keep(fix, "fix-old", 3*time.Hour)
	keep(vuln, "vuln", 2*time.Hour)
	keep(fix, "fix-new", time.Hour)
	// A fourth tree replaces the least recently used one, fix-old.
	keep(revert, "revert", 0)
	if n := len(treeSlots(filepath.Join(cache, "trees"), tkey)); n != maxTrees {
		t.Fatalf("%d trees kept, want %d", n, maxTrees)
	}

	// The fix is closest to fix-new (no change); vuln and revert differ
	// from it in one file.
	if from, mark := take(fix); from != fix || mark != "fix-new" {
		t.Fatalf("take(fix) = %s %q, want fix-new", from, mark)
	}
	// vuln and revert hold the same source: either is a zero-change tree.
	if from, mark := take(vuln); from != vuln && from != revert {
		t.Fatalf("take(vuln) = %s %q", from, mark)
	}
	// A tree too far from the commit stays where it is.
	old := maxRebuildChanges
	maxRebuildChanges = 0
	if from, mark := take(fix); from != "" {
		t.Fatalf("took %s %q, more than maxRebuildChanges away", from, mark)
	}
	maxRebuildChanges = old
	if from, _ := take(vuln); from == "" {
		t.Fatal("the last tree was not taken")
	}
	if from, mark := take(vuln); from != "" {
		t.Fatalf("take from an empty store = %s %q", from, mark)
	}

	// A tree whose commit the mirror does not know is dropped.
	keep(strings.Repeat("ab", 20), "unknown", 0)
	if from, _ := take(vuln); from != "" {
		t.Fatalf("took the unknown tree: %s", from)
	}
	if n := len(treeSlots(filepath.Join(cache, "trees"), tkey)); n != 0 {
		t.Fatalf("%d trees left, want the unknown one removed", n)
	}
}

func TestTreeKey(t *testing.T) {
	prof := rebuildProfile()
	k := treeKey("tinyparse", "asan", prof, "sha256:1")
	other := prof
	other.Rebuild = "make -j2"
	for what, got := range map[string]string{
		"project": treeKey("other", "asan", prof, "sha256:1"),
		"profile": treeKey("tinyparse", "ubsan", prof, "sha256:1"),
		"rebuild": treeKey("tinyparse", "asan", other, "sha256:1"),
		"image":   treeKey("tinyparse", "asan", prof, "sha256:2"),
	} {
		if got == k {
			t.Errorf("changing the %s keeps the tree key", what)
		}
	}
	if k == Key("tinyparse", "", "asan", prof, "sha256:1") {
		t.Error("tree key equals a build key")
	}
}
