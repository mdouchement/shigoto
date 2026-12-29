package daemon

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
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
			if cfg == "" {
				var err error
				cfg, err = config.Lookup(config.Filenames...)
				if err != nil {
					if err == os.ErrNotExist {
						return errors.New("no configuration found from the default pathes")
					}
					return err
				}
			}

			konf := koanf.New(".")
			if err := konf.Load(file.Provider(cfg), toml.Parser()); err != nil {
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

			ctx, cancel := signal.NotifyContext(c.Context(), os.Interrupt)
			defer cancel()
			hup := make(chan os.Signal, 1)
			signal.Notify(hup, syscall.SIGHUP)
			defer signal.Stop(hup)

			directory := filepath.Join(konf.String("directory"))
			if err := cron.Load(directory, pool, log); err != nil {
				return err
			}
			pool.Start()
			defer pool.Stop()

			reload := func() []byte {
				log.Info("Reloading daemon")
				if err := cron.Load(directory, pool, log); err != nil {
					log.WithError(err).Error("Failed to reload")
					return []byte(err.Error())
				}
				log.Info("Reloaded")
				return []byte("OK")
			}

			sock := socket.New(konf.String("socket"))
			if err := sock.Listen(); err != nil {
				return err
			}
			defer sock.Close()
			requests := make(chan chan []byte)
			listenErr := make(chan error, 1)
			go func() {
				listenErr <- sock.Serve(func(event []byte) []byte {
					if !bytes.Equal(event, socket.SignalReload) {
						return []byte("Unsupported signal")
					}
					reply := make(chan []byte)
					select {
					case requests <- reply:
						return <-reply
					case <-ctx.Done():
						return []byte("Daemon stopping")
					}
				})
			}()

			// Handle both reload paths in order so they cannot modify the pool concurrently.
			for {
				select {
				case <-ctx.Done():
					return nil
				case err := <-listenErr:
					return err
				case <-hup:
					reload()
				case reply := <-requests:
					reply <- reload()
				}
			}
		},
	}

	cfg string
)
