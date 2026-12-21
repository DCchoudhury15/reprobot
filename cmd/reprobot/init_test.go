package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DCchoudhury15/reprobot/internal/spec"
	"github.com/DCchoudhury15/reprobot/internal/testutil"
)

func files(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

func TestDetectBuild(t *testing.T) {
	for _, c := range []struct {
		files []string
		want  string
	}{
		{[]string{"configure.ac", "CMakeLists.txt", "Makefile.am"}, "autotools"},
		{[]string{"configure.in"}, "autotools"},
		{[]string{"configure", "Makefile.in"}, "configure script"},
		{[]string{"CMakeLists.txt", "meson.build"}, "CMake"},
		{[]string{"meson.build", "Makefile"}, "Meson"},
		{[]string{"Makefile", "src"}, "Makefile"},
		{[]string{"GNUmakefile"}, "Makefile"},
		{[]string{"README.md", "src"}, ""},
	} {
		bs, ok := detectBuild(files(c.files...))
		if got := bs.name; got != c.want || ok != (c.want != "") {
			t.Errorf("detectBuild(%v) = %q, %v; want %q", c.files, got, ok, c.want)
		}
	}
}

func TestProjectID(t *testing.T) {
	for repo, want := range map[string]string{
		"https://github.com/jqlang/jq.git":      "jq",
		"https://github.com/GNOME/libxml2/":     "libxml2",
		"git@github.com:PCRE2Project/pcre2.git": "pcre2",
		"/home/me/src/My Project":               "my-project",
		"https://example.org/Foo_Bar.Baz.git":   "foo_bar.baz",
		"https://example.org/---":               "project",
	} {
		if got := projectID(repo); got != want || !spec.ValidID(got) {
			t.Errorf("projectID(%q) = %q, want %q", repo, got, want)
		}
	}
}

// Every build system init knows writes a file that loads, with the
// sanitizer flags in the build command and the outputs as given.
func TestInitDraftLoads(t *testing.T) {
	for _, bs := range buildSystems {
		t.Run(bs.name, func(t *testing.T) {
			d := initDraft{repo: "https://example.org/x.git", sha: strings.Repeat("a", 40), id: "x", image: "gcc:15",
				system: bs, outputs: []string{"src/prog", "my tool,v2"}, submodules: true,
				cflags: "-std=gnu17", args: "--without-x"}
			p, err := draftProject(d)
			if err != nil {
				var buf bytes.Buffer
				d.write(&buf)
				t.Fatalf("does not load: %v\n%s", err, buf.String())
			}
			for _, sp := range initProfiles {
				prof := p.Profiles[sp.name]
				want := strings.ReplaceAll(bs.build("-std=gnu17 "+sp.cflags, sp.ldflags, "--without-x"), "\n", " ")
				if prof.Build != want {
					t.Errorf("%s build = %q, want %q", sp.name, prof.Build, want)
				}
				// The linker flags: as a variable, or CMake's linker flags.
				linked := strings.Contains(prof.Build, `LDFLAGS="`+sp.ldflags+`"`) ||
					strings.Contains(prof.Build, `-DCMAKE_EXE_LINKER_FLAGS="`+sp.ldflags+`"`)
				if !strings.Contains(prof.Build, "-std=gnu17 "+sp.cflags) || !linked ||
					!strings.Contains(prof.Build, " --without-x") {
					t.Errorf("%s build %q lacks the sanitizer flags, the extra flags or the extra arguments", sp.name, prof.Build)
				}
				if strings.TrimSpace(prof.Rebuild) == "" {
					t.Errorf("%s has no rebuild command", sp.name)
				}
				if strings.Join(prof.Outputs, "|") != "src/prog|my tool,v2" {
					t.Errorf("%s outputs = %q", sp.name, prof.Outputs)
				}
				for k, v := range sp.env {
					if prof.Env[k] != v {
						t.Errorf("%s env %s = %q, want %q", sp.name, k, prof.Env[k], v)
					}
				}
			}
			if p.ID != "x" || p.Repo != d.repo || p.Image != "gcc:15" {
				t.Errorf("project = %s %s %s", p.ID, p.Repo, p.Image)
			}
			var buf bytes.Buffer
			d.write(&buf)
			if !strings.Contains(buf.String(), "submodules") {
				t.Error("no note about the submodules")
			}
			if bs.needs != "" && !strings.Contains(buf.String(), "gcc:15 has no "+bs.needs) {
				t.Errorf("no note that gcc:15 lacks %s", bs.needs)
			}
		})
	}
}

func TestUniqueOutputs(t *testing.T) {
	keep, dropped := uniqueOutputs([]string{"a/tool", "b/tool", "c/other"})
	if strings.Join(keep, ",") != "a/tool,c/other" || strings.Join(dropped, ",") != "b/tool" {
		t.Errorf("keep %v, dropped %v", keep, dropped)
	}
}

func TestInitCommand(t *testing.T) {
	f := testutil.NewTinyparseRepo(t) // a Makefile project
	cache := t.TempDir()
	run := func(t *testing.T, discover discoverFunc, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		code := runInit(context.Background(), append([]string{"--repo", f.RepoDir, "--cache", cache}, args...), &out, &errOut, discover)
		return code, out.String(), errOut.String()
	}
	load := func(t *testing.T, yaml string) *spec.Project {
		t.Helper()
		path := filepath.Join(t.TempDir(), "p.yaml")
		if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
		p, err := spec.LoadProject(path)
		if err != nil {
			t.Fatalf("written file does not load: %v\n%s", err, yaml)
		}
		return p
	}

	t.Run("found programs", func(t *testing.T) {
		var asked string
		discover := func(_ context.Context, p *spec.Project, profile, sha, _ string) ([]string, string, error) {
			asked = p.ID + " " + profile + " " + sha
			return []string{"tinyparse", "test/tinyparse", "tools/dump"}, "", nil
		}
		code, out, errOut := run(t, discover, "--id", "tinyparse", "--commit", f.Vuln)
		if code != 0 {
			t.Fatalf("exit %d\n%s", code, errOut)
		}
		if asked != "tinyparse asan "+f.Vuln {
			t.Errorf("built %q, want the asan profile at the given commit", asked)
		}
		p := load(t, out)
		if got := strings.Join(p.Profiles["asan"].Outputs, ","); got != "tinyparse,tools/dump" {
			t.Errorf("outputs = %s, want the programs without the second tinyparse", got)
		}
		if !strings.Contains(errOut, "left out test/tinyparse") {
			t.Errorf("stderr does not say which program was left out:\n%s", errOut)
		}
		if !strings.Contains(p.Profiles["asan"].Build, "make -j2") {
			t.Errorf("asan build %q is not a make build", p.Profiles["asan"].Build)
		}
	})

	t.Run("build fails", func(t *testing.T) {
		discover := func(context.Context, *spec.Project, string, string, string) ([]string, string, error) {
			return nil, "make: *** no rule", errors.New("build failed: exit code 2")
		}
		code, out, errOut := run(t, discover)
		if code != 1 || !strings.Contains(out, "outputs: []") || !strings.Contains(errOut, "make: *** no rule") {
			t.Errorf("exit %d, want 1 with a file without outputs and the build log\nout:\n%s\nerr:\n%s", code, out, errOut)
		}
	})

	t.Run("no programs", func(t *testing.T) {
		discover := func(context.Context, *spec.Project, string, string, string) ([]string, string, error) {
			return nil, "", nil
		}
		if code, out, _ := run(t, discover); code != 1 || !strings.Contains(out, "outputs: []") {
			t.Errorf("exit %d, want 1 with empty outputs:\n%s", code, out)
		}
	})

	t.Run("no build", func(t *testing.T) {
		discover := func(context.Context, *spec.Project, string, string, string) ([]string, string, error) {
			t.Error("--no-build built")
			return nil, "", nil
		}
		if code, out, _ := run(t, discover, "--no-build"); code != 0 || !strings.Contains(out, "outputs: []") {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})

	t.Run("bad usage", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := runInit(context.Background(), nil, &out, &errOut, nil); code != 2 {
			t.Errorf("no --repo: exit %d, want 2", code)
		}
		if code, _, _ := run(t, nil, "--id", "Bad ID"); code != 2 {
			t.Errorf("bad --id: exit %d, want 2", code)
		}
	})
}
