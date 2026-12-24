// Package runner checks one reproducer end to end.
package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/DCchoudhury15/reprobot/internal/budget"
	"github.com/DCchoudhury15/reprobot/internal/build"
	"github.com/DCchoudhury15/reprobot/internal/claim"
	"github.com/DCchoudhury15/reprobot/internal/claimcheck"
	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/sandbox"
	"github.com/DCchoudhury15/reprobot/internal/sanitizer"
	"github.com/DCchoudhury15/reprobot/internal/source"
	"github.com/DCchoudhury15/reprobot/internal/spec"
	"github.com/DCchoudhury15/reprobot/internal/watch"
)

// Options for one check.
type Options struct {
	ProjectPath string // maintainer project config
	ReproPath   string // reporter repro.yaml; its files sit next to it
	CacheDir    string // git mirrors and build cache
	// Commit, when set, is tested instead of the reproducer's commit. A
	// fix check uses it to run the same report on the fix commit.
	Commit string
	// Parallel is the most runs of the proof of concept at the same time.
	// 0 picks as many as the process budget holds at once (see
	// MachineBudget), 1 runs them one after another. Either way every run
	// waits for its CPUs and memory in the budget.
	Parallel int
	// Progress, when set, gets a line about each slow step: a build that
	// takes longer than a second, a step of a bisect, the fix run. Lines
	// may be written from another goroutine.
	Progress io.Writer
}

// progressDelay is how long a build runs before Progress hears of it, so a
// cached build says nothing.
var progressDelay = time.Second

func (o Options) progress(format string, args ...any) {
	if o.Progress != nil {
		fmt.Fprintf(o.Progress, format+"\n", args...)
	}
}

// Settings for every proof of concept run.
const (
	RunUser         = "65534:65534" // nobody
	RunWorkDir      = "/work"
	RunPidsLimit    = 256
	RunTmpfsMB      = 64
	DefaultCPUs     = 2
	DefaultMemoryMB = 2048
	StderrTailBytes = 8 << 10
	ReportTailBytes = 16 << 10
)

// The sanitizer report channel.
//
// The verdict never comes from stdout or stderr: the reporter controls the
// input, and a program that echoes its input would let them print a fake
// sanitizer report. Instead every run gets a fresh out dir that the run
// user cannot list, with a subdir whose random name is given only to the
// sanitizer through log_path, and a random sanitizer exitcode. A crash
// counts only when a report file exists in that subdir and the exit code
// matches.
//
// A program whose input is code could read both secrets from its
// environment. So the run starts under reprobot-watch (package watch),
// which checks from outside the process that the program ended in the
// sanitizer runtime. A crash also needs that check to pass, and the report
// file must be the one the sanitizer names after the program's pid.
const (
	RunOutDir        = RunWorkDir + "/out"
	WatchPath        = "/reprobot-watch"
	MaxReportBytes   = 1 << 20
	minSanitizerExit = 64
	sanitizerExits   = 57 // exit codes 64 to 120
)

// BuildFailureTTL is how long a build that failed gives the same failure
// without building again. A fix check or a bisect may build a commit ahead
// of time and then ask for it again; a broken commit is built only once.
const BuildFailureTTL = 10 * time.Minute

// deps are the calls Run makes into other packages. Tests swap them for fakes.
type deps struct {
	loadReproducer func(path string) (*spec.Reproducer, error)
	loadProject    func(path string) (*spec.Project, error)
	checkAgainst   func(r *spec.Reproducer, p *spec.Project) error
	filePaths      func(r *spec.Reproducer, baseDir string) ([]string, error)
	reproducerHash func(reproPath string, r *spec.Reproducer) (string, error)
	resolve        func(ctx context.Context, cacheDir, repo, ref string) (string, string, error)
	claimCheck     func(ctx context.Context, mirrorDir, sha string, c spec.Claim) ([]string, error)
	build          func(ctx context.Context, cacheDir string, p *spec.Project, profile, sha, mirrorDir string) (build.Output, error)
	runtime        func(ctx context.Context) (string, error)
	sandboxRun     func(ctx context.Context, s sandbox.Spec) (sandbox.Outcome, error)
	startHelper    func(ctx context.Context, s sandbox.Spec) (name string, stop func(), err error)
	parse          func(stderr string) *result.Crash
	compare        func(c spec.Claim, crash *result.Crash) (bool, []string)
	secret         func() (token string, exitCode int, err error)
	watchBin       func(ctx context.Context, cacheDir string) (string, error)
	replayBin      func(ctx context.Context, cacheDir string) (string, error)
	sourceLine     func(ctx context.Context, mirrorDir, sha, rel string, n int) (string, error)
	budget         func(ctx context.Context) *budget.Budget
}

func realDeps() deps {
	return deps{
		loadReproducer: spec.LoadReproducer,
		loadProject:    spec.LoadProject,
		checkAgainst:   (*spec.Reproducer).CheckAgainst,
		filePaths:      (*spec.Reproducer).FilePaths,
		reproducerHash: spec.ReproducerHash,
		resolve:        source.Resolve,
		claimCheck:     claimcheck.Check,
		build: func(ctx context.Context, cacheDir string, p *spec.Project, profile, sha, mirrorDir string) (build.Output, error) {
			b := newBuilder(ctx, cacheDir)
			return b.Build(ctx, p, profile, sha, mirrorDir)
		},
		runtime:     sandbox.Runtime,
		sandboxRun:  sandbox.Run,
		startHelper: startHelper,
		parse:       sanitizer.Parse,
		compare:     claim.Compare,
		secret:      newSecret,
		watchBin:    ensureWatchBin,
		replayBin:   ensureReplayBin,
		sourceLine:  source.Line,
		budget:      MachineBudget,
	}
}

// newBuilder is the builder of every check: failures remembered for
// BuildFailureTTL, and build containers in the process budget.
func newBuilder(ctx context.Context, cacheDir string) *build.Builder {
	return &build.Builder{CacheDir: cacheDir, FailureTTL: BuildFailureTTL, Budget: MachineBudget(ctx)}
}

// machine holds the budget of this process: every build and every run of
// a proof of concept takes its CPUs and memory from it (package budget).
var machine struct {
	sync.Mutex
	b *budget.Budget
}

// SetBudget makes every later build and run of this process share b. A
// worker sets it from its --cpus and --memory-mb flags.
func SetBudget(b *budget.Budget) {
	machine.Lock()
	machine.b = b
	machine.Unlock()
}

// MachineBudget returns the budget of this process. Unless SetBudget gave
// one, it is sized on first use from the machine Docker runs containers
// on (budget.ForMachine), or from this machine when Docker cannot say.
func MachineBudget(ctx context.Context) *budget.Budget {
	machine.Lock()
	defer machine.Unlock()
	if machine.b == nil {
		cpus, memMB, err := sandbox.Host(ctx)
		if err != nil {
			cpus, memMB = runtime.NumCPU(), memTotalMB()
		}
		machine.b = budget.ForMachine(cpus, memMB)
	}
	return machine.b
}

// Run checks one reproducer and returns the verdict. Bad input gives a
// Result with State INVALID_INPUT, not an error. Errors are only for
// infrastructure problems (Docker down, disk full).
func Run(ctx context.Context, o Options) (*result.Result, error) {
	return run(ctx, o, realDeps())
}

func run(ctx context.Context, o Options, d deps) (*result.Result, error) {
	res := &result.Result{StartedAt: time.Now().UTC()}
	done := func(state result.State, reason string) (*result.Result, error) {
		res.State = state
		res.Reason = reason
		res.FinishedAt = time.Now().UTC()
		return res, nil
	}
	if o.CacheDir == "" {
		return nil, errors.New("runner: no cache dir")
	}
	cacheDir, err := filepath.Abs(o.CacheDir)
	if err != nil {
		return nil, fmt.Errorf("runner: %w", err)
	}
	sweepOnce(cacheDir)

	// 1. Load and check the inputs.
	in, err := loadInputs(o, d)
	if in.project != nil {
		res.Inputs.Project = in.project.ID
	}
	if in.repro != nil {
		res.Inputs.Profile = in.repro.Profile
	}
	res.Inputs.ReproducerHash = in.hash
	if err != nil {
		return done(result.InvalidInput, err.Error())
	}
	repro, project := in.repro, in.project

	// 2. A claim that is not a crash cannot be tested by running it.
	if repro.Claim.Sanitizer == "none" {
		return done(result.OutOfScope, "the claim is not a crash (claim.sanitizer is none), so running it cannot test it")
	}

	// 3. Fetch the source and pin the commit.
	mirror, sha, err := d.resolve(ctx, cacheDir, project.Repo, repro.Commit)
	if errors.Is(err, source.ErrUnknownRef) {
		return done(result.InvalidInput, fmt.Sprintf("commit %q does not exist in the project repo", repro.Commit))
	}
	if err != nil {
		return nil, fmt.Errorf("runner: fetch source: %w", err)
	}
	res.Inputs.Commit = sha

	// 4. Cheap static check of the claim text. Findings never change the
	// state by themselves.
	findings, err := d.claimCheck(ctx, mirror, sha, repro.Claim)
	if err != nil {
		return nil, fmt.Errorf("runner: claim check: %w", err)
	}
	res.ClaimFindings = findings

	// 5. Build, or reuse a cached build.
	began := time.Now()
	slow := time.AfterFunc(progressDelay, func() {
		o.progress("building profile %s at %s", repro.Profile, short(sha))
	})
	out, err := d.build(ctx, cacheDir, project, repro.Profile, sha, mirror)
	if !slow.Stop() {
		from := ""
		if out.RebuiltFrom != "" {
			from = ", rebuilt from " + short(out.RebuiltFrom)
		}
		o.progress("build of %s finished in %s%s", short(sha), time.Since(began).Round(time.Second), from)
	}
	res.Inputs.ImageDigest = out.ImageDigest
	res.Inputs.BuildCacheKey = out.Key
	res.Inputs.SandboxRuntime = out.Runtime
	res.BuildCacheHit = out.CacheHit
	res.BuildRebuiltFrom = out.RebuiltFrom
	if errors.Is(err, build.ErrBuildFailed) {
		res.BuildLogTail = out.LogTail
		reason := fmt.Sprintf("profile %q did not build at %s", repro.Profile, short(sha))
		// The log does not show a timeout or a missing output, so say it.
		if _, why, ok := strings.Cut(err.Error(), build.ErrBuildFailed.Error()+": "); ok {
			reason += ": " + why
		}
		return done(result.BuildFailed, reason)
	}
	if err != nil {
		return nil, fmt.Errorf("runner: build: %w", err)
	}

	// 6. Run the proof of concept repeat times, each in a fresh sandbox.
	rt, err := d.runtime(ctx)
	if err != nil {
		return nil, fmt.Errorf("runner: sandbox runtime: %w", err)
	}
	res.Inputs.SandboxRuntime = rt
	pocDir, err := makePocDir(cacheDir, repro.Files, in.files)
	if pocDir != "" {
		defer os.RemoveAll(pocDir)
	}
	if err != nil {
		return nil, fmt.Errorf("runner: copy reporter files: %w", err)
	}
	s := runSpec(project, repro, out.BinDir, pocDir)
	wbin, err := d.watchBin(ctx, cacheDir)
	if err != nil {
		return nil, fmt.Errorf("runner: crash check: %w", err)
	}
	s.Mounts = append(s.Mounts, sandbox.Mount{Source: wbin, Target: WatchPath, ReadOnly: true})

	// If the reproducer uses loopback servers, each run gets its own
	// helper container that runs the replay servers, and the program
	// shares its network namespace (loopback only, no external access).
	var helper *sandbox.Spec
	extraMB := 0
	if len(repro.Run.Servers) > 0 {
		rbin, err := d.replayBin(ctx, cacheDir)
		if err != nil {
			return nil, fmt.Errorf("runner: helper: replay binary: %w", err)
		}
		hs, err := prepareHelper(repro.Run.Servers, rbin, pocDir)
		if err != nil {
			return nil, fmt.Errorf("runner: %w", err)
		}
		helper, extraMB = &hs, hs.MemoryMB
	}

	n := repeat(repro.Run.Repeat)
	slot := runSlot{budget: d.budget(ctx), cpus: s.CPUs, memMB: s.MemoryMB + extraMB}
	par := parallelRuns(o.Parallel, n, slot.budget.Fits(slot.cpus, slot.memMB))
	if res.Runs, err = runAll(ctx, d, cacheDir, s, helper, slot, n, par); err != nil {
		return nil, err
	}

	// 7. Decide.
	state, crash, reason, cmp := Decide(repro.Claim, res.Runs, d.compare)
	res.Crash = crash
	setSite(ctx, d, mirror, sha, crash)
	res.ClaimFindings = append(res.ClaimFindings, cmp...)
	for _, r := range res.Runs {
		if r.Crash != nil {
			res.Crashed++
		}
	}
	return done(state, reason)
}

// Prepare fetches the commit of o and builds it, as Run would, without
// running anything. A later Run of the same commit then finds the build in
// the cache, or waits for this build to finish. A report that Run would
// not build (bad input, a claim that is not a crash) builds nothing.
func Prepare(ctx context.Context, o Options) error {
	return prepare(ctx, o, realDeps())
}

func prepare(ctx context.Context, o Options, d deps) error {
	if o.CacheDir == "" {
		return errors.New("runner: no cache dir")
	}
	cacheDir, err := filepath.Abs(o.CacheDir)
	if err != nil {
		return fmt.Errorf("runner: %w", err)
	}
	in, err := loadInputs(o, d)
	if err != nil || in.repro.Claim.Sanitizer == "none" {
		return err
	}
	mirror, sha, err := d.resolve(ctx, cacheDir, in.project.Repo, in.repro.Commit)
	if err != nil {
		return err
	}
	_, err = d.build(ctx, cacheDir, in.project, in.repro.Profile, sha, mirror)
	return err
}

type inputs struct {
	repro   *spec.Reproducer
	project *spec.Project
	files   []string // absolute paths of the reporter files
	hash    string
}

// loadInputs reads and checks both files. Every error it returns is bad input.
func loadInputs(o Options, d deps) (inputs, error) {
	var in inputs
	var err error
	if in.repro, err = d.loadReproducer(o.ReproPath); err != nil {
		return in, err
	}
	if o.Commit != "" {
		if !spec.ValidCommit(o.Commit) {
			return in, fmt.Errorf("commit %q is not a commit hash or tag name", o.Commit)
		}
		in.repro.Commit = o.Commit
	}
	if in.project, err = d.loadProject(o.ProjectPath); err != nil {
		return in, err
	}
	if err = d.checkAgainst(in.repro, in.project); err != nil {
		return in, err
	}
	profile, ok := in.project.Profiles[in.repro.Profile]
	if !ok {
		return in, fmt.Errorf("project %q has no profile %q", in.project.ID, in.repro.Profile)
	}
	if err = checkCmd(in.repro.Run.Cmd, profile.Outputs); err != nil {
		return in, err
	}
	if in.files, err = d.filePaths(in.repro, filepath.Dir(o.ReproPath)); err != nil {
		return in, err
	}
	if len(in.files) != len(in.repro.Files) {
		return in, fmt.Errorf("got %d file paths for %d files", len(in.files), len(in.repro.Files))
	}
	for i, p := range in.files {
		st, err := os.Stat(p)
		if err != nil {
			return in, fmt.Errorf("file %q: %w", in.repro.Files[i], err)
		}
		if !st.Mode().IsRegular() {
			return in, fmt.Errorf("file %q is not a regular file", in.repro.Files[i])
		}
	}
	if in.hash, err = d.reproducerHash(o.ReproPath, in.repro); err != nil {
		return in, err
	}
	return in, nil
}

// runSpec is the sandbox spec shared by every run.
func runSpec(p *spec.Project, r *spec.Reproducer, binDir, pocDir string) sandbox.Spec {
	env := map[string]string{}
	for k, v := range p.Profiles[r.Profile].Env {
		env[k] = v
	}
	if _, ok := env["UBSAN_OPTIONS"]; !ok {
		env["UBSAN_OPTIONS"] = "print_stacktrace=1"
	}
	cpus := p.Limits.CPUs
	if cpus <= 0 {
		cpus = DefaultCPUs
	}
	mem := p.Limits.MemoryMB
	if mem <= 0 {
		mem = DefaultMemoryMB
	}
	return sandbox.Spec{
		Image:   p.Image,
		Cmd:     r.Run.Cmd,
		User:    RunUser,
		Env:     env,
		WorkDir: RunWorkDir,
		Mounts: []sandbox.Mount{
			{Source: binDir, Target: RunWorkDir + "/bin", ReadOnly: true},
			{Source: pocDir, Target: RunWorkDir + "/poc", ReadOnly: true},
		},
		Network:      false,
		CPUs:         cpus,
		MemoryMB:     mem,
		PidsLimit:    RunPidsLimit,
		Timeout:      time.Duration(clamp(r.Run.TimeoutSeconds, spec.DefaultTimeoutSeconds, spec.MaxTimeoutSeconds)) * time.Second,
		ReadOnlyRoot: true,
		TmpfsMB:      RunTmpfsMB,
	}
}

func repeat(n int) int { return clamp(n, spec.DefaultRepeat, spec.MaxRepeat) }

// clamp gives def for values <= 0 and caps the rest at max. The loader
// already validates these; this is a second guard on reporter values.
func clamp(v, def, max int) int {
	if v <= 0 {
		return def
	}
	return min(v, max)
}

// makePocDir copies the reporter files into a new dir under
// cacheDir/tmp, keeping their relative names. Dirs and files are world
// readable because runs use an unprivileged uid.
func makePocDir(cacheDir string, names, paths []string) (string, error) {
	root := filepath.Join(cacheDir, "tmp")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(root, "poc-")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return dir, err
	}
	for i, name := range names {
		rel := filepath.Clean(name)
		if !filepath.IsLocal(rel) {
			return dir, fmt.Errorf("file name %q leaves the poc dir", name)
		}
		dst := filepath.Join(dir, rel)
		if err := mkdirs(dir, filepath.Dir(rel)); err != nil {
			return dir, err
		}
		if err := copyFile(paths[i], dst); err != nil {
			return dir, err
		}
	}
	return dir, nil
}

// mkdirs creates each dir of rel under base with mode 0755.
func mkdirs(base, rel string) error {
	if rel == "." {
		return nil
	}
	cur := base
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		if err := os.Mkdir(cur, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := os.Chmod(cur, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, 0o644)
}

// tail returns the last n bytes of s, starting on a UTF-8 rune boundary.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	for i := 0; i < len(s) && i < utf8.UTFMax; i++ {
		if utf8.RuneStart(s[i]) {
			return s[i:]
		}
	}
	if len(s) < utf8.UTFMax {
		return "" // only the end of a cut rune is left
	}
	return s // not UTF-8 text; keep the bytes
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// nRuns returns "1 run" or "n runs".
func nRuns(n int) string {
	if n == 1 {
		return "1 run"
	}
	return fmt.Sprintf("%d runs", n)
}

// Decide turns run outcomes into a verdict. It is a pure function.
//
// All runs crashed: the most common crash signature is compared with the
// claim. Some runs crashed: FLAKY. No run crashed: TIMEOUT if any run hit
// the time limit, else OOM if any run hit the memory limit, else
// NOT_REPRODUCED.
func Decide(c spec.Claim, runs []result.RunOutcome, compare func(spec.Claim, *result.Crash) (bool, []string)) (state result.State, crash *result.Crash, reason string, findings []string) {
	n := len(runs)
	if n == 0 {
		return result.NotReproduced, nil, "the proof of concept was not run (0 runs)", nil
	}
	crashed, timedOut, oom := 0, 0, 0
	for _, r := range runs {
		switch {
		case r.Crash != nil:
			crashed++
		case r.TimedOut:
			timedOut++
		case r.OOMKilled:
			oom++
		}
	}
	if crashed == 0 {
		switch {
		case timedOut > 0:
			return result.Timeout, nil, fmt.Sprintf("%d of %s hit the time limit", timedOut, nRuns(n)), nil
		case oom > 0:
			return result.OOM, nil, fmt.Sprintf("%d of %s hit the memory limit", oom, nRuns(n)), nil
		default:
			return result.NotReproduced, nil, "no crash in " + nRuns(n), nil
		}
	}

	crash, count, kinds := mostCommon(runs)
	match := false
	if compare != nil {
		match, findings = compare(c, crash)
	}
	reason = fmt.Sprintf("crashed in %d of %s", crashed, nRuns(n))
	switch {
	case crashed < n:
		state = result.Flaky
	case match:
		state, reason = result.ReproducedAsClaimed, reason+", as claimed"
	default:
		state, reason = result.ReproducedDifferent, reason+", but not as claimed"
	}
	if kinds > 1 {
		reason += fmt.Sprintf("; %d different crash signatures, the most common one was seen in %s", kinds, nRuns(count))
	}
	return state, crash, reason, findings
}

// mostCommon returns the first crash with the most common signature, how
// many runs had it, and how many different signatures there were. Ties go
// to the signature seen first.
func mostCommon(runs []result.RunOutcome) (crash *result.Crash, count, kinds int) {
	counts := map[string]int{}
	var order []*result.Crash
	for _, r := range runs {
		if r.Crash == nil {
			continue
		}
		if counts[r.Crash.Signature] == 0 {
			order = append(order, r.Crash)
		}
		counts[r.Crash.Signature]++
	}
	for _, c := range order {
		if counts[c.Signature] > count {
			crash, count = c, counts[c.Signature]
		}
	}
	return crash, count, len(order)
}

// setSite names the crashing line from the source at sha. The site only
// refines duplicate grouping, so a line that cannot be read leaves it empty
// and never changes the verdict.
func setSite(ctx context.Context, d deps, mirror, sha string, crash *result.Crash) {
	if crash == nil || d.sourceLine == nil {
		return
	}
	f, ok := sanitizer.SiteFrame(crash)
	if !ok {
		return
	}
	rel, ok := repoPath(f.File)
	if !ok {
		return
	}
	line, err := d.sourceLine(ctx, mirror, sha, rel, f.Line)
	if err != nil {
		return
	}
	sanitizer.SetSite(crash, f, line)
}

// repoPath turns a file name from a sanitizer frame into a path relative
// to the repo root. Builds see the source at build.SourceDir; a relative
// name is taken as relative to it. Anything else is not project source.
func repoPath(file string) (string, bool) {
	file = filepath.ToSlash(file)
	if strings.HasPrefix(file, "/") {
		rel, found := strings.CutPrefix(filepath.ToSlash(filepath.Clean(file)), build.SourceDir+"/")
		if !found {
			return "", false
		}
		file = rel
	}
	file = filepath.ToSlash(filepath.Clean(file))
	if file == "." || file == ".." || strings.HasPrefix(file, "../") {
		return "", false
	}
	return file, true
}

// checkCmd allows only programs the maintainers build. A shell, or any
// other program from the image, would let the reporter print anything.
func checkCmd(cmd, outputs []string) error {
	var allowed []string
	for _, o := range outputs {
		p := "bin/" + filepath.Base(o)
		allowed = append(allowed, p)
		if len(cmd) > 0 && (cmd[0] == p || cmd[0] == "./"+p || cmd[0] == RunWorkDir+"/"+p) {
			return nil
		}
	}
	got := ""
	if len(cmd) > 0 {
		got = cmd[0]
	}
	return fmt.Errorf("run.cmd[0] must be a program the project builds (%s), got %q", strings.Join(allowed, " or "), got)
}

// runSlot is what one run takes from the budget: its own limits, and the
// memory of its helper when it has one.
type runSlot struct {
	budget *budget.Budget
	cpus   float64
	memMB  int
}

// runAll runs the proof of concept n times, at most par at a time, and
// returns the outcomes in run order. Every run has its own container and
// report channel, so runs do not see each other. The first error stops the
// runs still going and is returned.
func runAll(ctx context.Context, d deps, cacheDir string, s sandbox.Spec, helper *sandbox.Spec, slot runSlot, n, par int) ([]result.RunOutcome, error) {
	outs := make([]result.RunOutcome, n)
	var helpers *helperPool
	if helper != nil {
		helpers = newHelperPool(ctx, d.startHelper, *helper, n, par)
		defer helpers.close()
	}
	if par <= 1 {
		for i := range outs {
			ro, err := runOnce(ctx, d, cacheDir, s, slot, helpers)
			if err != nil {
				return nil, err
			}
			outs[i] = ro
		}
		return outs, nil
	}
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	slots := make(chan struct{}, par)
start:
	for i := range outs {
		select {
		case slots <- struct{}{}:
		case <-rctx.Done():
			break start
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			ro, err := runOnce(rctx, d, cacheDir, s, slot, helpers)
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				mu.Unlock()
				return
			}
			outs[i] = ro
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("runner: run: %w", err)
	}
	return outs, nil
}

// parallelRuns is how many of the n runs go at the same time: want when
// it is set, else as many as fit in the whole budget at once. Asking for
// more than fit is fine: the runs past that wait for their turn.
func parallelRuns(want, n, fits int) int {
	if want > 0 {
		return min(want, n)
	}
	return max(1, min(n, fits))
}

// memTotalMB reads MemTotal from /proc/meminfo, or 0 when it cannot.
func memTotalMB() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			f := strings.Fields(rest)
			if len(f) == 2 && f[1] == "kB" {
				if kb, err := strconv.Atoi(f[0]); err == nil {
					return kb / 1024
				}
			}
		}
	}
	return 0
}

// MaxSanitizerStarts is how many times a run is started when the sanitizer
// cannot start the program in the sandbox (see needsRestart). About 6 in
// 10 MemorySanitizer starts fail on a host with vm.mmap_rnd_bits 32, so 10
// tries still failed a run 6 times in 1000; 30 make it about 2 in 10
// million. A failed start costs one container, about 0.3 s.
const MaxSanitizerStarts = 30

// ErrSanitizerStart means the sanitizer never got the program started.
// It is an infrastructure error: the report was not tested.
var ErrSanitizerStart = errors.New("the sanitizer could not start the program in the sandbox: it wants to restart it with address space randomization off, which the sandbox's seccomp filter does not allow. This happens with MemorySanitizer on hosts with vm.mmap_rnd_bits above 28; set it to 28 on the host")

// runOnce runs the proof of concept once, with a fresh report channel.
//
// MemorySanitizer (and other clang sanitizers) restarts a program with
// address space randomization off when the random layout clashes with its
// shadow memory, which happens often on kernels with high entropy (Ubuntu
// 23.10 and later). Docker's seccomp filter blocks that restart, so the
// sanitizer stops with a CHECK failure before the program runs. Such a
// start says nothing about the program, so it is tried again in a new
// container, at most MaxSanitizerStarts times.
func runOnce(ctx context.Context, d deps, cacheDir string, s sandbox.Spec, slot runSlot, helpers *helperPool) (result.RunOutcome, error) {
	for try := 1; ; try++ {
		ro, restart, err := runAttempt(ctx, d, cacheDir, s, slot, helpers)
		if err != nil || !restart {
			return ro, err
		}
		if try == MaxSanitizerStarts {
			return result.RunOutcome{}, fmt.Errorf("runner: %w (tried %d times)", ErrSanitizerStart, try)
		}
	}
}

// runAttempt is one start of runOnce. restart is set when the sanitizer
// could not start the program.
//
// It first waits for its slot in the budget, and holds it until the run's
// container is gone. When helpers is set, the attempt then takes its own
// helper container from it and runs the program in the helper's network
// namespace.
func runAttempt(ctx context.Context, d deps, cacheDir string, s sandbox.Spec, slot runSlot, helpers *helperPool) (ro result.RunOutcome, restart bool, err error) {
	release, err := slot.budget.Acquire(ctx, slot.cpus, slot.memMB)
	if err != nil {
		return result.RunOutcome{}, false, fmt.Errorf("runner: wait for CPUs and memory: %w", err)
	}
	defer release()
	if helpers != nil {
		name, stop, err := helpers.get(ctx)
		if err != nil {
			return result.RunOutcome{}, false, fmt.Errorf("runner: %w", err)
		}
		defer stop()
		s.NetworkContainer = name
	}
	token, code, err := d.secret()
	if err != nil {
		return result.RunOutcome{}, false, fmt.Errorf("runner: secret: %w", err)
	}
	outDir, err := makeOutDir(cacheDir, token)
	if outDir != "" {
		defer os.RemoveAll(outDir)
	}
	if err != nil {
		return result.RunOutcome{}, false, fmt.Errorf("runner: report dir: %w", err)
	}
	oc, err := d.sandboxRun(ctx, withReportChannel(s, outDir, token, code))
	if err != nil {
		return result.RunOutcome{}, false, fmt.Errorf("runner: run: %w", err)
	}
	crash, report, note, err := collectReport(outDir, token, code, oc.ExitCode, d.parse)
	if err != nil {
		return result.RunOutcome{}, false, fmt.Errorf("runner: %w", err)
	}
	if crash == nil && oc.ExitCode == code && needsRestart(filepath.Join(outDir, token)) {
		return result.RunOutcome{}, true, nil
	}
	// Docker can lose the out-of-memory event when the container exits at
	// the same moment, so say what is known instead of staying silent.
	if oc.ExitCode == exitKilled && !oc.TimedOut && !oc.OOMKilled {
		note = joinNotes(note, "exit code 137: the program was killed or exited with 137 itself; an out of memory kill is possible but Docker did not report one")
	}
	return result.RunOutcome{
		ExitCode:   oc.ExitCode,
		TimedOut:   oc.TimedOut,
		OOMKilled:  oc.OOMKilled,
		Duration:   oc.Duration,
		Crash:      crash,
		Note:       note,
		Report:     tail(report, ReportTailBytes),
		StderrTail: tail(oc.Stderr, StderrTailBytes),
	}, false, nil
}

// needsRestart says whether the run in report dir sub ended in a sanitizer
// that could not turn off address space randomization: the watcher saw the
// exit come from the sanitizer runtime, and a log file holds that CHECK
// failure. A program cannot fake this without faking a sanitizer exit,
// which the watcher catches.
func needsRestart(sub string) bool {
	v, err := readVerdict(sub)
	if err != nil || v == nil || !v.SanitizerExit {
		return false
	}
	entries, err := os.ReadDir(sub)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name() == watch.FileName {
			continue
		}
		b, why := readReport(filepath.Join(sub, e.Name()))
		if why == "" && bytes.Contains(b, []byte("Sanitizer: CHECK failed")) && bytes.Contains(b, []byte("ADDR_NO_RANDOMIZE")) {
			return true
		}
	}
	return false
}

// exitKilled is the exit code of a program ended by SIGKILL (128 + 9).
const exitKilled = 137

func joinNotes(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// newSecret returns a random log dir name and a random sanitizer exit code.
func newSecret() (string, int, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", 0, err
	}
	n, err := rand.Int(rand.Reader, big.NewInt(sanitizerExits))
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(b), minSanitizerExit + int(n.Int64()), nil
}

// makeOutDir makes dir (mode 0711: the run user may enter it but not list
// it) and dir/token (mode 2733: anyone may create files, only we may list).
// The setgid bit gives new files our group, so we can read them back even
// though the run user owns them.
func makeOutDir(cacheDir, token string) (string, error) {
	root := filepath.Join(cacheDir, "tmp")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(root, "out-")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o711); err != nil {
		return dir, err
	}
	sub := filepath.Join(dir, token)
	if err := os.Mkdir(sub, 0o700); err != nil {
		return dir, err
	}
	return dir, os.Chmod(sub, 0o733|os.ModeSetgid)
}

// withReportChannel returns a copy of s that mounts outDir, points the
// sanitizers at the secret log dir and exit code, and runs the command
// under reprobot-watch. Our options come last, so they win over the same
// options in the profile env.
func withReportChannel(s sandbox.Spec, outDir, token string, code int) sandbox.Spec {
	env := make(map[string]string, len(s.Env)+2)
	for k, v := range s.Env {
		env[k] = v
	}
	logDir := RunOutDir + "/" + token
	common := fmt.Sprintf("exitcode=%d:abort_on_error=0", code)
	env["ASAN_OPTIONS"] = joinOpts(env["ASAN_OPTIONS"], "log_path="+logDir+"/asan:"+common)
	env["UBSAN_OPTIONS"] = joinOpts(env["UBSAN_OPTIONS"], "log_path="+logDir+"/ubsan:"+common)
	env["MSAN_OPTIONS"] = joinOpts(env["MSAN_OPTIONS"], "log_path="+logDir+"/msan:"+common)
	s.Env = env
	s.Cmd = append([]string{WatchPath, "-code", strconv.Itoa(code), "-out", logDir, "--"}, s.Cmd...)
	s.Mounts = append(append([]sandbox.Mount(nil), s.Mounts...), sandbox.Mount{Source: outDir, Target: RunOutDir})
	return s
}

func joinOpts(base, extra string) string {
	base = strings.TrimSuffix(base, ":")
	if base == "" {
		return extra
	}
	return base + ":" + extra
}

// collectReport reads the sanitizer log files and the watcher's verdict of
// one run. A crash counts only when the exit code is the secret one, the
// watcher saw the program end in the sanitizer runtime, and the report is
// in the log file named after the program's pid. note explains a report
// that was not counted. An error from the watcher itself is an error.
func collectReport(outDir, token string, want, exit int, parse func(string) *result.Crash) (crash *result.Crash, report, note string, err error) {
	sub := filepath.Join(outDir, token)
	entries, err := os.ReadDir(sub) // sorted by name
	if err != nil {
		return nil, "", "", fmt.Errorf("read report dir: %w", err)
	}
	v, err := readVerdict(sub)
	if err != nil {
		return nil, "", "", err
	}
	var notes []string
	files := 0
	fromProgram := false
	for _, e := range entries {
		if e.Name() == watch.FileName {
			continue
		}
		b, why := readReport(filepath.Join(sub, e.Name()))
		if why != "" {
			notes = append(notes, why)
			continue
		}
		files++
		c := parse(string(b))
		if c == nil {
			continue
		}
		// Prefer the program's own log file over any other.
		if own := v != nil && logOf(e.Name(), v.Pid); crash == nil || (own && !fromProgram) {
			crash, report, fromProgram = c, string(b), own
		}
	}
	switch {
	case crash == nil:
	case exit != want:
		notes = append(notes, fmt.Sprintf("a sanitizer report was written but the exit code was %d, not the sanitizer exit code, so it was not counted", exit))
		crash, report = nil, ""
	case v == nil:
		notes = append(notes, "a sanitizer report was written but the crash check did not finish, so it was not counted")
		crash, report = nil, ""
	case !v.SanitizerExit:
		notes = append(notes, "a sanitizer report was written but "+v.Why+", so it was not counted")
		crash, report = nil, ""
	case !fromProgram:
		notes = append(notes, fmt.Sprintf("a sanitizer report was written, but not in the log file of the program (pid %d), so it was not counted", v.Pid))
		crash, report = nil, ""
	}
	if crash == nil && files > 0 && len(notes) == 0 {
		notes = append(notes, "the sanitizer wrote a log file without a crash report")
	}
	return crash, report, strings.Join(notes, "; "), nil
}

// readVerdict reads the watcher's verdict. It is nil when there is none,
// for example when the run was killed at the time limit.
func readVerdict(dir string) (*watch.Verdict, error) {
	b, why := readReport(filepath.Join(dir, watch.FileName))
	if why != "" {
		return nil, nil
	}
	var v watch.Verdict
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, nil
	}
	if v.Error != "" {
		return nil, fmt.Errorf("crash check: %s", v.Error)
	}
	return &v, nil
}

// logOf says whether a log file name is the one a sanitizer gives the
// process pid: <log_path>.<pid>, where log_path ends in asan, ubsan or msan.
func logOf(name string, pid int) bool {
	if pid <= 0 || !strings.HasSuffix(name, "."+strconv.Itoa(pid)) {
		return false
	}
	return strings.HasPrefix(name, "asan.") || strings.HasPrefix(name, "ubsan.") || strings.HasPrefix(name, "msan.")
}

// readReport reads one log file. It never follows symlinks and never
// blocks on a FIFO: the run user owns these files and could plant either.
// why is set when the file is skipped.
func readReport(path string) (b []byte, why string) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Sprintf("log file %q could not be opened, skipped", filepath.Base(path))
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Sprintf("log file %q is not a regular file, skipped", filepath.Base(path))
	}
	b, err = io.ReadAll(io.LimitReader(f, MaxReportBytes))
	if err != nil {
		return nil, fmt.Sprintf("log file %q could not be read, skipped", filepath.Base(path))
	}
	return b, ""
}
