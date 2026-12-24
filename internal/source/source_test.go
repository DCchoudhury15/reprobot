package source

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/testutil"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.org",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.org",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestResolve(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	ctx := context.Background()
	cases := map[string]string{
		f.Vuln:     f.Vuln,
		f.Fix[:7]:  f.Fix,
		"HEAD":     f.Revert,
		"main":     f.Revert,
		"HEAD~2":   f.Vuln,
		f.Revert:   f.Revert,
		f.Vuln[:9]: f.Vuln,
	}
	var mirror string
	for ref, want := range cases {
		m, sha, err := Resolve(ctx, cache, f.RepoDir, ref)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", ref, err)
		}
		if sha != want {
			t.Errorf("Resolve(%q) = %s, want %s", ref, sha, want)
		}
		if mirror == "" {
			mirror = m
		} else if m != mirror {
			t.Errorf("mirror changed: %s vs %s", m, mirror)
		}
	}
	if !strings.HasPrefix(mirror, filepath.Join(cache, "git")+string(filepath.Separator)) || !strings.HasSuffix(mirror, ".git") {
		t.Errorf("mirror path %s", mirror)
	}
	if len(filepath.Base(mirror)) != 16+len(".git") {
		t.Errorf("mirror name %s, want 16 hex + .git", filepath.Base(mirror))
	}
}

func TestResolveUnknownRef(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	for _, ref := range []string{"0123456789abcdef0123456789abcdef01234567", "nosuchtag", "v9.9"} {
		_, _, err := Resolve(context.Background(), cache, f.RepoDir, ref)
		if !errors.Is(err, ErrUnknownRef) {
			t.Errorf("Resolve(%q) err = %v, want ErrUnknownRef", ref, err)
		}
	}
	// A tree or blob is not a commit.
	tree := gitIn(t, f.RepoDir, "rev-parse", f.Vuln+"^{tree}")
	if _, _, err := Resolve(context.Background(), cache, f.RepoDir, tree); !errors.Is(err, ErrUnknownRef) {
		t.Errorf("tree id: err = %v, want ErrUnknownRef", err)
	}
}

func TestResolveFetchFailureIsNotUnknownRef(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-repo")
	_, _, err := Resolve(context.Background(), t.TempDir(), missing, "HEAD")
	if err == nil || errors.Is(err, ErrUnknownRef) {
		t.Fatalf("err = %v, want a non ErrUnknownRef error", err)
	}

	// Fetch failure on an existing mirror: the source repo is gone.
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	if _, _, err := Resolve(context.Background(), cache, f.RepoDir, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.RepoDir); err != nil {
		t.Fatal(err)
	}
	// A tag and a full id the mirror does not have both need a fetch.
	for _, ref := range []string{"HEAD", strings.Repeat("ab", 20)} {
		_, _, err = Resolve(context.Background(), cache, f.RepoDir, ref)
		if err == nil || errors.Is(err, ErrUnknownRef) {
			t.Fatalf("fetch failure for %q: err = %v, want a non ErrUnknownRef error", ref, err)
		}
	}
}

// A full commit id that the mirror already has resolves without the
// source repo, so a repeated check works offline.
func TestResolveFullSHANeedsNoFetch(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	if _, _, err := Resolve(context.Background(), cache, f.RepoDir, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.RepoDir); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{f.Vuln, f.Fix, f.Revert} {
		_, sha, err := Resolve(context.Background(), cache, f.RepoDir, want)
		if err != nil || sha != want {
			t.Errorf("Resolve(%s) = %q, %v; want it to resolve from the mirror", want, sha, err)
		}
	}
	// A short id of the same commit still fetches, and so fails here.
	if _, _, err := Resolve(context.Background(), cache, f.RepoDir, f.Vuln[:12]); err == nil {
		t.Error("short id resolved without a fetch")
	}
}

func TestResolveRejectsBadRefs(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	for _, ref := range []string{"--upload-pack=x", "-n", "", "main HEAD", "a\tb", "main\n", "x\x00y"} {
		cache := t.TempDir()
		_, _, err := Resolve(context.Background(), cache, f.RepoDir, ref)
		if err == nil {
			t.Errorf("Resolve(%q) = nil error", ref)
			continue
		}
		// Rejected before any git command: nothing was cloned.
		if _, serr := os.Stat(filepath.Join(cache, "git")); serr == nil {
			entries, _ := os.ReadDir(filepath.Join(cache, "git"))
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".git") {
					t.Errorf("Resolve(%q) cloned %s before rejecting", ref, e.Name())
				}
			}
		}
	}
}

func TestExport(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	ctx := context.Background()
	for _, c := range []struct{ sha, want string }{
		{f.Vuln, "vuln"},
		{f.Fix, "fixed"},
		{f.Revert, "vuln"},
	} {
		mirror, sha, err := Resolve(ctx, cache, f.RepoDir, c.sha)
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(t.TempDir(), "src")
		if err := Export(ctx, mirror, sha, dest); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dest, "tinyparse.c"))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(testutil.FixtureDir(), c.want, "tinyparse.c"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("tinyparse.c at %s does not match %s", sha[:7], c.want)
		}
		if _, err := os.Stat(filepath.Join(dest, "Makefile")); err != nil {
			t.Errorf("Makefile missing: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dest, ".git")); err == nil {
			t.Error(".git exported")
		}
	}
}

func TestExportRejectsShortSHA(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	mirror, _, err := Resolve(context.Background(), t.TempDir(), f.RepoDir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, sha := range []string{f.Vuln[:7], "--output=/tmp/x", "HEAD"} {
		if err := Export(context.Background(), mirror, sha, t.TempDir()); err == nil {
			t.Errorf("Export(%q) = nil error", sha)
		}
	}
}

func TestExportKeepsModesAndInnerSymlinks(t *testing.T) {
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "scripts", "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("scripts/run.sh", filepath.Join(repo, "run")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "init")

	mirror, sha, err := Resolve(context.Background(), t.TempDir(), repo, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := Export(context.Background(), mirror, sha, dest); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dest, "scripts", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("run.sh mode %v lost the executable bit", fi.Mode())
	}
	fi, err = os.Stat(filepath.Join(dest, "data.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o111 != 0 {
		t.Errorf("data.txt mode %v is executable", fi.Mode())
	}
	if l, err := os.Readlink(filepath.Join(dest, "run")); err != nil || l != "scripts/run.sh" {
		t.Errorf("symlink run = %q, %v", l, err)
	}
}

func TestResolveSeesNewCommit(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	ctx := context.Background()
	if _, sha, err := Resolve(ctx, cache, f.RepoDir, "HEAD"); err != nil || sha != f.Revert {
		t.Fatalf("first Resolve = %s, %v", sha, err)
	}
	if err := os.WriteFile(filepath.Join(f.RepoDir, "NEWS"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, f.RepoDir, "add", "NEWS")
	gitIn(t, f.RepoDir, "commit", "-q", "-m", "news")
	newSHA := gitIn(t, f.RepoDir, "rev-parse", "HEAD")
	gitIn(t, f.RepoDir, "tag", "v1.0")

	for _, ref := range []string{"HEAD", newSHA, "v1.0"} {
		_, sha, err := Resolve(ctx, cache, f.RepoDir, ref)
		if err != nil {
			t.Fatalf("Resolve(%q) after commit: %v", ref, err)
		}
		if sha != newSHA {
			t.Errorf("Resolve(%q) = %s, want new commit %s", ref, sha, newSHA)
		}
	}
}

func TestResolveConcurrent(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	const n = 10
	var wg sync.WaitGroup
	errs := make([]error, n)
	shas := make([]string, n)
	mirrors := make([]string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mirrors[i], shas[i], errs[i] = Resolve(context.Background(), cache, f.RepoDir, f.Vuln)
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Errorf("call %d: %v", i, errs[i])
			continue
		}
		if shas[i] != f.Vuln || mirrors[i] != mirrors[0] {
			t.Errorf("call %d: %s %s", i, mirrors[i], shas[i])
		}
	}
	// Only the final mirror is left; temp clones are gone.
	entries, err := os.ReadDir(filepath.Join(cache, "git"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".clone-") {
			t.Errorf("leftover temp clone %s", e.Name())
		}
	}
}

// countFetches counts the clones and fetches Resolve makes while the test
// runs.
func countFetches(t *testing.T) *atomic.Int32 {
	var n atomic.Int32
	orig := updateMirror
	updateMirror = func(ctx context.Context, gitDir, mirrorDir, repo string) error {
		n.Add(1)
		return orig(ctx, gitDir, mirrorDir, repo)
	}
	t.Cleanup(func() { updateMirror = orig })
	return &n
}

// mirrorLock takes the lock of repo's mirror, as a fetch in progress would.
func mirrorLock(t *testing.T, cache, repo string) (unlock func()) {
	t.Helper()
	sum := sha256.Sum256([]byte(repo))
	unlock, err := lockFile(context.Background(), filepath.Join(cache, "git", hex.EncodeToString(sum[:])[:16]+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	return unlock
}

// A full commit id the mirror has needs no lock, so it does not wait
// behind another check's fetch of the same repo.
func TestResolveFullSHADoesNotWaitForAFetch(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	if _, _, err := Resolve(context.Background(), cache, f.RepoDir, "HEAD"); err != nil {
		t.Fatal(err)
	}
	unlock := mirrorLock(t, cache, f.RepoDir)
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, sha, err := Resolve(ctx, cache, f.RepoDir, f.Vuln); err != nil || sha != f.Vuln {
		t.Fatalf("Resolve(full id) while the mirror is locked = %q, %v; want it at once", sha, err)
	}
	// A tag still waits for the lock.
	short, cancel2 := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel2()
	if _, _, err := Resolve(short, cache, f.RepoDir, "HEAD"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Resolve(tag) while the mirror is locked = %v, want to wait", err)
	}
}

// Checks that wait for the lock at the same time share the fetch that
// starts after they asked, instead of fetching one after another.
func TestResolveSharesFetches(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	if _, _, err := Resolve(context.Background(), cache, f.RepoDir, "HEAD"); err != nil {
		t.Fatal(err)
	}
	fetches := countFetches(t)
	unlock := mirrorLock(t, cache, f.RepoDir) // a fetch that began before they asked
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() { _, _, errs[i] = Resolve(context.Background(), cache, f.RepoDir, "main") })
	}
	time.Sleep(100 * time.Millisecond) // all of them wait for the lock now
	unlock()
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("call %d: %v", i, err)
		}
	}
	if got := fetches.Load(); got != 1 {
		t.Errorf("%d fetches for %d checks waiting at the same time, want 1", got, n)
	}
	// A check that asks after that fetch began fetches again: it may want
	// a tag pushed since.
	if _, _, err := Resolve(context.Background(), cache, f.RepoDir, "main"); err != nil {
		t.Fatal(err)
	}
	if got := fetches.Load(); got != 2 {
		t.Errorf("%d fetches after a later check, want 2", got)
	}
}

// A stamp left from a mirror that is gone does not stop the clone.
func TestResolveClonesAMissingMirror(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	m, _, err := Resolve(context.Background(), cache, f.RepoDir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(m); err != nil {
		t.Fatal(err)
	}
	stamps, _ := filepath.Glob(filepath.Join(cache, "git", "*.fetched"))
	if len(stamps) != 1 {
		t.Fatalf("stamps %v, want 1", stamps)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(stamps[0], future, future); err != nil {
		t.Fatal(err)
	}
	if _, sha, err := Resolve(context.Background(), cache, f.RepoDir, "main"); err != nil || sha != f.Revert {
		t.Fatalf("Resolve after the mirror was removed = %q, %v", sha, err)
	}
}

type entry struct {
	name, link string
	typ        byte
	body       string
}

func makeTar(t *testing.T, entries ...entry) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Linkname: e.link, Mode: 0o644, Size: int64(len(e.body))}
		if e.typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestExtractTarRejects(t *testing.T) {
	cases := map[string][]entry{
		"absolute name":     {{name: "/etc/evil", typ: tar.TypeReg, body: "x"}},
		"dotdot name":       {{name: "a/../../evil", typ: tar.TypeReg, body: "x"}},
		"absolute symlink":  {{name: "l", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"escaping symlink":  {{name: "a/l", typ: tar.TypeSymlink, link: "../../x"}},
		"dotdot symlink":    {{name: "l", typ: tar.TypeSymlink, link: ".."}},
		"write via symlink": {{name: "l", typ: tar.TypeSymlink, link: "."}, {name: "l/x", typ: tar.TypeReg, body: "x"}},
		// Lexically "d/l/x -> .." stays inside, but d/l points at the top,
		// so the link would really land at the top and point outside.
		"chained symlink": {
			{name: "d/", typ: tar.TypeDir},
			{name: "d/l", typ: tar.TypeSymlink, link: ".."},
			{name: "d/l/x", typ: tar.TypeSymlink, link: ".."},
		},
		"overwrite symlink": {{name: "f", typ: tar.TypeSymlink, link: "g"}, {name: "f", typ: tar.TypeReg, body: "x"}},
		"hard link":         {{name: "f", typ: tar.TypeReg, body: "x"}, {name: "h", typ: tar.TypeLink, link: "f"}},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dest := filepath.Join(root, "dest")
			if err := os.Mkdir(dest, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := extractTar(makeTar(t, entries...), dest); err == nil {
				t.Fatal("extractTar = nil error")
			}
			// Nothing may appear outside dest.
			out, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != 1 {
				t.Fatalf("files written outside dest: %v", out)
			}
		})
	}
}

func TestExtractTarAllowsInnerSymlinks(t *testing.T) {
	dest := t.TempDir()
	err := extractTar(makeTar(t,
		entry{name: "a/", typ: tar.TypeDir},
		entry{name: "a/f", typ: tar.TypeReg, body: "hi"},
		entry{name: "a/up", typ: tar.TypeSymlink, link: "../b"},
		entry{name: "self", typ: tar.TypeSymlink, link: "."},
	), dest)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "a", "f")); err != nil || string(b) != "hi" {
		t.Fatalf("a/f = %q, %v", b, err)
	}
}

func TestLine(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	ctx := context.Background()
	mirror, _, err := Resolve(ctx, t.TempDir(), f.RepoDir, f.Vuln)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(testutil.FixtureDir(), "vuln", "tinyparse.c"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for _, n := range []int{1, len(lines) / 2, len(lines)} {
		got, err := Line(ctx, mirror, f.Vuln, "tinyparse.c", n)
		if err != nil || got != lines[n-1] {
			t.Errorf("line %d = %q, %v; want %q", n, got, err, lines[n-1])
		}
	}
	if got, err := Line(ctx, mirror, f.Vuln, "./tinyparse.c", 1); err != nil || got != lines[0] {
		t.Errorf("./tinyparse.c line 1 = %q, %v", got, err)
	}
	for _, c := range []struct {
		sha, rel string
		n        int
	}{
		{f.Vuln, "tinyparse.c", len(lines) + 2},
		{f.Vuln, "tinyparse.c", 0},
		{f.Vuln, "missing.c", 1},
		{f.Vuln, "../tinyparse.c", 1},
		{f.Vuln, "/tinyparse.c", 1},
		{f.Vuln, ".", 1},
		{f.Vuln[:7], "tinyparse.c", 1},
		{"HEAD", "tinyparse.c", 1},
	} {
		if got, err := Line(ctx, mirror, c.sha, c.rel, c.n); err == nil {
			t.Errorf("Line(%q, %q, %d) = %q, want an error", c.sha, c.rel, c.n, got)
		}
	}
}

func TestFirstParentPath(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet", "-b", "main")
	commit := func(msg string) string {
		gitIn(t, dir, "commit", "--quiet", "--allow-empty", "-m", msg)
		return gitIn(t, dir, "rev-parse", "HEAD")
	}
	a := commit("a")
	b := commit("b")
	gitIn(t, dir, "checkout", "--quiet", "-b", "side")
	d := commit("d")
	e := commit("e")
	gitIn(t, dir, "checkout", "--quiet", "main")
	c := commit("c")
	gitIn(t, dir, "merge", "--quiet", "--no-ff", "-m", "m", "side")
	m := gitIn(t, dir, "rev-parse", "HEAD")
	f := commit("f")
	gitIn(t, dir, "checkout", "--quiet", "--orphan", "other")
	z := commit("z")
	_ = e

	ctx := context.Background()
	mirror, _, err := Resolve(ctx, t.TempDir(), dir, f)
	if err != nil {
		t.Fatal(err)
	}
	got, err := FirstParentPath(ctx, mirror, a, f)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{b, c, m, f}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("path a..f = %v, want %v (b c m f)", got, want)
	}
	if got, err := FirstParentPath(ctx, mirror, c, m); err != nil || len(got) != 1 || got[0] != m {
		t.Errorf("path c..m = %v, %v; want [m]", got, err)
	}
	for _, bad := range []struct{ name, good, bad string }{
		{"same commit", f, f},
		{"good after bad", f, a},
		{"good on a merged branch", d, f},
		{"unrelated history", z, f},
	} {
		if got, err := FirstParentPath(ctx, mirror, bad.good, bad.bad); !errors.Is(err, ErrBadRange) {
			t.Errorf("%s: got %v, %v; want ErrBadRange", bad.name, got, err)
		}
	}
	if _, err := FirstParentPath(ctx, mirror, a[:7], f); err == nil || errors.Is(err, ErrBadRange) {
		t.Errorf("short id: err = %v, want a plain error", err)
	}
}

// stuckGit puts a git first in PATH that hangs on one command and is the
// real git for every other one.
func stuckGit(t *testing.T, command string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do [ \"$a\" = " + command + " ] && exec sleep 60; done\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// When the time runs out while git works, git gets killed. The error must
// say that the time ran out: "signal: killed" reads like a crash or like
// too little memory.
func TestTimeLimitDuringGit(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	mirror, _, err := Resolve(context.Background(), cache, f.RepoDir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	tree := t.TempDir()
	if err := Export(context.Background(), mirror, f.Vuln, tree); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	for _, tc := range []struct {
		name, command string
		call          func(context.Context) error
	}{
		{"clone", "clone", func(ctx context.Context) error {
			_, _, err := Resolve(ctx, empty, f.RepoDir, "HEAD")
			return err
		}},
		{"fetch", "fetch", func(ctx context.Context) error {
			_, _, err := Resolve(ctx, cache, f.RepoDir, "HEAD")
			return err
		}},
		{"export", "archive", func(ctx context.Context) error {
			return Export(ctx, mirror, f.Vuln, filepath.Join(empty, "export"))
		}},
		{"update", "archive", func(ctx context.Context) error {
			return Update(ctx, mirror, f.Vuln, f.Fix, tree)
		}},
		{"path", "merge-base", func(ctx context.Context) error {
			_, err := FirstParentPath(ctx, mirror, f.Vuln, f.Fix)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stuckGit(t, tc.command)
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			err := tc.call(ctx)
			if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "killed") {
				t.Errorf("error = %v, want the deadline error", err)
			}
		})
	}
}
