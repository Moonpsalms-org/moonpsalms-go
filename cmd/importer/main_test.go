package main

import (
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
