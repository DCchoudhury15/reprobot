package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/build"
)

const cacheUsage = `usage: reprobot cache prune [--cache DIR] [--unused-for AGE] [--dry-run]

Removes cached builds that no check has used for AGE (default 30d). A
build counts as used when it is made and each time a check finds it in the
cache. Build trees kept for a profile's rebuild command go the same way,
counted as used when a build keeps one. Git mirrors stay.

  --cache DIR       the cache dir (default $XDG_CACHE_HOME/reprobot, else
                    ~/.cache/reprobot; a worker uses DATA/cache)
  --unused-for AGE  for example 30d, 12h or 90m
  --dry-run         only list what would be removed`

func cacheCmd(args []string, stdout, stderr io.Writer, now time.Time) int {
	if len(args) == 0 || args[0] != "prune" {
		fmt.Fprintln(stderr, cacheUsage)
		return 2
	}
	fs := flag.NewFlagSet("cache prune", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cache := fs.String("cache", "", "")
	unused := fs.String("unused-for", "30d", "")
	dry := fs.Bool("dry-run", false, "")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, cacheUsage)
			return 0
		}
		fmt.Fprintf(stderr, "reprobot cache prune: %v\n\n%s\n", err, cacheUsage)
		return 2
	}
	age, err := parseAge(*unused)
	if err != nil || fs.NArg() > 0 {
		if err == nil {
			err = fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
		}
		fmt.Fprintf(stderr, "reprobot cache prune: %v\n\n%s\n", err, cacheUsage)
		return 2
	}
	if *cache == "" {
		if *cache, err = defaultCacheDir(); err != nil {
			fmt.Fprintf(stderr, "reprobot cache prune: %v\n", err)
			return 1
		}
	}
	pruned, err := build.Prune(*cache, now.Add(-age), *dry)
	if err != nil {
		fmt.Fprintf(stderr, "reprobot cache prune: %v\n", err)
		return 1
	}
	var total int64
	builds, trees := 0, 0
	for _, p := range pruned {
		total += p.Bytes
		what := ""
		if p.Tree {
			trees++
			what = "tree "
		} else {
			builds++
		}
		fmt.Fprintf(stdout, "%s%s  last used %s  %s\n", what, p.Key[:min(16, len(p.Key))], p.LastUsed.Format("2006-01-02"), size(p.Bytes))
	}
	verb := "removed"
	if *dry {
		verb = "would remove"
	}
	treeNote := ""
	if trees > 0 {
		treeNote = fmt.Sprintf(" and %d build trees", trees)
	}
	fmt.Fprintf(stdout, "%s %d builds%s, %s\n", verb, builds, treeNote, size(total))
	return 0
}

// parseAge reads a duration that may also be given in days: 30d.
func parseAge(s string) (time.Duration, error) {
	var d time.Duration
	var err error
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var days int
		days, err = strconv.Atoi(n)
		d = time.Duration(days) * 24 * time.Hour
	} else {
		d, err = time.ParseDuration(s)
	}
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("--unused-for %q is not a positive age like 30d or 12h", s)
	}
	return d, nil
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
