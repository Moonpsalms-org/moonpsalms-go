package works

import (
	"errors"
	"slices"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/store"
)

func TestPublicationMissingOrder(t *testing.T) {
	for _, tt := range []struct {
		name, title, channel, rating string
		cover                        bool
		releases, mirrors            int64
		missing                      []string
	}{
		{"all missing", " \n\t", "unknown", "unknown", false, 0, 0, []string{"title", "channel", "content_rating", "cover", "published_release", "active_mirror"}},
		{"title", "\t", "galgame", "sfw", true, 1, 1, []string{"title"}},
		{"channel", "Title", "GALGAME", "sfw", true, 1, 1, []string{"channel"}},
		{"rating", "Title", "rpg", "unknown", true, 1, 1, []string{"content_rating"}},
		{"cover", "Title", "galgame", "nsfw", false, 1, 1, []string{"cover"}},
		{"release and mirror", "Title", "galgame", "sfw", true, 0, 0, []string{"published_release", "active_mirror"}},
		{"mirror", "Title", "rpg", "sfw", true, 2, 0, []string{"active_mirror"}},
		{"ready", "Title", "rpg", "nsfw", true, 2, 3, []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := publicationMissing(store.Work{Title: tt.title, Channel: tt.channel, ContentRating: tt.rating}, tt.cover, tt.releases, tt.mirrors)
			if got == nil || !slices.Equal(got, tt.missing) {
				t.Fatalf("got missing=%v, want %v", got, tt.missing)
			}
		})
	}
}

func TestPublicationRejectsInvalidIDBeforeDatabase(t *testing.T) {
	service := NewService(nil)
	for _, tt := range []struct {
		name string
		run  func() error
	}{
		{"PublishWork", func() error { _, err := service.PublishWork(t.Context(), "not-a-uuid"); return err }},
		{"TakeDownWork", func() error { _, err := service.TakeDownWork(t.Context(), "not-a-uuid"); return err }},
		{"AutoPublishImportedWork", func() error { _, err := service.AutoPublishImportedWork(t.Context(), "not-a-uuid"); return err }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("%s invalid ID: got %v, want %v", tt.name, err, ErrInvalidRequest)
			}
		})
	}
}
