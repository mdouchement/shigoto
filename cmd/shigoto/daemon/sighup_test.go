//go:build unix

package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSIGHUPReloadsJobs(t *testing.T) {
	// Run the real command in a child so SIGHUP can never terminate the test runner.
	if conf := os.Getenv("SHIGOTO_TEST_DAEMON_CONFIG"); conf != "" {
		Command.SetArgs([]string{"--config", conf})
		if err := Command.Execute(); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	conf := filepath.Join(dir, "daemon.toml")
	sock := filepath.Join(dir, "ctl.sock")
	if err := os.WriteFile(conf, []byte(fmt.Sprintf("directory = %q\nsocket = %q\n", dir, sock)), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSIGHUPReloadsJobs$")
	cmd.Env = append(os.Environ(), "SHIGOTO_TEST_DAEMON_CONFIG="+conf)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	waitForFile := func(path string) {
		t.Helper()
		for {
			if _, err := os.Stat(path); err == nil {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v", path, ctx.Err())
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	waitForFile(sock)
	marker := filepath.Join(dir, "ran")
	job := fmt.Sprintf("shigoto:\n  test:\n    schedule: '@every 1s'\n    workdir: %q\n    commands:\n      - touch ran\n", dir)
	if err := os.WriteFile(filepath.Join(dir, "test.yml"), []byte(job), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	waitForFile(marker)

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
