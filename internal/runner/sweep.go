package runner

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// staleAge is how old a temp entry in the cache dir must be before a sweep
// removes it. The process that makes an entry removes it when it is done,
// so one is left only when that process was killed. No build or run lasts
// this long, so an entry this old belongs to no one.
const staleAge = 24 * time.Hour

// sweepPatterns are the temp entries of the cache dir: reporter files and
// report dirs of runs, build work dirs, half written helper binaries and
// half cloned git mirrors.
var sweepPatterns = []string{"tmp/poc-*", "tmp/out-*", "builds/.tmp-*", "bin/.*", "git/.clone-*", "trees/.tmp-*"}

// swept holds the cache dirs this process has swept.
var swept sync.Map

// sweepOnce sweeps cacheDir the first time this process uses it.
func sweepOnce(cacheDir string) {
	if _, done := swept.LoadOrStore(cacheDir, true); !done {
		sweep(cacheDir, time.Now())
	}
}

// sweep removes the temp entries of cacheDir that were last changed more
// than staleAge before now, and returns their paths. Errors are skipped:
// the next process tries again.
func sweep(cacheDir string, now time.Time) []string {
	var removed []string
	for _, pat := range sweepPatterns {
		matches, _ := filepath.Glob(filepath.Join(cacheDir, pat))
		for _, p := range matches {
			st, err := os.Lstat(p)
			if err != nil || now.Sub(st.ModTime()) < staleAge {
				continue
			}
			if removeTree(p) == nil {
				removed = append(removed, p)
			}
		}
	}
	return removed
}

// removeTree removes p, first making directories writable if a build left
// read-only ones behind.
func removeTree(p string) error {
	if os.RemoveAll(p) == nil {
		return nil
	}
	_ = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(q, 0o700)
		}
		return nil
	})
	return os.RemoveAll(p)
}
