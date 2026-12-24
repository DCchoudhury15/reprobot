package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/budget"
	"github.com/DCchoudhury15/reprobot/internal/build"
	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/sandbox"
	"github.com/DCchoudhury15/reprobot/internal/source"
	"github.com/DCchoudhury15/reprobot/internal/spec"
	"github.com/DCchoudhury15/reprobot/internal/watch"
)

func crashOf(kind, sig string) *result.Crash {
	return &result.Crash{Sanitizer: "address", Kind: kind, Signature: sig}
}

// kindCompare matches when the crash kind equals the claimed kind and
// records which crash it was given.
type kindCompare struct{ got []*result.Crash }

func (k *kindCompare) fn(c spec.Claim, crash *result.Crash) (bool, []string) {
	k.got = append(k.got, crash)
	if crash.Kind == c.Kind {
		return true, nil
	}
	return false, []string{fmt.Sprintf("claimed %s, got %s", c.Kind, crash.Kind)}
}

func TestDecide(t *testing.T) {
	claim := spec.Claim{Sanitizer: "address", Kind: "heap-buffer-overflow", Frame: "parse_header"}
	hbo := crashOf("heap-buffer-overflow", "A")
	hbo2 := crashOf("heap-buffer-overflow", "A")
	sbo := crashOf("stack-buffer-overflow", "B")
	sbo2 := crashOf("stack-buffer-overflow", "B")
	crash := func(c *result.Crash) result.RunOutcome { return result.RunOutcome{ExitCode: 1, Crash: c} }
	clean := result.RunOutcome{}
	timeout := result.RunOutcome{TimedOut: true, ExitCode: -1}
	oom := result.RunOutcome{OOMKilled: true, ExitCode: 137}

	tests := []struct {
		name         string
		runs         []result.RunOutcome
		state        result.State
		crash        *result.Crash
		reason       string
		findings     []string
		compareCalls int
	}{
		{
			name:   "zero runs",
			state:  result.NotReproduced,
			reason: "the proof of concept was not run (0 runs)",
		},
		{
			name:         "all crashed as claimed",
			runs:         []result.RunOutcome{crash(hbo), crash(hbo2), crash(hbo2)},
			state:        result.ReproducedAsClaimed,
			crash:        hbo,
			reason:       "crashed in 3 of 3 runs, as claimed",
			compareCalls: 1,
		},
		{
			name:         "all crashed, other kind",
			runs:         []result.RunOutcome{crash(sbo), crash(sbo2)},
			state:        result.ReproducedDifferent,
			crash:        sbo,
			reason:       "crashed in 2 of 2 runs, but not as claimed",
			findings:     []string{"claimed heap-buffer-overflow, got stack-buffer-overflow"},
			compareCalls: 1,
		},
		{
			name:         "mixed signatures pick the majority",
			runs:         []result.RunOutcome{crash(sbo), crash(hbo), crash(hbo2)},
			state:        result.ReproducedAsClaimed,
			crash:        hbo,
			reason:       "crashed in 3 of 3 runs, as claimed; 2 different crash signatures, the most common one was seen in 2 runs",
			compareCalls: 1,
		},
		{
			name:         "mixed signatures, majority is not as claimed",
			runs:         []result.RunOutcome{crash(hbo), crash(sbo), crash(sbo2)},
			state:        result.ReproducedDifferent,
			crash:        sbo,
			reason:       "crashed in 3 of 3 runs, but not as claimed; 2 different crash signatures, the most common one was seen in 2 runs",
			findings:     []string{"claimed heap-buffer-overflow, got stack-buffer-overflow"},
			compareCalls: 1,
		},
		{
			name:         "tie goes to the first signature",
			runs:         []result.RunOutcome{crash(sbo), crash(hbo)},
			state:        result.ReproducedDifferent,
			crash:        sbo,
			reason:       "crashed in 2 of 2 runs, but not as claimed; 2 different crash signatures, the most common one was seen in 1 run",
			findings:     []string{"claimed heap-buffer-overflow, got stack-buffer-overflow"},
			compareCalls: 1,
		},
		{
			name:         "some runs crashed",
			runs:         []result.RunOutcome{clean, crash(hbo), clean},
			state:        result.Flaky,
			crash:        hbo,
			reason:       "crashed in 1 of 3 runs",
			compareCalls: 1,
		},
		{
			name:         "flaky keeps comparison findings",
			runs:         []result.RunOutcome{crash(sbo), timeout, crash(sbo2), oom},
			state:        result.Flaky,
			crash:        sbo,
			reason:       "crashed in 2 of 4 runs",
			findings:     []string{"claimed heap-buffer-overflow, got stack-buffer-overflow"},
			compareCalls: 1,
		},
		{
			name:   "timeout before oom",
			runs:   []result.RunOutcome{clean, oom, timeout},
			state:  result.Timeout,
			reason: "1 of 3 runs hit the time limit",
		},
		{
			name:   "all timed out",
			runs:   []result.RunOutcome{timeout, timeout},
			state:  result.Timeout,
			reason: "2 of 2 runs hit the time limit",
		},
		{
			name:   "oom before not reproduced",
			runs:   []result.RunOutcome{clean, oom, oom},
			state:  result.OOM,
			reason: "2 of 3 runs hit the memory limit",
		},
		{
			name:   "no crash",
			runs:   []result.RunOutcome{clean, {ExitCode: 1}, clean},
			state:  result.NotReproduced,
			reason: "no crash in 3 runs",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmp := &kindCompare{}
			state, crash, reason, findings := Decide(claim, tt.runs, cmp.fn)
			if state != tt.state {
				t.Errorf("state = %s, want %s", state, tt.state)
			}
			if crash != tt.crash {
				t.Errorf("crash = %+v, want %+v", crash, tt.crash)
			}
			if reason != tt.reason {
				t.Errorf("reason = %q, want %q", reason, tt.reason)
			}
			if !reflect.DeepEqual(findings, tt.findings) {
				t.Errorf("findings = %q, want %q", findings, tt.findings)
			}
			if len(cmp.got) != tt.compareCalls {
				t.Fatalf("compare called %d times, want %d", len(cmp.got), tt.compareCalls)
			}
			if tt.compareCalls > 0 && cmp.got[0] != tt.crash {
				t.Errorf("compare got crash %+v, want the representative %+v", cmp.got[0], tt.crash)
			}
		})
	}
}

const testSHA = "0123456789abcdef0123456789abcdef01234567"

// fake stands in for every package Run calls.
type fake struct {
	t         *testing.T
	repro     *spec.Reproducer
	project   *spec.Project
	reproPath string
	cacheDir  string
	commit    string // Options.Commit
	binDir    string
	buildOut  build.Output
	outcomes  []sandbox.Outcome // one per run
	reports   []string          // sanitizer log file each run writes ("" = none)
	// verdicts is the watch.json each run writes. A missing entry means
	// the watcher saw pid 1 end in the sanitizer when there is a report,
	// and a plain exit when there is none; "-" means no file.
	verdicts []string
	// reportName is the log file name the reports go to (default asan.1).
	reportName string

	loadReproErr, loadProjectErr, checkErr, filePathsErr, hashErr error
	filePathsOverride                                             []string
	resolveErr, claimCheckErr, buildErr, runtimeErr, runErr       error
	watchErr                                                      error

	parallel int            // Options.Parallel; 0 means 1 here, so runs stay in order
	bud      *budget.Budget // the process budget; big enough for anything when nil
	calls    []string
	specs    []sandbox.Spec
	pocFiles []map[string]string // poc dir contents seen by each run
	outDirs  []string
}

func newFake(t *testing.T) *fake {
	t.Helper()
	reproDir := filepath.Join(t.TempDir(), "repro")
	if err := os.MkdirAll(filepath.Join(reproDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"input.bin": "AAAA", "sub/extra.txt": "extra"} {
		if err := os.WriteFile(filepath.Join(reproDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	crash := sandbox.Outcome{ExitCode: 77, Stderr: "program stderr", Duration: time.Second}
	report := "CRASH heap-buffer-overflow"
	return &fake{
		t: t,
		repro: &spec.Reproducer{
			Version: 1, Project: "tinyparse", Commit: "v1.0", Profile: "asan",
			Run:   spec.Run{Cmd: []string{"bin/tinyparse", "poc/input.bin"}, TimeoutSeconds: 7, Repeat: 3},
			Files: []string{"input.bin", "sub/extra.txt"},
			Claim: spec.Claim{Sanitizer: "address", Kind: "heap-buffer-overflow", Frame: "parse_header"},
		},
		project: &spec.Project{
			Version: 1, ID: "tinyparse", Repo: "/repo/tinyparse", Image: "gcc:15",
			Profiles: map[string]spec.Profile{"asan": {
				Build: "make", Outputs: []string{"tinyparse"},
				Env: map[string]string{"ASAN_OPTIONS": "detect_leaks=0"},
			}},
		},
		reproPath: filepath.Join(reproDir, "repro.yaml"),
		cacheDir:  t.TempDir(),
		binDir:    t.TempDir(),
		buildOut:  build.Output{Key: "key1", CacheHit: true, LogTail: "build log", ImageDigest: "sha256:img", Runtime: "runc"},
		outcomes:  []sandbox.Outcome{crash, crash, crash},
		reports:   []string{report, report, report},
	}
}

func (f *fake) deps() deps {
	t := f.t
	return deps{
		loadReproducer: func(path string) (*spec.Reproducer, error) {
			f.calls = append(f.calls, "loadReproducer")
			if path != f.reproPath {
				t.Errorf("loadReproducer(%q)", path)
			}
			return f.repro, f.loadReproErr
		},
		loadProject: func(path string) (*spec.Project, error) {
			f.calls = append(f.calls, "loadProject")
			return f.project, f.loadProjectErr
		},
		checkAgainst: func(r *spec.Reproducer, p *spec.Project) error {
			f.calls = append(f.calls, "checkAgainst")
			return f.checkErr
		},
		filePaths: func(r *spec.Reproducer, baseDir string) ([]string, error) {
			f.calls = append(f.calls, "filePaths")
			if baseDir != filepath.Dir(f.reproPath) {
				t.Errorf("filePaths base dir %q", baseDir)
			}
			if f.filePathsOverride != nil {
				return f.filePathsOverride, f.filePathsErr
			}
			var out []string
			for _, name := range r.Files {
				out = append(out, filepath.Join(baseDir, name))
			}
			return out, f.filePathsErr
		},
		reproducerHash: func(reproPath string, r *spec.Reproducer) (string, error) {
			f.calls = append(f.calls, "reproducerHash")
			return "hash1", f.hashErr
		},
		resolve: func(ctx context.Context, cacheDir, repo, ref string) (string, string, error) {
			f.calls = append(f.calls, "resolve")
			wantRef := "v1.0"
			if f.commit != "" {
				wantRef = f.commit
			}
			if cacheDir != f.cacheDir || repo != "/repo/tinyparse" || ref != wantRef {
				t.Errorf("resolve(%q, %q, %q)", cacheDir, repo, ref)
			}
			if f.resolveErr != nil {
				return "", "", f.resolveErr
			}
			return "/mirror", testSHA, nil
		},
		claimCheck: func(ctx context.Context, mirrorDir, sha string, c spec.Claim) ([]string, error) {
			f.calls = append(f.calls, "claimCheck")
			if mirrorDir != "/mirror" || sha != testSHA || c != f.repro.Claim {
				t.Errorf("claimCheck(%q, %q, %+v)", mirrorDir, sha, c)
			}
			return []string{"static finding"}, f.claimCheckErr
		},
		build: func(ctx context.Context, cacheDir string, p *spec.Project, profile, sha, mirrorDir string) (build.Output, error) {
			f.calls = append(f.calls, "build")
			if cacheDir != f.cacheDir || p != f.project || profile != "asan" || sha != testSHA || mirrorDir != "/mirror" {
				t.Errorf("build(%q, %p, %q, %q, %q)", cacheDir, p, profile, sha, mirrorDir)
			}
			out := f.buildOut
			out.BinDir = f.binDir
			return out, f.buildErr
		},
		runtime: func(ctx context.Context) (string, error) {
			f.calls = append(f.calls, "runtime")
			return "runsc", f.runtimeErr
		},
		sandboxRun: func(ctx context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
			f.calls = append(f.calls, "sandboxRun")
			f.specs = append(f.specs, s)
			f.pocFiles = append(f.pocFiles, readPocDir(t, s))
			if f.runErr != nil {
				return sandbox.Outcome{}, f.runErr
			}
			i := len(f.specs) - 1
			out := mountSource(t, s, "/work/out")
			f.outDirs = append(f.outDirs, out)
			// Act like the sanitizer: write the report to the secret log dir.
			reported := i < len(f.reports) && f.reports[i] != ""
			if reported {
				name := f.reportName
				if name == "" {
					name = "asan.1"
				}
				if err := os.WriteFile(filepath.Join(out, "tok", name), []byte(f.reports[i]), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			// Act like reprobot-watch.
			verdict := fmt.Sprintf(`{"pid":1,"status":%d,"sanitizer_exit":%v}`, f.outcomes[i].ExitCode, reported)
			if i < len(f.verdicts) {
				verdict = f.verdicts[i]
			}
			if verdict != "-" {
				if err := os.WriteFile(filepath.Join(out, "tok", watch.FileName), []byte(verdict), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			return f.outcomes[i], nil
		},
		parse: func(stderr string) *result.Crash {
			if kind, ok := strings.CutPrefix(stderr, "CRASH "); ok {
				return crashOf(kind, "sig-"+kind)
			}
			return nil
		},
		compare: func(c spec.Claim, crash *result.Crash) (bool, []string) {
			return crash.Kind == c.Kind, []string{"compare finding"}
		},
		secret: func() (string, int, error) { return "tok", 77, nil },
		watchBin: func(ctx context.Context, cacheDir string) (string, error) {
			f.calls = append(f.calls, "watchBin")
			return "/cache/bin/reprobot-watch", f.watchErr
		},
		replayBin: func(ctx context.Context, cacheDir string) (string, error) {
			f.calls = append(f.calls, "replayBin")
			return "/cache/bin/reprobot-replay", nil
		},
		startHelper: func(ctx context.Context, s sandbox.Spec) (string, func(), error) {
			t.Error("a helper was started for a report without servers")
			return "", nil, errors.New("no helper")
		},
		budget: func(context.Context) *budget.Budget {
			if f.bud == nil {
				f.bud = budget.New(64, 1<<20)
			}
			return f.bud
		},
	}
}

func mountSource(t *testing.T, s sandbox.Spec, target string) string {
	t.Helper()
	for _, m := range s.Mounts {
		if m.Target == target {
			return m.Source
		}
	}
	t.Fatalf("no %s mount in %+v", target, s.Mounts)
	return ""
}

// readPocDir returns the files in the poc mount (relative name to
// content) and checks they are readable by an unprivileged uid.
func readPocDir(t *testing.T, s sandbox.Spec) map[string]string {
	t.Helper()
	var dir string
	for _, m := range s.Mounts {
		if m.Target == "/work/poc" {
			dir = m.Source
		}
	}
	if dir == "" {
		t.Error("no /work/poc mount")
		return nil
	}
	files := map[string]string{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		want := os.FileMode(0o644)
		if info.IsDir() {
			want = 0o755
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s has mode %v, want %v", p, info.Mode().Perm(), want)
		}
		if info.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		files[rel] = string(b)
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	return files
}

func (f *fake) run(t *testing.T) *result.Result {
	t.Helper()
	res, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Commit: f.commit, Parallel: max(f.parallel, 1)}, f.deps())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return res
}

func (f *fake) called(name string) int {
	n := 0
	for _, c := range f.calls {
		if c == name {
			n++
		}
	}
	return n
}

func TestRunReproduced(t *testing.T) {
	f := newFake(t)
	before := time.Now()
	res := f.run(t)

	if res.State != result.ReproducedAsClaimed || res.Reason != "crashed in 3 of 3 runs, as claimed" {
		t.Errorf("got %s %q", res.State, res.Reason)
	}
	wantInputs := result.Inputs{
		Project: "tinyparse", Commit: testSHA, Profile: "asan", ImageDigest: "sha256:img",
		ReproducerHash: "hash1", BuildCacheKey: "key1", SandboxRuntime: "runsc",
	}
	if res.Inputs != wantInputs {
		t.Errorf("inputs = %+v\nwant     %+v", res.Inputs, wantInputs)
	}
	if !res.BuildCacheHit || res.Crashed != 3 || len(res.Runs) != 3 {
		t.Errorf("cache hit %v, crashed %d, runs %d", res.BuildCacheHit, res.Crashed, len(res.Runs))
	}
	if res.Crash == nil || res.Crash.Signature != "sig-heap-buffer-overflow" {
		t.Errorf("crash = %+v", res.Crash)
	}
	if want := []string{"static finding", "compare finding"}; !reflect.DeepEqual(res.ClaimFindings, want) {
		t.Errorf("claim findings = %q, want %q", res.ClaimFindings, want)
	}
	if res.StartedAt.Before(before.Add(-time.Second)) || res.FinishedAt.Before(res.StartedAt) {
		t.Errorf("times: started %v finished %v", res.StartedAt, res.FinishedAt)
	}
	for i, r := range res.Runs {
		if r.ExitCode != 77 || r.Duration != time.Second || r.StderrTail != "program stderr" || r.Report != "CRASH heap-buffer-overflow" || r.Crash == nil || r.Note != "" {
			t.Errorf("run %d = %+v", i, r)
		}
	}

	if len(f.specs) != 3 {
		t.Fatalf("%d sandbox runs, want 3", len(f.specs))
	}
	pocDir := f.specs[0].Mounts[1].Source
	want := sandbox.Spec{
		Image: "gcc:15",
		Cmd:   []string{"/reprobot-watch", "-code", "77", "-out", "/work/out/tok", "--", "bin/tinyparse", "poc/input.bin"},
		User:  "65534:65534",
		Env: map[string]string{
			"ASAN_OPTIONS":  "detect_leaks=0:log_path=/work/out/tok/asan:exitcode=77:abort_on_error=0",
			"UBSAN_OPTIONS": "print_stacktrace=1:log_path=/work/out/tok/ubsan:exitcode=77:abort_on_error=0",
			"MSAN_OPTIONS":  "log_path=/work/out/tok/msan:exitcode=77:abort_on_error=0",
		},
		WorkDir: "/work",
		Mounts: []sandbox.Mount{
			{Source: f.binDir, Target: "/work/bin", ReadOnly: true},
			{Source: pocDir, Target: "/work/poc", ReadOnly: true},
			{Source: "/cache/bin/reprobot-watch", Target: "/reprobot-watch", ReadOnly: true},
			{Target: "/work/out"},
		},
		Network:      false,
		CPUs:         2,
		MemoryMB:     2048,
		PidsLimit:    256,
		Timeout:      7 * time.Second,
		ReadOnlyRoot: true,
		TmpfsMB:      64,
	}
	for i, s := range f.specs {
		want.Mounts[3].Source = f.outDirs[i]
		if !reflect.DeepEqual(s, want) {
			t.Errorf("run %d spec:\n got %+v\nwant %+v", i, s, want)
		}
	}
	wantFiles := map[string]string{"input.bin": "AAAA", filepath.Join("sub", "extra.txt"): "extra"}
	for i, files := range f.pocFiles {
		if !reflect.DeepEqual(files, wantFiles) {
			t.Errorf("run %d poc files = %v, want %v", i, files, wantFiles)
		}
	}
	if !strings.HasPrefix(pocDir, filepath.Join(f.cacheDir, "tmp")+string(filepath.Separator)) {
		t.Errorf("poc dir %q is not under the cache dir", pocDir)
	}
	if _, err := os.Stat(pocDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("poc dir still exists after Run: %v", err)
	}
	if f.project.Profiles["asan"].Env["UBSAN_OPTIONS"] != "" || f.project.Profiles["asan"].Env["ASAN_OPTIONS"] != "detect_leaks=0" {
		t.Error("Run changed the profile env map")
	}
	seen := map[string]bool{}
	for _, d := range f.outDirs {
		if seen[d] {
			t.Errorf("out dir %q reused across runs", d)
		}
		seen[d] = true
		if !strings.HasPrefix(d, filepath.Join(f.cacheDir, "tmp")+string(filepath.Separator)) {
			t.Errorf("out dir %q is not under the cache dir", d)
		}
		if _, err := os.Stat(d); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("out dir still exists after Run: %v", err)
		}
	}
}

func TestRunOutcomesAreCopied(t *testing.T) {
	f := newFake(t)
	f.outcomes = []sandbox.Outcome{
		{ExitCode: -1, TimedOut: true},
		{ExitCode: 137, OOMKilled: true},
		{ExitCode: 0, Stderr: strings.Repeat("x", 10000) + "END"},
	}
	f.reports = nil
	res := f.run(t)
	if res.State != result.Timeout || res.Reason != "1 of 3 runs hit the time limit" {
		t.Errorf("got %s %q", res.State, res.Reason)
	}
	if !res.Runs[0].TimedOut || res.Runs[0].ExitCode != -1 || !res.Runs[1].OOMKilled || res.Runs[1].ExitCode != 137 {
		t.Errorf("runs = %+v", res.Runs[:2])
	}
	tail := res.Runs[2].StderrTail
	if len(tail) != 8192 || !strings.HasSuffix(tail, "xEND") {
		t.Errorf("stderr tail has %d bytes, ends %q", len(tail), tail[max(0, len(tail)-4):])
	}
	if res.Crashed != 0 || res.Crash != nil {
		t.Errorf("crashed %d, crash %+v", res.Crashed, res.Crash)
	}
	if want := []string{"static finding"}; !reflect.DeepEqual(res.ClaimFindings, want) {
		t.Errorf("claim findings = %q, want %q", res.ClaimFindings, want)
	}
}

func TestRunStopsEarly(t *testing.T) {
	bad := errors.New("bad input file")
	tests := []struct {
		name    string
		setup   func(f *fake)
		state   result.State
		reason  string
		lastRun string // last dependency that must be called
	}{
		{"repro does not load", func(f *fake) { f.loadReproErr = bad }, result.InvalidInput, "bad input file", "loadReproducer"},
		{"project does not load", func(f *fake) { f.loadProjectErr = bad }, result.InvalidInput, "bad input file", "loadProject"},
		{"repro does not fit project", func(f *fake) { f.checkErr = bad }, result.InvalidInput, "bad input file", "checkAgainst"},
		{"profile missing", func(f *fake) { f.repro.Profile = "msan" }, result.InvalidInput, `project "tinyparse" has no profile "msan"`, "checkAgainst"},
		{"file escapes", func(f *fake) { f.filePathsErr = bad }, result.InvalidInput, "bad input file", "filePaths"},
		{"file missing", func(f *fake) {
			f.filePathsOverride = []string{filepath.Join(filepath.Dir(f.reproPath), "nope"), filepath.Join(filepath.Dir(f.reproPath), "sub")}
		}, result.InvalidInput, "", "filePaths"},
		{"file is a dir", func(f *fake) {
			f.filePathsOverride = []string{filepath.Join(filepath.Dir(f.reproPath), "input.bin"), filepath.Join(filepath.Dir(f.reproPath), "sub")}
		}, result.InvalidInput, `file "sub/extra.txt" is not a regular file`, "filePaths"},
		{"hash fails", func(f *fake) { f.hashErr = bad }, result.InvalidInput, "bad input file", "reproducerHash"},
		{"claim is not a crash", func(f *fake) { f.repro.Claim.Sanitizer = "none" }, result.OutOfScope,
			"the claim is not a crash (claim.sanitizer is none), so running it cannot test it", "reproducerHash"},
		{"unknown commit", func(f *fake) { f.resolveErr = fmt.Errorf("resolve v1.0: %w", source.ErrUnknownRef) }, result.InvalidInput,
			`commit "v1.0" does not exist in the project repo`, "resolve"},
		{"build fails", func(f *fake) { f.buildErr = fmt.Errorf("make: %w", build.ErrBuildFailed) }, result.BuildFailed,
			`profile "asan" did not build at 0123456`, "build"},
		{"an output is missing", func(f *fake) { f.buildErr = fmt.Errorf("%w: output tinyparse was not built", build.ErrBuildFailed) }, result.BuildFailed,
			`profile "asan" did not build at 0123456: output tinyparse was not built`, "build"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			tt.setup(f)
			res := f.run(t)
			if res.State != tt.state {
				t.Errorf("state = %s, want %s (reason %q)", res.State, tt.state, res.Reason)
			}
			if tt.reason != "" && res.Reason != tt.reason {
				t.Errorf("reason = %q, want %q", res.Reason, tt.reason)
			}
			if res.Reason == "" {
				t.Error("empty reason")
			}
			if got := f.calls[len(f.calls)-1]; got != tt.lastRun {
				t.Errorf("last call = %s, want %s (calls %v)", got, tt.lastRun, f.calls)
			}
			if f.called("sandboxRun") != 0 || len(res.Runs) != 0 {
				t.Error("the proof of concept ran")
			}
			if res.StartedAt.IsZero() || res.FinishedAt.IsZero() {
				t.Error("times not set")
			}
		})
	}
}

func TestRunBuildFailedKeepsDetails(t *testing.T) {
	f := newFake(t)
	f.buildErr = build.ErrBuildFailed
	f.buildOut.CacheHit = false
	res := f.run(t)
	if res.State != result.BuildFailed || res.BuildLogTail != "build log" {
		t.Errorf("state %s, log tail %q", res.State, res.BuildLogTail)
	}
	if res.Inputs.Commit != testSHA || res.Inputs.BuildCacheKey != "key1" || res.Inputs.ImageDigest != "sha256:img" || res.Inputs.SandboxRuntime != "runc" {
		t.Errorf("inputs = %+v", res.Inputs)
	}
	if want := []string{"static finding"}; !reflect.DeepEqual(res.ClaimFindings, want) {
		t.Errorf("claim findings = %q, want %q", res.ClaimFindings, want)
	}
}

func TestRunCommitOverride(t *testing.T) {
	f := newFake(t)
	f.commit = "fix1234"
	res := f.run(t)
	if res.State != result.ReproducedAsClaimed {
		t.Fatalf("state %s: %s", res.State, res.Reason)
	}
	if f.called("resolve") != 1 {
		t.Errorf("resolve called %d times", f.called("resolve"))
	}

	// A bad override is the caller's input, so it is INVALID_INPUT and
	// nothing is fetched.
	f = newFake(t)
	f.commit = "--upload-pack=x"
	res = f.run(t)
	if res.State != result.InvalidInput || !strings.Contains(res.Reason, "--upload-pack=x") {
		t.Errorf("state %s, reason %q", res.State, res.Reason)
	}
	if f.called("resolve") != 0 {
		t.Error("fetched despite a bad commit")
	}
}

func TestRunInfrastructureErrors(t *testing.T) {
	infra := errors.New("docker is down")
	tests := []struct {
		name  string
		setup func(f *fake)
	}{
		{"resolve", func(f *fake) { f.resolveErr = infra }},
		{"claim check", func(f *fake) { f.claimCheckErr = infra }},
		{"build", func(f *fake) { f.buildErr = infra }},
		{"runtime", func(f *fake) { f.runtimeErr = infra }},
		{"sandbox", func(f *fake) { f.runErr = infra }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			tt.setup(f)
			res, err := run(context.Background(), Options{ProjectPath: "/p", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, f.deps())
			if !errors.Is(err, infra) || res != nil {
				t.Fatalf("got %+v, %v; want nil and the infrastructure error", res, err)
			}
			if f.called("sandboxRun") > 1 {
				t.Error("kept running after an error")
			}
			// No poc dir may be left behind.
			entries, _ := os.ReadDir(filepath.Join(f.cacheDir, "tmp"))
			if len(entries) != 0 {
				t.Errorf("left %d entries in the cache tmp dir", len(entries))
			}
		})
	}
	f := newFake(t)
	if _, err := run(context.Background(), Options{ReproPath: f.reproPath}, f.deps()); err == nil {
		t.Error("empty cache dir: want an error")
	}
}

func TestRunSpecLimitsAndDefaults(t *testing.T) {
	p := &spec.Project{
		Image: "img",
		Profiles: map[string]spec.Profile{
			"ubsan": {Env: map[string]string{"UBSAN_OPTIONS": "halt_on_error=1"}},
		},
		Limits: spec.Limits{CPUs: 0.5, MemoryMB: 512},
	}
	r := &spec.Reproducer{Profile: "ubsan", Run: spec.Run{Cmd: []string{"x"}}}
	s := runSpec(p, r, "/bin", "/poc")
	if s.CPUs != 0.5 || s.MemoryMB != 512 {
		t.Errorf("limits: cpus %v, memory %d", s.CPUs, s.MemoryMB)
	}
	if s.Env["UBSAN_OPTIONS"] != "halt_on_error=1" || len(s.Env) != 1 {
		t.Errorf("profile UBSAN_OPTIONS must win: %v", s.Env)
	}
	if s.Timeout != 30*time.Second {
		t.Errorf("default timeout = %v", s.Timeout)
	}
	r.Run.TimeoutSeconds = 10000
	if s := runSpec(p, r, "/bin", "/poc"); s.Timeout != 300*time.Second {
		t.Errorf("capped timeout = %v", s.Timeout)
	}
	for in, want := range map[int]int{0: 5, -1: 5, 1: 1, 20: 20, 21: 20} {
		if got := repeat(in); got != want {
			t.Errorf("repeat(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestRunRepeatCount(t *testing.T) {
	f := newFake(t)
	f.repro.Run.Repeat = 0
	crash := sandbox.Outcome{ExitCode: 1, Stderr: "CRASH heap-buffer-overflow"}
	f.outcomes = []sandbox.Outcome{crash, crash, crash, crash, crash}
	res := f.run(t)
	if len(f.specs) != spec.DefaultRepeat || len(res.Runs) != spec.DefaultRepeat {
		t.Errorf("%d runs, want %d", len(f.specs), spec.DefaultRepeat)
	}
}

func TestPocDirRejectsEscapingNames(t *testing.T) {
	src := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../f", "/etc/f", "a/../../f", ""} {
		dir, err := makePocDir(t.TempDir(), []string{name}, []string{src})
		if err == nil {
			t.Errorf("name %q: want an error", name)
		}
		if dir != "" {
			os.RemoveAll(dir)
		}
	}
}

func TestTail(t *testing.T) {
	if got := tail("short", 10); got != "short" {
		t.Errorf("got %q", got)
	}
	if got := tail("abcdef", 3); got != "def" {
		t.Errorf("got %q", got)
	}
	// "é" is two bytes; a cut in its middle must drop the broken half.
	if got := tail("aé", 1); got != "" {
		t.Errorf("got %q", got)
	}
	if got := tail("xxéz", 3); got != "éz" {
		t.Errorf("got %q", got)
	}
	if got := tail("xxéz", 2); got != "z" {
		t.Errorf("got %q", got)
	}
}

// A sanitizer report on stderr is not a crash: the reporter controls the
// input and the program may echo it.
func TestRunIgnoresReportOnStderr(t *testing.T) {
	f := newFake(t)
	f.reports = nil
	echo := sandbox.Outcome{ExitCode: 77, Stderr: "CRASH heap-buffer-overflow"}
	f.outcomes = []sandbox.Outcome{echo, echo, echo}
	res := f.run(t)
	if res.State != result.NotReproduced || res.Crashed != 0 || res.Crash != nil {
		t.Errorf("got %s, crashed %d, crash %+v", res.State, res.Crashed, res.Crash)
	}
}

// A report file only counts with the secret exit code.
func TestRunIgnoresReportWithWrongExitCode(t *testing.T) {
	f := newFake(t)
	other := sandbox.Outcome{ExitCode: 1}
	f.outcomes = []sandbox.Outcome{other, other, other}
	res := f.run(t)
	if res.State != result.NotReproduced || res.Crashed != 0 {
		t.Errorf("got %s, crashed %d", res.State, res.Crashed)
	}
	for i, r := range res.Runs {
		if !strings.Contains(r.Note, "exit code was 1") || r.Report != "" {
			t.Errorf("run %d: note %q, report %q", i, r.Note, r.Report)
		}
	}
}

func TestRunRejectsCommandsTheProjectDoesNotBuild(t *testing.T) {
	for _, cmd := range [][]string{
		{"sh", "-c", "cat poc/report.txt >&2"},
		{"/bin/sh"},
		{"bin/../bin/tinyparse"},
		{"bin/other"},
		{"poc/input.bin"},
	} {
		f := newFake(t)
		f.repro.Run.Cmd = cmd
		res := f.run(t)
		if res.State != result.InvalidInput || f.called("sandboxRun") != 0 || f.called("build") != 0 {
			t.Errorf("cmd %q: got %s %q, %d runs", cmd, res.State, res.Reason, f.called("sandboxRun"))
		}
	}
	for _, first := range []string{"bin/tinyparse", "./bin/tinyparse", "/work/bin/tinyparse"} {
		if err := checkCmd([]string{first, "poc/input.bin"}, []string{"build/out/tinyparse"}); err != nil {
			t.Errorf("%q: %v", first, err)
		}
	}
}

func TestMakeOutDirModes(t *testing.T) {
	cache := t.TempDir()
	dir, err := makeOutDir(cache, "tok")
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir)
	if err != nil || st.Mode().Perm() != 0o711 {
		t.Errorf("out dir mode %v (%v), want 0711 so the run user cannot list it", st.Mode().Perm(), err)
	}
	st, err = os.Stat(filepath.Join(dir, "tok"))
	if err != nil || st.Mode().Perm() != 0o733 || st.Mode()&os.ModeSetgid == 0 {
		t.Errorf("log dir mode %v (%v), want 0733 with setgid", st.Mode(), err)
	}
}

// The run user owns the log files and could plant a symlink to a host file
// or a FIFO. Neither may be read or block.
func TestCollectReportSkipsSymlinksAndFifos(t *testing.T) {
	parse := func(s string) *result.Crash {
		if kind, ok := strings.CutPrefix(s, "CRASH "); ok {
			return crashOf(kind, "sig")
		}
		return nil
	}
	dir, err := makeOutDir(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(t.TempDir(), "host-file")
	if err := os.WriteFile(host, []byte("CRASH heap-buffer-overflow"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(host, filepath.Join(dir, "tok", "asan.1")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "tok", "asan.2"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var crash *result.Crash
	var report, note string
	go func() {
		defer close(done)
		crash, report, note, err = collectReport(dir, "tok", 77, 77, parse)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("collectReport blocked on a FIFO")
	}
	if err != nil || crash != nil || report != "" {
		t.Errorf("crash %+v, report %q, err %v", crash, report, err)
	}
	if strings.Count(note, "skipped") != 2 {
		t.Errorf("note = %q, want both files skipped", note)
	}
}

func TestWithReportChannelOptionsComeLast(t *testing.T) {
	s := sandbox.Spec{
		Env:    map[string]string{"ASAN_OPTIONS": "log_path=/tmp/x:exitcode=1:abort_on_error=1:"},
		Mounts: make([]sandbox.Mount, 1, 4),
	}
	got := withReportChannel(s, "/out", "tok", 99)
	if want := "log_path=/tmp/x:exitcode=1:abort_on_error=1:log_path=/work/out/tok/asan:exitcode=99:abort_on_error=0"; got.Env["ASAN_OPTIONS"] != want {
		t.Errorf("ASAN_OPTIONS = %q\nwant %q", got.Env["ASAN_OPTIONS"], want)
	}
	if got.Env["UBSAN_OPTIONS"] != "log_path=/work/out/tok/ubsan:exitcode=99:abort_on_error=0" {
		t.Errorf("UBSAN_OPTIONS = %q", got.Env["UBSAN_OPTIONS"])
	}
	if got.Env["MSAN_OPTIONS"] != "log_path=/work/out/tok/msan:exitcode=99:abort_on_error=0" {
		t.Errorf("MSAN_OPTIONS = %q", got.Env["MSAN_OPTIONS"])
	}
	if len(s.Env) != 1 || len(s.Mounts) != 1 || len(s.Cmd) != 0 {
		t.Error("withReportChannel changed the shared spec")
	}
	if want := []string{"/reprobot-watch", "-code", "99", "-out", "/work/out/tok", "--"}; !reflect.DeepEqual(got.Cmd, want) {
		t.Errorf("Cmd = %q, want %q", got.Cmd, want)
	}
	m := got.Mounts[len(got.Mounts)-1]
	if m.Source != "/out" || m.Target != "/work/out" || m.ReadOnly {
		t.Errorf("out mount = %+v", m)
	}
}

func TestNewSecret(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		tok, code, err := newSecret()
		if err != nil {
			t.Fatal(err)
		}
		if len(tok) != 32 || strings.Trim(tok, "0123456789abcdef") != "" || seen[tok] {
			t.Errorf("token %q", tok)
		}
		seen[tok] = true
		if code < 64 || code > 120 {
			t.Errorf("exit code %d outside 64..120", code)
		}
	}
}

// Exit code 137 without a timeout or the Docker out-of-memory flag gets a
// note. A confirmed out-of-memory kill, a timeout kill and other exit
// codes do not.
func TestRunNotesUnconfirmedKill(t *testing.T) {
	f := newFake(t)
	f.outcomes = []sandbox.Outcome{
		{ExitCode: 137},
		{ExitCode: 137, OOMKilled: true},
		{ExitCode: 137, TimedOut: true},
	}
	f.reports = nil
	res := f.run(t)
	if !strings.Contains(res.Runs[0].Note, "exit code 137") || !strings.Contains(res.Runs[0].Note, "out of memory kill is possible") {
		t.Errorf("run 0 note = %q, want the unconfirmed kill note", res.Runs[0].Note)
	}
	for i := 1; i < 3; i++ {
		if res.Runs[i].Note != "" {
			t.Errorf("run %d note = %q, want none", i, res.Runs[i].Note)
		}
	}

	f = newFake(t)
	f.outcomes = []sandbox.Outcome{{ExitCode: 1}, {ExitCode: 0}, {ExitCode: 136}}
	f.reports = nil
	for i, r := range f.run(t).Runs {
		if r.Note != "" {
			t.Errorf("exit %d: note = %q, want none", f.outcomes[i].ExitCode, r.Note)
		}
	}
}

func TestRunSetsSite(t *testing.T) {
	var asked []string
	line, lineErr := "\tmemcpy(buf,   name, len);\r", error(nil)
	check := func() *result.Result {
		t.Helper()
		f := newFake(t)
		d := f.deps()
		d.parse = siteParse
		d.sourceLine = func(ctx context.Context, mirror, sha, rel string, n int) (string, error) {
			asked = append(asked, fmt.Sprintf("%s %s %s:%d", mirror, sha, rel, n))
			return line, lineErr
		}
		res, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, d)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	res := check()
	if want := []string{"/mirror " + testSHA + " lib/tinyparse.c:12"}; !reflect.DeepEqual(asked, want) {
		t.Errorf("source lines read: %q, want %q", asked, want)
	}
	if res.Crash == nil || res.Crash.SiteText != "parse_header|memcpy(buf, name, len);" || len(res.Crash.Site) != 16 {
		t.Fatalf("crash = %+v", res.Crash)
	}

	// A line that cannot be read leaves the site empty and the verdict as is.
	lineErr = errors.New("no such file")
	res = check()
	if res.State != result.ReproducedAsClaimed || res.Crash == nil || res.Crash.Site != "" || res.Crash.SiteText != "" {
		t.Errorf("unreadable line: state %s, crash %+v", res.State, res.Crash)
	}
}

// siteParse returns a crash whose first project frame has a file and line.
func siteParse(stderr string) *result.Crash {
	if !strings.HasPrefix(stderr, "CRASH ") {
		return nil
	}
	return &result.Crash{Sanitizer: "address", Kind: "heap-buffer-overflow", Signature: "sig",
		Frames: []result.Frame{
			{Index: 0, Function: "__interceptor_memcpy", Module: "/lib/x86_64-linux-gnu/libasan.so.8"},
			{Index: 1, Function: "parse_header", File: "/src/lib/tinyparse.c", Line: 12},
			{Index: 2, Function: "main", File: "/src/main.c", Line: 3},
		}}
}

func TestRepoPath(t *testing.T) {
	for in, want := range map[string]string{
		"/src/a.c":           "a.c",
		"/src/lib/../b.c":    "b.c",
		"/src/lib/x/y.c":     "lib/x/y.c",
		"lib/a.c":            "lib/a.c",
		"./a.c":              "a.c",
		"/usr/include/x.h":   "",
		"/srcx/a.c":          "",
		"/src":               "",
		"/src/../etc/passwd": "",
		"../a.c":             "",
		"lib/../../a.c":      "",
		"":                   "",
	} {
		got, ok := repoPath(in)
		if got != want || ok != (want != "") {
			t.Errorf("repoPath(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

// A program whose input is code can read the secret log dir and exit code
// from its environment, write a report and exit with the code. The watcher
// sees that the exit did not come from the sanitizer, so it is not a crash.
func TestRunNeedsSanitizerExit(t *testing.T) {
	f := newFake(t)
	v := `{"pid":1,"status":77,"sanitizer_exit":false,"why":"exit_group was called from _exit in /usr/lib/libc.so.6, not from the sanitizer runtime"}`
	f.verdicts = []string{v, v, v}
	res := f.run(t)
	if res.State != result.NotReproduced || res.Crashed != 0 || res.Crash != nil {
		t.Errorf("got %s, crashed %d, crash %+v", res.State, res.Crashed, res.Crash)
	}
	if !strings.Contains(res.Runs[0].Note, "exit_group was called from _exit in /usr/lib/libc.so.6") {
		t.Errorf("note = %q", res.Runs[0].Note)
	}
}

// Without a verdict (the watcher was killed) a report is not counted.
func TestRunNeedsVerdict(t *testing.T) {
	f := newFake(t)
	f.verdicts = []string{"-", "-", "-"}
	res := f.run(t)
	if res.State != result.NotReproduced || res.Crashed != 0 {
		t.Errorf("got %s, crashed %d", res.State, res.Crashed)
	}
	if !strings.Contains(res.Runs[0].Note, "the crash check did not finish") {
		t.Errorf("note = %q", res.Runs[0].Note)
	}
}

// A report counts only from the log file of the program's own pid. Another
// process (or the program itself, before a real crash) could plant one.
func TestRunReportMustBeFromProgram(t *testing.T) {
	f := newFake(t)
	f.reportName = "asan.7"
	res := f.run(t)
	if res.State != result.NotReproduced || res.Crashed != 0 {
		t.Errorf("got %s, crashed %d", res.State, res.Crashed)
	}
	if !strings.Contains(res.Runs[0].Note, "not in the log file of the program (pid 1)") {
		t.Errorf("note = %q", res.Runs[0].Note)
	}
}

// A failing watcher is an infrastructure error, not a verdict on the report.
func TestRunWatchFailureIsAnError(t *testing.T) {
	f := newFake(t)
	f.verdicts = []string{`{"error":"ptrace: operation not permitted"}`}
	_, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, f.deps())
	if err == nil || !strings.Contains(err.Error(), "crash check: ptrace: operation not permitted") {
		t.Errorf("err = %v", err)
	}

	f = newFake(t)
	f.watchErr = errors.New("go build failed")
	_, err = run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, f.deps())
	if err == nil || !strings.Contains(err.Error(), "go build failed") || f.called("sandboxRun") != 0 {
		t.Errorf("err = %v, %d runs", err, f.called("sandboxRun"))
	}
}

// With a planted report next to the real one, the program's own file wins,
// whatever the names sort like.
func TestCollectReportPrefersProgramLog(t *testing.T) {
	parse := func(s string) *result.Crash {
		if kind, ok := strings.CutPrefix(s, "CRASH "); ok {
			return crashOf(kind, "sig")
		}
		return nil
	}
	dir, err := makeOutDir(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"asan.0":       "CRASH use-after-free",
		"asan.42":      "CRASH heap-buffer-overflow",
		"ubsan.9":      "CRASH stack-buffer-overflow",
		watch.FileName: `{"pid":42,"status":77,"sanitizer_exit":true}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, "tok", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	crash, report, note, err := collectReport(dir, "tok", 77, 77, parse)
	if err != nil || crash == nil || crash.Kind != "heap-buffer-overflow" || report != "CRASH heap-buffer-overflow" || note != "" {
		t.Errorf("crash %+v, report %q, note %q, err %v", crash, report, note, err)
	}
}

func TestLogOf(t *testing.T) {
	for name, want := range map[string]bool{
		"asan.42": true, "ubsan.42": true, "msan.42": true, "asan.tinyparse.42": true, "msan.142": false,
		"asan.142": false, "asan.4": false, "watch.json": false, "x.42": false, "asan.42.x": false,
	} {
		if got := logOf(name, 42); got != want {
			t.Errorf("logOf(%q, 42) = %v", name, got)
		}
	}
	if logOf("asan.0", 0) {
		t.Error("pid 0 matched")
	}
}

// crashingRun acts like one sandbox run that the sanitizer ends: it writes
// the report and the watcher verdict into the run's own out dir. It is
// safe to call from many goroutines.
func crashingRun(s sandbox.Spec) (sandbox.Outcome, error) {
	out := ""
	for _, m := range s.Mounts {
		if m.Target == RunOutDir {
			out = m.Source
		}
	}
	if out == "" {
		return sandbox.Outcome{}, errors.New("no out dir mount")
	}
	if err := os.WriteFile(filepath.Join(out, "tok", "asan.1"), []byte("CRASH heap-buffer-overflow"), 0o640); err != nil {
		return sandbox.Outcome{}, err
	}
	v := `{"pid":1,"status":77,"sanitizer_exit":true}`
	if err := os.WriteFile(filepath.Join(out, "tok", watch.FileName), []byte(v), 0o640); err != nil {
		return sandbox.Outcome{}, err
	}
	return sandbox.Outcome{ExitCode: 77, Duration: time.Millisecond}, nil
}

func TestRunsGoInParallel(t *testing.T) {
	f := newFake(t)
	f.repro.Run.Repeat = 5
	d := f.deps()
	var mu sync.Mutex
	running, peak, total := 0, 0, 0
	d.sandboxRun = func(ctx context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
		mu.Lock()
		running++
		total++
		peak = max(peak, running)
		mu.Unlock()
		defer func() {
			mu.Lock()
			running--
			mu.Unlock()
		}()
		time.Sleep(50 * time.Millisecond)
		return crashingRun(s)
	}
	o := Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 3}
	res, err := run(context.Background(), o, d)
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(res.Runs) != 5 || res.Crashed != 5 {
		t.Fatalf("%d sandbox runs, %d outcomes, %d crashed; want 5 each", total, len(res.Runs), res.Crashed)
	}
	if peak != 3 {
		t.Errorf("at most %d runs at the same time, want 3", peak)
	}
	if res.State != result.ReproducedAsClaimed {
		t.Errorf("state %s: %s", res.State, res.Reason)
	}
	for i, r := range res.Runs {
		if r.Crash == nil || r.ExitCode != 77 {
			t.Errorf("run %d: %+v", i, r)
		}
	}
}

func TestParallelRunErrorStopsTheRest(t *testing.T) {
	f := newFake(t)
	f.repro.Run.Repeat = 10
	d := f.deps()
	var mu sync.Mutex
	calls := 0
	d.sandboxRun = func(ctx context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			time.Sleep(20 * time.Millisecond)
			return sandbox.Outcome{}, errors.New("docker went away")
		}
		<-ctx.Done()
		return sandbox.Outcome{}, ctx.Err()
	}
	o := Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 3}
	done := make(chan struct{})
	var res *result.Result
	var err error
	go func() {
		defer close(done)
		res, err = run(context.Background(), o, d)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the other runs were not stopped")
	}
	if err == nil || !strings.Contains(err.Error(), "docker went away") || res != nil {
		t.Fatalf("got %v, %v; want the first error", res, err)
	}
	if calls > 3 {
		t.Errorf("%d runs started after the first error, want at most 3", calls)
	}
	// No report dir is left behind.
	if left, _ := filepath.Glob(filepath.Join(f.cacheDir, "tmp", "out-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestParallelRuns(t *testing.T) {
	for _, c := range []struct{ want, n, fits, got int }{
		{4, 5, 2, 4}, // asked for: the budget still makes the extra ones wait
		{8, 5, 2, 5}, // never more than the runs
		{0, 5, 3, 3}, // auto: as many as fit in the budget at once
		{0, 5, 9, 5},
		{0, 5, 0, 1}, // at least 1
		{1, 5, 9, 1},
	} {
		if got := parallelRuns(c.want, c.n, c.fits); got != c.got {
			t.Errorf("parallelRuns(%d, %d, %d) = %d, want %d", c.want, c.n, c.fits, got, c.got)
		}
	}
}

// Runs take their CPUs and memory from the budget while they go. With room
// for one run, asking for three at once still runs them one at a time, and
// all of it is given back at the end.
func TestRunsWaitForTheBudget(t *testing.T) {
	f := newFake(t)
	f.repro.Run.Repeat = 4
	f.bud = budget.New(3, 3000) // one run of 2 CPUs and 2048 MB at a time
	d := f.deps()
	var mu sync.Mutex
	running, peak := 0, 0
	d.sandboxRun = func(ctx context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
		mu.Lock()
		running++
		peak = max(peak, running)
		mu.Unlock()
		defer func() {
			mu.Lock()
			running--
			mu.Unlock()
		}()
		if c, m := f.bud.Free(); c != 1 || m != 3000-DefaultMemoryMB {
			t.Errorf("free while a run goes: %v CPUs, %d MB; want 1 and %d", c, m, 3000-DefaultMemoryMB)
		}
		time.Sleep(10 * time.Millisecond)
		return crashingRun(s)
	}
	res, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 3}, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Runs) != 4 || res.Crashed != 4 {
		t.Fatalf("%d runs, %d crashed; want 4 and 4", len(res.Runs), res.Crashed)
	}
	if peak != 1 {
		t.Errorf("%d runs at the same time in a budget for one, want 1", peak)
	}
	if c, m := f.bud.Free(); c != 3 || m != 3000 {
		t.Errorf("free after the check: %v CPUs, %d MB; want all of it back", c, m)
	}
}

// With Parallel 0 a check runs as many runs at once as the budget holds.
func TestAutoParallelFillsTheBudget(t *testing.T) {
	f := newFake(t)
	f.repro.Run.Repeat = 5
	f.bud = budget.New(6, 64000) // 3 runs of 2 CPUs
	d := f.deps()
	var mu sync.Mutex
	running, peak := 0, 0
	gate, opened := make(chan struct{}), false
	d.sandboxRun = func(ctx context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
		mu.Lock()
		running++
		peak = max(peak, running)
		// Runs 4 and 5 can bring the count back to 3 before the first
		// three have counted themselves out: open the gate only once.
		if running == 3 && !opened {
			close(gate)
			opened = true
		}
		mu.Unlock()
		select {
		case <-gate:
		case <-time.After(5 * time.Second):
			t.Error("3 runs never went at the same time")
		}
		mu.Lock()
		running--
		mu.Unlock()
		return crashingRun(s)
	}
	res, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 0}, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Runs) != 5 || peak != 3 {
		t.Errorf("%d runs, at most %d at once; want 5 and 3", len(res.Runs), peak)
	}
}

// A run that waits for the budget stops when the check is cancelled, and
// starts nothing.
func TestRunWaitingForTheBudgetStopsOnCancel(t *testing.T) {
	f := newFake(t)
	f.bud = budget.New(2, 4096)
	hold, err := f.bud.Acquire(context.Background(), 2, 4096) // another check has it all
	if err != nil {
		t.Fatal(err)
	}
	defer hold()
	d := f.deps()
	d.sandboxRun = func(ctx context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
		t.Error("a run started while the budget was full")
		return sandbox.Outcome{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	res, err := run(ctx, Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, d)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) || res != nil {
		t.Fatalf("got %v, %v; want the deadline error", res, err)
	}
}

func TestMemTotal(t *testing.T) {
	if _, err := os.Stat("/proc/meminfo"); err != nil {
		t.Skip("no /proc/meminfo")
	}
	if mb := memTotalMB(); mb <= 0 {
		t.Errorf("memTotalMB = %d", mb)
	}
}

func TestMachineBudget(t *testing.T) {
	defer SetBudget(nil)
	b := budget.New(3, 3000)
	SetBudget(b)
	if got := MachineBudget(context.Background()); got != b {
		t.Errorf("MachineBudget did not return the budget set with SetBudget")
	}
	SetBudget(nil)
	got := MachineBudget(context.Background())
	if c, m := got.Size(); c < 1 || m < 512 {
		t.Errorf("machine budget = %v CPUs, %d MB", c, m)
	}
	if MachineBudget(context.Background()) != got {
		t.Errorf("the machine budget is not kept for the process")
	}
	// Builds share it with the runs.
	if b := newBuilder(context.Background(), "/cache"); b.Budget != got || b.FailureTTL != BuildFailureTTL {
		t.Errorf("builder budget %p, failure TTL %v; want the machine budget %p and %v", b.Budget, b.FailureTTL, got, BuildFailureTTL)
	}
}

func TestPrepareBuildsWithoutRunning(t *testing.T) {
	f := newFake(t)
	f.commit = "v2.0"
	o := Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Commit: "v2.0"}
	if err := prepare(context.Background(), o, f.deps()); err != nil {
		t.Fatal(err)
	}
	if f.called("resolve") != 1 || f.called("build") != 1 {
		t.Errorf("calls %v, want one resolve and one build", f.calls)
	}
	for _, c := range []string{"claimCheck", "runtime", "watchBin", "sandboxRun"} {
		if f.called(c) != 0 {
			t.Errorf("prepare called %s: %v", c, f.calls)
		}
	}

	// A failed build is the error.
	f = newFake(t)
	f.buildErr = build.ErrBuildFailed
	o.ReproPath, o.CacheDir, o.Commit = f.reproPath, f.cacheDir, ""
	if err := prepare(context.Background(), o, f.deps()); !errors.Is(err, build.ErrBuildFailed) {
		t.Errorf("err = %v", err)
	}

	// Nothing is built for a claim that is not a crash or for bad input.
	f = newFake(t)
	f.repro.Claim = spec.Claim{Sanitizer: "none"}
	o.ReproPath, o.CacheDir = f.reproPath, f.cacheDir
	if err := prepare(context.Background(), o, f.deps()); err != nil || f.called("build") != 0 || f.called("resolve") != 0 {
		t.Errorf("out of scope: %v, calls %v", err, f.calls)
	}
	f = newFake(t)
	f.loadProjectErr = errors.New("bad project")
	o.ReproPath, o.CacheDir = f.reproPath, f.cacheDir
	if err := prepare(context.Background(), o, f.deps()); err == nil || f.called("build") != 0 {
		t.Errorf("bad input: %v, calls %v", err, f.calls)
	}
}

func TestWarm(t *testing.T) {
	o := Options{ProjectPath: "p", ReproPath: "r", CacheDir: "/c", Commit: "fix"}

	// Too few CPUs: nothing is built.
	called := false
	stop := warm(context.Background(), o, warmMinCPUs-1, func(context.Context, Options) error {
		called = true
		return nil
	})
	stop()
	if called {
		t.Error("built on a small machine")
	}

	// Stop cancels a build that is still going and waits for it.
	started, ended := make(chan Options, 1), make(chan struct{})
	stop = warm(context.Background(), o, warmMinCPUs, func(ctx context.Context, got Options) error {
		started <- got
		<-ctx.Done()
		close(ended)
		return ctx.Err()
	})
	if got := <-started; got != o {
		t.Errorf("prepared %+v, want %+v", got, o)
	}
	stop()
	select {
	case <-ended:
	default:
		t.Fatal("stop returned before the build ended")
	}
	stop() // a second stop does nothing

	// A build that ends on its own leaves stop with nothing to do.
	stop = warm(context.Background(), o, warmMinCPUs, func(context.Context, Options) error { return errors.New("no") })
	stop()
}

// msanCheck is what MemorySanitizer writes when it cannot turn off address
// space randomization to restart the program (seen in the sandbox).
const msanCheck = "MemorySanitizer: CHECK failed: msan_linux.cpp:193 \"((personality(old_personality | ADDR_NO_RANDOMIZE))) != ((-1))\" (0xffffffffffffffff, 0xffffffffffffffff) (tid=12)\n    <empty stack>\n\n"

// startsRun is a fake sandbox run: the first failures starts end in the
// MSan CHECK failure, the next ones crash. sanitizerExit is what the
// watcher says about the failed starts.
func startsRun(failures int, sanitizerExit bool, calls *int) func(context.Context, sandbox.Spec) (sandbox.Outcome, error) {
	var mu sync.Mutex
	return func(_ context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
		mu.Lock()
		*calls++
		n := *calls
		mu.Unlock()
		if n > failures {
			return crashingRun(s)
		}
		out := ""
		for _, m := range s.Mounts {
			if m.Target == RunOutDir {
				out = m.Source
			}
		}
		if err := os.WriteFile(filepath.Join(out, "tok", "ubsan.12"), []byte(msanCheck), 0o640); err != nil {
			return sandbox.Outcome{}, err
		}
		v := fmt.Sprintf(`{"pid":12,"status":77,"sanitizer_exit":%v}`, sanitizerExit)
		if err := os.WriteFile(filepath.Join(out, "tok", watch.FileName), []byte(v), 0o640); err != nil {
			return sandbox.Outcome{}, err
		}
		return sandbox.Outcome{ExitCode: 77}, nil
	}
}

func TestRunRestartsWhenTheSanitizerCannotStart(t *testing.T) {
	f := newFake(t)
	f.repro.Run.Repeat = 1
	d := f.deps()
	calls := 0
	d.sandboxRun = startsRun(2, true, &calls)
	res, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, d)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(res.Runs) != 1 || res.Crashed != 1 || res.State != result.ReproducedAsClaimed {
		t.Fatalf("%d starts, %d runs, %d crashed, %s", calls, len(res.Runs), res.Crashed, res.State)
	}

	// A sanitizer that never starts the program is an infrastructure
	// error, never a verdict that says there was no crash.
	f = newFake(t)
	f.repro.Run.Repeat = 1
	d = f.deps()
	calls = 0
	d.sandboxRun = startsRun(1000, true, &calls)
	res, err = run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, d)
	if !errors.Is(err, ErrSanitizerStart) || res != nil || calls != MaxSanitizerStarts {
		t.Fatalf("got %v, %v after %d starts", res, err, calls)
	}
	if left, _ := filepath.Glob(filepath.Join(f.cacheDir, "tmp", "out-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	// The same text from a program that did not end in the sanitizer
	// runtime is not believed: the run counts, as a run without a crash.
	f = newFake(t)
	f.repro.Run.Repeat = 1
	d = f.deps()
	calls = 0
	d.sandboxRun = startsRun(1000, false, &calls)
	res, err = run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, d)
	if err != nil || calls != 1 || res.State != result.NotReproduced {
		t.Fatalf("forged CHECK text: %v, %d starts, %+v", err, calls, res)
	}
}

func TestProgressOnSlowBuilds(t *testing.T) {
	old := progressDelay
	progressDelay = 20 * time.Millisecond
	t.Cleanup(func() { progressDelay = old })

	slowBuild := func(delay time.Duration) (string, *result.Result) {
		f := newFake(t)
		d := f.deps()
		orig := d.build
		d.build = func(ctx context.Context, cacheDir string, p *spec.Project, profile, sha, mirror string) (build.Output, error) {
			time.Sleep(delay)
			return orig(ctx, cacheDir, p, profile, sha, mirror)
		}
		var buf syncBuffer
		res, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1, Progress: &buf}, d)
		if err != nil {
			t.Fatal(err)
		}
		return buf.String(), res
	}
	out, res := slowBuild(150 * time.Millisecond)
	if !strings.Contains(out, "building profile asan at "+testSHA[:7]+"\n") || !strings.Contains(out, "build of "+testSHA[:7]+" finished in") {
		t.Errorf("slow build: progress %q", out)
	}
	if res.State != result.ReproducedAsClaimed {
		t.Errorf("state %s", res.State)
	}
	if out, _ := slowBuild(2 * time.Millisecond); out != "" {
		t.Errorf("cached build: progress %q, want none", out)
	}

	// A rebuild says which tree it started from, and the result keeps it.
	f := newFake(t)
	d := f.deps()
	orig := d.build
	d.build = func(ctx context.Context, cacheDir string, p *spec.Project, profile, sha, mirror string) (build.Output, error) {
		time.Sleep(150 * time.Millisecond)
		out, err := orig(ctx, cacheDir, p, profile, sha, mirror)
		out.RebuiltFrom = "abcdef0123456789abcdef0123456789abcdef01"
		return out, err
	}
	var buf syncBuffer
	res, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1, Progress: &buf}, d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "finished in 0s, rebuilt from abcdef0\n") {
		t.Errorf("rebuild: progress %q", buf.String())
	}
	if res.BuildRebuiltFrom != "abcdef0123456789abcdef0123456789abcdef01" {
		t.Errorf("BuildRebuiltFrom = %q", res.BuildRebuiltFrom)
	}
}

// syncBuffer is a bytes.Buffer for writes from several goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// helperLog records the helper containers a fake check starts and stops.
type helperLog struct {
	mu      sync.Mutex
	started []string
	live    map[string]bool
	specs   []sandbox.Spec
	maxLive int
}

func (h *helperLog) start(_ context.Context, s sandbox.Spec) (string, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	name := fmt.Sprintf("helper-%d", len(h.started))
	h.started = append(h.started, name)
	h.specs = append(h.specs, s)
	h.live[name] = true
	h.maxLive = max(h.maxLive, len(h.live))
	return name, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if !h.live[name] {
			panic("helper stopped twice: " + name)
		}
		delete(h.live, name)
	}, nil
}

// A run with loopback servers takes its helper's memory from the budget
// too, since the helper lives as long as the run.
func TestRunServersCountTheHelperInTheBudget(t *testing.T) {
	f := newFake(t)
	f.repro.Run.Servers = []spec.Server{{Port: 8080, Steps: []spec.Step{{Read: "line"}, {Send: "input.bin"}}}}
	f.bud = budget.New(8, 10000)
	d := f.deps()
	h := &helperLog{live: map[string]bool{}}
	d.startHelper = h.start
	d.sandboxRun = func(_ context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
		if c, m := f.bud.Free(); c != 6 || m != 10000-DefaultMemoryMB-helperMemoryMB {
			t.Errorf("free while a run with a helper goes: %v CPUs, %d MB; want 6 and %d", c, m, 10000-DefaultMemoryMB-helperMemoryMB)
		}
		return crashingRun(s)
	}
	if _, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, d); err != nil {
		t.Fatal(err)
	}
	if c, m := f.bud.Free(); c != 8 || m != 10000 {
		t.Errorf("free after the check: %v CPUs, %d MB", c, m)
	}
}

// Each run gets its own helper, joins its network namespace while the
// helper is up, and the helper is gone when the run is.
func TestRunServersOneHelperPerRun(t *testing.T) {
	f := newFake(t)
	f.repro.Run.Servers = []spec.Server{{Port: 8080, Steps: []spec.Step{{Read: "line"}, {Send: "input.bin"}}}}
	d := f.deps()
	h := &helperLog{live: map[string]bool{}}
	d.startHelper = h.start
	var mu sync.Mutex
	joined := map[string]bool{}
	gate := make(chan struct{})
	var arrived atomic.Int32
	d.sandboxRun = func(_ context.Context, s sandbox.Spec) (sandbox.Outcome, error) {
		h.mu.Lock()
		up := h.live[s.NetworkContainer]
		h.mu.Unlock()
		mu.Lock()
		if !up || joined[s.NetworkContainer] {
			t.Errorf("run joined %q: up %v, joined before %v", s.NetworkContainer, up, joined[s.NetworkContainer])
		}
		joined[s.NetworkContainer] = true
		mu.Unlock()
		// The three runs wait for each other: they go at the same time.
		if arrived.Add(1) == 3 {
			close(gate)
		}
		select {
		case <-gate:
		case <-time.After(10 * time.Second):
			t.Error("the runs did not go at the same time")
		}
		return crashingRun(s)
	}
	res, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 3}, d)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != result.ReproducedAsClaimed || len(res.Runs) != 3 {
		t.Fatalf("state %s, %d runs", res.State, len(res.Runs))
	}
	if len(h.started) != 3 || len(joined) != 3 || len(h.live) != 0 || h.maxLive != 3 {
		t.Errorf("helpers started %v, joined %v, still up %v, most up at once %d", h.started, joined, h.live, h.maxLive)
	}
	pocDir := mountSource(t, h.specs[0], "/files")
	if want := helperSpec("/cache/bin/reprobot-replay", pocDir); !reflect.DeepEqual(h.specs[0], want) {
		t.Errorf("helper spec\n got %+v\nwant %+v", h.specs[0], want)
	}
	if !slices.Contains(f.calls, "replayBin") {
		t.Error("the replay binary was not made ready")
	}
}

// A helper that does not start is an infrastructure error, and the
// helpers that did start are stopped.
func TestRunServersHelperFails(t *testing.T) {
	f := newFake(t)
	f.repro.Run.Servers = []spec.Server{{Port: 8080, Steps: []spec.Step{{Read: "line"}}}}
	d := f.deps()
	h := &helperLog{live: map[string]bool{}}
	var n atomic.Int32
	d.startHelper = func(ctx context.Context, s sandbox.Spec) (string, func(), error) {
		if n.Add(1) == 2 {
			return "", nil, errors.New("helper: service did not print READY within 30s")
		}
		return h.start(ctx, s)
	}
	d.sandboxRun = func(_ context.Context, s sandbox.Spec) (sandbox.Outcome, error) { return crashingRun(s) }
	res, err := run(context.Background(), Options{ProjectPath: "/p/project.yaml", ReproPath: f.reproPath, CacheDir: f.cacheDir, Parallel: 1}, d)
	if err == nil || !strings.Contains(err.Error(), "did not print READY") || res != nil {
		t.Fatalf("got %v, %v", res, err)
	}
	if len(h.live) != 0 {
		t.Errorf("helpers left up: %v", h.live)
	}
}
