package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/source"
	"github.com/DCchoudhury15/reprobot/internal/spec"
)

// Kept build trees, for profiles with a rebuild command:
//
//	trees/<tkey>-<n>/src     the source tree as the build left it
//	trees/<tkey>-<n>/commit  the commit it holds; its mtime is the last use
//	trees/<tkey>.lock        flock held while a tree is taken or kept
//
// tkey covers everything in the build key but the commit, so a tree is only
// reused for the same project, profile and image. A build takes a tree out
// (a rename), so no two builds ever share one.

// maxTrees is how many trees are kept per profile: a bisect builds up to
// three commits at the same time.
const maxTrees = 3

// maxRebuildChanges is the most paths a commit may differ from a kept tree
// by for a build to start from that tree. Past it, most of the tree builds
// again anyway, and a big jump is the most likely to change the build
// system in ways an incremental build misses, so the build starts clean.
var maxRebuildChanges = 500

// treeKey is the build key without the commit.
func treeKey(projectID, profileName string, prof spec.Profile, imageDigest string) string {
	h := sha256.New()
	putString(h, "reprobot-tree-v1")
	putString(h, Key(projectID, "", profileName, prof, imageDigest))
	return hex.EncodeToString(h.Sum(nil))
}

// treeSlots lists the kept trees of tkey.
func treeSlots(treesDir, tkey string) []string {
	m, _ := filepath.Glob(filepath.Join(treesDir, tkey+"-*"))
	return m
}

// takeTree moves the kept tree of tkey that differs least from sha to dst,
// which must not exist, and returns the commit it holds. It returns "" when
// no tree is kept, or the closest is more than maxRebuildChanges away. A
// tree whose commit the mirror does not know is removed.
func takeTree(ctx context.Context, cacheDir, tkey, mirrorDir, sha, dst string) (string, error) {
	treesDir := filepath.Join(cacheDir, "trees")
	if err := os.MkdirAll(treesDir, 0o755); err != nil {
		return "", err
	}
	unlock, err := lockFile(ctx, filepath.Join(treesDir, tkey+".lock"))
	if err != nil {
		return "", err
	}
	defer unlock()
	best, bestCommit, bestN := "", "", 0
	for _, slot := range treeSlots(treesDir, tkey) {
		b, err := os.ReadFile(filepath.Join(slot, "commit"))
		commit := strings.TrimSpace(string(b))
		n := 0
		if err == nil {
			n, err = source.Changed(ctx, mirrorDir, commit, sha)
		}
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			removeAll(slot)
			continue
		}
		if best == "" || n < bestN {
			best, bestCommit, bestN = slot, commit, n
		}
	}
	if best == "" || bestN > maxRebuildChanges {
		return "", nil
	}
	if err := os.Rename(filepath.Join(best, "src"), dst); err != nil {
		return "", err
	}
	removeAll(best)
	return bestCommit, nil
}

// keepTree keeps src, the tree a good build of sha left, for later builds
// of tkey. When maxTrees are kept already, the least recently used goes.
// src is moved, so on success it no longer exists.
func keepTree(ctx context.Context, cacheDir, tkey, sha, src string) error {
	treesDir := filepath.Join(cacheDir, "trees")
	if err := os.MkdirAll(treesDir, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(treesDir, ".tmp-")
	if err != nil {
		return err
	}
	defer removeAll(stage)
	if err := os.Rename(src, filepath.Join(stage, "src")); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "commit"), []byte(sha+"\n"), 0o644); err != nil {
		return err
	}

	unlock, err := lockFile(ctx, filepath.Join(treesDir, tkey+".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	slot := ""
	var oldest time.Time
	for n := range maxTrees {
		p := filepath.Join(treesDir, tkey+"-"+strconv.Itoa(n))
		st, err := os.Stat(filepath.Join(p, "commit"))
		if errors.Is(err, fs.ErrNotExist) {
			if _, err := os.Lstat(p); err == nil {
				removeAll(p) // half a tree: no commit file
			}
			slot = p
			break
		}
		if err == nil && (slot == "" || st.ModTime().Before(oldest)) {
			slot, oldest = p, st.ModTime()
		}
	}
	if slot == "" {
		return errors.New("no tree slot")
	}
	if _, err := os.Lstat(slot); err == nil {
		removeAll(slot)
	}
	return os.Rename(stage, slot)
}
