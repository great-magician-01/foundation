package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/great-magician-01/logwriter"
)

type logLine map[string]any

// decodeLines decodes newline-delimited JSON log output.
func decodeLines(t *testing.T, data []byte) []logLine {
	t.Helper()
	var lines []logLine
	for _, raw := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var line logLine
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatalf("decode log line %q: %v", raw, err)
		}
		lines = append(lines, line)
	}
	return lines
}

// withoutTime returns the line without its timestamp.
func withoutTime(line logLine) logLine {
	delete(line, "time")
	return line
}

func readLogFile(t *testing.T, dir string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, time.Now().Format("2006-01-02"), "app.log"))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	return data
}

func TestNewWritesJSONLinesToConsoleAndDailyFile(t *testing.T) {
	dir := t.TempDir()
	var console bytes.Buffer
	logger, closeLogs, err := newLogger("info", dir, time.Local, &console)
	if err != nil {
		t.Fatalf("newLogger: %v", err)
	}

	logger.Info("foundation started", "addr", ":16893", "count", 3)
	logger.Debug("below the configured level")
	logger.With("component", "http").WithGroup("req").Warn("slow request", "status", 500, "error", errors.New("boom"))
	closeLogs()

	data := readLogFile(t, dir)
	if !bytes.Equal(console.Bytes(), data) {
		t.Fatalf("console and file output differ:\nconsole=%s\nfile=%s", console.Bytes(), data)
	}
	raw := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if len(raw) != 2 {
		t.Fatalf("got %d lines, want 2: %s", len(raw), data)
	}
	if !bytes.HasPrefix(raw[0], []byte(`{"time":`)) || bytes.Index(raw[0], []byte(`"level"`)) > bytes.Index(raw[0], []byte(`"msg"`)) {
		t.Errorf("line does not start with time, level, msg: %s", raw[0])
	}

	lines := decodeLines(t, data)
	want := []logLine{
		{"level": "INFO", "msg": "foundation started", "addr": ":16893", "count": 3.0},
		{"level": "WARN", "msg": "slow request", "component": "http", "req.status": 500.0, "req.error": "boom"},
	}
	for i, wantLine := range want {
		stamp, ok := lines[i]["time"].(string)
		if !ok {
			t.Errorf("line %d has no time: %v", i, lines[i])
		} else if _, err := time.Parse(jsonTimeLayout, stamp); err != nil {
			t.Errorf("line %d has an invalid time %q: %v", i, stamp, err)
		}
		if got := withoutTime(lines[i]); !reflect.DeepEqual(got, wantLine) {
			t.Errorf("line %d = %v, want %v", i, got, wantLine)
		}
	}
}

func TestLevelsMapToLogwriterLevels(t *testing.T) {
	var console bytes.Buffer
	logger, closeLogs, err := newLogger("debug", "", time.Local, &console)
	if err != nil {
		t.Fatalf("newLogger: %v", err)
	}

	ctx := context.Background()
	logger.Debug("at debug")
	logger.Log(ctx, slog.LevelInfo+1, "above info")
	logger.Log(ctx, slog.LevelWarn+1, "above warn")
	logger.Log(ctx, slog.LevelError+4, "above error")
	closeLogs()

	lines := decodeLines(t, console.Bytes())
	want := []string{"DEBUG", "INFO", "WARN", "ERROR"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d: %s", len(lines), len(want), console.Bytes())
	}
	for i, level := range want {
		if lines[i]["level"] != level {
			t.Errorf("line %d level = %v, want %s", i, lines[i]["level"], level)
		}
	}
}

type resolving struct{}

func (resolving) LogValue() slog.Value { return slog.StringValue("resolved") }

func TestGroupsQualifyAttributes(t *testing.T) {
	var console bytes.Buffer
	logger, closeLogs, err := newLogger("info", "", time.Local, &console)
	if err != nil {
		t.Fatalf("newLogger: %v", err)
	}

	logger.With("a", 1).WithGroup("").WithGroup("g").With("b", 2).Info("m",
		slog.Group("", "c", 3),
		slog.Group("h", "d", 4),
		slog.Group("empty"),
		slog.String("e", "x"),
		slog.Any("valuer", resolving{}),
		slog.Any("tags", []string{"p", "q"}),
	)
	closeLogs()

	lines := decodeLines(t, console.Bytes())
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1: %s", len(lines), console.Bytes())
	}
	want := logLine{
		"level": "INFO", "msg": "m",
		"a": 1.0, "g.b": 2.0, "g.c": 3.0, "g.h.d": 4.0, "g.e": "x",
		"g.valuer": "resolved", "g.tags": []any{"p", "q"},
	}
	if got := withoutTime(lines[0]); !reflect.DeepEqual(got, want) {
		t.Errorf("line = %v, want %v", got, want)
	}
}

func TestFileOnlyKeepsRecordOutOfConsole(t *testing.T) {
	dir := t.TempDir()
	var console bytes.Buffer
	logger, closeLogs, err := newLogger("info", dir, time.Local, &console)
	if err != nil {
		t.Fatalf("newLogger: %v", err)
	}

	logger.Info("visible")
	logger.Info("secret", FileOnly(), "token", "abc")
	closeLogs()

	consoleLines := decodeLines(t, console.Bytes())
	if len(consoleLines) != 1 || consoleLines[0]["msg"] != "visible" {
		t.Fatalf("console got %v, want only the visible record", consoleLines)
	}
	fileLines := decodeLines(t, readLogFile(t, dir))
	if len(fileLines) != 2 {
		t.Fatalf("file got %d lines, want 2", len(fileLines))
	}
	if _, leaked := fileLines[1]["logwriter.file_only"]; leaked {
		t.Error("the file-only marker reached the output")
	}
	if fileLines[1]["token"] != "abc" {
		t.Errorf("file-only record lost its fields: %v", fileLines[1])
	}
}

func TestHandleAfterCloseReportsClosed(t *testing.T) {
	lw, err := logwriter.New(logwriter.Config{Console: true, ConsoleWriter: io.Discard})
	if err != nil {
		t.Fatalf("logwriter.New: %v", err)
	}
	h := &handler{lw: lw, level: slog.LevelInfo}
	if err := lw.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	err = h.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "late", 0))
	if !errors.Is(err, logwriter.ErrClosed) {
		t.Fatalf("Handle after Close = %v, want %v", err, logwriter.ErrClosed)
	}
}

func TestEnabledUsesConfiguredLevel(t *testing.T) {
	lw, err := logwriter.New(logwriter.Config{Console: true, ConsoleWriter: io.Discard})
	if err != nil {
		t.Fatalf("logwriter.New: %v", err)
	}
	defer func() { _ = lw.Close() }()

	h := &handler{lw: lw, level: slog.LevelWarn}
	ctx := context.Background()
	for level, want := range map[slog.Level]bool{
		slog.LevelDebug: false,
		slog.LevelInfo:  false,
		slog.LevelWarn:  true,
		slog.LevelError: true,
	} {
		if got := h.Enabled(ctx, level); got != want {
			t.Errorf("Enabled(%v) = %v, want %v", level, got, want)
		}
	}
}

func TestWriterLevel(t *testing.T) {
	for level, want := range map[slog.Level]logwriter.Level{
		slog.LevelDebug - 1: logwriter.DebugLevel,
		slog.LevelDebug:     logwriter.DebugLevel,
		slog.LevelInfo:      logwriter.InfoLevel,
		slog.LevelInfo + 1:  logwriter.InfoLevel,
		slog.LevelWarn:      logwriter.WarnLevel,
		slog.LevelWarn + 1:  logwriter.WarnLevel,
		slog.LevelError:     logwriter.ErrorLevel,
		slog.LevelError + 4: logwriter.ErrorLevel,
	} {
		if got := writerLevel(level); got != want {
			t.Errorf("writerLevel(%v) = %v, want %v", level, got, want)
		}
	}
}

func TestZoneMismatch(t *testing.T) {
	if zoneMismatch(nil) {
		t.Error("a nil location reported a mismatch")
	}
	_, offset := time.Now().Zone()
	if zoneMismatch(time.FixedZone("same", offset)) {
		t.Error("the same offset reported a mismatch")
	}
	if !zoneMismatch(time.FixedZone("other", offset+3600)) {
		t.Error("a different offset did not report a mismatch")
	}
}

func TestNewRejectsLogDirThatIsAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if _, _, err := newLogger("info", path, time.Local, io.Discard); err == nil {
		t.Fatal("expected an error for a log directory that is a file")
	}
}

func TestConcurrentLoggingKeepsEveryRecord(t *testing.T) {
	dir := t.TempDir()
	logger, closeLogs, err := newLogger("info", dir, time.Local, io.Discard)
	if err != nil {
		t.Fatalf("newLogger: %v", err)
	}

	const goroutines, perGoroutine = 8, 50
	var wg sync.WaitGroup
	for id := 0; id < goroutines; id++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for seq := 0; seq < perGoroutine; seq++ {
				logger.Info("tick", "goroutine", id, "seq", seq)
			}
		}(id)
	}
	wg.Wait()
	closeLogs()

	if lines := decodeLines(t, readLogFile(t, dir)); len(lines) != goroutines*perGoroutine {
		t.Errorf("got %d lines, want %d", len(lines), goroutines*perGoroutine)
	}
}
