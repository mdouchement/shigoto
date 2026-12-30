package shigoto

import (
	"errors"
	"fmt"
	stdio "io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/DeRuina/timberjack"
	"github.com/knadh/koanf/v2"
	"github.com/mdouchement/shigoto/pkg/io"
)

const mebibyte = 1 << 20

type logRotation struct {
	size, keep int
	compress   bool
	mu         sync.Mutex
	files      map[string]*rollingFile
}

func loadLogRotation(k *koanf.Koanf, path string) (*logRotation, error) {
	if !k.Exists(path) {
		return nil, nil
	}
	s := strings.ToUpper(strings.TrimSpace(k.String(path + ".size")))
	for _, suffix := range []string{"MIB", "MB", "M"} {
		if v, ok := strings.CutSuffix(s, suffix); ok {
			s = strings.TrimSpace(v)
			break
		}
	}
	size, err := strconv.Atoi(s)
	if err != nil || size < 1 || int64(size) > math.MaxInt64/mebibyte {
		return nil, fmt.Errorf("%s.size: expected a positive whole number of MiB, e.g. 10M", path)
	}
	keep, err := strconv.Atoi(k.String(path + ".rotate"))
	if err != nil || keep < 1 {
		return nil, fmt.Errorf("%s.rotate: expected a positive backup count", path)
	}
	compress, ok := k.Get(path + ".compress").(bool)
	if k.Exists(path+".compress") && !ok {
		return nil, fmt.Errorf("%s.compress: expected a boolean", path)
	}
	return &logRotation{size: size, keep: keep, compress: compress, files: make(map[string]*rollingFile)}, nil
}

// OpenLogFile opens a job log or runner redirect, respecting the job's rotation policy.
func (b *Baito) OpenLogFile(path string) (io.WriteSyncer, error) {
	r := b.rotation
	if r == nil {
		return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if w, ok := r.files[path]; ok {
		return w, nil
	}
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("logrotate requires a regular file: %s", path)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// Preserve validation at configuration load (including creation permissions).
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	w := &rollingFile{path: path, policy: r}
	r.files[path] = w
	return w, nil
}

type rollingFile struct {
	mu     sync.Mutex
	path   string
	policy *logRotation
	log    *timberjack.Logger
}

func (w *rollingFile) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.log == nil {
		w.log = &timberjack.Logger{Filename: w.path, MaxSize: w.policy.size, MaxBackups: w.policy.keep, Compress: w.policy.compress}
	}
	// A single large command write can exceed one backup's capacity.
	var written int
	for len(p) > 0 {
		chunk := p[:min(len(p), 32*1024)]
		n, err := w.log.Write(chunk)
		written += n
		if err != nil {
			return written, err
		}
		if n != len(chunk) {
			return written, stdio.ErrShortWrite
		}
		p = p[n:]
	}
	return written, nil
}

func (w *rollingFile) Close() error { return w.Sync() }

func (w *rollingFile) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.log == nil {
		return nil
	}
	// Runners sync at command boundaries. Wait for compression and pruning before
	// a one-shot CLI exits; the next scheduled run gets a fresh writer.
	err := errors.Join(w.log.Sync(), w.log.Close())
	w.log = nil
	return err
}
