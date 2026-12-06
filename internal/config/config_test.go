package config_test

import (
	"os"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/config"
)

func TestLoad(t *testing.T) {
	const exampleURL = "postgres://example@localhost/moon"
	for _, tt := range []struct {
		name                            string
		databaseURL, httpAddr, logLevel string
		unsetDatabase                   bool
		want                            config.Config
		wantErr                         bool
	}{
		{name: "missing database", unsetDatabase: true, wantErr: true},
		{name: "empty database", wantErr: true},
		{name: "whitespace database", databaseURL: " \t\n", wantErr: true},
		{name: "defaults", databaseURL: exampleURL, want: config.Config{DatabaseURL: exampleURL, HTTPAddr: ":8080", LogLevel: "info"}},
		{name: "custom values", databaseURL: exampleURL, httpAddr: "127.0.0.1:9090", logLevel: "debug", want: config.Config{DatabaseURL: exampleURL, HTTPAddr: "127.0.0.1:9090", LogLevel: "debug"}},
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
			got, err := config.Load()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load error: got %v, want error=%v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("Load: got %+v, want %+v (err=%v)", got, tt.want, err)
			}
		})
	}
}
