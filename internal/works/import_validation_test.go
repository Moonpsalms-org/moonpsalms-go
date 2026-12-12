package works_test

import (
	"context"
	"errors"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/works"
)

func TestUpsertRejectsInvalidImportBeforeDatabase(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(*works.ImportAggregate)
	}{
		{"work key", func(a *works.ImportAggregate) { a.WorkKey = "invalid" }},
		{"title", func(a *works.ImportAggregate) { a.Title = " " }},
		{"channel", func(a *works.ImportAggregate) { a.Channel = "invalid" }},
		{"rating", func(a *works.ImportAggregate) { a.ContentRating = "invalid" }},
		{"missing rating", func(a *works.ImportAggregate) { a.ContentRating = "" }},
		{"unknown company role", func(a *works.ImportAggregate) { a.Companies = []works.Company{{Name: "Studio", Role: "unknown"}} }},
		{"blank company name", func(a *works.ImportAggregate) { a.Companies = []works.Company{{Name: " ", Role: "developer"}} }},
		{"releases", func(a *works.ImportAggregate) { a.Releases = nil }},
		{"release key", func(a *works.ImportAggregate) { a.Releases[0].ReleaseKey = " " }},
		{"resource role", func(a *works.ImportAggregate) { a.Releases[0].ResourceRole = "invalid" }},
		{"localization type", func(a *works.ImportAggregate) { a.Releases[0].LocalizationType = "invalid" }},
		{"platform", func(a *works.ImportAggregate) { a.Releases[0].PlatformOrSource = "invalid" }},
		{"mirrors", func(a *works.ImportAggregate) { a.Releases[0].Mirrors = nil }},
		{"provider", func(a *works.ImportAggregate) { a.Releases[0].Mirrors[0].Provider = " " }},
		{"source key", func(a *works.ImportAggregate) { a.Releases[0].Mirrors[0].SourceKey = " " }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := works.ImportAggregate{
				WorkKey: "4f7514f1-b850-45b6-a76c-0ed3e4bd8084", Title: "Example work", Channel: "galgame", ContentRating: "sfw",
				Releases: []works.ImportRelease{{ReleaseKey: "example-release", ResourceRole: "main", LocalizationType: "raw", PlatformOrSource: "pc", Mirrors: []works.ImportMirror{{Provider: "example", SourceKey: "example-source"}}}},
			}
			tt.mutate(&a)
			_, err := works.NewService(nil).UpsertFromImport(context.Background(), a)
			if !errors.Is(err, works.ErrInvalidImport) {
				t.Fatalf("import error: got %v, want ErrInvalidImport before database access", err)
			}
		})
	}
}
