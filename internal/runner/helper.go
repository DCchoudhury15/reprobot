package runner

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/sandbox"
	"github.com/DCchoudhury15/reprobot/internal/spec"
)

// helperImage is the minimal image for the replay helper.
const helperImage = "alpine:3.21"

// helperBinName is the name of the static replay binary.
const helperBinName = "reprobot-replay"

// replayPath is where the helper container sees the replay binary. The
// name matters: a reprobot binary started as reprobot-replay runs the
// replay servers (see UseSelfAsHelpers).
const replayPath = "/" + helperBinName

// helperReady is printed by the helper when all listeners are up.
const helperReady = "READY"

// helperStartTimeout limits how long we wait for the helper to print READY.
const helperStartTimeout = 30 * time.Second

// Limits of the helper container. It only serves a few scripted TCP
// connections, but the program under test talks to it, so it is locked
// down like a run: no network beyond loopback, no capabilities, a read-only
// root, an unprivileged user, and small memory, pid and CPU limits.
const (
	helperMemoryMB  = 256
	helperPidsLimit = 64
	helperCPUs      = 1
	helperTmpfsMB   = 8
)

// helperSpecFile is the server spec the helper reads, in the reporter
// files dir.
const helperSpecFile = ".reprobot-servers.json"

// prepareHelper writes the server spec into pocDir and returns the spec of
// a helper container that runs the replay binary bin. Each run starts its
// own helper from it (see runAttempt) and shares its network namespace,
// so runs never see each other's connections and can go at the same time.
func prepareHelper(servers []spec.Server, bin, pocDir string) (sandbox.Spec, error) {
	b, err := json.Marshal(servers)
	if err != nil {
		return sandbox.Spec{}, fmt.Errorf("helper: marshal spec: %w", err)
	}
	if err := os.WriteFile(filepath.Join(pocDir, helperSpecFile), b, 0o644); err != nil {
		return sandbox.Spec{}, fmt.Errorf("helper: write spec: %w", err)
	}
	return helperSpec(bin, pocDir), nil
}

// helperSpec is the helper container: the replay servers, reading the
// reporter files read-only.
func helperSpec(bin, pocDir string) sandbox.Spec {
	return sandbox.Spec{
		Image: helperImage,
		Cmd:   []string{replayPath, "-spec", "/files/" + helperSpecFile, "-files", "/files"},
		User:  RunUser,
		Mounts: []sandbox.Mount{
			{Source: bin, Target: replayPath, ReadOnly: true},
			{Source: pocDir, Target: "/files", ReadOnly: true},
		},
		CPUs:         helperCPUs,
		MemoryMB:     helperMemoryMB,
		PidsLimit:    helperPidsLimit,
		ReadOnlyRoot: true,
		TmpfsMB:      helperTmpfsMB,
	}
}

// startHelper starts one helper container and waits for its READY line.
func startHelper(ctx context.Context, s sandbox.Spec) (name string, stop func(), err error) {
	sv, err := sandbox.Start(ctx, s, helperReady, helperStartTimeout)
	if err != nil {
		return "", nil, fmt.Errorf("helper: %w", err)
	}
	return sv.Name, sv.Stop, nil
}

// ensureReplayBin returns a static binary that runs the replay servers.
func ensureReplayBin(ctx context.Context, cacheDir string) (string, error) {
	return ensureBin(ctx, cacheDir, helperBinName, "./cmd/reprobot-replay/")
}

// ensureWatchBin returns a static binary that runs the crash check.
func ensureWatchBin(ctx context.Context, cacheDir string) (string, error) {
	return ensureBin(ctx, cacheDir, "reprobot-watch", "./cmd/reprobot-watch/")
}

// selfHelpers says that this program also runs as reprobot-watch and
// reprobot-replay when started under those names.
var selfHelpers atomic.Bool

// UseSelfAsHelpers tells the runner that this program also runs as
// reprobot-watch and reprobot-replay when it is started under those names,
// as cmd/reprobot does. When the program is a static binary, a copy of it
// is the crash check and the replay helper, so nothing is built with go
// build and no source tree or Go toolchain is needed.
func UseSelfAsHelpers() { selfHelpers.Store(true) }

// built records the binaries this process has made ready, so each is made
// once per process. A binary left by an older reprobot is never reused:
// the crash check must match the code that reads its verdict.
var built = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

// ensureBin returns a static binary for one helper: a copy of this program
// when it can be its own helper, else pkg built into cacheDir/bin/name.
func ensureBin(ctx context.Context, cacheDir, name, pkg string) (string, error) {
	binDir := filepath.Join(cacheDir, "bin")
	built.Lock()
	defer built.Unlock()
	if selfHelpers.Load() {
		if bin := built.m["self "+binDir]; bin != "" {
			return bin, nil
		}
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("find this program: %w", err)
		}
		bin, err := copyStatic(exe, binDir)
		if err != nil {
			return "", err
		}
		if bin != "" {
			built.m["self "+binDir] = bin
			return bin, nil
		}
	}
	bin := filepath.Join(binDir, name)
	if built.m[bin] != "" {
		return bin, nil
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	modRoot, err := findModRoot()
	if err != nil {
		if selfHelpers.Load() {
			return "", errors.New("this reprobot is not a static binary, so it cannot be its own crash check, and it is not run from the reprobot source tree, so the check cannot be built; install it with CGO_ENABLED=0 go install github.com/DCchoudhury15/reprobot/cmd/reprobot@latest")
		}
		return "", err
	}

	// Build with CGO_ENABLED=0 for a static binary that runs in any
	// container. Build to a new name and rename it into place, so a run
	// that has the old binary mounted never sees a half written file.
	tmp, err := os.CreateTemp(binDir, "."+name+"-")
	if err != nil {
		return "", err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	cmd := exec.CommandContext(ctx, "go", "build", "-o", tmp.Name(), pkg)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	cmd.Dir = modRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("go build %s: %w\n%s", name, err, out)
	}
	if err := os.Rename(tmp.Name(), bin); err != nil {
		return "", err
	}
	built.m[bin] = bin
	return bin, nil
}

// copyStatic copies the program exe into binDir as reprobot-<hash of its
// content> and returns that path, or "" when exe is not a static binary
// (a dynamic one needs the image's libc, which may not match). A copy that
// is already there is used as is; the name says it is the same program.
func copyStatic(exe, binDir string) (string, error) {
	f, err := elf.Open(exe)
	if err != nil {
		return "", nil // not an ELF file
	}
	static := true
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			static = false
		}
	}
	f.Close()
	if !static {
		return "", nil
	}
	in, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer in.Close()
	h := sha256.New()
	if _, err := io.Copy(h, in); err != nil {
		return "", err
	}
	bin := filepath.Join(binDir, "reprobot-"+hex.EncodeToString(h.Sum(nil))[:16])
	if st, err := os.Lstat(bin); err == nil && st.Mode().IsRegular() {
		return bin, nil
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(binDir, ".reprobot-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), bin); err != nil {
		return "", err
	}
	return bin, nil
}

// findModRoot walks up from the current executable or working directory to
// find the reprobot source tree: a directory whose go.mod is this module.
func findModRoot() (string, error) {
	var starts []string
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	for _, dir := range starts {
		for range 10 {
			if isModRoot(dir) {
				return dir, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "", errors.New("cannot find the reprobot source tree (go.mod)")
}

// modulePath is the module the helpers are built from.
const modulePath = "github.com/DCchoudhury15/reprobot"

func isModRoot(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "module" {
			return f[1] == modulePath
		}
	}
	return false
}
