package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/DCchoudhury15/reprobot/internal/build"
	"github.com/DCchoudhury15/reprobot/internal/source"
	"github.com/DCchoudhury15/reprobot/internal/spec"
)

const initUsage = `usage: reprobot init --repo URL [--commit REV] [--id ID] [--configure ARGS] [--cflags FLAGS]
                     [--image IMAGE] [--cache DIR] [--no-build] > project.yaml

Writes a first project file for a C or C++ project. It looks at the files
at the top of the repository to pick the build (autotools, a configure
script, CMake, Meson or a Makefile), writes asan and ubsan profiles, then
builds the asan profile once in the build sandbox and lists the programs
the build made as the outputs. Check the result before you use it: the
build may need options of its own, and the outputs should be only the
programs that reproducers run.

  --repo URL      git URL (or local path) of the project (required)
  --commit REV    commit, tag or branch to look at and build (default HEAD)
  --id ID         project id (default: from the repository name)
  --configure ARGS  extra arguments for ./configure (or cmake, meson setup,
                  make), for example "--without-python"
  --cflags FLAGS  extra compiler flags, before the sanitizer flags
  --image IMAGE   build and run image (default gcc:15)
  --cache DIR     git mirrors and build cache
                  (default $XDG_CACHE_HOME/reprobot, else ~/.cache/reprobot)
  --no-build      do not build; the outputs are left empty for you to fill

Exit codes: 0 the file is ready to check, 1 it was written but the build
failed or made no programs (fill in what is missing), 2 bad usage.`

// buildSystem is one way of building a project that init knows.
type buildSystem struct {
	name string
	// marker is the top-level file that shows the project uses it.
	marker []string
	// build returns the build command with these compiler and linker
	// flags and extra arguments for the configure step.
	build   func(cflags, ldflags, args string) string
	rebuild string
	// needs names tools that gcc:15 does not have.
	needs string
}

// buildSystems in the order init prefers them. Autotools comes before
// CMake because many projects have both and gcc:15 has no cmake.
var buildSystems = []buildSystem{
	{
		name:   "autotools",
		marker: []string{"configure.ac", "configure.in"},
		build: func(cflags, ldflags, args string) string {
			return "autoreconf -fi\n&& ./configure --disable-shared" + withArgs(args) + "\n" + flagArgs(cflags, ldflags) + "\n&& make -j2"
		},
		rebuild: "make -j2",
	},
	{
		name:   "configure script",
		marker: []string{"configure"},
		build: func(cflags, ldflags, args string) string {
			return "./configure --disable-shared" + withArgs(args) + "\n" + flagArgs(cflags, ldflags) + "\n&& make -j2"
		},
		rebuild: "make -j2",
	},
	{
		name:   "CMake",
		marker: []string{"CMakeLists.txt"},
		build: func(cflags, ldflags, args string) string {
			return "cmake -S . -B build -DCMAKE_BUILD_TYPE=Debug -DBUILD_SHARED_LIBS=OFF" + withArgs(args) + "\n" +
				fmt.Sprintf("-DCMAKE_C_FLAGS=%q -DCMAKE_CXX_FLAGS=%q\n-DCMAKE_EXE_LINKER_FLAGS=%q", cflags, cflags, ldflags) +
				"\n&& cmake --build build -j2"
		},
		rebuild: "cmake --build build -j2",
		needs:   "cmake",
	},
	{
		name:   "Meson",
		marker: []string{"meson.build"},
		build: func(cflags, ldflags, args string) string {
			return fmt.Sprintf("CFLAGS=%q CXXFLAGS=%q LDFLAGS=%q\nmeson setup build --buildtype=debug -Ddefault_library=static", cflags, cflags, ldflags) + withArgs(args) +
				"\n&& ninja -C build"
		},
		rebuild: "ninja -C build",
		needs:   "meson and ninja",
	},
	{
		name:   "Makefile",
		marker: []string{"GNUmakefile", "makefile", "Makefile"},
		build: func(cflags, ldflags, args string) string {
			return "make -j2 " + flagArgs(cflags, ldflags) + withArgs(args)
		},
		rebuild: "", // same as build: set below
	},
}

// withArgs puts extra arguments after a command, or nothing.
func withArgs(args string) string {
	if args = strings.TrimSpace(args); args == "" {
		return ""
	}
	return " " + args
}

// flagArgs passes the flags as make or configure variables.
func flagArgs(cflags, ldflags string) string {
	return fmt.Sprintf("CFLAGS=%q CXXFLAGS=%q LDFLAGS=%q", cflags, cflags, ldflags)
}

// sanitizerProfile is one profile init writes.
type sanitizerProfile struct {
	name, cflags, ldflags string
	env                   map[string]string
}

var initProfiles = []sanitizerProfile{
	{"asan", "-fsanitize=address -g -O1 -fno-omit-frame-pointer", "-fsanitize=address",
		map[string]string{"ASAN_OPTIONS": "detect_leaks=0:symbolize=1"}},
	{"ubsan", "-fsanitize=undefined -fno-sanitize-recover=all -g -O1", "-fsanitize=undefined", nil},
}

// detectBuild picks the build system from the top-level file names.
func detectBuild(files map[string]bool) (buildSystem, bool) {
	for _, bs := range buildSystems {
		for _, m := range bs.marker {
			if files[m] {
				return bs, true
			}
		}
	}
	return buildSystem{}, false
}

var nonID = regexp.MustCompile(`[^a-z0-9._-]+`)

// projectID makes a project id from a repository URL or path.
func projectID(repo string) string {
	name := strings.TrimSuffix(strings.TrimRight(repo, "/"), "/")
	name = path.Base(strings.ReplaceAll(name, ":", "/"))
	name = strings.TrimSuffix(strings.ToLower(name), ".git")
	name = strings.Trim(nonID.ReplaceAllString(name, "-"), "-._")
	if len(name) > 64 {
		name = name[:64]
	}
	if name == "" {
		return "project"
	}
	return name
}

// initDraft is what init writes.
type initDraft struct {
	repo, sha, id, image string
	// cflags go before the sanitizer flags; args after the configure
	// (or cmake, meson setup, make) command.
	cflags, args string
	system       buildSystem
	outputs      []string
	submodules   bool // the repository has .gitmodules
}

// submoduleNote says why a build that needs a submodule fails.
const submoduleNote = "this repository has git submodules (.gitmodules), and builds see only the repository itself: turn off the parts that need them (often a configure option) or use a project that includes them"

// write prints the project file.
func (d initDraft) write(w io.Writer) {
	fmt.Fprintf(w, "# Written by reprobot init for %s at %s.\n", d.repo, d.sha)
	fmt.Fprintf(w, "# Build: %s. Check the build commands and the outputs before use.\n", d.system.name)
	if d.system.needs != "" && d.image == "gcc:15" {
		fmt.Fprintf(w, "# gcc:15 has no %s: use an image that has it (builds have no network).\n", d.system.needs)
	}
	if d.submodules {
		fmt.Fprintf(w, "# Note: %s.\n", submoduleNote)
	}
	if len(d.outputs) == 0 {
		fmt.Fprintln(w, "# outputs is empty: list the programs that reproducers run.")
	}
	fmt.Fprintf(w, "version: 1\nid: %s\nrepo: %s\nimage: %s\nprofiles:\n", d.id, yamlString(d.repo), yamlString(d.image))
	for _, p := range initProfiles {
		fmt.Fprintf(w, "  %s:\n    build: >-\n", p.name)
		cmd := d.system.build(strings.TrimSpace(d.cflags+" "+p.cflags), p.ldflags, d.args)
		for _, line := range strings.Split(cmd, "\n") {
			fmt.Fprintf(w, "      %s\n", line)
		}
		rebuild := d.system.rebuild
		if rebuild == "" {
			rebuild = strings.ReplaceAll(cmd, "\n", " ")
		}
		fmt.Fprintf(w, "    rebuild: %s\n", yamlString(rebuild))
		outs := make([]string, len(d.outputs))
		for i, o := range d.outputs {
			outs[i] = yamlString(o)
		}
		fmt.Fprintf(w, "    outputs: [%s]\n", strings.Join(outs, ", "))
		if len(p.env) > 0 {
			fmt.Fprintln(w, "    env:")
			for k, v := range p.env {
				fmt.Fprintf(w, "      %s: %s\n", k, yamlString(v))
			}
		}
	}
	fmt.Fprintf(w, "limits:\n  cpus: 2\n  memory_mb: 2048\n  build_timeout_seconds: 900\n")
}

var plainYAML = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/=+-]*$`)

// yamlString writes s as a YAML scalar, quoted (JSON is valid YAML) unless
// it is plain.
func yamlString(s string) string {
	if plainYAML.MatchString(s) {
		return s
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// uniqueOutputs drops programs whose file name an earlier one already has:
// every output lands in bin/ under its file name.
func uniqueOutputs(programs []string) (keep, dropped []string) {
	seen := map[string]bool{}
	for _, p := range programs {
		if seen[path.Base(p)] {
			dropped = append(dropped, p)
			continue
		}
		seen[path.Base(p)] = true
		keep = append(keep, p)
	}
	return keep, dropped
}

// topFiles lists the file names at the top of the tree at sha.
func topFiles(ctx context.Context, mirrorDir, sha string) (map[string]bool, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", mirrorDir, "ls-tree", "--name-only", sha).Output()
	if err != nil {
		return nil, fmt.Errorf("list files at %s: %w", sha, err)
	}
	files := map[string]bool{}
	for _, f := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if f != "" {
			files[f] = true
		}
	}
	return files, nil
}

// discoverFunc builds a profile once and returns the programs it made;
// build.Builder.Discover has this type.
type discoverFunc func(ctx context.Context, p *spec.Project, profile, sha, mirrorDir string) ([]string, string, error)

func initCmd(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runInit(ctx, args, stdout, stderr, nil)
}

// runInit is initCmd; discover replaces the real build in tests.
func runInit(ctx context.Context, args []string, stdout, stderr io.Writer, discover discoverFunc) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, initUsage) }
	repo := fs.String("repo", "", "")
	commit := fs.String("commit", "HEAD", "")
	id := fs.String("id", "", "")
	image := fs.String("image", "gcc:15", "")
	configure := fs.String("configure", "", "")
	cflags := fs.String("cflags", "", "")
	cache := fs.String("cache", "", "")
	noBuild := fs.Bool("no-build", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	fail := func(code int, err error) int {
		fmt.Fprintln(stderr, "reprobot init:", err)
		return code
	}
	if *repo == "" || fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	if *id == "" {
		*id = projectID(*repo)
	}
	if !spec.ValidID(*id) {
		return fail(2, fmt.Errorf("--id %q: use lower-case letters, digits, '.', '_' and '-'", *id))
	}
	if *cache == "" {
		var err error
		if *cache, err = defaultCacheDir(); err != nil {
			return fail(1, err)
		}
	}
	cacheDir, err := filepath.Abs(*cache)
	if err != nil {
		return fail(1, err)
	}
	fmt.Fprintf(stderr, "fetching %s\n", *repo)
	mirrorDir, sha, err := source.Resolve(ctx, cacheDir, *repo, *commit)
	if err != nil {
		return fail(1, err)
	}
	files, err := topFiles(ctx, mirrorDir, sha)
	if err != nil {
		return fail(1, err)
	}
	system, ok := detectBuild(files)
	if !ok {
		return fail(1, fmt.Errorf("no configure.ac, configure, CMakeLists.txt, meson.build or Makefile at the top of %s; write the project file by hand (see docs/DESIGN.md)", *repo))
	}
	d := initDraft{repo: *repo, sha: sha, id: *id, image: *image, cflags: *cflags, args: *configure,
		system: system, submodules: files[".gitmodules"]}
	fmt.Fprintf(stderr, "%s at %s: %s build\n", *id, sha[:12], system.name)
	if *noBuild {
		d.write(stdout)
		return 0
	}
	if discover == nil {
		discover = (&build.Builder{CacheDir: cacheDir}).Discover
	}
	draft := d
	draft.outputs = []string{"placeholder"} // the build does not read outputs
	p, err := draftProject(draft)
	if err != nil {
		return fail(1, err)
	}
	fmt.Fprintf(stderr, "building the asan profile once to find its programs (up to 15 minutes)\n")
	programs, tail, err := discover(ctx, p, "asan", sha, mirrorDir)
	if err != nil {
		d.write(stdout)
		fmt.Fprintf(stderr, "reprobot init: %v\n%s\nThe file above has no outputs. Run init again with the options the build needs\n(--configure for configure, cmake or make arguments, --cflags for compiler flags),\nor fix the build command and list the programs by hand.\n", err, tail)
		if d.submodules {
			fmt.Fprintf(stderr, "Note: %s.\n", submoduleNote)
		}
		return 1
	}
	keep, dropped := uniqueOutputs(programs)
	for _, p := range dropped {
		fmt.Fprintf(stderr, "left out %s: an output with the same file name is already listed\n", p)
	}
	d.outputs = keep
	if len(keep) == 0 {
		d.write(stdout)
		fmt.Fprintln(stderr, "reprobot init: the build made no programs; list the outputs by hand")
		return 1
	}
	// The file must load as written.
	if _, err := draftProject(d); err != nil {
		return fail(1, fmt.Errorf("the written project file does not load: %w", err))
	}
	d.write(stdout)
	fmt.Fprintf(stderr, "found %d programs: %s\n", len(keep), strings.Join(keep, ", "))
	return 0
}

// draftProject writes d to a temporary file and loads it as a project.
func draftProject(d initDraft) (*spec.Project, error) {
	f, err := os.CreateTemp("", "reprobot-init-*.yaml")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	d.write(f)
	if err := f.Close(); err != nil {
		return nil, err
	}
	return spec.LoadProject(f.Name())
}
