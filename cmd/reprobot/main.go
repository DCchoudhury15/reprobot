// Command reprobot checks security reports by running them.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/replay"
	"github.com/DCchoudhury15/reprobot/internal/runner"
	"github.com/DCchoudhury15/reprobot/internal/watch"
)

const usage = `usage:
  reprobot run --project project.yaml [--cache DIR] [--parallel N] [--fix COMMIT | --bisect GOOD] [--json | --sign-key KEY] repro.yaml
  reprobot serve [flags]
  reprobot worker [flags]
  reprobot signer --db URL --sign-key KEY
  reprobot init --repo URL [--commit REV] > project.yaml
  reprobot token NAME >> tokens-file
  reprobot cache prune [--cache DIR] [--unused-for AGE] [--dry-run]
  reprobot keygen DIR
  reprobot verify --key signing.pub ENVELOPE
  reprobot version`

func main() {
	// The runner starts a copy of this program inside run containers as
	// the crash check and the replay helper (see runner.UseSelfAsHelpers).
	switch filepath.Base(os.Args[0]) {
	case "reprobot-watch":
		os.Exit(watch.Main(os.Args[1:]))
	case "reprobot-replay":
		os.Exit(replay.Main(os.Args[1:]))
	}
	runner.UseSelfAsHelpers()

	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	args := os.Args[2:]
	switch os.Args[1] {
	case "run":
		os.Exit(runCmd(args))
	case "serve":
		os.Exit(serveCmd(args))
	case "worker":
		os.Exit(workerCmd(args))
	case "signer":
		os.Exit(signerCmd(args))
	case "init":
		os.Exit(initCmd(args, os.Stdout, os.Stderr))
	case "token":
		os.Exit(tokenCmd(args, os.Stdout, os.Stderr))
	case "cache":
		os.Exit(cacheCmd(args, os.Stdout, os.Stderr, time.Now()))
	case "keygen":
		os.Exit(keygenCmd(args, os.Stdout, os.Stderr))
	case "verify":
		os.Exit(verifyCmd(args, os.Stdin, os.Stdout, os.Stderr))
	case "version", "--version":
		info, _ := debug.ReadBuildInfo()
		fmt.Println("reprobot", versionOf(version, info))
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}
