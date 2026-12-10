package main

import (
	"errors"
	"flag"
	"io"
	"testing"
)

func TestImporterMediaOptions(t *testing.T) {
	for _, tt := range []struct {
		name    string
		args    []string
		sync    bool
		max     int
		invalid bool
	}{
		{"default", nil, false, 8, false}, {"enabled", []string{"--sync-media"}, true, 8, false}, {"zero quota", []string{"--sync-media", "--max-screenshots=0"}, true, 0, false}, {"negative", []string{"--max-screenshots=-1"}, false, 0, true}, {"channel", []string{"--default-channel=unknown"}, false, 0, true}, {"positional", []string{"unexpected"}, false, 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseImporterOptions(tt.args, io.Discard)
			if (err != nil) != tt.invalid {
				t.Fatalf("options: got err=%v invalid=%t", err, tt.invalid)
			}
			if !tt.invalid && (got.SyncMedia != tt.sync || got.MaxScreenshots != tt.max) {
				t.Fatalf("media options: got %+v", got)
			}
		})
	}
}

func TestImporterAutoPublishOption(t *testing.T) {
	for _, tt := range []struct {
		name                   string
		args                   []string
		autoPublish, syncMedia bool
		invalid                bool
		wantErr                error
	}{
		{"default", nil, false, false, false, nil},
		{"enabled", []string{"--auto-publish"}, true, false, false, nil},
		{"with media", []string{"--auto-publish", "--sync-media"}, true, true, false, nil},
		{"explicit false", []string{"--auto-publish=false"}, false, false, false, nil},
		{"invalid bool", []string{"--auto-publish=notabool"}, false, false, true, nil},
		{"help flag", []string{"--help"}, false, false, true, flag.ErrHelp},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseImporterOptions(tt.args, io.Discard)
			if (err != nil) != tt.invalid {
				t.Fatalf("parseImporterOptions(%v): got err=%v, want invalid=%t", tt.args, err, tt.invalid)
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("error: got %v, want %v", err, tt.wantErr)
			}
			if !tt.invalid && (got.AutoPublish != tt.autoPublish || got.SyncMedia != tt.syncMedia) {
				t.Fatalf("got %+v, want auto-publish=%t sync-media=%t", got, tt.autoPublish, tt.syncMedia)
			}
		})
	}
}
