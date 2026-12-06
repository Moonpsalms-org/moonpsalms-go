package works_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/works"
)

func TestLockSets(t *testing.T) {
	for _, tt := range []struct {
		name                    string
		whitelist               works.FieldWhitelist
		existing, changed, want []string
		wantErr                 error
	}{
		{"work dedup", works.WorkProtectedFields, []string{works.WorkFieldTitle, works.WorkFieldTitle}, []string{works.WorkFieldAliases, works.WorkFieldTitle}, []string{works.WorkFieldAliases, works.WorkFieldTitle}, nil},
		{"release", works.ReleaseProtectedFields, nil, []string{works.ReleaseFieldTitle, works.ReleaseFieldLanguages}, []string{works.ReleaseFieldLanguages, works.ReleaseFieldTitle}, nil},
		{"mirror endpoints", works.MirrorProtectedFields, nil, []string{works.MirrorFieldEndpoints}, []string{works.MirrorFieldEndpoints}, nil},
		{"mirror raw url rejected", works.MirrorProtectedFields, nil, []string{"url"}, nil, works.ErrInvalidProtectedField},
		{"unknown rejected", works.WorkProtectedFields, nil, []string{"last_import_hash"}, nil, works.ErrInvalidProtectedField},
		{"empty whitelist", "", nil, []string{""}, nil, works.ErrInvalidProtectedField},
	} {
		t.Run(tt.name, func(t *testing.T) {
			existingBefore, changedBefore := slices.Clone(tt.existing), slices.Clone(tt.changed)
			got, err := works.MergeLocks(tt.existing, tt.changed, tt.whitelist)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error: got %v, want %v", err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("locks: got %v, want %v (err=%v)", got, tt.want, err)
			}
			if !slices.Equal(tt.existing, existingBefore) || !slices.Equal(tt.changed, changedBefore) {
				t.Fatalf("input ownership: got existing=%v changed=%v, want existing=%v changed=%v", tt.existing, tt.changed, existingBefore, changedBefore)
			}
		})
	}
	if got, want := works.UnlockFields([]string{works.WorkFieldTitle, works.WorkFieldAliases, works.WorkFieldTitle}, works.WorkFieldAliases), []string{works.WorkFieldTitle}; !slices.Equal(got, want) {
		t.Fatalf("unlocked fields: got %v, want %v", got, want)
	}
	for _, tt := range []struct {
		fields []string
		field  string
		want   bool
	}{
		{[]string{works.MirrorFieldEndpoints}, works.MirrorFieldEndpoints, true},
		{nil, works.WorkFieldTitle, false},
	} {
		if got := works.IsLocked(tt.fields, tt.field); got != tt.want {
			t.Fatalf("IsLocked(%v, %q): got %v, want %v", tt.fields, tt.field, got, tt.want)
		}
	}
}
