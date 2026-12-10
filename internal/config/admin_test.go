package config_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/config"
)

func TestAdminConfig(t *testing.T) {
	defaultOrigins := []string{"http://localhost:3000", "http://127.0.0.1:3000"}
	for _, tt := range []struct {
		name, origins, secure, proxies, invalidField string
		wantOrigins                                  []string
		wantSecure                                   bool
		wantProxies                                  []string
	}{
		{name: "defaults", wantOrigins: defaultOrigins, wantSecure: true},
		{name: "explicit secure true", secure: " true ", wantOrigins: defaultOrigins, wantSecure: true},
		{
			name: "custom", origins: " https://admin.example.test,http://localhost:8080 ", secure: "false", proxies: "127.0.0.1, 192.0.2.0/24,::1",
			wantOrigins: []string{"https://admin.example.test", "http://localhost:8080"}, wantSecure: false, wantProxies: []string{"127.0.0.1", "192.0.2.0/24", "::1"},
		},
		{name: "wildcard subdomain", origins: "https://*.example.test", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "bare wildcard", origins: "*", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "origin trailing slash", origins: "https://example.test/", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "origin subpath", origins: "https://example.test/admin", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "origin query", origins: "https://example.test?x=1", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "origin fragment", origins: "https://example.test#", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "origin credentials", origins: "https://user:password@example.test", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "origin empty port", origins: "https://example.test:", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "origin port range", origins: "https://example.test:65536", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "non HTTP origin", origins: "ftp://example.test", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "null origin", origins: "null", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "empty entry", origins: "https://example.test,", invalidField: "ADMIN_ALLOWED_ORIGINS"},
		{name: "invalid bool", secure: "1", invalidField: "SESSION_COOKIE_SECURE"},
		{name: "proxy hostname", proxies: "localhost", invalidField: "TRUSTED_PROXIES"},
		{name: "proxy IPv6 zone", proxies: "fe80::1%eth0", invalidField: "TRUSTED_PROXIES"},
		{name: "proxy invalid prefix", proxies: "192.0.2.0/99", invalidField: "TRUSTED_PROXIES"},
		{name: "proxy empty entry", proxies: "127.0.0.1,", invalidField: "TRUSTED_PROXIES"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "postgres://example@localhost/moon")
			t.Setenv("PUBLIC_MEDIA_BASE_URL", "")
			t.Setenv("ADMIN_ALLOWED_ORIGINS", tt.origins)
			t.Setenv("SESSION_COOKIE_SECURE", tt.secure)
			t.Setenv("TRUSTED_PROXIES", tt.proxies)
			setTestS3(t)
			got, err := config.LoadServer()
			if tt.invalidField != "" {
				if err == nil || !strings.Contains(err.Error(), tt.invalidField) {
					t.Fatalf("config: got %v, want error mentioning %s", err, tt.invalidField)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadServer: got err=%v, want nil", err)
			}
			if got.SessionCookieSecure != tt.wantSecure || !slices.Equal(got.AdminAllowedOrigins, tt.wantOrigins) || (tt.wantProxies == nil && got.TrustedProxies != nil) || !slices.Equal(got.TrustedProxies, tt.wantProxies) {
				t.Fatalf("admin config: got origins=%v secure=%t proxies=%#v, want origins=%v secure=%t proxies=%#v", got.AdminAllowedOrigins, got.SessionCookieSecure, got.TrustedProxies, tt.wantOrigins, tt.wantSecure, tt.wantProxies)
			}
		})
	}
}
