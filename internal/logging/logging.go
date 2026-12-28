// Package logging wires the application's slog loggers to logwriter, which
// queues records and writes them to the console and to daily log files.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/great-magician-01/logwriter"
)

// New returns a slog logger whose records are queued by logwriter and written
// as JSON lines to the console and, when logDir is not empty, to
// <logDir>/<YYYY-MM-DD>/app.log. The returned function drains the queue and
// closes the log file; it is safe to call more than once and must run before
// the process exits, because os.Exit skips deferred calls.
func New(level, logDir string, loc *time.Location) (*slog.Logger, func(), error) {
	return newLogger(level, logDir, loc, os.Stdout)
}

func newLogger(level, logDir string, loc *time.Location, console io.Writer) (*slog.Logger, func(), error) {
	lvl := parseLevel(level)
	cfg := logwriter.Config{
		Level:     writerLevel(lvl),
		Formatter: logwriter.FormatterFunc(formatJSON),
		Console:   true,
		OnError: func(err error) {
			fmt.Fprintln(os.Stderr, "foundation: log writer:", err)
		},
	}
	if console != nil {
		cfg.ConsoleWriter = console
	}
	if strings.TrimSpace(logDir) != "" {
		if err := os.MkdirAll(logDir, 0o755); err != nil {
			return nil, nil, fmt.Errorf("create log directory: %w", err)
		}
		// DirectoryByDay keeps the existing layout: one directory per day
		// holding app.log.
		cfg.File = true
		cfg.Directory = logDir
		cfg.DirectoryByDay = true
		cfg.FilePrefix = "app"
	}
	if zoneMismatch(loc) {
		fmt.Fprintf(os.Stderr, "foundation: log directory dates follow the process time zone; set TZ=%s to match the configured timezone\n", loc)
	}
	lw, err := logwriter.New(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("create log writer: %w", err)
	}
	logger := slog.New(&handler{lw: lw, level: lvl})
	slog.SetDefault(logger)
	var once sync.Once
	closeLogs := func() {
		// Background errors already reached OnError; Close only drains the
		// queue and closes the file.
		once.Do(func() { _ = lw.Close() })
	}
	return logger, closeLogs, nil
}

func parseLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// zoneMismatch reports whether loc differs from the process time zone at the
// current instant. logwriter dates its directories with the process-local
// date, so a mismatch moves the day boundary of the log files.
func zoneMismatch(loc *time.Location) bool {
	if loc == nil {
		return false
	}
	now := time.Now()
	_, localOffset := now.In(time.Local).Zone()
	_, wantOffset := now.In(loc).Zone()
	return localOffset != wantOffset
}
