package config_test

import (
	"github.com/sayafx/moonpsalms-go/internal/config"
	"testing"
)

func TestOptionalMetadataConfig(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(map[bool]string{false: "anonymous defaults", true: "trim optional configuration"}[custom], func(t *testing.T) {
			t.Setenv("DATABASE_URL", "postgres://example@localhost/moon")
			t.Setenv("ADMIN_ALLOWED_ORIGINS", "")
			t.Setenv("SESSION_COOKIE_SECURE", "")
			t.Setenv("TRUSTED_PROXIES", "")
			t.Setenv("PUBLIC_MEDIA_BASE_URL", "")
			setTestS3(t)
			for _, key := range []string{"NEXTMOE_API_KEY", "BANGUMI_ACCESS_TOKEN", "VNDB_API_TOKEN", "BANGUMI_USER_AGENT"} {
				value := " \t "
				if custom {
					value = " unit-only-value "
				}
				t.Setenv(key, value)
			}
			got, err := config.LoadServer()
			if err != nil {
				t.Fatal("optional metadata configuration prevented startup")
			}
			if custom {
				if got.Metadata.NextMoeAPIKey != "unit-only-value" || got.Metadata.BangumiAccessToken != "unit-only-value" || got.Metadata.VNDBAPIToken != "unit-only-value" || got.Metadata.BangumiUserAgent != "unit-only-value" {
					t.Fatal("metadata configuration was not trimmed")
				}
			} else if got.Metadata.NextMoeAPIKey != "" || got.Metadata.BangumiAccessToken != "" || got.Metadata.VNDBAPIToken != "" || got.Metadata.BangumiUserAgent != "moonpsalms-go/0.1" {
				t.Fatal("anonymous metadata defaults differ")
			}
		})
	}
}
