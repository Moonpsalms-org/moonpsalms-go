package config_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/config"
)

func TestLoadServer(t *testing.T) {
	const exampleURL = "postgres://example@localhost/moon"
	exampleS3 := config.S3{
		Endpoint:        "https://objects.example.test",
		Region:          "auto",
		Bucket:          "test-bucket",
		AccessKeyID:     "example-access",
		SecretAccessKey: "example-secret",
	}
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
		{name: "defaults", databaseURL: exampleURL, want: config.Server{Base: config.Base{DatabaseURL: exampleURL, LogLevel: "info"}, HTTPAddr: ":8080", PublicMediaBaseURL: "/media", S3: exampleS3, Metadata: config.Metadata{BangumiUserAgent: "moonpsalms-go/0.1"}, SessionCookieSecure: true, AdminAllowedOrigins: []string{"http://localhost:3000", "http://127.0.0.1:3000"}}},
		{name: "custom values", databaseURL: exampleURL, httpAddr: "127.0.0.1:9090", logLevel: "debug", want: config.Server{Base: config.Base{DatabaseURL: exampleURL, LogLevel: "debug"}, HTTPAddr: "127.0.0.1:9090", PublicMediaBaseURL: "/media", S3: exampleS3, Metadata: config.Metadata{BangumiUserAgent: "moonpsalms-go/0.1"}, SessionCookieSecure: true, AdminAllowedOrigins: []string{"http://localhost:3000", "http://127.0.0.1:3000"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("NEXTMOE_API_KEY", "")
			t.Setenv("BANGUMI_ACCESS_TOKEN", "")
			t.Setenv("BANGUMI_USER_AGENT", "")
			t.Setenv("VNDB_API_TOKEN", "")
			t.Setenv("DATABASE_URL", tt.databaseURL)
			t.Setenv("ADMIN_ALLOWED_ORIGINS", "")
			t.Setenv("SESSION_COOKIE_SECURE", "")
			t.Setenv("TRUSTED_PROXIES", "")
			t.Setenv("HTTP_ADDR", tt.httpAddr)
			t.Setenv("PUBLIC_MEDIA_BASE_URL", "")
			t.Setenv("LOG_LEVEL", tt.logLevel)
			if tt.unsetDatabase {
				if err := os.Unsetenv("DATABASE_URL"); err != nil {
					t.Fatalf("unset DATABASE_URL: got %v, want nil", err)
				}
			}
			setTestS3(t)
			got, err := config.LoadServer()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load error: got %v, want error=%v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Load: got %+v, want %+v (err=%v)", got, tt.want, err)
			}
			base, baseErr := config.LoadBase()
			if base != tt.want.Base || (baseErr != nil) != tt.wantErr {
				t.Fatalf("LoadBase: got %+v err=%v, want %+v error=%t", base, baseErr, tt.want.Base, tt.wantErr)
			}
		})
	}
}

func TestPublicMediaBaseURL(t *testing.T) {
	for _, tt := range []struct {
		name, input, want string
		invalid           bool
	}{
		{"empty default", "", "/media", false},
		{"whitespace default", " \t", "/media", false},
		{"site path trailing slash", "/assets/", "/assets", false},
		{"site path multiple trailing slashes", " /assets/images/// ", "/assets/images", false},
		{"root path", "/", "/", false},
		{"https origin trailing slash", "https://cdn.example.test/", "https://cdn.example.test", false},
		{"https with path and trailing slashes", " https://cdn.example.test/media/// ", "https://cdn.example.test/media", false},
		{"http with port", "http://localhost:8080", "http://localhost:8080", false},
		{"relative path", "images", "", true},
		{"protocol relative", "//evil.com", "", true},
		{"missing host", "https://", "", true},
		{"ftp scheme", "ftp://cdn.example.test", "", true},
		{"javascript scheme", "javascript:alert(1)", "", true},
		{"query string", "/images?q=1", "", true},
		{"empty query marker", "/images?", "", true},
		{"fragment", "/images#fragment", "", true},
		{"empty fragment marker", "/images#", "", true},
		{"credentials", "https://user:pass@cdn.example.test", "", true},
		{"backslash", "/images\\escape", "", true},
		{"invalid port", "https://cdn.example.test:invalid", "", true},
		{"newline control char", "/images\npart", "", true},
		{"tab control char", "/images\tpart", "", true},
		{"del control char", "/images\x7fpart", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "postgres://example@localhost/moon")
			t.Setenv("ADMIN_ALLOWED_ORIGINS", "")
			t.Setenv("SESSION_COOKIE_SECURE", "")
			t.Setenv("TRUSTED_PROXIES", "")
			t.Setenv("PUBLIC_MEDIA_BASE_URL", tt.input)
			setTestS3(t)
			got, err := config.LoadServer()
			if (err != nil) != tt.invalid || got.PublicMediaBaseURL != tt.want {
				t.Fatalf("media base: got %q err=%v, want %q invalid=%t", got.PublicMediaBaseURL, err, tt.want, tt.invalid)
			}
			if err != nil && !strings.Contains(err.Error(), "PUBLIC_MEDIA_BASE_URL") {
				t.Fatalf("config error: got %v, want environment variable name", err)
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
				t.Fatalf("unmarshal log: got err=%v, want nil", err)
			}
			if entry.Level != tt.threshold.String() || entry.Msg != "included" {
				t.Fatalf("log entry: got %+v, want level=%q msg=included", entry, tt.threshold.String())
			}
		})
	}
}
