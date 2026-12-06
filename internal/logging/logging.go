package logging

import (
	"errors"
	"io"
	"log/slog"
)

func New(w io.Writer, level string) (*slog.Logger, error) {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		return nil, errors.New("invalid LOG_LEVEL (expected debug, info, warn, or error)")
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l})), nil
}
