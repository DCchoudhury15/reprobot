package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// buildStatic builds the crash check as a small static program.
func buildStatic(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds a program")
	}
	root, err := findModRoot()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "prog")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/reprobot-watch/")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func TestCopyStatic(t *testing.T) {
	exe := buildStatic(t)
	binDir := filepath.Join(t.TempDir(), "bin")
	bin, err := copyStatic(exe, binDir)
	if err != nil || bin == "" {
		t.Fatalf("copyStatic = %q, %v", bin, err)
	}
	if filepath.Dir(bin) != binDir || !strings.HasPrefix(filepath.Base(bin), "reprobot-") || len(filepath.Base(bin)) != len("reprobot-")+16 {
		t.Errorf("copy at %s", bin)
	}
	want, _ := os.ReadFile(exe)
	got, _ := os.ReadFile(bin)
	if string(got) != string(want) {
		t.Error("the copy is not the same program")
	}
	if st, err := os.Stat(bin); err != nil || st.Mode().Perm() != 0o755 {
		t.Errorf("copy mode: %v, %v", st.Mode(), err)
	}

	// Asked again, it keeps the copy it has.
	stamp := filepath.Join(binDir, "stamp")
	if err := os.WriteFile(stamp, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(bin)
	again, err := copyStatic(exe, binDir)
	after, _ := os.Stat(bin)
	if again != bin || err != nil || !os.SameFile(before, after) {
		t.Errorf("second copy: %q, %v; same file %v", again, err, os.SameFile(before, after))
	}

	// A different program gets a different name.
	if err := os.WriteFile(exe, append(want, 0), 0o755); err != nil {
		t.Fatal(err)
	}
	other, err := copyStatic(exe, binDir)
	if err != nil || other == bin || other == "" {
		t.Errorf("changed program: %q, %v (first copy %q)", other, err, bin)
	}
	if left, _ := filepath.Glob(filepath.Join(binDir, ".reprobot-*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestCopyStaticSkipsOtherPrograms(t *testing.T) {
	binDir := t.TempDir()
	script := filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// This test binary links libc unless cgo is off; /bin/sh always does
	// on the systems this runs on.
	for _, exe := range []string{script, "/bin/sh"} {
		bin, err := copyStatic(exe, binDir)
		if err != nil || bin != "" {
			t.Errorf("copyStatic(%s) = %q, %v; want nothing", exe, bin, err)
		}
	}
	if entries, _ := os.ReadDir(binDir); len(entries) != 0 {
		t.Errorf("copied %d files", len(entries))
	}
}

func TestIsModRoot(t *testing.T) {
	dir := t.TempDir()
	for content, want := range map[string]bool{
		"module github.com/DCchoudhury15/reprobot\n\ngo 1.26\n":  true,
		"// comment\nmodule github.com/DCchoudhury15/reprobot\n": true,
		"module example.com/other\n":                             false,
		"module github.com/DCchoudhury15/reprobot/v2\n":          false,
		"go 1.26\n": false,
	} {
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := isModRoot(dir); got != want {
			t.Errorf("isModRoot(%q) = %v, want %v", content, got, want)
		}
	}
	if isModRoot(t.TempDir()) {
		t.Error("a dir without go.mod")
	}
}

func TestHelperArgs(t *testing.T) {
	args := helperArgs("reprobot-x-helper", "/cache/bin/r", "/cache/tmp/poc-1")
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--network=none", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--read-only",
		"--user=65534:65534", "--memory=256m", "--memory-swap=256m", "--pids-limit=64", "--cpus=1",
		"--ulimit=core=0", "--label=reprobot=1",
		"--volume=/cache/bin/r:/reprobot-replay:ro", "--volume=/cache/tmp/poc-1:/files:ro",
	} {
		if !strings.Contains(joined, want+" ") {
			t.Errorf("helper args lack %s: %s", want, joined)
		}
	}
	// The image and command come after every flag.
	i := slices.Index(args, helperImage)
	if i < 0 || args[i+1] != replayPath || strings.HasPrefix(args[len(args)-1], "--") {
		t.Errorf("image and command: %q", args)
	}
	for _, a := range args[1:i] {
		if !strings.HasPrefix(a, "--") {
			t.Errorf("%q before the image is not a flag", a)
		}
	}
}
