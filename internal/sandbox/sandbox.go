// Package sandbox runs one command in a fresh, locked-down container.
//
// It drives the docker CLI. Every run gets a new container that is always
// removed. Without gVisor (runsc) the container still runs with no network,
// no capabilities, no new privileges, a pid limit, a memory limit without
// swap, a CPU limit and (when asked) a read-only root.
package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Mount is a bind mount into the container.
type Mount struct {
	Source   string
	Target   string
	ReadOnly bool
}

// Spec describes one sandboxed command.
type Spec struct {
	Image            string
	Cmd              []string
	User             string // "uid:gid"; empty means the image default
	Env              map[string]string
	WorkDir          string
	Mounts           []Mount
	Network          bool   // false means no network at all
	NetworkContainer string // share another container's network namespace
	CPUs             float64
	MemoryMB         int
	PidsLimit        int
	Timeout          time.Duration // zero means no limit other than ctx
	ReadOnlyRoot     bool
	TmpfsMB          int // size of the /tmp tmpfs

	// volumes are the paths the image declares with VOLUME. Run and Start
	// look them up (see imageVolumes).
	volumes []string
}

// Outcome is what happened.
type Outcome struct {
	ExitCode  int
	Stdout    string // first MaxStdout bytes
	Stderr    string // last MaxStderr bytes
	TimedOut  bool
	OOMKilled bool
	Duration  time.Duration
	// StartError is set when the command could not be started at all, for
	// example when it does not exist. ExitCode is then 126 or 127.
	StartError string
	// Container is the name of the container used for this run. It is
	// already removed when Run returns.
	Container string
}

// Defaults used when a Spec field is zero.
const (
	DefaultTmpfsMB   = 64
	DefaultPidsLimit = 256
	DefaultMemoryMB  = 1024
	DefaultCPUs      = 1
)

// Output limits: the first MaxStdout bytes of stdout and the last MaxStderr
// bytes of stderr are kept. Sanitizer reports go to stderr and come last.
const (
	MaxStdout = 1 << 20
	MaxStderr = 1 << 20
)

// cleanupTimeout bounds docker kill and docker rm, which run even after ctx
// is cancelled.
const cleanupTimeout = 30 * time.Second

// runtimeTTL is how long Runtime reuses an answer. docker info takes tens
// of milliseconds and every run asked for it again. A worker that runs for
// days still sees gVisor within a minute of it being installed.
const runtimeTTL = time.Minute

// runtimeCache holds the last answer of Runtime. Errors are not kept.
var runtimeCache struct {
	sync.Mutex
	name string
	at   time.Time
	// lookup and now are the docker call and the clock; tests swap them.
	lookup func(ctx context.Context) (string, error)
	now    func() time.Time
}

// Runtime returns "runsc" when the gVisor runtime is registered with
// Docker, otherwise "runc". The answer is reused for runtimeTTL.
func Runtime(ctx context.Context) (string, error) {
	c := &runtimeCache
	c.Lock()
	defer c.Unlock()
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	if c.name != "" && now().Sub(c.at) < runtimeTTL {
		return c.name, nil
	}
	lookup := lookupRuntime
	if c.lookup != nil {
		lookup = c.lookup
	}
	name, err := lookup(ctx)
	if err != nil {
		return "", err
	}
	c.name, c.at = name, now()
	return name, nil
}

func lookupRuntime(ctx context.Context) (string, error) {
	if e := engineFor(); e != nil {
		var info struct{ Runtimes json.RawMessage }
		if _, err := e.do(ctx, http.MethodGet, "/info", nil, &info); err != nil {
			return "", err
		}
		return parseRuntimes(info.Runtimes)
	}
	out, err := docker(ctx, "info", "--format", "{{json .Runtimes}}")
	if err != nil {
		return "", err
	}
	return parseRuntimes(out)
}

func parseRuntimes(out []byte) (string, error) {
	var rts map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(out), &rts); err != nil {
		return "", fmt.Errorf("parse docker runtimes: %w", err)
	}
	if _, ok := rts["runsc"]; ok {
		return "runsc", nil
	}
	return "runc", nil
}

// Host returns the CPUs and the memory in MB of the machine Docker runs
// containers on. That is the daemon's machine, which is not always this
// one: reprobot may itself run in a container, or talk to a remote daemon.
func Host(ctx context.Context) (cpus, memMB int, err error) {
	var info hostInfo
	if e := engineFor(); e != nil {
		if _, err := e.do(ctx, http.MethodGet, "/info", nil, &info); err != nil {
			return 0, 0, err
		}
	} else {
		out, err := docker(ctx, "info", "--format", "{{json .}}")
		if err != nil {
			return 0, 0, err
		}
		if err := json.Unmarshal(bytes.TrimSpace(out), &info); err != nil {
			return 0, 0, fmt.Errorf("parse docker info: %w", err)
		}
	}
	if info.NCPU <= 0 || info.MemTotal <= 0 {
		return 0, 0, fmt.Errorf("docker info gave %d CPUs and %d bytes of memory", info.NCPU, info.MemTotal)
	}
	return info.NCPU, int(info.MemTotal >> 20), nil
}

type hostInfo struct {
	NCPU     int
	MemTotal int64
}

// Run starts one fresh container, waits for it, and always removes it.
//
// It talks to the Docker Engine API on its unix socket when it can (see
// engineFor), and drives the docker command otherwise. Both do the same;
// the API saves starting four docker processes per container.
func Run(ctx context.Context, s Spec) (Outcome, error) {
	rt, err := Runtime(ctx)
	if err != nil {
		return Outcome{}, err
	}
	name, err := containerName()
	if err != nil {
		return Outcome{}, err
	}
	if s.volumes, err = imageVolumes(ctx, s); err != nil {
		return Outcome{}, err
	}
	if e := engineFor(); e != nil {
		cfg, err := createConfig(s, rt)
		if err != nil {
			return Outcome{}, err
		}
		return e.run(ctx, s, cfg, name)
	}
	args, err := createArgs(s, name, rt)
	if err != nil {
		return Outcome{}, err
	}
	return runCLI(ctx, s, args, name)
}

// runCLI is Run with the docker command.
func runCLI(ctx context.Context, s Spec, args []string, name string) (Outcome, error) {
	out := Outcome{Container: name}

	// Remove the container on every path, also when ctx is cancelled.
	// docker rm -f on a name that was never created only returns an error.
	// -v removes the volumes Docker made for the image's VOLUME paths;
	// without it every container leaves them on the host's disk.
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		_, _ = docker(cctx, "rm", "-f", "-v", name)
	}()

	// docker create is not cut short by ctx. If the client were killed
	// mid-create, the daemon could still make the container after the rm
	// above had run, and it would be left behind. Create is quick, so it
	// gets its own bound and ctx is checked once it returns.
	cctx, cancelCreate := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	_, err := docker(cctx, args...)
	cancelCreate()
	if err != nil {
		return out, fmt.Errorf("create container: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return out, fmt.Errorf("run container: %w", err)
	}

	stdout := &headBuffer{limit: MaxStdout}
	stderr := &tailBuffer{limit: MaxStderr}
	cmd := exec.CommandContext(ctx, "docker", "start", "-a", name)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 5 * time.Second

	begin := time.Now()
	if err := cmd.Start(); err != nil {
		return out, fmt.Errorf("start container: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var deadline <-chan time.Time
	if s.Timeout > 0 {
		t := time.NewTimer(s.Timeout)
		defer t.Stop()
		deadline = t.C
	}
	select {
	case <-done:
	case <-deadline:
		kctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		_, kerr := docker(kctx, "kill", name)
		cancel()
		// kill fails when the container already stopped on its own.
		out.TimedOut = kerr == nil
		<-done
	}
	out.Duration = time.Since(begin)
	out.Stdout = stdout.String()
	out.Stderr = stderr.String()

	if err := ctx.Err(); err != nil {
		return out, fmt.Errorf("run container: %w", err)
	}

	st, err := inspectState(ctx, name)
	if err != nil {
		return out, err
	}
	if st.Running {
		// docker start -a returned early; wait for the real exit.
		if _, err := docker(ctx, "wait", name); err != nil {
			return out, fmt.Errorf("wait container: %w", err)
		}
		if st, err = inspectState(ctx, name); err != nil {
			return out, err
		}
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
	}
	return out, nil
}

type containerState struct {
	Status    string
	Running   bool
	OOMKilled bool
	ExitCode  int
	Error     string
}

func inspectState(ctx context.Context, name string) (containerState, error) {
	var st containerState
	b, err := docker(ctx, "inspect", "--type", "container", "--format", "{{json .State}}", name)
	if err != nil {
		return st, fmt.Errorf("inspect container: %w", err)
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &st); err != nil {
		return st, fmt.Errorf("parse container state: %w", err)
	}
	return st, nil
}

// resolve checks s and fills in the defaults of zero fields. Both ways of
// creating a container start from its answer.
func resolve(s Spec) (Spec, []string, error) {
	if s.Image == "" || strings.HasPrefix(s.Image, "-") {
		return s, nil, fmt.Errorf("sandbox: bad image %q", s.Image)
	}
	if len(s.Cmd) == 0 {
		return s, nil, errors.New("sandbox: empty command")
	}
	if s.TmpfsMB <= 0 {
		s.TmpfsMB = DefaultTmpfsMB
	}
	if s.PidsLimit <= 0 {
		s.PidsLimit = DefaultPidsLimit
	}
	if s.MemoryMB <= 0 {
		s.MemoryMB = DefaultMemoryMB
	}
	if s.CPUs <= 0 {
		s.CPUs = DefaultCPUs
	}
	keys := make([]string, 0, len(s.Env))
	for k := range s.Env {
		if k == "" || strings.ContainsAny(k, "=\x00") {
			return s, nil, fmt.Errorf("sandbox: bad env name %q", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if s.WorkDir != "" && !filepath.IsAbs(s.WorkDir) {
		return s, nil, fmt.Errorf("sandbox: workdir %q is not absolute", s.WorkDir)
	}
	for _, m := range s.Mounts {
		// A relative -v source names a docker volume, a missing one is
		// created by the daemon, and ":" splits the -v value.
		if !filepath.IsAbs(m.Source) || !filepath.IsAbs(m.Target) ||
			strings.Contains(m.Source, ":") || strings.Contains(m.Target, ":") {
			return s, nil, fmt.Errorf("sandbox: bad mount %q -> %q", m.Source, m.Target)
		}
		if _, err := os.Stat(m.Source); err != nil {
			return s, nil, fmt.Errorf("sandbox: mount source: %w", err)
		}
	}
	return s, keys, nil
}

// bind is the -v value (and the API's Binds entry) of one mount.
func bind(m Mount) string {
	v := m.Source + ":" + m.Target
	if m.ReadOnly {
		v += ":ro"
	}
	return v
}

// hiddenVolume are the options of the tmpfs that hides a VOLUME path: empty,
// not writable for the program, and too small to hold anything.
const hiddenVolume = "rw,nosuid,nodev,mode=0555,size=64k"

// imageVolumes returns the paths s.Image declares with VOLUME, sorted. It
// returns none when the root may be written anyway.
//
// Docker mounts a new volume at every such path. That volume is writable,
// also with a read-only root, and it is a plain directory on the host's
// disk without a size limit: a program could fill the disk through it.
func imageVolumes(ctx context.Context, s Spec) ([]string, error) {
	if !s.ReadOnlyRoot {
		return nil, nil
	}
	info, err := ensureImage(ctx, s.Image)
	if err != nil {
		return nil, err
	}
	var out []string
	for v := range info.Config.Volumes {
		// The daemon also takes a relative path, and "," or ":" would
		// split the --mount and --tmpfs values. No real image has these.
		if !path.IsAbs(v) || strings.ContainsAny(v, ",:\"\r\n") {
			return nil, fmt.Errorf("sandbox: image %s declares VOLUME %q, which cannot be made read-only", s.Image, v)
		}
		out = append(out, path.Clean(v))
	}
	sort.Strings(out)
	return slices.Compact(out), nil
}

// coverVolumes says how to take away the writable volumes of the image. A
// path in readOnly gets a read-only volume, which still has the image's
// files. A path in hidden has mounts of s below it. Docker cannot make
// their mount points inside a read-only volume, so it gets a tmpfs with
// the options hiddenVolume. Paths s mounts itself need nothing.
func coverVolumes(s Spec) (readOnly, hidden []string) {
	for _, v := range s.volumes {
		own, above := v == "/tmp", false
		for _, m := range s.Mounts {
			t := path.Clean(m.Target)
			own = own || t == v
			above = above || strings.HasPrefix(t, v+"/")
		}
		switch {
		case own:
		case above:
			hidden = append(hidden, v)
		default:
			readOnly = append(readOnly, v)
		}
	}
	return readOnly, hidden
}

// createArgs builds the docker create command line. Values are passed in
// --flag=value form so no value can be read as a flag.
func createArgs(s Spec, name, runtime string) ([]string, error) {
	s, keys, err := resolve(s)
	if err != nil {
		return nil, err
	}
	tmpfs, pids, mem, cpus := s.TmpfsMB, s.PidsLimit, s.MemoryMB, s.CPUs

	args := []string{"create",
		"--name=" + name,
		"--label=reprobot=1",
		"--log-driver=none",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"--pids-limit=" + strconv.Itoa(pids),
		fmt.Sprintf("--memory=%dm", mem),
		fmt.Sprintf("--memory-swap=%dm", mem),
		"--cpus=" + strconv.FormatFloat(cpus, 'f', -1, 64),
		"--ulimit=core=0",
		fmt.Sprintf("--tmpfs=/tmp:rw,nosuid,nodev,size=%dm", tmpfs),
	}
	switch {
	case s.NetworkContainer != "":
		args = append(args, "--network=container:"+s.NetworkContainer)
	case !s.Network:
		args = append(args, "--network=none")
	}
	if s.ReadOnlyRoot {
		args = append(args, "--read-only")
	}
	readOnly, hidden := coverVolumes(s)
	for _, v := range readOnly {
		args = append(args, "--mount=type=volume,destination="+v+",readonly")
	}
	for _, v := range hidden {
		args = append(args, "--tmpfs="+v+":"+hiddenVolume)
	}
	if s.User != "" {
		args = append(args, "--user="+s.User)
	}
	if runtime == "runsc" {
		args = append(args, "--runtime=runsc")
	}
	for _, k := range keys {
		args = append(args, "--env="+k+"="+s.Env[k])
	}
	if s.WorkDir != "" {
		args = append(args, "--workdir="+s.WorkDir)
	}
	for _, m := range s.Mounts {
		args = append(args, "--volume="+bind(m))
	}
	args = append(args, s.Image)
	args = append(args, s.Cmd...)
	return args, nil
}

// ImageDigest returns the content digest of an image, pulling it if needed.
// It returns the sha256 digest from RepoDigests, or the image ID when the
// image has no repo digest (for example, a locally built image).
func ImageDigest(ctx context.Context, image string) (string, error) {
	info, err := ensureImage(ctx, image)
	if err != nil {
		return "", err
	}
	return pickDigest(image, info.RepoDigests, info.ID), nil
}

// ensureImage describes an image, pulling it first when it is not there.
func ensureImage(ctx context.Context, image string) (imageInfo, error) {
	if image == "" || strings.HasPrefix(image, "-") {
		return imageInfo{}, fmt.Errorf("sandbox: bad image %q", image)
	}
	info, err := inspectImage(ctx, image)
	if err != nil {
		if perr := pullImage(ctx, image); perr != nil {
			return info, fmt.Errorf("image %s: %v; pull: %w", image, err, perr)
		}
		return inspectImage(ctx, image)
	}
	return info, nil
}

// pullImage fetches an image with the docker command, which has the logins
// for private registries. Where it is not installed, as in reprobot's own
// image, the daemon is asked directly. That works for every public image.
func pullImage(ctx context.Context, image string) error {
	if _, err := exec.LookPath("docker"); err != nil {
		if e := engineFor(); e != nil {
			return e.pull(ctx, image)
		}
	}
	_, err := docker(ctx, "pull", "--quiet", image)
	return err
}

// imageRef is what an image reference may hold: a name, a tag and a digest.
var imageRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]*$`)

// validRef says whether image can go into an API path as it is: only
// reference characters, and no ".." that would climb out of /images/.
func validRef(image string) bool {
	return imageRef.MatchString(image) && !strings.Contains(image, "..")
}

type imageInfo struct {
	ID          string `json:"Id"`
	RepoDigests []string
	Config      struct {
		Volumes map[string]struct{}
	}
}

func inspectImage(ctx context.Context, image string) (imageInfo, error) {
	var info imageInfo
	if e := engineFor(); e != nil {
		if !validRef(image) {
			return info, fmt.Errorf("sandbox: bad image %q", image)
		}
		// The image name goes into the path as it is; the API reads
		// everything up to /json as the name, slashes included.
		_, err := e.do(ctx, http.MethodGet, "/images/"+image+"/json", nil, &info)
		return info, err
	}
	b, err := docker(ctx, "image", "inspect", "--format", "{{json .}}", image)
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &info); err != nil {
		return info, fmt.Errorf("parse image info: %w", err)
	}
	return info, nil
}

// pickDigest prefers the repo digest of the image's own repository; an
// image tagged under several names has one repo digest per name.
func pickDigest(image string, repoDigests []string, id string) string {
	want := normalizeRepo(image)
	first := ""
	for _, rd := range repoDigests {
		repo, dg, ok := strings.Cut(rd, "@")
		if !ok {
			continue
		}
		if first == "" {
			first = dg
		}
		if normalizeRepo(repo) == want {
			return dg
		}
	}
	if first != "" {
		return first
	}
	return id
}

// normalizeRepo strips the tag or digest and the default Docker Hub prefix.
func normalizeRepo(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	ref = strings.TrimPrefix(ref, "docker.io/")
	ref = strings.TrimPrefix(ref, "library/")
	return ref
}

func containerName() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "reprobot-" + hex.EncodeToString(b), nil
}

// docker runs one docker CLI command and returns its stdout.
func docker(ctx context.Context, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 2048 {
			msg = msg[len(msg)-2048:]
		}
		return nil, fmt.Errorf("docker %s: %w: %s", args[0], err, msg)
	}
	return stdout.Bytes(), nil
}

// headBuffer keeps the first limit bytes written to it.
type headBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (h *headBuffer) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if room := h.limit - len(h.buf); room > 0 {
		h.buf = append(h.buf, p[:min(room, len(p))]...)
	}
	// Report a full write so the copy keeps draining the pipe.
	return len(p), nil
}

func (h *headBuffer) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return string(h.buf)
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(p) >= t.limit {
		t.buf = append(t.buf[:0], p[len(p)-t.limit:]...)
		return len(p), nil
	}
	t.buf = append(t.buf, p...)
	// Trim only when the buffer is twice the limit, so the copy cost
	// stays linear in the bytes written.
	if len(t.buf) >= 2*t.limit {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.limit:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.buf) > t.limit {
		return string(t.buf[len(t.buf)-t.limit:])
	}
	return string(t.buf)
}
