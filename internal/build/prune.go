package build

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Pruned is one build, or one kept build tree, that Prune removed or
// would remove in a dry run.
type Pruned struct {
	Key      string
	Tree     bool // a build tree kept for rebuilds, not a build
	LastUsed time.Time
	Bytes    int64
}

// Prune removes the cached builds under cacheDir that no check has used
// since before. A build counts as used when it is made and every time a
// check finds it in the cache. A build whose key is locked (being built
// right now) is left alone. With dryRun it only says what it would
// remove. Kept build trees go the same way: a tree counts as used when a
// build keeps it. Builds and trees are listed oldest first.
func Prune(cacheDir string, before time.Time, dryRun bool) ([]Pruned, error) {
	builds, err := prune(filepath.Join(cacheDir, "builds"), "done", false, before, dryRun)
	if err != nil {
		return nil, err
	}
	trees, err := prune(filepath.Join(cacheDir, "trees"), "commit", true, before, dryRun)
	if err != nil {
		return nil, err
	}
	out := append(builds, trees...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastUsed.Before(out[j].LastUsed) })
	return out, nil
}

// prune removes the entries of dir whose marker file is older than before.
// A build entry is locked by <key>.lock, a tree <tkey>-<n> by <tkey>.lock.
func prune(dir, marker string, trees bool, before time.Time, dryRun bool) ([]Pruned, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Pruned
	for _, e := range entries {
		key := e.Name()
		if !e.IsDir() || strings.HasPrefix(key, ".") {
			continue
		}
		entry := filepath.Join(dir, key)
		st, err := os.Stat(filepath.Join(entry, marker))
		if err != nil || !st.ModTime().Before(before) {
			continue
		}
		lock := key
		if trees {
			i := strings.LastIndexByte(key, '-')
			if i < 0 {
				continue
			}
			lock = key[:i]
		}
		p := Pruned{Key: key, Tree: trees, LastUsed: st.ModTime(), Bytes: dirSize(entry)}
		if !dryRun {
			unlock, ok := tryLock(filepath.Join(dir, lock+".lock"))
			if !ok {
				continue
			}
			// The lock file stays: removing it could let two builders of
			// this key each lock a different file.
			removeAll(entry)
			unlock()
			if _, err := os.Lstat(entry); err == nil {
				continue
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// markUsed records that a check used the build in entry.
func markUsed(entry string) {
	now := time.Now()
	_ = os.Chtimes(filepath.Join(entry, "done"), now, now)
}

// tryLock takes the flock on path if nobody holds it.
func tryLock(path string) (unlock func(), ok bool) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, false
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, true
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}
