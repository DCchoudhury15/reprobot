package sandbox

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// volumeImage makes a local image from testImage where /data is writable by
// everyone and holds the file seed, and that declares volumes. It is
// removed when the test ends.
func volumeImage(t *testing.T, volumes ...string) string {
	t.Helper()
	requireDocker(t)
	name, err := containerName()
	if err != nil {
		t.Fatal(err)
	}
	list, err := json.Marshal(volumes)
	if err != nil {
		t.Fatal(err)
	}
	image := name + ":volumes"
	sh := func(args ...string) {
		t.Helper()
		if b, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
			t.Fatalf("docker %s: %v: %s", args[0], err, b)
		}
	}
	defer func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() }()
	sh("run", "--name", name, "--label", "reprobot-test=1", "--network", "none", testImage,
		"sh", "-c", "mkdir -m 1777 /data && echo from-the-image > /data/seed")
	sh("commit", "--change", "VOLUME "+string(list), name, image)
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", "-f", image).Run() })
	return image
}

// volumeName finds the volumes of a container in its /proc/self/mountinfo.
var volumeName = regexp.MustCompile(`/volumes/([0-9a-f]{64})/_data`)

// assertVolumesRemoved checks that no volume named in mountinfo is left.
func assertVolumesRemoved(t *testing.T, mountinfo string) {
	t.Helper()
	found := volumeName.FindAllStringSubmatch(mountinfo, -1)
	if len(found) == 0 {
		t.Fatalf("no volume in the mounts, so this test checks nothing:\n%s", mountinfo)
	}
	for _, m := range found {
		if err := exec.Command("docker", "volume", "inspect", m[1]).Run(); err == nil {
			t.Errorf("volume %s was left behind", m[1])
			_ = exec.Command("docker", "volume", "rm", m[1]).Run()
		}
	}
}

// Docker gives every VOLUME of an image a writable directory on the host's
// disk, also with a read-only root. A program must not be able to write
// there, the image's files must still be there, and nothing may stay behind.
func TestRunImageVolumesAreReadOnly(t *testing.T) {
	t.Parallel()
	image := volumeImage(t, "/data")
	out := run(t, Spec{Image: image, User: "65534:65534", ReadOnlyRoot: true,
		Cmd: []string{"sh", "-c", "cat /data/seed; echo x > /data/new && echo WROTE; cat /proc/self/mountinfo"}})
	if strings.Contains(out.Stdout, "WROTE") {
		t.Error("the program wrote to a volume of the image")
	}
	if !strings.HasPrefix(out.Stdout, "from-the-image\n") {
		t.Errorf("the image's file is gone; stdout %q, stderr %q", out.Stdout, out.Stderr)
	}
	if !strings.Contains(out.Stderr, "Read-only file system") {
		t.Errorf("stderr = %q, want a read-only error", out.Stderr)
	}
	assertVolumesRemoved(t, out.Stdout)
}

// A VOLUME at a mount of the sandbox, at /tmp, or above a mount must not
// change what works: the mounts stay as given and /tmp keeps its limit.
func TestRunImageVolumesNextToMounts(t *testing.T) {
	t.Parallel()
	image := volumeImage(t, "/data", "/tmp", "/work", "/src")
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	out := run(t, Spec{Image: image, User: "65534:65534", ReadOnlyRoot: true, TmpfsMB: 4,
		Mounts: []Mount{{Source: dir, Target: "/src"}, {Source: dir, Target: "/work/out"}},
		Cmd: []string{"sh", "-c", `
			echo a > /src/a && echo b > /work/out/b && echo MOUNTS-OK
			echo c > /work/c && echo WROTE-ABOVE
			dd if=/dev/zero of=/tmp/big bs=1M count=16 2>/dev/null || echo TMP-IS-LIMITED
			cat /proc/self/mountinfo`}})
	for _, want := range []string{"MOUNTS-OK\n", "TMP-IS-LIMITED\n"} {
		if !strings.Contains(out.Stdout, want) {
			t.Errorf("no %q in stdout; stderr %q", want, out.Stderr)
		}
	}
	if strings.Contains(out.Stdout, "WROTE-ABOVE") {
		t.Error("the program wrote to a volume above a mount")
	}
	for _, f := range []string{"a", "b"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("file written to a mount: %v", err)
		}
	}
	assertVolumesRemoved(t, out.Stdout)
}

// A service (the replay helper) gets the same treatment.
func TestStartServiceImageVolumesAreReadOnly(t *testing.T) {
	t.Parallel()
	image := volumeImage(t, "/data")
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	sv, err := Start(ctx, Spec{Image: image, User: "65534:65534", ReadOnlyRoot: true,
		Mounts: []Mount{{Source: dir, Target: "/out"}},
		Cmd:    []string{"sh", "-c", "echo x > /data/new && echo WROTE > /out/wrote; cat /proc/self/mountinfo > /out/mounts; echo READY; sleep 60"},
	}, "READY", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	sv.Stop()
	if _, err := os.Stat(filepath.Join(dir, "wrote")); err == nil {
		t.Error("the service wrote to a volume of the image")
	}
	mounts, err := os.ReadFile(filepath.Join(dir, "mounts"))
	if err != nil {
		t.Fatal(err)
	}
	assertVolumesRemoved(t, string(mounts))
}

func TestCoverVolumes(t *testing.T) {
	dir := t.TempDir()
	s := Spec{Image: "gcc:15", Cmd: []string{"true"}, ReadOnlyRoot: true,
		Mounts:  []Mount{{Source: dir, Target: "/src/"}, {Source: dir, Target: "/work/out"}},
		volumes: []string{"/data", "/src", "/tmp", "/work", "/workshop"},
	}
	readOnly, hidden := coverVolumes(s)
	if want := []string{"/data", "/workshop"}; !slices.Equal(readOnly, want) {
		t.Errorf("read-only = %v, want %v", readOnly, want)
	}
	if want := []string{"/work"}; !slices.Equal(hidden, want) {
		t.Errorf("hidden = %v, want %v", hidden, want)
	}

	// Both ways of creating a container carry them.
	args, err := createArgs(s, "n", "runc")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"--mount=type=volume,destination=/data,readonly",
		"--mount=type=volume,destination=/workshop,readonly",
		"--tmpfs=/work:rw,nosuid,nodev,mode=0555,size=64k",
	} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %s in %v", want, args)
		}
	}
	cfg, err := createConfig(s, "runc")
	if err != nil {
		t.Fatal(err)
	}
	if want := []volumeMount{{"volume", "/data", true}, {"volume", "/workshop", true}}; !slices.Equal(cfg.HostConfig.Mounts, want) {
		t.Errorf("Mounts = %+v, want %+v", cfg.HostConfig.Mounts, want)
	}
	if got := cfg.HostConfig.Tmpfs["/work"]; got != "rw,nosuid,nodev,mode=0555,size=64k" {
		t.Errorf("tmpfs of /work = %q", got)
	}
	if got := cfg.HostConfig.Tmpfs["/tmp"]; got != "rw,nosuid,nodev,size=64m" {
		t.Errorf("tmpfs of /tmp = %q", got)
	}
}

// A VOLUME that cannot be covered must stop the run, not be ignored.
func TestImageVolumesRefusesWhatItCannotCover(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"data", "/a,b"} {
		image := volumeImage(t, v)
		_, err := Run(context.Background(), Spec{Image: image, ReadOnlyRoot: true, Cmd: []string{"true"}})
		if err == nil || !strings.Contains(err.Error(), "declares VOLUME") {
			t.Errorf("VOLUME %q: err = %v, want it refused", v, err)
		}
	}
	// Without a read-only root the image's volumes are left alone.
	image := volumeImage(t, "/data")
	out := run(t, Spec{Image: image, User: "65534:65534", Cmd: []string{"sh", "-c", "echo x > /data/new && echo WROTE; cat /proc/self/mountinfo"}})
	if !strings.HasPrefix(out.Stdout, "WROTE\n") {
		t.Errorf("stdout = %q, stderr = %q", out.Stdout, out.Stderr)
	}
	assertVolumesRemoved(t, out.Stdout)
}
