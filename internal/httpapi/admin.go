package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/oapi-codegen/nullable"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

// AdminCatalog owns work aggregate transactions and returns caller-owned views.
// Implementations support concurrent calls and honor request cancellation.
type AdminCatalog interface {
	ListAdminWorks(context.Context, works.AdminWorkFilter) (works.AdminWorkList, error)
	GetAdminWork(context.Context, string) (works.AdminWork, error)
	CreateWork(context.Context, works.WorkInput) (works.AdminWork, error)
	UpdateWork(context.Context, string, works.WorkPatch) (works.AdminWork, error)
	DeleteWork(context.Context, string) error
	PublishWork(context.Context, string) (works.AdminWork, error)
	TakeDownWork(context.Context, string) (works.AdminWork, error)
	FillWorkMetadata(context.Context, string, works.MetadataFillInput) (works.MetadataFillResult, error)
	CreateRelease(context.Context, string, works.ReleaseInput) (works.AdminRelease, error)
	UpdateRelease(context.Context, string, works.ReleasePatch) (works.AdminRelease, error)
	DeleteRelease(context.Context, string) error
	ReorderReleases(context.Context, string, []string) error
	CreateMirror(context.Context, string, works.MirrorInput) (works.AdminMirror, error)
	UpdateMirror(context.Context, string, works.MirrorPatch) (works.AdminMirror, error)
	DeleteMirror(context.Context, string) error
	ReorderMirrors(context.Context, string, []string) error
}

// decodeAdmin rejects explicit null on non-nullable properties before pointer
// decoding can collapse it into an absent field. DecodeJSON enforces the byte
// limit and single value; the typed decoder rejects unknown nested properties.
func decodeAdmin(c *gin.Context, target any, nullableKeys, required []string) error {
	var raw json.RawMessage
	if err := DecodeJSON(c, &raw, 1<<20); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return &InvalidRequestError{Fields: map[string]string{"body": "must be a JSON object"}}
	}
	for _, key := range required {
		if _, ok := fields[key]; !ok {
			return &InvalidRequestError{Fields: map[string]string{key: "is required"}}
		}
	}
	for key, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) && !slices.Contains(nullableKeys, key) {
			return &InvalidRequestError{Fields: map[string]string{key: "must not be null"}}
		}
	}
	// Nested request fields and array elements are non-nullable.
	for key, value := range fields {
		if slices.Contains(nullableKeys, key) && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			continue
		}
		var item any
		if err := json.Unmarshal(value, &item); err != nil {
			return &InvalidRequestError{Err: err}
		}
		if containsNull(item) {
			return &InvalidRequestError{Fields: map[string]string{key: "must not contain null values"}}
		}
	}
	for _, entry := range []struct {
		name     string
		required []string
	}{
		{"titles", []string{"lang", "value", "is_machine", "source"}},
		{"intros", []string{"lang", "value", "is_machine", "source"}},
		{"companies", []string{"name", "role"}},
		{"official_links", []string{"url", "source", "origin"}},
		{"files", []string{"part_no", "name", "url"}},
	} {
		if value, ok := fields[entry.name]; ok {
			var entries []map[string]json.RawMessage
			if err := json.Unmarshal(value, &entries); err != nil {
				return &InvalidRequestError{Err: err}
			}
			for _, item := range entries {
				for _, key := range entry.required {
					if _, ok := item[key]; !ok {
						return &InvalidRequestError{Fields: map[string]string{entry.name: "missing required property: " + key}}
					}
				}
			}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return &InvalidRequestError{Err: err}
	}
	return nil
}
func optionalPatch[T any](p *T) works.PatchField[T] {
	if p == nil {
		return works.PatchField[T]{}
	}
	return works.PatchField[T]{Set: true,
		Valid: true,
		Value: *p}
}
func nullablePatch[T any](p nullable.Nullable[T]) works.PatchField[T] {
	return works.PatchField[T]{Set: p.IsSpecified(),
		Valid: p.IsSpecified() && !p.IsNull(),
		Value: p.GetOrEmpty()}
}
func stringPatch[T ~string](p *T) works.PatchField[string] {
	if p == nil {
		return works.PatchField[string]{}
	}
	return works.PatchField[string]{Set: true,
		Valid: true,
		Value: string(*p)}
}
func valueOrZero[T any](p *T) T {
	if p != nil {
		return *p
	}
	var zero T
	return zero
}
func convertSlice[A, B any](in []A, fn func(A) B) []B {
	out := make([]B, 0, len(in))
	for _, v := range in {
		out = append(out, fn(v))
	}
	return out
}
func convertedPatch[A, B any](p *[]A, fn func(A) B) works.PatchField[[]B] {
	if p == nil {
		return works.PatchField[[]B]{}
	}
	return works.PatchField[[]B]{Set: true,
		Valid: true,
		Value: convertSlice(*p, fn)}
}
func localizedInput(v LocalizedText) works.LocalizedText {
	return works.LocalizedText{Lang: v.Lang,
		Value:     v.Value,
		IsMachine: v.IsMachine,
		Source:    v.Source}
}
func companyInput(v Company) works.Company {
	return works.Company{Name: v.Name,
		Role: string(v.Role)}
}
func linkInput(v AdminOfficialLink) works.OfficialLink {
	return works.OfficialLink{ImportLink: works.ImportLink{URL: v.Url,
		Source: v.Source,
		Label:  v.Label},
		Origin: string(v.Origin)}
}
func fileInput(v DownloadFile) works.ImportFile {
	return works.ImportFile{PartNo: v.PartNo,
		Name: v.Name,
		URL:  v.Url}
}

func registerAdmin(router *gin.Engine, service AdminCatalog, sessions SessionService, base string, logger *slog.Logger) {
	if strings.TrimSpace(base) == "" {
		base = "/media"
	}
	base = strings.TrimRight(base, "/")
	admin := router.Group("/api/admin", RequireAdmin(sessions, logger))
	admin.GET("/works", func(c *gin.Context) {
		filter, err := publicWorkFilter(c.Request.URL.RawQuery)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		query, _ := url.ParseQuery(c.Request.URL.RawQuery)
		if len(query["publication_state"]) > 1 || (query.Has("publication_state") && !slices.Contains([]string{"draft", "published", "taken_down"}, query.Get("publication_state"))) {
			WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{"publication_state": "must be draft, published or taken_down"}})
			return
		}
		result, err := service.ListAdminWorks(c.Request.Context(), works.AdminWorkFilter{PublicWorkFilter: filter,
			PublicationState: query.Get("publication_state")})
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		response := AdminWorkList{Items: []AdminWorkSummary{},
			Page:     result.Page,
			PageSize: result.PageSize,
			Total:    result.Total}
		for _, w := range result.Items {
			response.Items = append(response.Items, adminSummaryDTO(w, base))
		}
		c.JSON(http.StatusOK, response)
	})
	admin.GET("/works/:id", func(c *gin.Context) {
		result, err := service.GetAdminWork(c.Request.Context(), c.Param("id"))
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusOK, adminWorkDTO(result, base))
	})
	admin.POST("/works", func(c *gin.Context) {
		var body WorkCreate
		if err := decodeAdmin(c, &body, nil, []string{"title", "channel", "content_rating"}); err != nil {
			WriteError(c, logger, err)
			return
		}
		if body.Slug != nil && strings.TrimSpace(*body.Slug) == "" {
			WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{"slug": "must not be blank"}})
			return
		}
		in := works.WorkInput{Slug: valueOrZero(body.Slug),
			Channel:       string(body.Channel),
			Title:         body.Title,
			ContentRating: string(body.ContentRating),
			ReleaseDate:   body.ReleaseDate,
			Aliases:       valueOrZero(body.Aliases),
			Titles:        convertSlice(valueOrZero(body.Titles), localizedInput),
			Intros:        convertSlice(valueOrZero(body.Intros), localizedInput),
			Companies:     convertSlice(valueOrZero(body.Companies), companyInput),
			OfficialLinks: convertSlice(valueOrZero(body.OfficialLinks), linkInput)}
		result, err := service.CreateWork(c.Request.Context(), in)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusCreated, adminWorkDTO(result, base))
	})
	admin.PATCH("/works/:id", func(c *gin.Context) {
		var body WorkPatch
		if err := decodeAdmin(c, &body, []string{"release_date", "cover_media_id"}, nil); err != nil {
			WriteError(c, logger, err)
			return
		}
		p := works.WorkPatch{Slug: optionalPatch(body.Slug),
			Channel:       stringPatch(body.Channel),
			Title:         optionalPatch(body.Title),
			ContentRating: stringPatch(body.ContentRating),
			CoverMediaID:  nullablePatch(body.CoverMediaId),
			ReleaseDate:   nullablePatch(body.ReleaseDate),
			Aliases:       optionalPatch(body.Aliases),
			Titles:        convertedPatch(body.Titles, localizedInput),
			Intros:        convertedPatch(body.Intros, localizedInput),
			Companies:     convertedPatch(body.Companies, companyInput),
			OfficialLinks: convertedPatch(body.OfficialLinks, linkInput),
			UnlockFields:  valueOrZero(body.UnlockFields)}
		result, err := service.UpdateWork(c.Request.Context(), c.Param("id"), p)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusOK, adminWorkDTO(result, base))
	})
	admin.DELETE("/works/:id", func(c *gin.Context) {
		if err := service.DeleteWork(c.Request.Context(), c.Param("id")); err != nil {
			WriteError(c, logger, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
	admin.POST("/works/:id/publish", func(c *gin.Context) {
		result, err := service.PublishWork(c.Request.Context(), c.Param("id"))
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusOK, adminWorkDTO(result, base))
	})
	admin.POST("/works/:id/takedown", func(c *gin.Context) {
		result, err := service.TakeDownWork(c.Request.Context(), c.Param("id"))
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusOK, adminWorkDTO(result, base))
	})
	admin.POST("/works/:id/releases", func(c *gin.Context) {
		var b ReleaseCreate
		if err := decodeAdmin(c, &b, nil, []string{"display_group", "resource_role", "title", "localization_type", "platform", "censorship"}); err != nil {
			WriteError(c, logger, err)
			return
		}
		in := works.ReleaseInput{DisplayGroup: string(b.DisplayGroup),
			ResourceRole:       string(b.ResourceRole),
			Title:              b.Title,
			LocalizationType:   string(b.LocalizationType),
			Languages:          valueOrZero(b.Languages),
			Platform:           string(b.Platform),
			GameVersion:        b.GameVersion,
			LocalizationGroups: valueOrZero(b.LocalizationGroups),
			EditionTags:        valueOrZero(b.EditionTags),
			Censorship:         string(b.Censorship),
			Notes:              b.Notes,
			SortOrder:          valueOrZero(b.SortOrder)}
		result, err := service.CreateRelease(c.Request.Context(), c.Param("id"), in)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusCreated, adminReleaseDTO(result))
	})
	admin.PATCH("/releases/:id", func(c *gin.Context) {
		var b ReleasePatch
		if err := decodeAdmin(c, &b, []string{"game_version", "notes"}, nil); err != nil {
			WriteError(c, logger, err)
			return
		}
		p := works.ReleasePatch{DisplayGroup: stringPatch(b.DisplayGroup),
			ResourceRole:       stringPatch(b.ResourceRole),
			Title:              optionalPatch(b.Title),
			LocalizationType:   stringPatch(b.LocalizationType),
			Languages:          optionalPatch(b.Languages),
			Platform:           stringPatch(b.Platform),
			GameVersion:        nullablePatch(b.GameVersion),
			LocalizationGroups: optionalPatch(b.LocalizationGroups),
			EditionTags:        optionalPatch(b.EditionTags),
			Censorship:         stringPatch(b.Censorship),
			Notes:              nullablePatch(b.Notes),
			SortOrder:          optionalPatch(b.SortOrder),
			PublicationState:   stringPatch(b.PublicationState),
			UnlockFields:       valueOrZero(b.UnlockFields)}
		result, err := service.UpdateRelease(c.Request.Context(), c.Param("id"), p)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusOK, adminReleaseDTO(result))
	})
	admin.DELETE("/releases/:id", func(c *gin.Context) {
		if err := service.DeleteRelease(c.Request.Context(), c.Param("id")); err != nil {
			WriteError(c, logger, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
	admin.PUT("/works/:id/releases/order", func(c *gin.Context) {
		var b OrderRequest
		if err := decodeAdmin(c, &b, nil, []string{"ids"}); err != nil {
			WriteError(c, logger, err)
			return
		}
		if err := service.ReorderReleases(c.Request.Context(), c.Param("id"), b.Ids); err != nil {
			WriteError(c, logger, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
	admin.POST("/releases/:id/mirrors", func(c *gin.Context) {
		var b MirrorCreate
		if err := decodeAdmin(c, &b, nil, []string{"provider"}); err != nil {
			WriteError(c, logger, err)
			return
		}
		if b.AvailabilityState != nil && !b.AvailabilityState.Valid() {
			WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{"availability_state": "must be active, broken or disabled"}})
			return
		}
		in := works.MirrorInput{Provider: b.Provider,
			URL:               b.Url,
			Files:             convertSlice(valueOrZero(b.Files), fileInput),
			ExtractCode:       b.ExtractCode,
			ExtractPassword:   b.ExtractPassword,
			FileSizeBytes:     b.FileSizeBytes,
			Note:              b.Note,
			IsRecommended:     valueOrZero(b.IsRecommended),
			SortOrder:         valueOrZero(b.SortOrder),
			AvailabilityState: string(valueOrZero(b.AvailabilityState))}
		result, err := service.CreateMirror(c.Request.Context(), c.Param("id"), in)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusCreated, adminMirrorDTO(result))
	})
	admin.PATCH("/mirrors/:id", func(c *gin.Context) {
		var b MirrorPatch
		if err := decodeAdmin(c, &b, []string{"url", "extract_code", "extract_password", "file_size_bytes", "note"}, nil); err != nil {
			WriteError(c, logger, err)
			return
		}
		p := works.MirrorPatch{Provider: optionalPatch(b.Provider),
			URL:               nullablePatch(b.Url),
			Files:             convertedPatch(b.Files, fileInput),
			ExtractCode:       nullablePatch(b.ExtractCode),
			ExtractPassword:   nullablePatch(b.ExtractPassword),
			FileSizeBytes:     nullablePatch(b.FileSizeBytes),
			Note:              nullablePatch(b.Note),
			IsRecommended:     optionalPatch(b.IsRecommended),
			SortOrder:         optionalPatch(b.SortOrder),
			AvailabilityState: stringPatch(b.AvailabilityState),
			UnlockFields:      valueOrZero(b.UnlockFields)}
		result, err := service.UpdateMirror(c.Request.Context(), c.Param("id"), p)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusOK, adminMirrorDTO(result))
	})
	admin.DELETE("/mirrors/:id", func(c *gin.Context) {
		if err := service.DeleteMirror(c.Request.Context(), c.Param("id")); err != nil {
			WriteError(c, logger, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
	admin.PUT("/releases/:id/mirrors/order", func(c *gin.Context) {
		var b OrderRequest
		if err := decodeAdmin(c, &b, nil, []string{"ids"}); err != nil {
			WriteError(c, logger, err)
			return
		}
		if err := service.ReorderMirrors(c.Request.Context(), c.Param("id"), b.Ids); err != nil {
			WriteError(c, logger, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}

func containsNull(value any) bool {
	if value == nil {
		return true
	}
	switch v := value.(type) {
	case map[string]any:
		for _, item := range v {
			if containsNull(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if containsNull(item) {
				return true
			}
		}
	}
	return false
}
