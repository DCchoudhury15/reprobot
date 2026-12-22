package sandbox

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Service is a container started by Start. It runs until Stop.
type Service struct {
	// Name is the container name. Another container joins its network
	// namespace with Spec.NetworkContainer.
	Name string
	stop func()
	once sync.Once
}

// Stop kills and removes the container. It is safe to call more than once
// and from more than one goroutine.
func (sv *Service) Stop() { sv.once.Do(sv.stop) }

// serviceName names a service's container. Tests replace it to learn the
// names of services that failed to start.
var serviceName = containerName

// serviceStderr is how much of a service's stderr an error from Start
// quotes.
const serviceStderr = 4 << 10

// Start creates and starts a container that keeps running, such as a
// server the sandboxed program talks to, and returns once the container
// prints the line ready on stdout. It waits at most wait. The container
// gets the same limits and lockdown as Run, but always the default
// runtime: it runs reprobot's own code, and a container that shares its
// network namespace must be on the same runtime. s.Timeout is ignored.
//
// When Start fails the container is already removed, and the error quotes
// the end of its stderr.
func Start(ctx context.Context, s Spec, ready string, wait time.Duration) (*Service, error) {
	name, err := serviceName()
	if err != nil {
		return nil, err
	}
	if s.volumes, err = imageVolumes(ctx, s); err != nil {
		return nil, err
	}
	if e := engineFor(); e != nil {
		cfg, err := createConfig(s, "")
		if err != nil {
			return nil, err
		}
		return e.start(ctx, cfg, name, ready, wait)
	}
	args, err := createArgs(s, name, "")
	if err != nil {
		return nil, err
	}
	return startCLI(ctx, args, name, ready, wait)
}

// start is Start with the Engine API.
func (e *engine) start(ctx context.Context, cfg containerConfig, name, ready string, wait time.Duration) (*Service, error) {
	path := "/containers/" + url.PathEscape(name)
	remove := func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		_, _ = e.do(cctx, http.MethodDelete, path+"?force=1&v=1", nil, nil)
	}
	// Create is not cut short by ctx, as in run.
	cctx, cancelCreate := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	err := e.create(cctx, name, cfg)
	cancelCreate()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		remove()
		return nil, fmt.Errorf("create service: %w", err)
	}
	conn, stream, err := e.attach(ctx, path)
	if err != nil {
		remove()
		return nil, fmt.Errorf("attach service: %w", err)
	}
	pr, pw := io.Pipe()
	stderr := &tailBuffer{limit: serviceStderr}
	demuxed := make(chan struct{})
	go func() {
		defer close(demuxed)
		pw.CloseWithError(demux(stream, pw, stderr))
	}()
	// fail ends the output stream, waits for it, and removes the
	// container. Closing the reader first lets a blocked write return.
	fail := func(err error) (*Service, error) {
		pr.Close()
		conn.Close()
		<-demuxed
		remove()
		return nil, withStderr(err, stderr.String())
	}
	if _, err := e.do(ctx, http.MethodPost, path+"/start", nil, nil); err != nil {
		return fail(fmt.Errorf("start service: %w", err))
	}
	if err := waitReady(ctx, pr, ready, wait); err != nil {
		return fail(err)
	}
	// Keep reading so the service never blocks on a full pipe.
	go func() { _, _ = io.Copy(io.Discard, pr) }()
	return &Service{Name: name, stop: func() {
		pr.Close()
		conn.Close()
		<-demuxed
		remove()
	}}, nil
}

// startCLI is Start with the docker command.
func startCLI(ctx context.Context, args []string, name, ready string, wait time.Duration) (*Service, error) {
	remove := func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		_, _ = docker(cctx, "rm", "-f", "-v", name)
	}
	cctx, cancelCreate := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	_, err := docker(cctx, args...)
	cancelCreate()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		remove()
		return nil, fmt.Errorf("create service: %w", err)
	}
	pr, pw := io.Pipe()
	stderr := &tailBuffer{limit: serviceStderr}
	// Not tied to ctx: the service lives until Stop.
	cmd := exec.Command("docker", "start", "-a", name)
	cmd.Stdout = pw
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		remove()
		return nil, fmt.Errorf("start service: %w", err)
	}
	stopped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		pw.Close()
		close(stopped)
	}()
	stop := func() {
		remove()
		pr.Close()
		<-stopped
	}
	if err := waitReady(ctx, pr, ready, wait); err != nil {
		stop()
		return nil, withStderr(err, stderr.String())
	}
	go func() { _, _ = io.Copy(io.Discard, pr) }()
	return &Service{Name: name, stop: stop}, nil
}

// waitReady reads lines from r until one is ready (spaces around it are
// ignored), r ends, wait passes or ctx is done.
func waitReady(ctx context.Context, r io.Reader, ready string, wait time.Duration) error {
	found := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) == ready {
				found <- nil
				return
			}
		}
		err := sc.Err()
		if err == nil || errors.Is(err, io.ErrClosedPipe) {
			err = fmt.Errorf("service stopped without printing %s", ready)
		}
		found <- err
	}()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case err := <-found:
		return err
	case <-t.C:
		return fmt.Errorf("service did not print %s within %s", ready, wait)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func withStderr(err error, stderr string) error {
	if s := strings.TrimSpace(stderr); s != "" {
		return fmt.Errorf("%w; stderr: %s", err, s)
	}
	return err
}
