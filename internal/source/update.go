package source

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// change is one path that differs between two commits.
type change struct {
	path    string // slash-separated, as git prints it
	newMode string // "000000" when the path is gone at the new commit
}

// maxPathspecBytes bounds the paths Update names on the git archive command
// line. More than that and it reads the whole tree and picks the files.
var maxPathspecBytes = 64 << 10

// diff lists the paths that differ between commits from and to.
func diff(ctx context.Context, mirrorDir, from, to string) ([]change, error) {
	if !isFullSHA(from) || !isFullSHA(to) {
		return nil, fmt.Errorf("source: diff needs full commit shas, got %q and %q", from, to)
	}
	out, err := git(ctx, "-C", mirrorDir, "diff-tree", "-r", "-z", "--no-renames", "--no-abbrev", from, to)
	if err != nil {
		return nil, fmt.Errorf("git diff-tree %s %s: %w", from, to, err)
	}
	return parseRawDiff(out)
}

// parseRawDiff reads `git diff-tree -r -z` output: for each path a
// ":oldmode newmode oldsha newsha status" field, a NUL, the path, a NUL.
func parseRawDiff(out []byte) ([]change, error) {
	var changes []change
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		meta := string(fields[i])
		if meta == "" {
			continue
		}
		parts := strings.Fields(meta)
		if !strings.HasPrefix(meta, ":") || len(parts) != 5 || i+1 >= len(fields) {
			return nil, fmt.Errorf("unexpected git diff-tree output %q", meta)
		}
		i++
		changes = append(changes, change{path: string(fields[i]), newMode: parts[1]})
	}
	return changes, nil
}

// Changed returns how many paths differ between commits from and to.
func Changed(ctx context.Context, mirrorDir, from, to string) (int, error) {
	changes, err := diff(ctx, mirrorDir, from, to)
	return len(changes), err
}

// Update turns dest, an export of commit from, into an export of commit to.
// It rewrites only the paths that differ between the two commits and leaves
// every other file as it is, with its old modification time, so a build
// tree keeps its object files and make rebuilds only what changed. Files a
// build added are kept unless a path of to replaces them.
//
// All writes go through an os.Root on dest, and a path under a symlink is
// refused, so whatever a build left in dest, Update writes nothing outside
// it. On error dest is left half updated and must be thrown away.
func Update(ctx context.Context, mirrorDir, from, to, dest string) error {
	changes, err := diff(ctx, mirrorDir, from, to)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()

	// Remove every changed path first: a file at from may be a directory at
	// to, or the other way round.
	want := map[string]bool{}
	var paths []string
	size := 0
	for _, c := range changes {
		rel, err := cleanName(c.path)
		if err != nil {
			return err
		}
		if err := noSymlinkParents(dest, rel); err != nil {
			return err
		}
		if err := root.RemoveAll(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		switch c.newMode {
		case "000000", "160000": // gone, or a submodule (git archive writes none)
			continue
		}
		want[rel] = true
		paths = append(paths, c.path)
		size += len(c.path) + 1
	}
	if len(want) == 0 {
		return nil
	}
	if size > maxPathspecBytes {
		paths = nil
	}
	if err := archiveInto(ctx, mirrorDir, to, paths, root, dest, want); err != nil {
		return fmt.Errorf("update %s to %s: %w", from, to, err)
	}
	for rel := range want {
		return fmt.Errorf("update %s to %s: %s is missing from the archive", from, to, rel)
	}
	return nil
}

// archiveInto streams `git archive sha [paths]` and writes the entries in
// want through root, deleting each from want once it is written.
func archiveInto(ctx context.Context, mirrorDir, sha string, paths []string, root *os.Root, dest string, want map[string]bool) error {
	gitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := append([]string{"-C", mirrorDir, "archive", "--format=tar", sha, "--"}, paths...)
	var stderr bytes.Buffer
	cmd := exec.CommandContext(gitCtx, "git", args...)
	// Paths are file names, not patterns.
	cmd.Env = append(gitEnv(), "GIT_LITERAL_PATHSPECS=1")
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	r, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	xerr := writeWanted(tar.NewReader(r), root, dest, want)
	if xerr != nil {
		cancel()
	}
	werr := cmd.Wait()
	if ctx.Err() != nil && (xerr != nil || werr != nil) {
		return fmt.Errorf("git archive: %w", ctx.Err())
	}
	if xerr != nil {
		return xerr
	}
	if werr != nil {
		return fmt.Errorf("git archive: %w: %s", werr, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func writeWanted(tr *tar.Reader, root *os.Root, dest string, want map[string]bool) error {
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader || h.Typeflag == tar.TypeDir {
			continue
		}
		rel, err := cleanName(h.Name)
		if err != nil {
			return err
		}
		if !want[rel] {
			continue
		}
		if err := noSymlinkParents(dest, rel); err != nil {
			return err
		}
		if dir := filepath.Dir(rel); dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		switch h.Typeflag {
		case tar.TypeReg:
			perm := os.FileMode(h.Mode) & 0o777
			f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm|0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := linkInside(h.Name, rel, h.Linkname); err != nil {
				return err
			}
			if err := root.Symlink(h.Linkname, rel); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported tar entry %s (type %q)", h.Name, h.Typeflag)
		}
		delete(want, rel)
	}
}

// linkInside fails when a symlink at rel pointing to link would leave the
// tree it is in.
func linkInside(name, rel, link string) error {
	if link == "" || filepath.IsAbs(link) {
		return fmt.Errorf("symlink %s -> %q leaves the tree", name, link)
	}
	resolved := filepath.Join(filepath.Dir(rel), filepath.FromSlash(link))
	if resolved == ".." || strings.HasPrefix(resolved, ".."+string(filepath.Separator)) {
		return fmt.Errorf("symlink %s -> %q leaves the tree", name, link)
	}
	return nil
}
