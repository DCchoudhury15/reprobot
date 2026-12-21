package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerSignLaterFlags(t *testing.T) {
	// Fails before the database is opened, so the URL is never used.
	stderr := captureStderr(t, func() {
		code := workerCmd([]string{"--db", "postgres://x", "--data", t.TempDir(), "--projects", t.TempDir(),
			"--sign-key", filepath.Join(t.TempDir(), "signing.key"), "--sign-later"})
		if code != 2 {
			t.Errorf("exit %d, want 2", code)
		}
	})
	if !strings.Contains(stderr, "--sign-key and --sign-later do not go together") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestSignerFlags(t *testing.T) {
	stderr := captureStderr(t, func() {
		if code := signerCmd([]string{"--db", "postgres://x"}); code != 2 {
			t.Errorf("without --sign-key: exit %d, want 2", code)
		}
	})
	if !strings.Contains(stderr, "sign-key") {
		t.Errorf("stderr = %q, want it to name --sign-key", stderr)
	}
	// A key that cannot be read stops the signer before the database is
	// opened.
	stderr = captureStderr(t, func() {
		code := signerCmd([]string{"--db", "postgres://x", "--sign-key", filepath.Join(t.TempDir(), "missing.key")})
		if code != 1 {
			t.Errorf("missing key: exit %d, want 1", code)
		}
	})
	if !strings.Contains(stderr, "reprobot signer:") {
		t.Errorf("stderr = %q", stderr)
	}
}
