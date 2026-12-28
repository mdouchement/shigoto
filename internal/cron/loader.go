package cron

import (
	"fmt"
	"path/filepath"

	"github.com/mdouchement/logger"
	"github.com/mdouchement/shigoto/pkg/shigoto"
)

// Load loads all shigoto files from the given workdir and registers it to the given pool and starts them.
// It reload already registred shigoto if a change is detected.
func Load(workdir string, pool *Pool, log logger.Logger) error {
	filenames, err := filepath.Glob(filepath.Join(workdir, "*.yml"))
	if err != nil {
		return err
	}

	loaded := make(map[string]*shigoto.Shigoto, len(filenames))
	ordered := make([]*shigoto.Shigoto, 0, len(filenames))
	for _, filename := range filenames {
		s, err := shigoto.Load(filename)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(filename), err)
		}

		if len(s.Baito) == 0 {
			continue
		}

		loaded[s.Name] = s
		ordered = append(ordered, s)
	}

	for _, name := range pool.Names() {
		if _, ok := loaded[name]; !ok {
			pool.StopShigoto(name)
		}
	}

	for _, s := range ordered {
		registred := pool.Get(s.Name)
		if registred == nil {
			pool.Register(s) // New Shigoto
			pool.StartShigoto(s.Name)
			continue
		}

		if s.Same(registred) {
			continue
		}

		// Reloading

		pool.StopShigoto(s.Name)
		pool.Register(s)
		pool.StartShigoto(s.Name)
	}

	return nil
}
