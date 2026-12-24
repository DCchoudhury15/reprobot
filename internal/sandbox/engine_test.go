package sandbox

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The behavior tests in sandbox_test.go run on whichever path engineFor
// picks. CI runs them once as they are and once with REPROBOT_DOCKER_CLI=1.
func TestEngineChoice(t *testing.T) {
	requireDocker(t)
	e := engineFor()
	switch {
	case os.Getenv(CLIEnv) == "1":
		if e != nil {
			t.Error("REPROBOT_DOCKER_CLI=1 but the Engine API is used")
		}
	case os.Getenv("DOCKER_HOST") == "" && os.Getenv("DOCKER_CONTEXT") == "":
		if _, err := os.Stat("/var/run/docker.sock"); err == nil && e == nil {
			t.Error("the Docker socket is there but the Engine API is not used")
		}
	}
}

func TestSocketPath(t *testing.T) {
	noContext := t.TempDir()
	desktop := t.TempDir()
	if err := os.WriteFile(filepath.Join(desktop, "config.json"), []byte(`{"currentContext":"desktop-linux"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dflt := t.TempDir()
	if err := os.WriteFile(filepath.Join(dflt, "config.json"), []byte(`{"currentContext":"default","auths":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		env    map[string]string
		config string
		want   string
		ok     bool
	}{
		{nil, noContext, "/var/run/docker.sock", true},
		{map[string]string{"DOCKER_HOST": "unix:///run/user/1000/docker.sock"}, noContext, "/run/user/1000/docker.sock", true},
		{map[string]string{"DOCKER_HOST": "tcp://10.0.0.1:2376"}, noContext, "", false},
		{map[string]string{"DOCKER_HOST": "ssh://me@box"}, noContext, "", false},
		{map[string]string{"DOCKER_HOST": "unix://"}, noContext, "", false},
		{map[string]string{"DOCKER_CONTEXT": "remote"}, noContext, "", false},
		{map[string]string{"DOCKER_CONTEXT": "default"}, noContext, "/var/run/docker.sock", true},
		{nil, desktop, "", false},
		{nil, dflt, "/var/run/docker.sock", true},
		// DOCKER_HOST wins over a context, as with the docker command.
		{map[string]string{"DOCKER_HOST": "unix:///s.sock"}, desktop, "/s.sock", true},
	} {
		got, ok := socketPath(func(k string) string { return c.env[k] }, c.config)
		if got != c.want || ok != c.ok {
			t.Errorf("env %v config %s: %q %v, want %q %v", c.env, filepath.Base(c.config), got, ok, c.want, c.ok)
		}
	}
}

// createConfig must make the same container as createArgs.
func TestCreateConfig(t *testing.T) {
	dir := t.TempDir()
	s := Spec{
		Image: "gcc:15", Cmd: []string{"sh", "-c", "x"}, User: "65534:65534",
		Env:     map[string]string{"B": "2", "A": "1=1"},
		WorkDir: "/work",
		Mounts:  []Mount{{Source: dir, Target: "/w/bin", ReadOnly: true}, {Source: dir, Target: "/w/out"}},
		CPUs:    1.5, MemoryMB: 512, PidsLimit: 64, ReadOnlyRoot: true, TmpfsMB: 32,
	}
	cfg, err := createConfig(s, "runsc")
	if err != nil {
		t.Fatal(err)
	}
	hc := cfg.HostConfig
	checks := []struct {
		what      string
		got, want any
	}{
		{"image", cfg.Image, "gcc:15"},
		{"cmd", strings.Join(cfg.Cmd, " "), "sh -c x"},
		{"user", cfg.User, "65534:65534"},
		{"env", strings.Join(cfg.Env, " "), "A=1=1 B=2"},
		{"workdir", cfg.WorkingDir, "/work"},
		{"label", cfg.Labels["reprobot"], "1"},
		{"binds", strings.Join(hc.Binds, " "), dir + ":/w/bin:ro " + dir + ":/w/out"},
		{"network", hc.NetworkMode, "none"},
		{"runtime", hc.Runtime, "runsc"},
		{"read-only", hc.ReadonlyRootfs, true},
		{"caps", strings.Join(hc.CapDrop, ","), "ALL"},
		{"security", strings.Join(hc.SecurityOpt, ","), "no-new-privileges"},
		{"pids", hc.PidsLimit, int64(64)},
		{"memory", hc.Memory, int64(512 << 20)},
		{"swap", hc.MemorySwap, int64(512 << 20)},
		{"cpus", hc.NanoCpus, int64(1_500_000_000)},
		{"ulimits", len(hc.Ulimits) == 1 && hc.Ulimits[0] == (ulimit{Name: "core"}), true},
		{"tmpfs", hc.Tmpfs["/tmp"], "rw,nosuid,nodev,size=32m"},
		{"log", hc.LogConfig.Type, "none"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.what, c.got, c.want)
		}
	}

	// Defaults and the other network modes.
	cfg, err = createConfig(Spec{Image: "gcc:15", Cmd: []string{"true"}, Network: true}, "runc")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HostConfig.NetworkMode != "" || cfg.HostConfig.Runtime != "" || cfg.HostConfig.ReadonlyRootfs ||
		cfg.HostConfig.Memory != DefaultMemoryMB<<20 || cfg.HostConfig.PidsLimit != DefaultPidsLimit ||
		cfg.HostConfig.NanoCpus != DefaultCPUs*1e9 || cfg.HostConfig.Tmpfs["/tmp"] != "rw,nosuid,nodev,size=64m" {
		t.Errorf("defaults: %+v", cfg.HostConfig)
	}
	cfg, _ = createConfig(Spec{Image: "gcc:15", Cmd: []string{"true"}, NetworkContainer: "helper"}, "runc")
	if cfg.HostConfig.NetworkMode != "container:helper" {
		t.Errorf("network mode %q", cfg.HostConfig.NetworkMode)
	}

	// The same specs are refused as by createArgs.
	for _, bad := range []Spec{
		{Image: "", Cmd: []string{"x"}},
		{Image: "-x", Cmd: []string{"x"}},
		{Image: "i"},
		{Image: "i", Cmd: []string{"x"}, Env: map[string]string{"A=B": "1"}},
		{Image: "i", Cmd: []string{"x"}, WorkDir: "rel"},
		{Image: "i", Cmd: []string{"x"}, Mounts: []Mount{{Source: "vol", Target: "/m"}}},
		{Image: "i", Cmd: []string{"x"}, Mounts: []Mount{{Source: "/no/such/dir", Target: "/m"}}},
		{Image: "i", Cmd: []string{"x"}, Mounts: []Mount{{Source: dir, Target: "/m:rw"}}},
	} {
		_, err1 := createConfig(bad, "runc")
		_, err2 := createArgs(bad, "n", "runc")
		if err1 == nil || err2 == nil {
			t.Errorf("%+v: createConfig %v, createArgs %v; want both to refuse", bad, err1, err2)
		}
	}
}

func frame(stream byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

func TestDemux(t *testing.T) {
	var in []byte
	in = append(in, frame(1, "out1\n")...)
	in = append(in, frame(2, "err1\n")...)
	in = append(in, frame(0, "stdin echo\n")...)
	in = append(in, frame(1, "")...)
	in = append(in, frame(1, "out2\n")...)
	var stdout, stderr bytes.Buffer
	if err := demux(bytes.NewReader(in), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "out1\nout2\n" || stderr.String() != "err1\n" {
		t.Errorf("stdout %q stderr %q", stdout.String(), stderr.String())
	}

	// A cut frame is an error, not a silent end.
	cut := frame(1, "0123456789")[:12]
	if err := demux(bytes.NewReader(cut), &stdout, &stderr); err == nil {
		t.Error("a cut frame gave no error")
	}
}

func TestApiErrorStatus(t *testing.T) {
	err := error(&apiError{Status: 404, Message: "No such image: x"})
	if !isStatus(err, 404) || isStatus(err, 409) || isStatus(os.ErrNotExist, 404) {
		t.Error("isStatus")
	}
	if !strings.Contains(err.Error(), "No such image") {
		t.Error(err)
	}

}

// pull reads the daemon's progress to the end, and finds an error in it.
func TestPull(t *testing.T) {
	const digest = "gcc@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, c := range []struct {
		name, image, asks string
		status            int
		body              string
		want              string // part of the error; empty for none
	}{
		{"tag", "gcc:15", "gcc:15", 200, `{"status":"Pulling"}` + "\n" + `{"status":"Done"}` + "\n", ""},
		{"no tag", "gcc", "gcc:latest", 200, `{"status":"Done"}`, ""},
		{"no tag, registry with a port", "localhost:5000/gcc", "localhost:5000/gcc:latest", 200, "", ""},
		{"digest", digest, digest, 200, "", ""},
		{"not found", "gcc:nope", "gcc:nope", 404, `{"message":"manifest unknown"}`, "404 manifest unknown"},
		{"fails on the way", "gcc:15", "gcc:15", 200,
			`{"status":"Pulling"}` + "\n" + `{"errorDetail":{"message":"no space left on device"},"error":"no space left on device"}`, "no space left"},
		{"cut off", "gcc:15", "gcc:15", 200, `{"status":"Pull`, "unexpected EOF"},
		{"bad name", "../containers", "", 200, "", "bad image"},
	} {
		t.Run(c.name, func(t *testing.T) {
			asked := ""
			e := testEngine(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/images/create" {
					t.Errorf("got %s %s", r.Method, r.URL)
				}
				asked = r.URL.Query().Get("fromImage")
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			err := e.pull(t.Context(), c.image)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("error %v, want %q", err, c.want)
			}
			if asked != c.asks {
				t.Errorf("asked for %q, want %q", asked, c.asks)
			}
		})
	}
}

// testEngine answers on a unix socket like the Docker daemon.
func testEngine(t *testing.T, h http.HandlerFunc) *engine {
	t.Helper()
	// Not t.TempDir: a socket's path must be shorter than 108 bytes.
	dir, err := os.MkdirTemp("", "rb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	return newEngine(sock)
}
