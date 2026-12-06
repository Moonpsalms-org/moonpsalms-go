package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/logging"
)

func TestNew(t *testing.T) {
	for _, tt := range []struct {
		name, level string
		threshold   slog.Level
		wantErr     bool
	}{
		{name: "debug", level: "debug", threshold: slog.LevelDebug},
		{name: "info", level: "info", threshold: slog.LevelInfo},
		{name: "warn", level: "warn", threshold: slog.LevelWarn},
		{name: "error", level: "error", threshold: slog.LevelError},
		{name: "uppercase", level: "INFO", threshold: slog.LevelInfo},
		{name: "offset", level: "warn+2", threshold: slog.LevelWarn + 2},
		{name: "empty", wantErr: true},
		{name: "unknown", level: "verbose", wantErr: true},
		{name: "invalid offset", level: "info+bad", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			logger, err := logging.New(&output, tt.level)
			if (err != nil) != tt.wantErr {
				t.Fatalf("New error: got %v, want error=%v", err, tt.wantErr)
			}
			if tt.wantErr {
				if logger != nil || output.Len() != 0 {
					t.Fatalf("invalid level: got logger=%v output=%q, want nil logger and empty output", logger, output.String())
				}
				return
			}
			logger.Log(context.Background(), tt.threshold-1, "filtered")
			if output.Len() != 0 {
				t.Fatalf("filtered log: got %q, want empty output", output.String())
			}
			logger.Log(context.Background(), tt.threshold, "example", "value", "<>&")
			var entry struct {
				Time    string `json:"time"`
				Level   string `json:"level"`
				Message string `json:"msg"`
				Value   string `json:"value"`
			}
			if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
				t.Fatalf("JSON log: got err=%v, want nil", err)
			}
			if entry.Time == "" || entry.Level != tt.threshold.String() || entry.Message != "example" || entry.Value != "<>&" {
				t.Fatalf("JSON log: got %+v, want nonempty time level=%q msg=example value=<>&", entry, tt.threshold.String())
			}
		})
	}
}
