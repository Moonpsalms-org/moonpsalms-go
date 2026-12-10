package config

import (
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
)

type Base struct {
	DatabaseURL string
	LogLevel    string
}

type Server struct {
	Base
	HTTPAddr            string
	PublicMediaBaseURL  string
	AdminAllowedOrigins []string
	SessionCookieSecure bool
	TrustedProxies      []string
	S3                  *S3
	Metadata            Metadata
}

func LoadBase() (Base, error) {
	c := Base{
		DatabaseURL: os.Getenv("DATABASE_URL"),
		LogLevel:    os.Getenv("LOG_LEVEL"),
	}
	if strings.TrimSpace(c.DatabaseURL) == "" {
		return Base{}, errors.New("DATABASE_URL is required")
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	return c, nil
}

func LoadServer() (Server, error) {
	base, err := LoadBase()
	if err != nil {
		return Server{}, err
	}
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	mediaBase := strings.TrimSpace(os.Getenv("PUBLIC_MEDIA_BASE_URL"))
	if mediaBase == "" {
		mediaBase = "/media"
	}
	u, err := url.Parse(mediaBase)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(mediaBase, "\\\r\n\t") || strings.Contains(mediaBase, "#") {
		return Server{}, errors.New("PUBLIC_MEDIA_BASE_URL must be an http/https URL or an absolute site path without credentials, query or fragment")
	}
	if !((u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.Opaque == "") && !(u.Scheme == "" && u.Host == "" && strings.HasPrefix(mediaBase, "/") && !strings.HasPrefix(mediaBase, "//")) {
		return Server{}, errors.New("PUBLIC_MEDIA_BASE_URL must be an http/https URL or an absolute site path")
	}
	mediaBase = strings.TrimRight(mediaBase, "/")
	if mediaBase == "" {
		mediaBase = "/"
	}
	origins, secure, proxies, err := loadAdminConfig()
	if err != nil {
		return Server{}, err
	}
	s3, err := LoadS3(false)
	if err != nil {
		return Server{}, err
	}
	return Server{
		Base: base, HTTPAddr: addr, PublicMediaBaseURL: mediaBase,
		AdminAllowedOrigins: origins, SessionCookieSecure: secure, TrustedProxies: proxies,
		S3:       s3,
		Metadata: loadMetadata(),
	}, nil
}

func NewLogger(w io.Writer, level string) (*slog.Logger, error) {
	var parsed slog.Level
	if err := parsed.UnmarshalText([]byte(level)); err != nil {
		return nil, errors.New("invalid log level")
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: parsed})), nil
}
