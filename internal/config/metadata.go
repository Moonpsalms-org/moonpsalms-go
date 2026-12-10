package config

import (
	"os"
	"strings"
)

// Metadata contains optional online enrichment credentials. Never log this
// value. Missing credentials never prevent server startup.
type Metadata struct {
	NextMoeAPIKey      string
	BangumiAccessToken string
	BangumiUserAgent   string
	VNDBAPIToken       string
}

func loadMetadata() Metadata {
	userAgent := strings.TrimSpace(os.Getenv("BANGUMI_USER_AGENT"))
	if userAgent == "" {
		userAgent = "moonpsalms-go/0.1"
	}
	return Metadata{
		NextMoeAPIKey:      strings.TrimSpace(os.Getenv("NEXTMOE_API_KEY")),
		BangumiAccessToken: strings.TrimSpace(os.Getenv("BANGUMI_ACCESS_TOKEN")),
		BangumiUserAgent:   userAgent,
		VNDBAPIToken:       strings.TrimSpace(os.Getenv("VNDB_API_TOKEN")),
	}
}
