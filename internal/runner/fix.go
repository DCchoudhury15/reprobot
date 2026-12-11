package runner

import (
	"context"
	"fmt"
	"runtime"
	"sync"

	"github.com/DCchoudhury15/reprobot/internal/result"
)

// WarmFunc starts building the commit of o (o.Commit) in the background,
// so a later run of it finds the build in the cache. stop ends the build if
// it is still going and waits for it; calling it again does nothing.
type WarmFunc func(ctx context.Context, o Options) (stop func())

// warmMinCPUs is the fewest CPUs on which Warm builds anything. With fewer,
// a second build would slow down the runs and could push them into their
// time limit.
const warmMinCPUs = 4

// Warm is the real WarmFunc: it runs Prepare in the background. Errors are
// dropped; the run that needs the commit meets them again. It does nothing
// on a machine with fewer than warmMinCPUs CPUs.
func Warm(ctx context.Context, o Options) (stop func()) {
	return warm(ctx, o, runtime.NumCPU(), Prepare)
}

func warm(ctx context.Context, o Options, cpus int, prepare func(context.Context, Options) error) (stop func()) {
	if cpus < warmMinCPUs {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = prepare(ctx, o)
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}

// CheckFix runs the report again on fixCommit, when before (the run on the
// report's own commit) reproduced, and returns the fix check. The fix
// commit is not built when before did not reproduce. An error is an
// infrastructure error of the fix run. run is Run, or a fake in tests.
func CheckFix(ctx context.Context, run func(context.Context, Options) (*result.Result, error), o Options, before *result.Result, fixCommit string) (*result.FixCheck, error) {
	var after *result.Result
	if before.Reproduced() {
		o.Commit = fixCommit
		o.progress("running the report on the fix commit %s", fixCommit)
		var err error
		if after, err = run(ctx, o); err != nil {
			return nil, fmt.Errorf("fix commit: %w", err)
		}
		if after == nil {
			return nil, fmt.Errorf("fix commit: runner returned no result")
		}
	}
	state, reason := result.CheckFix(before, after)
	return &result.FixCheck{FixCommit: fixCommit, Fix: state, Reason: reason, Report: before, FixRun: after}, nil
}
