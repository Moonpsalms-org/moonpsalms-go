package config_test

import (
	"os"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/config"
)

func clearS3(t *testing.T) {
	t.Helper()
	for _, key := range []string{"S3_ENDPOINT", "S3_REGION", "S3_BUCKET", "S3_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY", "S3_USE_PATH_STYLE"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func setTestS3(t *testing.T) config.S3 {
	t.Helper()
	clearS3(t)
	t.Setenv("S3_ENDPOINT", "https://objects.example.test/")
	t.Setenv("S3_BUCKET", "test-bucket")
	t.Setenv("S3_ACCESS_KEY_ID", "example-access")
	t.Setenv("S3_SECRET_ACCESS_KEY", "example-secret")
	return config.S3{
		Endpoint:        "https://objects.example.test",
		Region:          "auto",
		Bucket:          "test-bucket",
		AccessKeyID:     "example-access",
		SecretAccessKey: "example-secret",
	}
}

func TestS3Config(t *testing.T) {
	for _, tt := range []struct {
		name          string
		configured    bool
		variable      string
		value         string
		wantRegion    string
		wantPathStyle bool
		invalid       bool
	}{
		{name: "absent fails", invalid: true},
		{name: "complete defaults", configured: true, wantRegion: "auto"},
		{name: "custom region", configured: true, variable: "S3_REGION", value: "us-east-1", wantRegion: "us-east-1"},
		{name: "path style false", configured: true, variable: "S3_USE_PATH_STYLE", value: "false", wantRegion: "auto"},
		{name: "path style true", configured: true, variable: "S3_USE_PATH_STYLE", value: "true", wantRegion: "auto", wantPathStyle: true},
		{name: "region only", variable: "S3_REGION", value: "auto", invalid: true},
		{name: "empty required variable", configured: true, variable: "S3_BUCKET", value: "", invalid: true},
		{name: "whitespace secret", configured: true, variable: "S3_SECRET_ACCESS_KEY", value: " \t ", invalid: true},
		{name: "credentials in endpoint", configured: true, variable: "S3_ENDPOINT", value: "https://user:password@example.test", invalid: true},
		{name: "query in endpoint", configured: true, variable: "S3_ENDPOINT", value: "https://example.test?x=1", invalid: true},
		{name: "fragment in endpoint", configured: true, variable: "S3_ENDPOINT", value: "https://example.test#", invalid: true},
		{name: "empty port in endpoint", configured: true, variable: "S3_ENDPOINT", value: "https://example.test:", invalid: true},
		{name: "port out of range in endpoint", configured: true, variable: "S3_ENDPOINT", value: "https://example.test:65536", invalid: true},
		{name: "non-http endpoint scheme", configured: true, variable: "S3_ENDPOINT", value: "ftp://example.test", invalid: true},
		{name: "invalid bucket slash", configured: true, variable: "S3_BUCKET", value: "bad/bucket", invalid: true},
		{name: "invalid bucket space", configured: true, variable: "S3_BUCKET", value: "bad bucket", invalid: true},
		{name: "bad bool", configured: true, variable: "S3_USE_PATH_STYLE", value: "yes", invalid: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clearS3(t)
			if tt.configured {
				setTestS3(t)
			}
			if tt.variable != "" {
				t.Setenv(tt.variable, tt.value)
			}
			got, err := config.LoadS3()
			if (err != nil) != tt.invalid {
				t.Fatalf("S3 config error: got %v, want invalid=%t", err, tt.invalid)
			}
			if err != nil {
				if strings.Contains(err.Error(), "example-secret") {
					t.Fatal("config error exposed secret")
				}
				return
			}
			if got.Region != tt.wantRegion || got.Endpoint != "https://objects.example.test" || got.UsePathStyle != tt.wantPathStyle {
				t.Fatalf("S3 config: got region=%q endpoint=%q pathStyle=%t, want region=%q endpoint=%q pathStyle=%t", got.Region, got.Endpoint, got.UsePathStyle, tt.wantRegion, "https://objects.example.test", tt.wantPathStyle)
			}
		})
	}

	t.Run("LoadServer requires complete S3", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			partial bool
		}{
			{"absent S3", false},
			{"partial S3", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				clearS3(t)
				t.Setenv("DATABASE_URL", "postgres://example@localhost/moon")
				t.Setenv("ADMIN_ALLOWED_ORIGINS", "")
				t.Setenv("SESSION_COOKIE_SECURE", "")
				t.Setenv("TRUSTED_PROXIES", "")
				t.Setenv("PUBLIC_MEDIA_BASE_URL", "")
				if tc.partial {
					t.Setenv("S3_REGION", "auto")
				}
				if _, err := config.LoadServer(); err == nil {
					t.Fatalf("LoadServer (%s): got nil, want error", tc.name)
				}
			})
		}
	})
}
