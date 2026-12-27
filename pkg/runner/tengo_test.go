package runner_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/mdouchement/logger"
	"github.com/mdouchement/shigoto/pkg/runner"
	"github.com/mdouchement/shigoto/pkg/shigoto"
)

func TestTengoGetenv(t *testing.T) {
	t.Setenv("SHIGOTO_TEST_JOB", "host")
	t.Setenv("SHIGOTO_TEST_EMPTY", "nonempty")
	t.Setenv("SHIGOTO_TEST_HOST", "inherited")

	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := &shigoto.Baito{
				FieldName: name,
				FieldEnvironment: map[string]string{
					"SHIGOTO_TEST_JOB":   name,
					"SHIGOTO_TEST_EMPTY": "",
				},
			}
			out := filepath.Join(t.TempDir(), "result")
			src := fmt.Sprintf(`
				os := import("os")
				job := os.getenv("SHIGOTO_TEST_JOB")
				empty := os.getenv("SHIGOTO_TEST_EMPTY")
				host := os.getenv("SHIGOTO_TEST_HOST")
				os.write_file(%q, job + "|" + empty + "|" + host)
			`, out)
			r, err := runner.Lookup(ctx, map[string]any{"tengo": src})
			if err != nil {
				t.Fatal(err)
			}
			r.AttachLogger(logger.NewNullLogger())
			r.Run()
			if err := r.Error(); err != nil {
				t.Fatal(err)
			}

			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if want := name + "||inherited"; string(got) != want {
				t.Errorf("script received %q, want %q", got, want)
			}
			if got := os.Getenv("SHIGOTO_TEST_JOB"); got != "host" {
				t.Errorf("process environment changed to %q", got)
			}
		})
	}
}
