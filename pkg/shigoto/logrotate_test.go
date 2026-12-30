package shigoto_test

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mdouchement/logger"
	"github.com/mdouchement/shigoto/pkg/runner"
	"github.com/mdouchement/shigoto/pkg/shigoto"
)

const oneMiB = 1 << 20

func job(t *testing.T, dir, options, commands string) (*shigoto.Shigoto, error) {
	t.Helper()
	p := filepath.Join(dir, "job.yml")
	config := "shigoto:\n  job:\n    schedule: '@every 1h'\n" + options + "    commands:\n" + commands
	if err := os.WriteFile(p, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return shigoto.Load(p)
}

func run(t *testing.T, job shigoto.Baito) {
	t.Helper()
	r := runner.Chain(job.Commands()...)
	r.AttachLogger(logger.NewNullLogger())
	r.Run()
	if err := r.Error(); err != nil {
		t.Fatal(err)
	}
}

func TestRotateJobLogAndRunnerRedirects(t *testing.T) {
	for _, kind := range []string{"exec", "sh"} {
		for _, dest := range []string{"logs_file", "redirect"} {
			t.Run(kind+"/"+dest, func(t *testing.T) {
				dir := t.TempDir()
				log := filepath.Join(dir, "out.log")
				opt := "    logrotate:\n      size: 1M\n      rotate: 2\n      compress: true\n"
				cmd := fmt.Sprintf("      - %s: echo marker\n", kind)
				if dest == "logs_file" {
					opt += fmt.Sprintf("    logs_file: %q\n", log)
				} else {
					cmd += fmt.Sprintf("        redirect: %q\n", log)
				}
				j, err := job(t, dir, opt, cmd)
				if err != nil {
					t.Fatal(err)
				}
				// The active file already exists when the next scheduled run starts.
				for i := 1; i <= 3; i++ {
					fill := bytes.Repeat([]byte{byte('0' + i)}, oneMiB)
					if err := os.WriteFile(log, fill, 0o600); err != nil {
						t.Fatal(err)
					}
					run(t, j.Baito["job"])
					if b, err := os.ReadFile(log); err != nil || string(b) != "marker\n" {
						t.Fatalf("active file after run %d: bytes=%d, err=%v", i, len(b), err)
					}
				}
				archives, err := filepath.Glob(filepath.Join(dir, "*.gz"))
				if err != nil || len(archives) != 2 {
					t.Fatalf("archives=%v, err=%v", archives, err)
				}
				found := map[byte]bool{}
				for _, name := range archives {
					data, err := os.ReadFile(name)
					if err != nil {
						t.Fatal(err)
					}
					gz, err := gzip.NewReader(bytes.NewReader(data))
					if err != nil {
						t.Fatal(err)
					}
					b, err := io.ReadAll(gz)
					if err != nil || len(b) != oneMiB || !bytes.Equal(b, bytes.Repeat(b[:1], oneMiB)) {
						t.Fatalf("%s: bad archive (%d bytes), err=%v", name, len(b), err)
					}
					if err := gz.Close(); err != nil {
						t.Fatal(err)
					}
					found[b[0]] = true
				}
				if !found['2'] || !found['3'] {
					t.Fatalf("wrong generations kept: %v", found)
				}
			})
		}
	}
}

func TestAppendWithoutRotation(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "out.log")
	if err := os.WriteFile(log, bytes.Repeat([]byte("x"), oneMiB), 0o600); err != nil {
		t.Fatal(err)
	}
	j, err := job(t, dir, fmt.Sprintf("    logs_file: %q\n", log), "      - sh: echo marker\n")
	if err != nil {
		t.Fatal(err)
	}
	run(t, j.Baito["job"])
	got, err := os.ReadFile(log)
	if err != nil || len(got) != oneMiB+len("marker\n") || !bytes.HasSuffix(got, []byte("marker\n")) {
		t.Fatalf("unrotated file: bytes=%d, err=%v", len(got), err)
	}
}

func TestInvalidRotation(t *testing.T) {
	for _, fields := range []string{"size: -1M\n      rotate: 2", "size: 1M\n      rotate: 0", "size: 1M\n      rotate: 2\n      compress: 'yes'"} {
		_, err := job(t, t.TempDir(), "    logrotate:\n      "+fields+"\n", "      - sh: echo marker\n")
		if err == nil || !strings.Contains(err.Error(), ".logrotate.") {
			t.Errorf("invalid settings %q: %v", fields, err)
		}
	}
}

func TestLargeSingleWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.log")
	j, err := job(t, dir, fmt.Sprintf("    logs_file: %q\n    logrotate: {size: 1M, rotate: 2}\n", path), "      - sh: echo unused\n")
	if err != nil {
		t.Fatal(err)
	}
	b := j.Baito["job"]
	w := b.LogsFile()
	payload := append(bytes.Repeat([]byte("a"), oneMiB), 'b')
	if n, err := w.Write(payload); err != nil || n != len(payload) {
		t.Fatalf("write = %d, %v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "b" {
		t.Fatalf("active log: %d bytes, %v", len(got), err)
	}
	names, err := filepath.Glob(filepath.Join(dir, "out-*.log"))
	if err != nil || len(names) != 1 {
		t.Fatalf("plain backups = %v, %v", names, err)
	}
	got, err = os.ReadFile(names[0])
	if err != nil || !bytes.Equal(got, payload[:oneMiB]) {
		t.Fatalf("archived log: %d bytes, %v", len(got), err)
	}
}

func TestRotationWithoutFile(t *testing.T) {
	dir := t.TempDir()
	j, err := job(t, dir, "    logrotate: {size: 1M, rotate: 2}\n", "      - sh: echo marker\n")
	if err != nil {
		t.Fatal(err)
	}
	b := j.Baito["job"]
	if b.LogsFile() != nil {
		t.Fatal("rotation selected a file for a stdout-only job")
	}
	if _, err := b.OpenLogFile(dir); err == nil {
		t.Fatal("expected a non-regular log destination to be rejected")
	}
}
