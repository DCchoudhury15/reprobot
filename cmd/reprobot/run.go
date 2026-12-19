package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/runner"
	"github.com/DCchoudhury15/reprobot/internal/sign"
)

// Exit codes of "reprobot run".
const (
	exitAsClaimed = 0 // REPRODUCED_AS_CLAIMED
	exitVerdict   = 1 // any other verdict
	exitUsage     = 2 // bad command line
	exitInfra     = 3 // infrastructure error (Docker, disk, network)
)

const runUsage = `usage: reprobot run --project project.yaml [--cache DIR] [--parallel N] [--fix COMMIT | --bisect GOOD] [--json | --sign-key KEY] repro.yaml

  --project FILE  maintainer project config (required)
  --cache DIR     git mirrors and build cache
                  (default $XDG_CACHE_HOME/reprobot, else ~/.cache/reprobot)
  --parallel N    most runs of the proof of concept at the same time
                  (default 0: as many as fit in the CPUs and memory of
                  the Docker host; 1 runs them one after another)
  --json          print the result as JSON
  --sign-key KEY  print the result as a signed envelope (see reprobot keygen);
                  with --fix or --bisect, the whole check is signed
  --fix COMMIT    also run the report on COMMIT, the commit that claims to
                  fix it, and say whether the fix works
  --bisect GOOD   find the first commit with the crash, between GOOD (an
                  older commit without it, on the main line) and the
                  report commit

Flags go before repro.yaml.
Exit codes: 0 reproduced as claimed (with --fix: FIXED, with --bisect:
FOUND), 1 any other verdict, 2 usage error, 3 infrastructure error.`

type runArgs struct {
	project  string
	cache    string
	parallel int
	json     bool
	signKey  string
	fix      string
	bisect   string
	repro    string
}

func runCmd(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runMain(ctx, args, os.Stdout, os.Stderr, runFuncs{run: runner.Run, path: runner.CommitPath, warm: runner.Warm})
}

// runFuncs are the runner calls runMain makes. Tests swap them for fakes;
// a nil warm builds nothing ahead of time.
type runFuncs struct {
	run  func(context.Context, runner.Options) (*result.Result, error)
	path runner.PathFunc
	warm runner.WarmFunc
}

func runMain(ctx context.Context, args []string, stdout, stderr io.Writer, f runFuncs) int {
	run, path := f.run, f.path
	a, err := parseRunArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, runUsage)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "reprobot run: %v\n\n%s\n", err, runUsage)
		return exitUsage
	}
	// Load the key first, so a bad key fails before a long run.
	var key ed25519.PrivateKey
	if a.signKey != "" {
		if key, err = sign.LoadPrivateKey(a.signKey); err != nil {
			fmt.Fprintf(stderr, "reprobot run: %v\n", err)
			return exitUsage
		}
	}
	if a.cache == "" {
		if a.cache, err = defaultCacheDir(); err != nil {
			fmt.Fprintf(stderr, "reprobot run: %v\n", err)
			return exitInfra
		}
	}
	opts := runner.Options{ProjectPath: a.project, ReproPath: a.repro, CacheDir: a.cache, Parallel: a.parallel, Progress: progressTo(stderr)}
	// Build the fix commit while the report runs on its own commit.
	stopWarm := func() {}
	if a.fix != "" && f.warm != nil {
		fo := opts
		fo.Commit = a.fix
		stopWarm = f.warm(ctx, fo)
	}
	defer stopWarm()
	res, err := run(ctx, opts)
	if err != nil {
		fmt.Fprintf(stderr, "reprobot run: %v\n", err)
		return exitInfra
	}
	if a.fix != "" {
		return fixMain(ctx, a, key, opts, res, stdout, stderr, run)
	}
	if a.bisect != "" {
		return bisectMain(ctx, a, key, opts, res, stdout, stderr, run, path, f.warm)
	}
	switch {
	case key != nil:
		payload, err := json.Marshal(res)
		if err == nil {
			err = writeIndented(stdout, sign.Sign(key, payload))
		}
		if err != nil {
			fmt.Fprintf(stderr, "reprobot run: %v\n", err)
			return exitInfra
		}
	case a.json:
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			fmt.Fprintf(stderr, "reprobot run: %v\n", err)
			return exitInfra
		}
	default:
		printResult(stdout, res)
	}
	return exitCode(res.State)
}

func parseRunArgs(args []string) (runArgs, error) {
	var a runArgs
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.project, "project", "", "")
	fs.StringVar(&a.cache, "cache", "", "")
	fs.IntVar(&a.parallel, "parallel", 0, "")
	fs.BoolVar(&a.json, "json", false, "")
	fs.StringVar(&a.signKey, "sign-key", "", "")
	fs.StringVar(&a.fix, "fix", "", "")
	fs.StringVar(&a.bisect, "bisect", "", "")
	if err := fs.Parse(args); err != nil {
		return a, err
	}
	switch {
	case a.project == "":
		return a, errors.New("--project is required")
	case a.parallel < 0:
		return a, errors.New("--parallel must be 0 or more")
	case a.fix != "" && a.bisect != "":
		return a, errors.New("--fix and --bisect do not go together; run them one at a time")
	case a.json && a.signKey != "":
		return a, errors.New("--json and --sign-key do not go together; the envelope holds the JSON")
	case fs.NArg() == 0:
		return a, errors.New("missing repro.yaml")
	case fs.NArg() > 1:
		return a, fmt.Errorf("unexpected arguments after %s: %s (flags go before repro.yaml)",
			fs.Arg(0), strings.Join(fs.Args()[1:], " "))
	}
	a.repro = fs.Arg(0)
	return a, nil
}

// fixMain runs the report again on the fix commit, when it reproduced on
// its own commit, and prints the fix verdict. With a key it prints the fix
// check as a signed envelope.
func fixMain(ctx context.Context, a runArgs, key ed25519.PrivateKey, opts runner.Options, before *result.Result, stdout, stderr io.Writer, run func(context.Context, runner.Options) (*result.Result, error)) int {
	fc, err := runner.CheckFix(ctx, run, opts, before, a.fix)
	if err != nil {
		fmt.Fprintf(stderr, "reprobot run: %v\n", err)
		return exitInfra
	}
	switch {
	case key != nil:
		payload, err := json.Marshal(fc)
		if err == nil {
			err = writeIndented(stdout, sign.SignAs(key, sign.FixPayloadType, payload))
		}
		if err != nil {
			fmt.Fprintf(stderr, "reprobot run: %v\n", err)
			return exitInfra
		}
	case a.json:
		if err := writeIndented(stdout, fc); err != nil {
			fmt.Fprintf(stderr, "reprobot run: %v\n", err)
			return exitInfra
		}
	default:
		fmt.Fprintln(stdout, "== on the report commit ==")
		printResult(stdout, fc.Report)
		if fc.FixRun != nil {
			fmt.Fprintln(stdout, "\n== on the fix commit ==")
			printResult(stdout, fc.FixRun)
		}
		fmt.Fprintln(stdout)
		fmt.Fprintf(stdout, "%-10s %s\n", "fix:", fc.Fix)
		fmt.Fprintf(stdout, "%-10s %s\n", "reason:", fc.Reason)
	}
	if fc.Fix == result.Fixed {
		return exitAsClaimed
	}
	return exitVerdict
}

// bisectMain finds the first commit with the crash and prints the bisect.
// With a key it prints the bisect as a signed envelope.
func bisectMain(ctx context.Context, a runArgs, key ed25519.PrivateKey, opts runner.Options, before *result.Result, stdout, stderr io.Writer, run func(context.Context, runner.Options) (*result.Result, error), path runner.PathFunc, warm runner.WarmFunc) int {
	b, err := runner.Bisect(ctx, run, path, warm, opts, before, a.bisect)
	if err != nil {
		fmt.Fprintf(stderr, "reprobot run: %v\n", err)
		return exitInfra
	}
	switch {
	case key != nil:
		payload, err := json.Marshal(b)
		if err == nil {
			err = writeIndented(stdout, sign.SignAs(key, sign.BisectPayloadType, payload))
		}
		if err != nil {
			fmt.Fprintf(stderr, "reprobot run: %v\n", err)
			return exitInfra
		}
	case a.json:
		if err := writeIndented(stdout, b); err != nil {
			fmt.Fprintf(stderr, "reprobot run: %v\n", err)
			return exitInfra
		}
	default:
		fmt.Fprintln(stdout, "== on the report commit ==")
		printResult(stdout, b.Report)
		printBisect(stdout, b)
	}
	if b.Bisect == result.Found {
		return exitAsClaimed
	}
	return exitVerdict
}

func printBisect(w io.Writer, b *result.Bisect) {
	if len(b.Steps) > 0 {
		fmt.Fprintln(w, "\n== bisect ==")
		for _, s := range b.Steps {
			fmt.Fprintf(w, "  %s  %-4s  %-22s %s\n", shortSHA(s.Commit), s.Verdict, s.State, s.Reason)
		}
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "%-10s %s\n", "bisect:", b.Bisect)
	fmt.Fprintf(w, "%-10s %s\n", "reason:", b.Reason)
	if b.FirstBad != "" {
		fmt.Fprintf(w, "%-10s %s\n", "first bad:", b.FirstBad)
		fmt.Fprintf(w, "%-10s %s\n", "last good:", b.LastGood)
	}
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// defaultCacheDir is $XDG_CACHE_HOME/reprobot, else ~/.cache/reprobot.
// progressTo returns w when it is a terminal, so a person watching sees
// slow builds and bisect steps, and scripts and logs get only the result.
// It is a variable so tests can stand in for a terminal.
var progressTo = func(w io.Writer) io.Writer {
	if f, ok := w.(*os.File); ok {
		if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
			return w
		}
	}
	return nil
}

func defaultCacheDir() (string, error) {
	if d := os.Getenv("XDG_CACHE_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "reprobot"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("no default cache dir, use --cache: %w", err)
	}
	return filepath.Join(home, ".cache", "reprobot"), nil
}

func exitCode(s result.State) int {
	if s == result.ReproducedAsClaimed {
		return exitAsClaimed
	}
	return exitVerdict
}

func printResult(w io.Writer, r *result.Result) {
	line := func(label, value string) {
		if value != "" {
			fmt.Fprintf(w, "%-10s %s\n", label+":", value)
		}
	}
	line("state", string(r.State))
	line("reason", r.Reason)

	if c := r.Crash; c != nil {
		fmt.Fprintln(w)
		desc := strings.TrimSpace(c.Sanitizer + " " + c.Kind)
		if c.Access != "" {
			desc += ", " + c.Access
			if c.Size > 0 {
				desc += fmt.Sprintf(" of size %d", c.Size)
			}
		}
		line("crash", desc)
		if frames := topFrames(c.Frames, 3); len(frames) > 0 {
			fmt.Fprintln(w, "frames:")
			for _, f := range frames {
				fmt.Fprintf(w, "  #%d %s\n", f.Index, frameText(f))
			}
		}
		line("signature", c.Signature)
		if c.SignatureText != "" {
			fmt.Fprintf(w, "%-10s %s\n", "", c.SignatureText)
		}
	}

	if len(r.ClaimFindings) > 0 {
		fmt.Fprintln(w, "\nclaim findings:")
		for _, f := range r.ClaimFindings {
			fmt.Fprintf(w, "  - %s\n", f)
		}
	}

	if r.BuildLogTail != "" {
		fmt.Fprintln(w, "\nbuild log (end):")
		for _, l := range strings.Split(strings.TrimRight(r.BuildLogTail, "\n"), "\n") {
			fmt.Fprintf(w, "  %s\n", l)
		}
	}

	fmt.Fprintln(w)
	commit := r.Inputs.Commit
	if len(commit) > 7 {
		commit = commit[:7]
	}
	line("commit", commit)
	line("image", r.Inputs.ImageDigest)
	line("runtime", r.Inputs.SandboxRuntime)
	if r.Inputs.BuildCacheKey != "" {
		hit := "no"
		if r.BuildCacheHit {
			hit = "yes"
		}
		line("cache hit", hit)
	}
	if from := r.BuildRebuiltFrom; from != "" {
		line("build", "rebuilt from "+from[:min(7, len(from))])
	}
	if !r.StartedAt.IsZero() && !r.FinishedAt.IsZero() {
		line("duration", r.FinishedAt.Sub(r.StartedAt).Round(100*time.Millisecond).String())
	}
}

// runtimeFrame reports whether a frame belongs to the sanitizer runtime or
// libc, not to the project.
func runtimeFrame(f result.Frame) bool {
	for _, p := range []string{"__asan", "__interceptor", "__sanitizer", "__ubsan", "__lsan", "__libc_", "_start"} {
		if strings.HasPrefix(f.Function, p) {
			return true
		}
	}
	for _, s := range []string{"libsanitizer/", "compiler-rt/", "sysdeps/", "csu/"} {
		if strings.Contains(f.File, s) {
			return true
		}
	}
	return f.File == "" || strings.HasPrefix(f.File, "/usr/")
}

// topFrames returns the first n project frames, or the first n frames when
// none look like project code.
func topFrames(frames []result.Frame, n int) []result.Frame {
	var out []result.Frame
	for _, f := range frames {
		if !runtimeFrame(f) && len(out) < n {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		out = frames[:min(n, len(frames))]
	}
	return out
}

func frameText(f result.Frame) string {
	where := f.File
	if where != "" && f.Line > 0 {
		where += fmt.Sprintf(":%d", f.Line)
	}
	if where == "" {
		where = f.Module
	}
	return strings.TrimSpace(f.Function + " " + where)
}
