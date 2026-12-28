package logging

import (
	"encoding/json"

	"github.com/great-magician-01/logwriter"
)

// jsonTimeLayout matches the timestamp the standard JSON handler writes.
const jsonTimeLayout = "2006-01-02T15:04:05.000Z07:00"

// formatJSON renders an entry as one JSON line with time, level and msg first,
// followed by the structured fields in order. It keeps the shape the
// application logged with slog.NewJSONHandler before logwriter took over the
// output.
func formatJSON(entry logwriter.Entry) ([]byte, error) {
	line := make([]byte, 0, 256)
	line = append(line, `{"time":`...)
	line = appendJSONString(line, entry.Time.Format(jsonTimeLayout))
	line = append(line, `,"level":`...)
	line = appendJSONString(line, entry.Level.String())
	line = append(line, `,"msg":`...)
	line = appendJSONString(line, entry.Message)
	for _, field := range entry.Fields {
		line = append(line, ',')
		line = appendJSONString(line, field.Key)
		line = append(line, ':')
		line = appendJSONValue(line, field.Value)
	}
	return append(line, '}', '\n'), nil
}

func appendJSONString(line []byte, s string) []byte {
	// Marshalling a string never fails and escapes the same characters as the
	// standard JSON handler.
	encoded, _ := json.Marshal(s)
	return append(line, encoded...)
}

func appendJSONValue(line []byte, value any) []byte {
	if err, ok := value.(error); ok {
		if _, marshaler := value.(json.Marshaler); !marshaler {
			return appendJSONString(line, err.Error())
		}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return appendJSONString(line, "!ERROR:"+err.Error())
	}
	return append(line, encoded...)
}
