package source

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// write creates the files (path -> content) under dir. A content starting
// with "->" makes a symlink, and a path ending in "*x" an executable.
func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, "*x") {
			name = strings.TrimSuffix(name, "*x")
			mode = 0o755
		}
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if target, ok := strings.CutPrefix(content, "->"); ok {
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
}

// updateRepo makes a repo with two commits and returns its mirror and the
// two shas.
func updateRepo(t *testing.T) (mirror, from, to string) {
	t.Helper()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	write(t, repo, map[string]string{
		"keep.c":       "keep\n",
		"change.c":     "old\n",
		"gone.c":       "gone\n",
		"flip":         "a file at from, a dir at to\n",
		"dir/inner.c":  "inner old\n",
		"link":         "->keep.c",
		"run.sh":       "#!/bin/sh\n",
		"odd/[x]*?.c":  "pattern characters\n",
		"dir2/sub/f.c": "becomes a file\n",
	})
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "from")
	from = gitIn(t, repo, "rev-parse", "HEAD")

	for _, p := range []string{"gone.c", "flip", "link", "dir2"} {
		if err := os.RemoveAll(filepath.Join(repo, p)); err != nil {
			t.Fatal(err)
		}
	}
	write(t, repo, map[string]string{
		"change.c":    "new\n",
		"flip/x.c":    "now in a dir\n",
		"dir/inner.c": "inner new\n",
		"new/add.c":   "added\n",
		"link":        "->change.c",
		"run.sh*x":    "#!/bin/sh\necho hi\n",
		"odd/[x]*?.c": "pattern characters, changed\n",
		"dir2":        "a file now\n",
		":!keep.c":    "read as an exclude pattern unless paths are literal\n",
	})
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "to")
	to = gitIn(t, repo, "rev-parse", "HEAD")

	mirror, _, err := Resolve(context.Background(), t.TempDir(), repo, to)
	if err != nil {
		t.Fatal(err)
	}
	return mirror, from, to
}

// snapshot reads every file and symlink under dir: path -> content, or
// "->target" for a symlink, with " (x)" added for an executable.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.Type()&fs.ModeSymlink != 0 {
			l, err := os.Readlink(p)
			out[rel] = "->" + l
			return err
		}
		b, err := os.ReadFile(p)
		fi, _ := d.Info()
		s := string(b)
		if fi.Mode().Perm()&0o100 != 0 {
			s += " (x)"
		}
		out[rel] = s
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUpdate(t *testing.T) {
	for _, full := range []bool{false, true} {
		name := "pathspecs"
		if full {
			name = "whole tree"
		}
		t.Run(name, func(t *testing.T) {
			if full {
				old := maxPathspecBytes
				maxPathspecBytes = 0
				t.Cleanup(func() { maxPathspecBytes = old })
			}
			testUpdate(t)
		})
	}
}

func testUpdate(t *testing.T) {
	ctx := context.Background()
	mirror, from, to := updateRepo(t)
	dest := t.TempDir()
	if err := Export(ctx, mirror, from, dest); err != nil {
		t.Fatal(err)
	}
	// What a build leaves behind: object files, and a file at a path that
	// the next commit adds.
	write(t, dest, map[string]string{"keep.o": "object\n", "new/add.c": "generated\n"})
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{"keep.c", "keep.o", "change.c"} {
		if err := os.Chtimes(filepath.Join(dest, p), old, old); err != nil {
			t.Fatal(err)
		}
	}

	if err := Update(ctx, mirror, from, to, dest); err != nil {
		t.Fatal(err)
	}

	clean := t.TempDir()
	if err := Export(ctx, mirror, to, clean); err != nil {
		t.Fatal(err)
	}
	want := snapshot(t, clean)
	want["keep.o"] = "object\n"
	got := snapshot(t, dest)
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s = %q, want %q", p, got[p], w)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s is left over", p)
		}
	}
	for p, wantOld := range map[string]bool{"keep.c": true, "keep.o": true, "change.c": false} {
		fi, err := os.Stat(filepath.Join(dest, p))
		if err != nil {
			t.Fatal(err)
		}
		if isOld := fi.ModTime().Equal(old); isOld != wantOld {
			t.Errorf("%s mtime %v: kept old time = %v, want %v", p, fi.ModTime(), isOld, wantOld)
		}
	}
}

func TestUpdateSameCommit(t *testing.T) {
	ctx := context.Background()
	mirror, from, _ := updateRepo(t)
	dest := t.TempDir()
	if err := Export(ctx, mirror, from, dest); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dest)
	if err := Update(ctx, mirror, from, from, dest); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, dest); len(got) != len(before) {
		t.Errorf("same commit update changed the tree: %d files, was %d", len(got), len(before))
	}
	if n, err := Changed(ctx, mirror, from, from); err != nil || n != 0 {
		t.Errorf("Changed(from, from) = %d, %v", n, err)
	}
}

func TestChanged(t *testing.T) {
	mirror, from, to := updateRepo(t)
	n, err := Changed(context.Background(), mirror, from, to)
	if err != nil {
		t.Fatal(err)
	}
	// change.c, gone.c, flip, flip/x.c, dir/inner.c, new/add.c, link,
	// run.sh, odd/[x]*?.c, dir2/sub/f.c, dir2, :!keep.c
	if n != 12 {
		t.Errorf("Changed = %d, want 12", n)
	}
	if _, err := Changed(context.Background(), mirror, from[:7], to); err == nil {
		t.Error("Changed with a short sha = nil error")
	}
}

// A build can leave symlinks in its tree. Update must never write or
// delete through them.
func TestUpdateStaysInTree(t *testing.T) {
	ctx := context.Background()
	mirror, from, to := updateRepo(t)

	t.Run("changed file is a symlink", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "victim")
		write(t, filepath.Dir(outside), map[string]string{"victim": "keep me\n"})
		dest := t.TempDir()
		if err := Export(ctx, mirror, from, dest); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dest, "change.c")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dest, "change.c")); err != nil {
			t.Fatal(err)
		}
		if err := Update(ctx, mirror, from, to, dest); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(outside); string(b) != "keep me\n" {
			t.Errorf("file outside the tree = %q", b)
		}
		fi, err := os.Lstat(filepath.Join(dest, "change.c"))
		if err != nil || !fi.Mode().IsRegular() {
			t.Errorf("change.c is not a regular file: %v %v", fi, err)
		}
	})

	t.Run("parent dir is a symlink", func(t *testing.T) {
		outside := t.TempDir()
		write(t, outside, map[string]string{"inner.c": "keep me\n"})
		dest := t.TempDir()
		if err := Export(ctx, mirror, from, dest); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(dest, "dir")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dest, "dir")); err != nil {
			t.Fatal(err)
		}
		err := Update(ctx, mirror, from, to, dest)
		if err == nil || !strings.Contains(err.Error(), "under a symlink") {
			t.Errorf("Update = %v, want an under a symlink error", err)
		}
		if b, _ := os.ReadFile(filepath.Join(outside, "inner.c")); !bytes.Equal(b, []byte("keep me\n")) {
			t.Errorf("file outside the tree = %q", b)
		}
	})
}

func TestUpdateRefusesLinkOutOfTree(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	write(t, repo, map[string]string{"a.c": "a\n"})
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "from")
	from := gitIn(t, repo, "rev-parse", "HEAD")
	write(t, repo, map[string]string{"sub/esc": "->../../outside"})
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "to")
	to := gitIn(t, repo, "rev-parse", "HEAD")
	mirror, _, err := Resolve(ctx, t.TempDir(), repo, to)
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := Export(ctx, mirror, from, dest); err != nil {
		t.Fatal(err)
	}
	err = Update(ctx, mirror, from, to, dest)
	if err == nil || !strings.Contains(err.Error(), "leaves the tree") {
		t.Errorf("Update = %v, want a leaves the tree error", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "sub", "esc")); err == nil {
		t.Error("the symlink was made")
	}
}

func TestParseRawDiff(t *testing.T) {
	good := ":100644 100644 aaaa bbbb M\x00a.c\x00:100644 000000 aaaa 0000 D\x00b c.c\x00"
	got, err := parseRawDiff([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != (change{"a.c", "100644"}) || got[1] != (change{"b c.c", "000000"}) {
		t.Errorf("parseRawDiff = %+v", got)
	}
	for _, bad := range []string{
		"100644 100644 aaaa bbbb M\x00a.c\x00", // no colon
		":100644 aaaa bbbb M\x00a.c\x00",       // four fields
		":100644 100644 aaaa bbbb M",           // no path
	} {
		if _, err := parseRawDiff([]byte(bad)); err == nil {
			t.Errorf("parseRawDiff(%q) = nil error", bad)
		}
	}
}
