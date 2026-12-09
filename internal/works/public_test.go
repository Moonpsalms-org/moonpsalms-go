package works

import (
	"math"
	"testing"
)

func TestLiteralKeyword(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input string
		want  string
		valid bool
	}{
		{"empty", "", "", false},
		{"whitespace only", "  \t\n ", "", false},
		{"plain", "Moon", "%Moon%", true},
		{"trimmed", "  Moon  ", "%Moon%", true},
		{"interior space", "Moon Basic", "%Moon Basic%", true},
		{"percent", "100%", `%100\%%`, true},
		{"underscore", "a_b", `%a\_b%`, true},
		{"backslash", `a\b`, `%a\\b%`, true},
		{"all wildcards", `%_\`, `%\%\_\\%`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := literalKeyword(tt.input)
			if got.String != tt.want || got.Valid != tt.valid {
				t.Fatalf("keyword: got %+v, want %q valid=%t", got, tt.want, tt.valid)
			}
		})
	}
}

func TestListPublicWorksInvalidPagination(t *testing.T) {
	service := NewService(nil)
	for _, tt := range []struct {
		name   string
		filter PublicWorkFilter
	}{
		{"negative page", PublicWorkFilter{Page: -1, PageSize: 20}},
		{"negative page size", PublicWorkFilter{Page: 1, PageSize: -1}},
		{"page size over max", PublicWorkFilter{Page: 1, PageSize: 51}},
		{"offset overflow", PublicWorkFilter{Page: math.MaxInt64, PageSize: 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := service.ListPublicWorks(t.Context(), tt.filter)
			if err == nil {
				t.Fatalf("ListPublicWorks(%+v): got %+v err=nil, want error", tt.filter, got)
			}
		})
	}
}
