package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// CLIEnv names the environment variable that makes the sandbox drive the
// docker command instead of the Engine API: REPROBOT_DOCKER_CLI=1.
const CLIEnv = "REPROBOT_DOCKER_CLI"

// engine talks to the Docker Engine API on a unix socket.
type engine struct {
	sock string
	c    *http.Client
}

var theEngine struct {
	once sync.Once
	e    *engine
}

// engineFor returns the Engine API client, or nil when the docker command
// must be used: REPROBOT_DOCKER_CLI=1 is set, DOCKER_HOST is not a unix
// socket, a docker context other than the default is in use (only the
// docker command knows where it points), or the socket does not answer.
// It decides once per process.
func engineFor() *engine {
	theEngine.once.Do(func() {
		if os.Getenv(CLIEnv) == "1" {
			return
		}
		sock, ok := socketPath(os.Getenv, dockerConfigDir())
		if !ok {
			return
		}
		e := newEngine(sock)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := e.do(ctx, http.MethodGet, "/_ping", nil, nil); err == nil {
			theEngine.e = e
		}
	})
	return theEngine.e
}

func newEngine(sock string) *engine {
	return &engine{sock: sock, c: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
		MaxIdleConnsPerHost: 32,
	}}}
}

// socketPath finds the daemon's unix socket the way the docker command
// would for the default context. ok is false when the docker command
// would go elsewhere.
func socketPath(getenv func(string) string, configDir string) (string, bool) {
	if h := getenv("DOCKER_HOST"); h != "" {
		p, ok := strings.CutPrefix(h, "unix://")
		if !ok || p == "" {
			return "", false
		}
		return p, true
	}
	if c := getenv("DOCKER_CONTEXT"); c != "" && c != "default" {
		return "", false
	}
	if b, err := os.ReadFile(filepath.Join(configDir, "config.json")); err == nil {
		var cfg struct {
			CurrentContext string `json:"currentContext"`
		}
		if json.Unmarshal(b, &cfg) == nil && cfg.CurrentContext != "" && cfg.CurrentContext != "default" {
			return "", false
		}
	}
	return "/var/run/docker.sock", true
}

func dockerConfigDir() string {
	if d := os.Getenv("DOCKER_CONFIG"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".docker")
}

// apiError is an error answer of the daemon.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("docker API: %d %s", e.Status, e.Message)
}

// newAPIError reads the message from an error answer's body.
func newAPIError(status int, body []byte) *apiError {
	var m struct{ Message string }
	_ = json.Unmarshal(body, &m)
	if m.Message == "" {
		m.Message = strings.TrimSpace(string(body))
	}
	return &apiError{Status: status, Message: m.Message}
}

func isStatus(err error, status int) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.Status == status
}

// do sends one request with a JSON body (when body is not nil) and decodes
// a JSON answer into out (when out is not nil).
func (e *engine) do(ctx context.Context, method, path string, body, out any) (int, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, r)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := e.c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		return resp.StatusCode, newAPIError(resp.StatusCode, b)
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, fmt.Errorf("docker API %s %s: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}

// containerConfig is the body of POST /containers/create.
type containerConfig struct {
	Image        string
	Cmd          []string
	User         string `json:",omitempty"`
	Env          []string
	WorkingDir   string `json:",omitempty"`
	Labels       map[string]string
	AttachStdout bool
	AttachStderr bool
	HostConfig   hostConfig
}

type hostConfig struct {
	Binds          []string
	Mounts         []volumeMount `json:",omitempty"`
	NetworkMode    string        `json:",omitempty"`
	Runtime        string        `json:",omitempty"`
	ReadonlyRootfs bool
	CapDrop        []string
	SecurityOpt    []string
	PidsLimit      int64
	Memory         int64
	MemorySwap     int64
	NanoCpus       int64
	Ulimits        []ulimit
	Tmpfs          map[string]string
	LogConfig      logConfig
}

type volumeMount struct {
	Type     string
	Target   string
	ReadOnly bool
}

type ulimit struct {
	Name string
	Soft int64
	Hard int64
}

type logConfig struct {
	Type string
}

// createConfig is createArgs for the Engine API: the same container.
func createConfig(s Spec, runtime string) (containerConfig, error) {
	s, keys, err := resolve(s)
	if err != nil {
		return containerConfig{}, err
	}
	mem := int64(s.MemoryMB) << 20
	hc := hostConfig{
		ReadonlyRootfs: s.ReadOnlyRoot,
		CapDrop:        []string{"ALL"},
		SecurityOpt:    []string{"no-new-privileges"},
		PidsLimit:      int64(s.PidsLimit),
		Memory:         mem,
		MemorySwap:     mem,
		NanoCpus:       int64(s.CPUs * 1e9),
		Ulimits:        []ulimit{{Name: "core", Soft: 0, Hard: 0}},
		Tmpfs:          map[string]string{"/tmp": fmt.Sprintf("rw,nosuid,nodev,size=%dm", s.TmpfsMB)},
		LogConfig:      logConfig{Type: "none"},
	}
	switch {
	case s.NetworkContainer != "":
		hc.NetworkMode = "container:" + s.NetworkContainer
	case !s.Network:
		hc.NetworkMode = "none"
	}
	if runtime == "runsc" {
		hc.Runtime = "runsc"
	}
	for _, m := range s.Mounts {
		hc.Binds = append(hc.Binds, bind(m))
	}
	readOnly, hidden := coverVolumes(s)
	for _, v := range readOnly {
		hc.Mounts = append(hc.Mounts, volumeMount{Type: "volume", Target: v, ReadOnly: true})
	}
	for _, v := range hidden {
		hc.Tmpfs[v] = hiddenVolume
	}
	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, k+"="+s.Env[k])
	}
	return containerConfig{
		Image:        s.Image,
		Cmd:          s.Cmd,
		User:         s.User,
		Env:          env,
		WorkingDir:   s.WorkDir,
		Labels:       map[string]string{"reprobot": "1"},
		AttachStdout: true,
		AttachStderr: true,
		HostConfig:   hc,
	}, nil
}

// run is Run with the Engine API. It does what runCLI does, step by step.
func (e *engine) run(ctx context.Context, s Spec, cfg containerConfig, name string) (Outcome, error) {
	out := Outcome{Container: name}
	path := "/containers/" + url.PathEscape(name)

	// Remove the container on every path, also when ctx is cancelled.
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		_, _ = e.do(cctx, http.MethodDelete, path+"?force=1&v=1", nil, nil)
	}()

	// Create is not cut short by ctx, as in runCLI: a request dropped
	// mid-create could leave the daemon to make the container after the
	// remove above had run.
	cctx, cancelCreate := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	err := e.create(cctx, name, cfg)
	cancelCreate()
	if err != nil {
		return out, fmt.Errorf("create container: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return out, fmt.Errorf("run container: %w", err)
	}

	// Attach before start, so no output is lost.
	stdout := &headBuffer{limit: MaxStdout}
	stderr := &tailBuffer{limit: MaxStderr}
	conn, stream, err := e.attach(ctx, path)
	if err != nil {
		return out, fmt.Errorf("attach container: %w", err)
	}
	defer conn.Close()
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		_ = demux(stream, stdout, stderr)
	}()
	stopAttach := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopAttach()

	begin := time.Now()
	_, startErr := e.do(ctx, http.MethodPost, path+"/start", nil, nil)
	if startErr == nil {
		waitDone := make(chan error, 1)
		go func() {
			_, err := e.do(ctx, http.MethodPost, path+"/wait?condition=not-running", nil, nil)
			waitDone <- err
		}()
		var deadline <-chan time.Time
		if s.Timeout > 0 {
			t := time.NewTimer(s.Timeout)
			defer t.Stop()
			deadline = t.C
		}
		select {
		case <-waitDone:
		case <-deadline:
			kctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
			_, kerr := e.do(kctx, http.MethodPost, path+"/kill", nil, nil)
			cancel()
			// kill fails when the container already stopped on its own.
			out.TimedOut = kerr == nil
			<-waitDone
		}
	}
	out.Duration = time.Since(begin)
	if startErr != nil {
		conn.Close()
	}
	// The stream ends when the container does; do not wait forever for a
	// daemon that keeps it open.
	select {
	case <-streamDone:
	case <-time.After(5 * time.Second):
		conn.Close()
		<-streamDone
	}
	out.Stdout = stdout.String()
	out.Stderr = stderr.String()
	if startErr != nil {
		var ae *apiError
		if errors.As(startErr, &ae) {
			out.Stderr += "Error response from daemon: " + ae.Message + "\n"
		}
	}

	if err := ctx.Err(); err != nil {
		return out, fmt.Errorf("run container: %w", err)
	}
	var info struct{ State containerState }
	if _, err := e.do(ctx, http.MethodGet, path+"/json", nil, &info); err != nil {
		return out, fmt.Errorf("inspect container: %w", err)
	}
	st := info.State
	if st.Running {
		if _, err := e.do(ctx, http.MethodPost, path+"/wait?condition=not-running", nil, nil); err != nil {
			return out, fmt.Errorf("wait container: %w", err)
		}
		if _, err := e.do(ctx, http.MethodGet, path+"/json", nil, &info); err != nil {
			return out, fmt.Errorf("inspect container: %w", err)
		}
		st = info.State
	}
	out.ExitCode = st.ExitCode
	out.OOMKilled = st.OOMKilled
	if st.Status == "created" {
		// The command never started (for example: not found).
		out.StartError = st.Error
		if out.StartError == "" {
			out.StartError = "container did not start"
		}
		if out.ExitCode == 0 {
			return out, fmt.Errorf("container did not start: %s", strings.TrimSpace(out.Stderr))
		}
	} else if startErr != nil {
		return out, fmt.Errorf("start container: %w", startErr)
	}
	return out, nil
}

// create makes the container. An image that is not there is pulled once,
// as docker create does.
func (e *engine) create(ctx context.Context, name string, cfg containerConfig) error {
	path := "/containers/create?name=" + url.QueryEscape(name)
	_, err := e.do(ctx, http.MethodPost, path, cfg, nil)
	if !isStatus(err, http.StatusNotFound) {
		return err
	}
	if perr := pullImage(ctx, cfg.Image); perr != nil {
		return fmt.Errorf("%v; pull: %w", err, perr)
	}
	_, err = e.do(ctx, http.MethodPost, path, cfg, nil)
	return err
}

// pull fetches a public image. The daemon answers with a stream of progress
// messages. It has to be read to its end: closing it early stops the pull,
// and a pull that fails after it began says so only in there.
func (e *engine) pull(ctx context.Context, image string) error {
	if !validRef(image) {
		return fmt.Errorf("sandbox: bad image %q", image)
	}
	// Without a tag or digest, the API pulls every tag there is.
	if !strings.Contains(image, "@") && strings.LastIndex(image, ":") <= strings.LastIndex(image, "/") {
		image += ":latest"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/images/create?fromImage="+url.QueryEscape(image), nil)
	if err != nil {
		return err
	}
	resp, err := e.c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return newAPIError(resp.StatusCode, b)
	}
	dec := json.NewDecoder(resp.Body)
	for {
		var m struct{ Error string }
		switch err := dec.Decode(&m); {
		case err == io.EOF:
			return nil
		case err != nil:
			return fmt.Errorf("docker API: pull %s: %w", image, err)
		case m.Error != "":
			return errors.New(m.Error)
		}
	}
}

// attach opens the container's output stream: the request is upgraded to a
// raw connection that carries stdout and stderr frames.
func (e *engine) attach(ctx context.Context, path string) (net.Conn, *bufio.Reader, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", e.sock)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequest(http.MethodPost, "http://docker"+path+"/attach?stream=1&stdout=1&stderr=1", nil)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		conn.Close()
		return nil, nil, &apiError{Status: resp.StatusCode, Message: strings.TrimSpace(string(b))}
	}
	return conn, br, nil
}

// demux splits the attach stream of a container without a TTY into stdout
// and stderr. Each frame is an 8 byte header (stream, 3 zero bytes, size as
// big endian uint32) and size bytes of output.
func demux(r io.Reader, stdout, stderr io.Writer) error {
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		var w io.Writer
		switch hdr[0] {
		case 1:
			w = stdout
		case 2:
			w = stderr
		default:
			w = io.Discard
		}
		if _, err := io.CopyN(w, r, int64(binary.BigEndian.Uint32(hdr[4:]))); err != nil {
			return err
		}
	}
}
