package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mdouchement/shigoto/internal/socket"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func tengoJobYAML(name, outPath, content string) string {
	return fmt.Sprintf(`shigoto:
  %s:
    schedule: "@every 1s"
    commands:
      - tengo: |
          os := import("os")
          os.write_file(%q, %q)
`, name, outPath, content)
}

func waitForFile(t *testing.T, path, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && string(data) == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	data, err := os.ReadFile(path)
	t.Fatalf("timed out waiting for %s == %q (got %q, err=%v)", path, want, string(data), err)
}

func waitForSocket(t *testing.T, sockPath string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sockPath); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for socket %s", sockPath)
}

func TestDaemonReloadOnSIGHUP(t *testing.T) {
	baseDir := t.TempDir()
	dir1 := filepath.Join(baseDir, "dir1")
	dir2 := filepath.Join(baseDir, "dir2")
	if err := os.MkdirAll(dir1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir2, 0o755); err != nil {
		t.Fatal(err)
	}

	sockPath := filepath.Join(baseDir, "shigoto.sock")
	cfgPath := filepath.Join(baseDir, "shigoto.toml")
	out1 := filepath.Join(baseDir, "out1")
	out2 := filepath.Join(baseDir, "out2")
	out3 := filepath.Join(baseDir, "out3")

	writeTestFile(t, cfgPath, fmt.Sprintf("directory = %q\nsocket = %q\n", dir1, sockPath))
	writeTestFile(t, filepath.Join(dir1, "job.yml"), tengoJobYAML("job1", out1, "v1"))

	sigCh := make(chan os.Signal, 4)
	errCh := make(chan error, 1)
	go func() {
		errCh <- run(context.Background(), cfgPath, sigCh)
	}()

	waitForFile(t, out1, "v1", 5*time.Second)

	// Update job.yml and reload via SIGHUP.
	writeTestFile(t, filepath.Join(dir1, "job.yml"), tengoJobYAML("job1", out2, "v2"))
	sigCh <- syscall.SIGHUP
	waitForFile(t, out2, "v2", 5*time.Second)

	// Write invalid shigoto.toml and send SIGHUP: daemon must stay alive and keep running existing job.
	writeTestFile(t, cfgPath, "directory = [invalid\n")
	sigCh <- syscall.SIGHUP
	if err := os.Remove(out2); err != nil {
		t.Fatal(err)
	}
	waitForFile(t, out2, "v2", 5*time.Second)

	// Point shigoto.toml to dir2 with a new job and reload via SIGHUP.
	writeTestFile(t, filepath.Join(dir2, "job2.yml"), tengoJobYAML("job2", out3, "v3"))
	writeTestFile(t, cfgPath, fmt.Sprintf("directory = %q\nsocket = %q\n", dir2, sockPath))
	sigCh <- syscall.SIGHUP
	waitForFile(t, out3, "v3", 5*time.Second)

	// Write invalid YAML in dir2 and send SIGHUP: existing job must keep running.
	writeTestFile(t, filepath.Join(dir2, "broken.yml"), "shigoto:\n  bad:\n    schedule: [invalid\n")
	sigCh <- syscall.SIGHUP
	if err := os.Remove(out3); err != nil {
		t.Fatal(err)
	}
	waitForFile(t, out3, "v3", 5*time.Second)

	// Graceful shutdown on SIGTERM.
	sigCh <- syscall.SIGTERM
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("daemon returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for daemon shutdown")
	}
}

func TestDaemonConcurrentSIGHUPAndSocketReload(t *testing.T) {
	baseDir := t.TempDir()
	jobsDir := filepath.Join(baseDir, "jobs")
	if err := os.MkdirAll(jobsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sockPath := filepath.Join(baseDir, "shigoto.sock")
	cfgPath := filepath.Join(baseDir, "shigoto.toml")
	outPath := filepath.Join(baseDir, "out")

	writeTestFile(t, cfgPath, fmt.Sprintf("directory = %q\nsocket = %q\n", jobsDir, sockPath))
	writeTestFile(t, filepath.Join(jobsDir, "job.yml"), tengoJobYAML("job", outPath, "ok"))

	sigCh := make(chan os.Signal, 8)
	errCh := make(chan error, 1)
	go func() {
		errCh <- run(context.Background(), cfgPath, sigCh)
	}()

	waitForSocket(t, sockPath, 5*time.Second)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 5 {
			sigCh <- syscall.SIGHUP
			time.Sleep(10 * time.Millisecond)
		}
	}()
	go func() {
		defer wg.Done()
		sock := socket.New(sockPath)
		for range 5 {
			payload, err := sock.Request(socket.SignalReload)
			if err != nil {
				t.Errorf("socket reload failed: %v", err)
				return
			}
			if string(payload) != "OK" {
				t.Errorf("socket reload returned %q, want OK", string(payload))
				return
			}
		}
	}()
	wg.Wait()

	sigCh <- os.Interrupt
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("daemon returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for daemon shutdown")
	}
}
