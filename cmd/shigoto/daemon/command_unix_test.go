//go:build unix

package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestDaemonSignalNotifySIGHUP(t *testing.T) {
	baseDir := t.TempDir()
	jobsDir := filepath.Join(baseDir, "jobs")
	if err := os.MkdirAll(jobsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sockPath := filepath.Join(baseDir, "shigoto.sock")
	cfgPath := filepath.Join(baseDir, "shigoto.toml")
	out1 := filepath.Join(baseDir, "out1")
	out2 := filepath.Join(baseDir, "out2")

	writeTestFile(t, cfgPath, fmt.Sprintf("directory = %q\nsocket = %q\n", jobsDir, sockPath))
	writeTestFile(t, filepath.Join(jobsDir, "job.yml"), tengoJobYAML("job", out1, "before"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- run(ctx, cfgPath, nil)
	}()

	waitForFile(t, out1, "before", 5*time.Second)

	writeTestFile(t, filepath.Join(jobsDir, "job.yml"), tengoJobYAML("job", out2, "after"))
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatalf("failed to send SIGHUP: %v", err)
	}
	waitForFile(t, out2, "after", 5*time.Second)

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("daemon returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for daemon shutdown")
	}
}
