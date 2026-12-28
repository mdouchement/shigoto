package cron_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mdouchement/logger"
	"github.com/mdouchement/shigoto/internal/cron"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadReloadAndRemove(t *testing.T) {
	dir := t.TempDir()
	log := logger.NewNullLogger()
	pool := cron.New(log)
	defer pool.Stop()

	jobA := `shigoto:
  task_a:
    schedule: "@every 1h"
    commands:
      - echo a1
`
	jobB := `shigoto:
  task_b:
    schedule: "@every 1h"
    commands:
      - echo b1
`
	writeFile(t, filepath.Join(dir, "a.yml"), jobA)
	writeFile(t, filepath.Join(dir, "b.yml"), jobB)

	if err := cron.Load(dir, pool, log); err != nil {
		t.Fatalf("initial load failed: %v", err)
	}

	origA := pool.Get("a.yml")
	origB := pool.Get("b.yml")
	if origA == nil || origB == nil {
		t.Fatalf("expected a.yml and b.yml to be registered, got a=%v b=%v", origA, origB)
	}

	// Modify a.yml only; b.yml should remain untouched.
	jobAUpdated := `shigoto:
  task_a:
    schedule: "@every 2h"
    commands:
      - echo a2
`
	writeFile(t, filepath.Join(dir, "a.yml"), jobAUpdated)

	if err := cron.Load(dir, pool, log); err != nil {
		t.Fatalf("reload failed: %v", err)
	}

	gotA := pool.Get("a.yml")
	gotB := pool.Get("b.yml")
	if gotA == origA || gotA.Same(origA) {
		t.Fatal("expected a.yml to be reloaded")
	}
	if gotB != origB {
		t.Fatal("expected unchanged b.yml to remain untouched")
	}

	// Introduce an invalid YAML file alongside a valid change to b.yml.
	// Reload must fail without mutating existing jobs.
	writeFile(t, filepath.Join(dir, "b.yml"), `shigoto:
  task_b:
    schedule: "@every 3h"
    commands:
      - echo b2
`)
	writeFile(t, filepath.Join(dir, "broken.yml"), "shigoto:\n  bad:\n    schedule: [invalid\n")

	if err := cron.Load(dir, pool, log); err == nil {
		t.Fatal("expected error for invalid YAML file")
	}
	if pool.Get("a.yml") != gotA {
		t.Fatal("expected a.yml to stay unchanged after failed reload")
	}
	if pool.Get("b.yml") != origB {
		t.Fatal("expected b.yml to stay unchanged after failed reload")
	}

	// Fix broken file by removing it and also delete a.yml.
	if err := os.Remove(filepath.Join(dir, "broken.yml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "a.yml")); err != nil {
		t.Fatal(err)
	}

	if err := cron.Load(dir, pool, log); err != nil {
		t.Fatalf("reload after removal failed: %v", err)
	}
	if pool.Get("a.yml") != nil {
		t.Fatal("expected deleted a.yml to be removed from pool")
	}
	if pool.Get("b.yml") == origB {
		t.Fatal("expected b.yml to be reloaded")
	}

	// Empty b.yml should stop and remove it from pool.
	writeFile(t, filepath.Join(dir, "b.yml"), "shigoto: {}\n")
	if err := cron.Load(dir, pool, log); err != nil {
		t.Fatalf("reload after emptying b.yml failed: %v", err)
	}
	if pool.Get("b.yml") != nil {
		t.Fatal("expected emptied b.yml to be removed from pool")
	}
}
