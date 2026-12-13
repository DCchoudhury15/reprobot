package sandbox

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// pongServer listens on loopback port 9000, says READY, and answers every
// connection with "pong". A server prints READY only once it listens. It
// also prints 1 MB to stdout per connection, which blocks it unless the
// output is read after READY.
var pongServer = []string{"perl", "-MIO::Socket::INET", "-e",
	`$s = IO::Socket::INET->new(Listen => 5, LocalAddr => "127.0.0.1:9000", ReuseAddr => 1) or die "listen: $!";` +
		`$| = 1; print "starting\nREADY\n";` +
		`while ($c = $s->accept) { print "." x 1048576, "\n"; print $c "pong\n"; close $c }`}

// running says whether a container with this name exists and runs.
func running(t *testing.T, name string) bool {
	t.Helper()
	b, err := exec.Command("docker", "ps", "-q", "--filter", "name=^/"+name+"$").CombinedOutput()
	if err != nil {
		t.Fatalf("docker ps: %v: %s", err, b)
	}
	return strings.TrimSpace(string(b)) != ""
}

// A service runs until Stop, another container reaches it on loopback
// through its network namespace, and nothing else does.
func TestStartService(t *testing.T) {
	requireDocker(t)
	ctx := context.Background()
	sv, err := Start(ctx, Spec{Image: testImage, Cmd: pongServer, User: "65534:65534", ReadOnlyRoot: true, MemoryMB: 256, PidsLimit: 64}, "READY", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer sv.Stop()
	if !running(t, sv.Name) {
		t.Fatalf("service %s is not running after Start", sv.Name)
	}
	client := []string{"bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/9000 && cat <&3"}

	// The service keeps answering: it is not stuck on output nobody reads.
	for i := range 5 {
		out := run(t, Spec{Cmd: client, NetworkContainer: sv.Name})
		if out.ExitCode != 0 || out.Stdout != "pong\n" {
			t.Fatalf("client %d: exit %d, stdout %q, stderr %q", i, out.ExitCode, out.Stdout, out.Stderr)
		}
	}
	// A container that does not join the namespace cannot reach it.
	if out := run(t, Spec{Cmd: client}); out.ExitCode == 0 {
		t.Errorf("a container without the service's namespace reached it: %q", out.Stdout)
	}

	sv.Stop()
	assertRemoved(t, sv.Name)
	sv.Stop() // a second Stop does nothing
}

func TestStartServiceFailures(t *testing.T) {
	requireDocker(t)
	for _, tc := range []struct {
		name string
		cmd  []string
		wait time.Duration
		want []string
	}{
		{"exits", []string{"sh", "-c", "echo not yet; echo listen failed >&2; exit 3"}, time.Minute,
			[]string{"stopped without printing READY", "listen failed"}},
		{"never ready", []string{"sleep", "60"}, 2 * time.Second,
			[]string{"did not print READY within 2s"}},
		{"not found", []string{"/no/such/program"}, time.Minute,
			[]string{"no such file"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			names := recordNames(t)
			sv, err := Start(context.Background(), Spec{Image: testImage, Cmd: tc.cmd}, "READY", tc.wait)
			if err == nil {
				sv.Stop()
				t.Fatal("Start succeeded")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			for _, n := range *names {
				assertRemoved(t, n)
			}
		})
	}
}

func TestStartServiceContextCancel(t *testing.T) {
	requireDocker(t)
	// Cancelled before Start: nothing is left either.
	done, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	names := recordNames(t)
	if _, err := Start(done, Spec{Image: testImage, Cmd: pongServer}, "READY", time.Minute); err == nil {
		t.Fatal("Start with a cancelled context succeeded")
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(2*time.Second, cancel)
	if _, err := Start(ctx, Spec{Image: testImage, Cmd: []string{"sleep", "60"}}, "READY", time.Minute); err == nil {
		t.Fatal("Start succeeded")
	}
	if len(*names) != 2 {
		t.Fatalf("names %q", *names)
	}
	for _, n := range *names {
		assertRemoved(t, n)
	}
}

// Many services at once each get their own container and namespace.
func TestStartServiceParallel(t *testing.T) {
	requireDocker(t)
	var wg sync.WaitGroup
	names := make([]string, 4)
	for i := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sv, err := Start(context.Background(), Spec{Image: testImage, Cmd: pongServer}, "READY", time.Minute)
			if err != nil {
				t.Error(err)
				return
			}
			defer sv.Stop()
			names[i] = sv.Name
			out, err := Run(context.Background(), Spec{Image: testImage, NetworkContainer: sv.Name,
				Cmd: []string{"bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/9000 && cat <&3"}})
			if err != nil || out.Stdout != "pong\n" {
				t.Errorf("client of %s: %v, %q %q", sv.Name, err, out.Stdout, out.Stderr)
			}
		}()
	}
	wg.Wait()
	for _, n := range names {
		if n != "" {
			assertRemoved(t, n)
		}
	}
}

// recordNames makes Start report the container names it uses, so a test
// can check that a failed Start removed its container. Other tests running
// at the same time may have reprobot containers of their own.
func recordNames(t *testing.T) *[]string {
	t.Helper()
	var names []string
	old := serviceName
	serviceName = func() (string, error) {
		n, err := old()
		names = append(names, n)
		return n, err
	}
	t.Cleanup(func() { serviceName = old })
	return &names
}
