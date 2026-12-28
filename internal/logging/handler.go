package logging

import (
	"context"
	"log/slog"
	"strings"

	"github.com/great-magician-01/logwriter"
)

// fileOnlyMarker is the sentinel field logwriter strips from an entry to keep
// it out of the console. Its value has an unexported type that only FileOnly
// can produce, so comparing an attribute value with it is safe: a value of any
// other type differs in dynamic type and never reaches an uncomparable ==.
var fileOnlyMarker = logwriter.FileOnly()

// FileOnly returns an attribute that keeps a record out of the console while
// still writing it to the log file, for payloads that must not be shown in a
// terminal. It has no effect when no log directory is configured.
func FileOnly() slog.Attr {
	return slog.Any(fileOnlyMarker.Key, fileOnlyMarker.Value)
}

// handler is an slog.Handler that forwards records to a logwriter logger. It
// is immutable after construction, so the loggers derived from it with With
// and WithGroup can be used concurrently.
type handler struct {
	lw     *logwriter.Logger
	level  slog.Level
	groups []string          // groups qualifying the attributes that follow
	attrs  []logwriter.Field // attributes from WithAttrs, already qualified
}

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *handler) Handle(_ context.Context, r slog.Record) error {
	fields := make([]logwriter.Field, 0, len(h.attrs)+r.NumAttrs())
	fields = append(fields, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		fields = appendAttr(fields, h.groups, a)
		return true
	})
	return h.lw.Log(writerLevel(r.Level), r.Message, fields...)
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	fields := make([]logwriter.Field, 0, len(h.attrs)+len(attrs))
	fields = append(fields, h.attrs...)
	for _, a := range attrs {
		fields = appendAttr(fields, h.groups, a)
	}
	return &handler{lw: h.lw, level: h.level, groups: h.groups, attrs: fields}
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := make([]string, len(h.groups), len(h.groups)+1)
	copy(groups, h.groups)
	groups = append(groups, name)
	return &handler{lw: h.lw, level: h.level, groups: groups, attrs: h.attrs}
}

// appendAttr appends a as one field, or as one field per member when a is a
// group. Members are qualified with the open groups and the group's own key;
// a group without a key is inlined and an empty group is dropped, which
// matches the standard JSON handler.
func appendAttr(fields []logwriter.Field, groups []string, a slog.Attr) []logwriter.Field {
	a.Value = a.Value.Resolve()
	if a.Value.Kind() == slog.KindGroup {
		members := a.Value.Group()
		if len(members) == 0 {
			return fields
		}
		if a.Key != "" {
			nested := make([]string, len(groups), len(groups)+1)
			copy(nested, groups)
			groups = append(nested, a.Key)
		}
		for _, member := range members {
			fields = appendAttr(fields, groups, member)
		}
		return fields
	}
	if a.Key == fileOnlyMarker.Key && a.Value.Kind() == slog.KindAny && a.Value.Any() == fileOnlyMarker.Value {
		return append(fields, fileOnlyMarker)
	}
	return append(fields, logwriter.Field{Key: qualify(groups, a.Key), Value: a.Value.Any()})
}

func qualify(groups []string, key string) string {
	if len(groups) == 0 {
		return key
	}
	return strings.Join(groups, ".") + "." + key
}

// writerLevel maps an slog level to the closest logwriter level at or below it.
func writerLevel(level slog.Level) logwriter.Level {
	switch {
	case level < slog.LevelInfo:
		return logwriter.DebugLevel
	case level < slog.LevelWarn:
		return logwriter.InfoLevel
	case level < slog.LevelError:
		return logwriter.WarnLevel
	default:
		return logwriter.ErrorLevel
	}
}
