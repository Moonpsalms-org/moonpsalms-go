package config

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
)

type Base struct {
	DatabaseURL string
	LogLevel    string
}

type Server struct {
	Base
	HTTPAddr string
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
	return Server{Base: base, HTTPAddr: addr}, nil
}

func NewLogger(w io.Writer, level string) (*slog.Logger, error) {
	var parsed slog.Level
	if err := parsed.UnmarshalText([]byte(level)); err != nil {
		return nil, errors.New("invalid log level")
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: parsed})), nil
}
