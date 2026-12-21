//go:build e2e

package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DCchoudhury15/reprobot/internal/result"
	"github.com/DCchoudhury15/reprobot/internal/runner"
	"github.com/DCchoudhury15/reprobot/internal/testutil"
)

// init on the tinyparse repo (a Makefile project) builds it once in the
// sandbox, lists the program, and the file it writes reproduces the bug.
func TestE2EInitWritesAWorkingProject(t *testing.T) {
	f := testutil.NewTinyparseRepo(t)
	cache := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	var out, errOut bytes.Buffer
	code := runInit(ctx, []string{"--repo", f.RepoDir, "--commit", f.Vuln, "--id", "tinyparse", "--cache", cache}, &out, &errOut, nil)
	if code != 0 {
		t.Fatalf("init exit %d\n%s\n%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), "outputs: [tinyparse]") {
		t.Fatalf("init did not list the tinyparse program:\n%s", out.String())
	}
	projectPath, reproPath := testutil.WriteInputs(t, f.RepoDir, f.Vuln)
	if err := os.WriteFile(projectPath, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := runner.Run(ctx, runner.Options{ProjectPath: projectPath, ReproPath: reproPath, CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	if res.State != result.ReproducedAsClaimed {
		t.Fatalf("with the written project file: %s (%s)\nbuild log: %s", res.State, res.Reason, res.BuildLogTail)
	}
}
