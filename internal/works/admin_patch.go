package works

import (
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// patchChanges records normalized changes, so no-op inputs neither lock nor write.
type patchChanges struct {
	keys    []string
	changed map[string]bool
	err     error
}

func newChanges(keys []string) *patchChanges {
	return &patchChanges{keys: slices.Clone(keys), changed: map[string]bool{}}
}
func (c *patchChanges) finish(legal, unlock []string) ([]string, bool, error) {
	if c.err != nil {
		return nil, false, c.err
	}
	for _, key := range unlock {
		if !slices.Contains(legal, key) {
			return nil, false, invalid("unlock_fields", "unknown field: "+key)
		}
		if c.changed[key] {
			return nil, false, invalid("unlock_fields", "cannot change and unlock the same field")
		}
	}
	for _, key := range legal {
		if c.changed[key] && !slices.Contains(c.keys, key) {
			c.keys = append(c.keys, key)
		}
	}
	before := len(c.keys)
	c.keys = slices.DeleteFunc(c.keys, func(key string) bool { return slices.Contains(unlock, key) })
	return array(c.keys), len(c.changed) > 0 || before != len(c.keys), nil
}
func patchValue[T comparable](c *patchChanges, key string, p PatchField[T], dst *T) {
	if !p.Set {
		return
	}
	if !p.Valid {
		c.err = invalid(key, "must not be null")
		return
	}
	if *dst != p.Value {
		*dst = p.Value
		c.changed[key] = true
	}
}
func patchString(c *patchChanges, key string, p PatchField[string], dst *string) {
	if p.Valid {
		p.Value = strings.TrimSpace(p.Value)
	}
	patchValue(c, key, p, dst)
}
func patchText(c *patchChanges, key string, p PatchField[string], dst *pgtype.Text) {
	if !p.Set {
		return
	}
	next := pgtype.Text{}
	if p.Valid {
		next = normalizedText(&p.Value)
	}
	if next != *dst {
		*dst = next
		c.changed[key] = true
	}
}
func patchSlice[T any](c *patchChanges, key string, p PatchField[[]T], dst *[]T) {
	if !p.Set {
		return
	}
	if !p.Valid {
		c.err = invalid(key, "must not be null")
		return
	}
	next := array(p.Value)
	if !reflect.DeepEqual(array(*dst), next) {
		*dst = next
		c.changed[key] = true
	}
}
func patchJSON[T any](c *patchChanges, key string, p PatchField[[]T], dst *[]byte) {
	if !p.Set {
		return
	}
	if !p.Valid {
		c.err = invalid(key, "must not be null")
		return
	}
	next, err := json.Marshal(array(p.Value))
	if err != nil {
		c.err = err
		return
	}
	var old, newValue any
	if err = json.Unmarshal(*dst, &old); err != nil {
		c.err = err
		return
	}
	if err = json.Unmarshal(next, &newValue); err != nil {
		c.err = err
		return
	}
	if !reflect.DeepEqual(old, newValue) {
		*dst = next
		c.changed[key] = true
	}
}
func array[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}
func normalizedText(v *string) pgtype.Text {
	if v == nil {
		return pgtype.Text{}
	}
	s := strings.TrimSpace(*v)
	return pgtype.Text{String: s, Valid: s != ""}
}
func adminID(raw string) (int64, error) {
	id, err := mediaID(raw)
	if err != nil {
		return id, invalid("id", "must be a positive integer")
	}
	return id, nil
}
func adminError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		if pg.Code == "23505" {
			return ErrConflict
		}
		if slices.Contains([]string{"23502", "23503", "23514", "22001", "22003", "22021"}, pg.Code) {
			return invalid("request", "violates a data constraint")
		}
	}
	return err
}
func enum(field, value string, allowed ...string) error {
	if !slices.Contains(allowed, value) {
		return invalid(field, "unsupported value")
	}
	return nil
}
func required(field, value string) error {
	if strings.TrimSpace(value) == "" || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return invalid(field, "must not be blank")
	}
	return nil
}
func validState(s string) error {
	return enum("publication_state", s, "draft", "published", "taken_down")
}
func validateWork(row WorkInput) error {
	if err := required("title", row.Title); err != nil {
		return err
	}
	if err := required("slug", row.Slug); err != nil {
		return err
	}
	if err := enum("channel", row.Channel, "galgame", "rpg"); err != nil {
		return err
	}
	if err := enum("content_rating", row.ContentRating, "sfw", "nsfw"); err != nil {
		return err
	}
	for _, company := range row.Companies {
		if err := required("companies", company.Name); err != nil {
			return err
		}
		if err := enum("companies", company.Role, "developer", "publisher"); err != nil {
			return err
		}
	}
	for _, link := range row.OfficialLinks {
		if !safeAdminURL(link.URL) {
			return invalid("official_links", "must contain safe HTTP or HTTPS URLs")
		}
		if link.Origin != "manual" && link.Origin != "import" {
			return invalid("official_links", "invalid origin")
		}
	}
	return nil
}
func validateRelease(in ReleaseInput) error {
	for _, v := range []struct {
		key, value string
		allowed    []string
	}{
		{"display_group", in.DisplayGroup, []string{"base", "patch_tool", "extra"}},
		{"resource_role", in.ResourceRole, []string{"main", "dlc", "patch", "ost", "artbook_extra", "save", "doc", "mod", "tool", "other"}},
		{"localization_type", in.LocalizationType, []string{"raw", "fan_zh", "official_zh", "ai_or_mtl", "none", "unknown"}},
		{"platform", in.Platform, []string{"pc", "krkr", "tyranor", "ons", "android", "psp", "switch", "macos", "linux", "other", "none"}},
		{"censorship", in.Censorship, []string{"censored", "uncensored", "unknown", "na"}},
	} {
		if err := enum(v.key, v.value, v.allowed...); err != nil {
			return err
		}
	}
	return required("title", in.Title)
}
func safeAdminURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for key := range query {
		key = strings.ToLower(key)
		for _, s := range []string{"token", "secret", "api_key", "apikey", "api-key", "authorization", "password"} {
			if strings.Contains(key, s) {
				return false
			}
		}
	}
	return true
}
func validateMirror(in MirrorInput) error {
	if err := required("provider", in.Provider); err != nil {
		return err
	}
	if err := enum("availability_state", in.AvailabilityState, "active", "broken", "disabled"); err != nil {
		return err
	}
	hasURL := normalizedText(in.URL).Valid
	if hasURL == (len(in.Files) > 0) {
		return invalid("endpoints", "provide exactly one nonempty URL or file list")
	}
	if hasURL && !safeAdminURL(strings.TrimSpace(*in.URL)) {
		return invalid("url", "must be a safe HTTP or HTTPS URL")
	}
	for i, file := range in.Files {
		if file.PartNo != i+1 || strings.TrimSpace(file.Name) == "" || !safeAdminURL(file.URL) {
			return invalid("files", "require safe URLs and consecutive part numbers starting at 1")
		}
	}
	if in.FileSizeBytes != nil && *in.FileSizeBytes <= 0 {
		return invalid("file_size_bytes", "must be positive")
	}
	return nil
}
