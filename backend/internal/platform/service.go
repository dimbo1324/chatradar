package platform

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	// reloadEvery is how often server.toml is looked at for a changed [logging] section.
	reloadEvery = 15 * time.Second
	// Grace is how long a task has to stop.
	Grace = 20 * time.Second
)

// Version is set at build time with -ldflags.
var Version = "dev"

// LoggingConfig is [logging] of server.toml.
type LoggingConfig struct {
	Level    Level            `toml:"level"`
	Starts   bool             `toml:"starts"`
	Services map[string]Level `toml:"services"`
	Areas    map[string]Level `toml:"areas"`
}

// DefaultLogging is what an absent section means.
func DefaultLogging() LoggingConfig { return LoggingConfig{Level: LevelInfo} }

// LevelFor is the level of one service.
func (c LoggingConfig) LevelFor(service string) Level {
	if level, ok := c.Services[service]; ok {
		return level
	}

	return c.Level
}

// Run is the whole of a service's main: it logs from the first moment, follows the log
// settings while working, stops on SIGTERM or Ctrl-C and says how it ended.
func Run(service string, work func(context.Context) error) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	path := DataPathsFromEnv().ServerTOML()
	config, ok := readLogging(path)
	if !ok {
		config = DefaultLogging()
	}
	defaultLogger = newLogger(service, os.Stdout)
	defaultLogger.apply(config)
	Info(ctx, "platform", "starting", F("version", Version), F("log_level", config.Level.String()),
		F("go", runtime.Version()))

	following, endFollowing := context.WithCancel(ctx)
	defer endFollowing()
	go follow(following, path, config)

	err := work(ctx)
	if err != nil && !errors.Is(err, context.Canceled) {
		Error(context.Background(), "platform", "stopped by an error", F("error", err))

		return err
	}
	Info(context.Background(), "platform", "stopped")

	return nil
}

func follow(ctx context.Context, path string, applied LoggingConfig) {
	ticker := time.NewTicker(reloadEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		wanted, ok := readLogging(path)
		if !ok || sameLogging(wanted, applied) {
			continue
		}
		applied = wanted
		defaultLogger.apply(wanted)
		Info(ctx, "platform", "log settings applied", F("log_level", wanted.Level.String()))
	}
}

func sameLogging(a, b LoggingConfig) bool {
	equal := func(x, y map[string]Level) bool {
		if len(x) != len(y) {
			return false
		}
		for key, value := range x {
			if other, ok := y[key]; !ok || other != value {
				return false
			}
		}

		return true
	}

	return a.Level == b.Level && a.Starts == b.Starts &&
		equal(a.Services, b.Services) && equal(a.Areas, b.Areas)
}

// readLogging reads only [logging]: a mistake elsewhere in the file must not silence the log
// that would report it. A file that does not parse changes nothing.
func readLogging(path string) (LoggingConfig, bool) {
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultLogging(), true
	}
	if err != nil {
		return LoggingConfig{}, false
	}
	section := struct {
		Logging LoggingConfig `toml:"logging"`
	}{DefaultLogging()}
	if _, err := toml.Decode(string(text), &section); err != nil {
		return LoggingConfig{}, false
	}
	config := section.Logging
	if unknown := unknownAreas(config); len(unknown) > 0 {
		Warn(context.Background(), "platform", "unknown log areas are ignored",
			F("areas", strings.Join(unknown, ", ")))
	}

	return config, true
}

var logAreas = []string{"bus", "db", "digest", "gpu", "http", "llm", "privacy", "search", "telegram", "tools"}

func unknownAreas(config LoggingConfig) []string {
	var unknown []string
	for area := range config.Areas {
		if !slices.Contains(logAreas, area) {
			unknown = append(unknown, area)
		}
	}
	slices.Sort(unknown)

	return unknown
}
