package works_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/works"
)

func TestAdminInputValidationBeforeDatabase(t *testing.T) {
	service := works.NewService(nil)
	const id = "9007199254740991"
	for _, tt := range []struct {
		name      string
		in        works.MirrorInput
		wantField string
	}{
		{"blank provider", works.MirrorInput{Provider: "  ", URL: ptr("https://example.test")}, "provider"},
		{"invalid availability", works.MirrorInput{Provider: "test", URL: ptr("https://example.test"), AvailabilityState: "unknown"}, "availability_state"},
		{"neither endpoint", works.MirrorInput{Provider: "test"}, "endpoints"},
		{"both endpoints", works.MirrorInput{Provider: "test", URL: ptr("https://example.test"), Files: []works.ImportFile{{PartNo: 1, Name: "game", URL: "https://example.test"}}}, "endpoints"},
		{"credentials", works.MirrorInput{Provider: "test", URL: ptr("https://user:pass@example.test")}, "url"},
		{"secret query", works.MirrorInput{Provider: "test", URL: ptr("https://example.test?access_token=secret")}, "url"},
		{"apikey query", works.MirrorInput{Provider: "test", URL: ptr("https://example.test?api_key=secret")}, "url"},
		{"fragment", works.MirrorInput{Provider: "test", URL: ptr("https://example.test#fragment")}, "url"},
		{"bad scheme", works.MirrorInput{Provider: "test", URL: ptr("javascript:alert(1)")}, "url"},
		{"part gap at start", works.MirrorInput{Provider: "test", Files: []works.ImportFile{{PartNo: 2, Name: "game", URL: "https://example.test"}}}, "files"},
		{"part gap mid-list", works.MirrorInput{Provider: "test", Files: []works.ImportFile{{PartNo: 1, Name: "p1", URL: "https://example.test/1"}, {PartNo: 3, Name: "p3", URL: "https://example.test/3"}}}, "files"},
		{"blank file name", works.MirrorInput{Provider: "test", Files: []works.ImportFile{{PartNo: 1, Name: " ", URL: "https://example.test/1"}}}, "files"},
		{"unsafe file URL", works.MirrorInput{Provider: "test", Files: []works.ImportFile{{PartNo: 1, Name: "p1", URL: "https://example.test?password=secret"}}}, "files"},
		{"zero bytes", works.MirrorInput{Provider: "test", URL: ptr("https://example.test"), FileSizeBytes: ptr(int64(0))}, "file_size_bytes"},
		{"negative bytes", works.MirrorInput{Provider: "test", URL: ptr("https://example.test"), FileSizeBytes: ptr(int64(-5))}, "file_size_bytes"},
	} {
		t.Run("mirror/"+tt.name, func(t *testing.T) {
			_, err := service.CreateMirror(context.Background(), id, tt.in)
			var validation *works.ValidationError
			if !errors.Is(err, works.ErrInvalidRequest) || !errors.As(err, &validation) || validation.Field != tt.wantField {
				t.Fatalf("CreateMirror: got %v, want ValidationError on %q", err, tt.wantField)
			}
			if validation.Error() == "" {
				t.Fatal("ValidationError.Error() returned empty string")
			}
		})
	}
	for _, tt := range []struct {
		name      string
		in        works.WorkInput
		wantField string
	}{
		{"blank title", works.WorkInput{Title: " ", Channel: "galgame", ContentRating: "sfw"}, "title"},
		{"NUL title", works.WorkInput{Title: "a\x00b", Channel: "galgame", ContentRating: "sfw"}, "title"},
		{"unknown channel", works.WorkInput{Title: "Title", Channel: "unknown", ContentRating: "sfw"}, "channel"},
		{"unknown rating", works.WorkInput{Title: "Title", Channel: "rpg", ContentRating: "unknown"}, "content_rating"},
		{"blank company name", works.WorkInput{Title: "Title", Channel: "rpg", ContentRating: "sfw", Companies: []works.Company{{Name: " \t", Role: "developer"}}}, "companies"},
		{"legacy company role", works.WorkInput{Title: "Title", Channel: "rpg", ContentRating: "sfw", Companies: []works.Company{{Name: "Studio", Role: "brand"}}}, "companies"},
		{"unknown company role", works.WorkInput{Title: "Title", Channel: "rpg", ContentRating: "sfw", Companies: []works.Company{{Name: "Studio", Role: "unknown"}}}, "companies"},
		{"unsafe official link", works.WorkInput{Title: "Title", Channel: "rpg", ContentRating: "sfw", OfficialLinks: []works.OfficialLink{{ImportLink: works.ImportLink{URL: "https://example.test?token=1", Source: "vndb"}, Origin: "manual"}}}, "official_links"},
		{"invalid official link origin", works.WorkInput{Title: "Title", Channel: "rpg", ContentRating: "sfw", OfficialLinks: []works.OfficialLink{{ImportLink: works.ImportLink{URL: "https://example.test", Source: "vndb"}, Origin: "scraped"}}}, "official_links"},
	} {
		t.Run("work/"+tt.name, func(t *testing.T) {
			_, err := service.CreateWork(t.Context(), tt.in)
			var validation *works.ValidationError
			if !errors.Is(err, works.ErrInvalidRequest) || !errors.As(err, &validation) || validation.Field != tt.wantField {
				t.Fatalf("CreateWork: got %v, want ValidationError on %q", err, tt.wantField)
			}
		})
	}
	validRelease := works.ReleaseInput{DisplayGroup: "base", ResourceRole: "main", Title: "Main", LocalizationType: "raw", Platform: "pc", Censorship: "unknown"}
	for _, tt := range []struct {
		name      string
		mutate    func(*works.ReleaseInput)
		wantField string
	}{
		{"invalid display_group", func(in *works.ReleaseInput) { in.DisplayGroup = "other" }, "display_group"},
		{"invalid resource_role", func(in *works.ReleaseInput) { in.ResourceRole = "bad" }, "resource_role"},
		{"invalid localization_type", func(in *works.ReleaseInput) { in.LocalizationType = "bad" }, "localization_type"},
		{"invalid platform", func(in *works.ReleaseInput) { in.Platform = "atari" }, "platform"},
		{"invalid censorship", func(in *works.ReleaseInput) { in.Censorship = "bad" }, "censorship"},
		{"blank title", func(in *works.ReleaseInput) { in.Title = " \t" }, "title"},
	} {
		t.Run("release/"+tt.name, func(t *testing.T) {
			in := validRelease
			tt.mutate(&in)
			_, err := service.CreateRelease(t.Context(), id, in)
			var validation *works.ValidationError
			if !errors.Is(err, works.ErrInvalidRequest) || !errors.As(err, &validation) || validation.Field != tt.wantField {
				t.Fatalf("CreateRelease: got %v, want ValidationError on %q", err, tt.wantField)
			}
		})
	}
	if _, err := service.CreateRelease(t.Context(), "not-a-uuid", validRelease); !errors.Is(err, works.ErrInvalidRequest) {
		t.Fatalf("invalid release parent ID: got %v, want ErrInvalidRequest", err)
	}
	if _, err := service.CreateMirror(t.Context(), "not-a-uuid", works.MirrorInput{Provider: "manual", URL: ptr("https://example.test")}); !errors.Is(err, works.ErrInvalidRequest) {
		t.Fatalf("invalid mirror parent ID: got %v, want ErrInvalidRequest", err)
	}
}

func TestLockKeysAndErrorChains(t *testing.T) {
	if !slices.Contains(works.WorkLockKeys(), works.WorkFieldCoverMediaID) ||
		!slices.Contains(works.ReleaseLockKeys(), works.ReleaseFieldLanguages) ||
		!slices.Equal(works.MirrorLockKeys(), []string{works.MirrorFieldEndpoints}) {
		t.Fatal("lock key catalogs do not include expected keys")
	}
	pubErr := &works.PublishRequirementsError{Missing: []string{"cover"}}
	if !errors.Is(pubErr, works.ErrPublishRequirementsNotMet) || pubErr.Error() == "" {
		t.Fatalf("PublishRequirementsError: got %v, want ErrPublishRequirementsNotMet", pubErr)
	}
	cause := errors.New("rollback")
	notCommitted := &works.MediaNotCommittedError{Err: cause}
	if !errors.Is(notCommitted, cause) || notCommitted.Error() != cause.Error() {
		t.Fatalf("MediaNotCommittedError: got %v, want cause %v", notCommitted, cause)
	}
}

func ptr[T any](v T) *T { return &v }
