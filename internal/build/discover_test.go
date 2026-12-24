package build

import (
	"context"
	"debug/elf"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DCchoudhury15/reprobot/internal/sandbox"
	"github.com/DCchoudhury15/reprobot/internal/testutil"
)

// elfFile returns a file of this host whose ELF type and program
// interpreter are as asked, or skips the test.
func elfFile(t *testing.T, typ elf.Type, interp bool, candidates ...string) string {
	t.Helper()
	for _, c := range candidates {
		real, err := filepath.EvalSymlinks(c)
		if err != nil {
			continue
		}
		f, err := elf.Open(real)
		if err != nil {
			continue
		}
		has := false
		for _, p := range f.Progs {
			has = has || p.Type == elf.PT_INTERP
		}
		f.Close()
		if f.Type == typ && has == interp {
			return real
		}
	}
	t.Skipf("no %v ELF file (interpreter %v) among %v on this host", typ, interp, candidates)
	return ""
}

func copyTo(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, mode); err != nil {
		t.Fatal(err)
	}
	// WriteFile keeps the mode of a file that is already there.
	if err := os.Chmod(dst, mode); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverFindsTheNewPrograms(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pie := elfFile(t, elf.ET_DYN, true, "/usr/bin/true", "/bin/true", "/usr/bin/env")
	lib := elfFile(t, elf.ET_DYN, false, "/lib/x86_64-linux-gnu/libm.so.6", "/usr/lib/x86_64-linux-gnu/libm.so.6",
		"/lib64/libm.so.6", "/lib/aarch64-linux-gnu/libm.so.6", "/usr/lib/libm.so.6")

	f := testutil.NewTinyparseRepo(t)
	b := &Builder{CacheDir: t.TempDir()}
	mirror, sha := resolve(t, b.CacheDir, f.RepoDir, f.Vuln)
	var cmd string
	b.run = func(_ context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
		cmd = strings.Join(s.Cmd, " ")
		src := s.Mounts[0].Source
		copyTo(t, self, filepath.Join(src, "tool"), 0o755)          // fixed address program
		copyTo(t, pie, filepath.Join(src, "src", "app"), 0o755)     // position independent program
		copyTo(t, lib, filepath.Join(src, "lib", "libx.so"), 0o755) // shared library
		copyTo(t, self, filepath.Join(src, "notexec"), 0o644)       // program without x bit
		copyTo(t, "/dev/null", filepath.Join(src, "run.sh"), 0o755) // empty "script"
		copyTo(t, self, filepath.Join(src, "tinyparse.c"), 0o755)   // a file the repo already had
		// What CMake and Meson build to try the compiler.
		copyTo(t, pie, filepath.Join(src, "build", "CMakeFiles", "3.31.6", "CompilerIdC", "a.out"), 0o755)
		copyTo(t, pie, filepath.Join(src, "build", "meson-private", "sanitycheckc.exe"), 0o755)
		return sandbox.Outcome{}, nil
	}
	p := tinyparseProject(t, f.RepoDir)
	prof := p.Profiles["asan"]
	prof.Outputs = nil // init does not know them yet
	p.Profiles["asan"] = prof
	got, _, err := b.Discover(context.Background(), p, "asan", sha, mirror)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "src/app,tool" {
		t.Errorf("Discover = %q, want [src/app tool]", got)
	}
	if !strings.Contains(cmd, prof.Build) {
		t.Errorf("sandbox ran %q, want the profile's build %q", cmd, prof.Build)
	}
	if left, _ := filepath.Glob(filepath.Join(b.CacheDir, ".tmp-discover-*")); len(left) != 0 {
		t.Errorf("work dirs left behind: %v", left)
	}
}

func TestDiscoverReportsAFailedBuild(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	b := &Builder{CacheDir: t.TempDir()}
	mirror, sha := resolve(t, b.CacheDir, f.RepoDir, f.Vuln)
	b.run = func(context.Context, sandbox.Spec) (sandbox.Outcome, error) {
		return sandbox.Outcome{ExitCode: 2, Stderr: "configure: error: no TLS"}, nil
	}
	got, tail, err := b.Discover(context.Background(), tinyparseProject(t, f.RepoDir), "asan", sha, mirror)
	if !errors.Is(err, ErrBuildFailed) || got != nil || !strings.Contains(tail, "no TLS") {
		t.Errorf("Discover = %q, %q, %v; want ErrBuildFailed with the log", got, tail, err)
	}
}
