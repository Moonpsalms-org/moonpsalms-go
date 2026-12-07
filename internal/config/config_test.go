package config_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/config"
)

func TestLoadServer(t *testing.T) {
	const exampleURL = "postgres://example@localhost/moon"
	for _, tt := range []struct {
		name                            string
		databaseURL, httpAddr, logLevel string
		unsetDatabase                   bool
		want                            config.Server
		wantErr                         bool
	}{
		{name: "missing database", unsetDatabase: true, wantErr: true},
		{name: "empty database", wantErr: true},
		{name: "whitespace database", databaseURL: " \t\n", wantErr: true},
		{name: "defaults", databaseURL: exampleURL, want: config.Server{Base: config.Base{DatabaseURL: exampleURL, LogLevel: "info"}, HTTPAddr: ":8080"}},
		{name: "custom values", databaseURL: exampleURL, httpAddr: "127.0.0.1:9090", logLevel: "debug", want: config.Server{Base: config.Base{DatabaseURL: exampleURL, LogLevel: "debug"}, HTTPAddr: "127.0.0.1:9090"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", tt.databaseURL)
			t.Setenv("HTTP_ADDR", tt.httpAddr)
			t.Setenv("LOG_LEVEL", tt.logLevel)
			if tt.unsetDatabase {
				if err := os.Unsetenv("DATABASE_URL"); err != nil {
					t.Fatalf("unset DATABASE_URL: got %v, want nil", err)
				}
			}
			got, err := config.LoadServer()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load error: got %v, want error=%v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("Load: got %+v, want %+v (err=%v)", got, tt.want, err)
			}
			base, baseErr := config.LoadBase()
			if base != tt.want.Base || (baseErr != nil) != tt.wantErr {
				t.Fatalf("LoadBase: got %+v err=%v, want %+v error=%t", base, baseErr, tt.want.Base, tt.wantErr)
			}
		})
	}
}

func TestNewLogger(t *testing.T) {
	for _, tt := range []struct {
		level     string
		threshold slog.Level
		wantErr   bool
	}{
		{"debug", slog.LevelDebug, false}, {"INFO", slog.LevelInfo, false}, {"warn", slog.LevelWarn, false}, {"error", slog.LevelError, false}, {"warn+2", slog.LevelWarn + 2, false}, {"", 0, true}, {"verbose", 0, true}, {"info+bad", 0, true},
	} {
		t.Run(tt.level, func(t *testing.T) {
			var output bytes.Buffer
			logger, err := config.NewLogger(&output, tt.level)
			if (err != nil) != tt.wantErr {
				t.Fatalf("logger error: got %v, want error=%t", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			logger.Log(context.Background(), tt.threshold-1, "filtered")
			if output.Len() != 0 {
				t.Fatalf("filtered log: got %q, want empty", output.String())
			}
			logger.Log(context.Background(), tt.threshold, "included")
			var entry struct{ Level, Msg string }
			if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Level != tt.threshold.String() || entry.Msg != "included" {
				t.Fatalf("log entry: got %+v, want level=%q msg=included", entry, tt.threshold.String())
			}
		})
	}
}
