package shigoto

import (
	"fmt"
	"os"

	"github.com/knadh/koanf/v2"
	"github.com/mdouchement/shigoto/pkg/io"
	"github.com/mdouchement/shigoto/pkg/runner"
	"github.com/mdouchement/shigoto/pkg/templater"
	"github.com/mdouchement/upathex"
	"github.com/robfig/cron/v3"
)

type (
	// A Baito (aka Arubaito from German Arbeit) is a task/job that will be runned at a scheduled time.
	Baito struct {
		FieldName        string
		FieldSchedule    Schedule
		FieldWorkdir     string
		FieldLogsFile    io.WriteSyncer
		FieldVariables   map[string]string
		FieldEnvironment map[string]string
		FieldCommands    []runner.Runner
		rotation         *logRotation
	}

	// A Schedule describes a job's duty cycle.
	Schedule cron.Schedule

	schedule struct {
		Schedule
		raw string
	}
)

func (s *schedule) String() string {
	return s.raw
}

// Name returns the name.
func (b *Baito) Name() string {
	return b.FieldName
}

// Schedule returns the schedule.
func (b *Baito) Schedule() Schedule {
	return b.FieldSchedule
}

// Workdir returns the working directory.
func (b *Baito) Workdir() string {
	return b.FieldWorkdir
}

// LogsFile returns the logs file where stdout/stderr are redirected.
func (b *Baito) LogsFile() io.WriteSyncer {
	return b.FieldLogsFile
}

// Variables returns the variables.
func (b *Baito) Variables() map[string]string {
	return b.FieldVariables
}

// Environment returns the environment variables.
func (b *Baito) Environment() map[string]string {
	return b.FieldEnvironment
}

// Commands returns the commands to be executed.
func (b *Baito) Commands() []runner.Runner {
	return b.FieldCommands
}

// ExpandEnv replaces ${var} or $var in the string according to the values
// of the current environment variables. References to undefined
// variables left as there are.
func (b *Baito) ExpandEnv(str string) string {
	str = upathex.ExpandEnvWithCustom(str, b.FieldEnvironment)
	return os.ExpandEnv(str)
}

// ExpandVariables replace templatized variables by their values.
func (b *Baito) ExpandVariables(str string) string {
	return templater.New(b).Replace(str)
}

// ExpandTilde replaces the tilde prefix of a path by the current user home directory.
// It also replaces `~mdouchement/' by the mdouchement home directory.
func (b *Baito) ExpandTilde(str string) (string, error) {
	return upathex.ExpandTilde(str)
}

// ExpandAll replace templatized variables and environment variables by their values.
// It does not include ExpandTilde because it's used only for specific values.
func (b *Baito) ExpandAll(str string) string {
	s := b.ExpandVariables(str)
	return b.ExpandEnv(s)
}

func loadBaito(konf *koanf.Koanf, name string) (*Baito, error) {
	baito := &Baito{
		FieldName: name,
	}

	baito.loadVariables(konf)
	baito.loadEnvironment(konf)
	baito.loadWorkdir(konf)

	if err := baito.loadSchedule(konf); err != nil {
		return nil, err
	}

	var err error
	baito.rotation, err = loadLogRotation(konf, entrypoint+"."+name+".logrotate")
	if err != nil {
		return nil, err
	}

	if err := baito.loadLogsFile(konf); err != nil {
		return nil, err
	}

	if err := baito.loadCommands(konf); err != nil {
		return nil, err
	}

	return baito, nil
}

func (b *Baito) loadVariables(konf *koanf.Koanf) {
	b.FieldVariables = konf.StringMap(globalvariables)

	path := fmt.Sprintf("%s.%s.variables", entrypoint, b.FieldName)
	if !konf.Exists(path) {
		return
	}

	for k, v := range konf.StringMap(path) {
		b.FieldVariables[k] = b.ExpandVariables(v)
	}
}

func (b *Baito) loadEnvironment(konf *koanf.Koanf) {
	b.FieldEnvironment = konf.StringMap(globalenv)

	path := fmt.Sprintf("%s.%s.environment", entrypoint, b.FieldName)
	if !konf.Exists(path) {
		return
	}

	for k, v := range konf.StringMap(path) {
		b.FieldEnvironment[k] = b.ExpandAll(v)
	}
}

func (b *Baito) loadWorkdir(konf *koanf.Koanf) (err error) {
	path := fmt.Sprintf("%s.%s.workdir", entrypoint, b.FieldName)
	b.FieldWorkdir = b.ExpandAll(konf.String(path))
	b.FieldWorkdir, err = b.ExpandTilde(b.FieldWorkdir)
	return err
}

func (b *Baito) loadSchedule(konf *koanf.Koanf) error {
	path := fmt.Sprintf("%s.%s.schedule", entrypoint, b.FieldName)
	if !konf.Exists(path) {
		return fmt.Errorf("%s: missing schedule", path)
	}

	s := &schedule{
		raw: konf.String(path),
	}
	b.FieldSchedule = s

	var err error
	s.Schedule, err = cron.ParseStandard(s.raw)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	return nil
}

func (b *Baito) loadLogsFile(konf *koanf.Koanf) (err error) {
	path := fmt.Sprintf("%s.%s.logs_file", entrypoint, b.FieldName)

	logfile := konf.String(path)
	if logfile == "" {
		return nil
	}
	logfile = b.ExpandAll(logfile)
	logfile, err = b.ExpandTilde(logfile)
	if err != nil {
		return err
	}

	b.FieldLogsFile, err = b.OpenLogFile(logfile)
	if err != nil {
		return fmt.Errorf("could not create logs redirection file: %w", err)
	}

	return nil
}

func (b *Baito) loadCommands(konf *koanf.Koanf) error {
	path := fmt.Sprintf("%s.%s.commands", entrypoint, b.FieldName)
	if !konf.Exists(path) {
		return fmt.Errorf("%s: missing commands", path)
	}

	sl, ok := konf.Get(path).([]any)
	if !ok {
		return fmt.Errorf("%s: expected commands to be an array", path)
	}

	templater := templater.New(b)
	for i, command := range sl {
		var err error
		var c runner.Runner

		switch v := command.(type) {
		case string:
			v = templater.Replace(v)
			c, err = runner.Lookup(b, map[string]any{"exec": v})
		case map[string]any:
			v = templater.ReplaceMapI(v)
			c, err = runner.Lookup(b, v)
		default:
			return fmt.Errorf("%s: invalid command format", path)
		}

		if err != nil {
			return fmt.Errorf("%s[%d]: load: %w", path, i, err)
		}
		b.FieldCommands = append(b.FieldCommands, c)
	}

	return templater.Err()
}
