package daemon

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"

	"github.com/knadh/koanf/parsers/toml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
	"github.com/mdouchement/logger"
	"github.com/mdouchement/shigoto/internal/config"
	"github.com/mdouchement/shigoto/internal/cron"
	"github.com/mdouchement/shigoto/internal/socket"
	"github.com/spf13/cobra"
)

func init() {
	Command.Flags().StringVarP(&cfg, "config", "c", "", "Configuration file")
}

var (
	// Command launches the deamon subcommand.
	Command = &cobra.Command{
		Use:   "daemon",
		Short: "Start Shigoto service",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfgPath := cfg
			if cfgPath == "" {
				var err error
				cfgPath, err = config.Lookup(config.Filenames...)
				if err != nil {
					if err == os.ErrNotExist {
						return errors.New("no configuration found from the default pathes")
					}
					return err
				}
			}

			return run(c.Context(), cfgPath, nil)
		},
	}

	cfg string
)

func loadConfig(path string) (*koanf.Koanf, error) {
	konf := koanf.New(".")
	if err := konf.Load(file.Provider(path), toml.Parser()); err != nil {
		return nil, err
	}
	return konf, nil
}

func run(ctx context.Context, cfgPath string, sigCh <-chan os.Signal) error {
	konf, err := loadConfig(cfgPath)
	if err != nil {
		return err
	}

	l := slog.New(logger.NewSlogTextHandler(os.Stdout, &logger.SlogTextOption{
		Level:           slog.LevelInfo,
		DisableColors:   !konf.Bool("log.force_color"),
		ForceColors:     konf.Bool("log.force_color"),
		ForceFormatting: konf.Bool("log.force_formating"),
		PrefixRE:        regexp.MustCompile(`^(\[.*?\])\s`),
		FullTimestamp:   true,
		TimestampFormat: "2006-01-02 15:04:05",
	}))
	log := logger.WrapSlog(l)
	pool := cron.New(log)

	var reloadMu sync.Mutex
	reload := func() error {
		reloadMu.Lock()
		defer reloadMu.Unlock()

		log.Info("Reloading daemon")

		newKonf, err := loadConfig(cfgPath)
		if err != nil {
			log.WithError(err).Error("Fail to reloading")
			return err
		}

		if err := cron.Load(filepath.Join(newKonf.String("directory")), pool, log); err != nil {
			log.WithError(err).Error("Fail to reloading")
			return err
		}

		log.Info("Reloaded")
		return nil
	}

	//
	//

	sock := socket.New(konf.String("socket"))
	defer sock.Close()

	sockErrCh := make(chan error, 1)
	go func() {
		err := sock.Listen(func(event []byte) []byte {
			if bytes.Equal(event, socket.SignalReload) {
				if err := reload(); err != nil {
					return []byte(err.Error())
				}
				return []byte("OK")
			}
			return []byte("Unsupported signal")
		})
		if err != nil {
			sockErrCh <- err
		}
	}()

	//
	//

	if err := cron.Load(filepath.Join(konf.String("directory")), pool, log); err != nil {
		return err
	}
	pool.Start()
	defer pool.Stop()

	if sigCh == nil {
		ch := make(chan os.Signal, 2)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer signal.Stop(ch)
		sigCh = ch
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-sockErrCh:
			return err
		case sig := <-sigCh:
			if sig == syscall.SIGHUP {
				_ = reload()
				continue
			}
			return nil
		}
	}
}
