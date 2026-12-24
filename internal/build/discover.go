package build

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DCchoudhury15/reprobot/internal/source"
	"github.com/DCchoudhury15/reprobot/internal/spec"
)

// Discover builds profileName of p at sha in the build sandbox, like
// Build, and returns the programs the build made: new ELF executables in
// the source tree, as paths relative to it, sorted. It keeps nothing and
// does not need the profile's outputs, so it can find them for a new
// project file (reprobot init). Shared libraries, object files and scripts
// are left out. logTail is the end of the build log, also when the build
// fails.
func (b *Builder) Discover(ctx context.Context, p *spec.Project, profileName, sha, mirrorDir string) (programs []string, logTail string, err error) {
	if p == nil {
		return nil, "", errors.New("build: nil project")
	}
	prof, ok := p.Profiles[profileName]
	if !ok {
		return nil, "", fmt.Errorf("build: project %s has no profile %q", p.ID, profileName)
	}
	if strings.TrimSpace(prof.Build) == "" {
		return nil, "", fmt.Errorf("build: profile %q has an empty build command", profileName)
	}
	if b.CacheDir == "" {
		return nil, "", errors.New("build: empty cache dir")
	}
	if err := os.MkdirAll(b.CacheDir, 0o755); err != nil {
		return nil, "", err
	}
	work, err := os.MkdirTemp(b.CacheDir, ".tmp-discover-")
	if err != nil {
		return nil, "", err
	}
	defer removeAll(work)
	srcDir := filepath.Join(work, "src")
	if err := source.Export(ctx, mirrorDir, sha, srcDir); err != nil {
		return nil, "", err
	}
	before, err := listFiles(srcDir)
	if err != nil {
		return nil, "", err
	}
	prof.Outputs = nil // nothing to copy: the programs are found below
	logTail, _, err = b.compile(ctx, p, prof, prof.Build, srcDir, work)
	if err != nil {
		return nil, logTail, err
	}
	after, err := listFiles(srcDir)
	if err != nil {
		return nil, logTail, err
	}
	for rel := range after {
		if !before[rel] && !isProbe(rel) && isProgram(filepath.Join(srcDir, rel)) {
			programs = append(programs, filepath.ToSlash(rel))
		}
	}
	sort.Strings(programs)
	return programs, logTail, nil
}

// isProbe reports whether rel is in a folder where CMake or Meson keeps the
// small programs it builds to try the compiler. They are not the project's.
func isProbe(rel string) bool {
	for _, dir := range strings.Split(filepath.ToSlash(rel), "/") {
		if dir == "CMakeFiles" || dir == "meson-private" {
			return true
		}
	}
	return false
}

// listFiles returns the regular files under dir, relative to it.
func listFiles(dir string) (map[string]bool, error) {
	files := map[string]bool{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			files[rel] = true
		}
		return nil
	})
	return files, err
}

// isProgram reports whether path is an executable ELF program: a fixed
// address executable, or a position independent one (it asks for a
// program interpreter, which shared libraries do not).
func isProgram(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm()&0o111 == 0 {
		return false
	}
	f, err := elf.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if f.Type == elf.ET_EXEC {
		return true
	}
	if f.Type != elf.ET_DYN {
		return false
	}
	for _, prog := range f.Progs {
		if prog.Type == elf.PT_INTERP {
			return true
		}
	}
	return false
}
