package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/metadata"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

// MetadataFetcher retrieves normalized suggestions without database access.
// Implementations honor cancellation, support concurrent calls, and return only
// safe classified errors and suggestions scrubbed of configured credentials.
type MetadataFetcher interface {
	Fetch(context.Context, string, string) (metadata.Suggestion, error)
}

func metadataWorkID(raw string) bool {
	if raw == "" || raw[0] < '1' || raw[0] > '9' {
		return false
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return false
		}
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	return err == nil && id > 0
}
func metadataUnavailable(c *gin.Context) {
	writeErrorResponse(c, http.StatusServiceUnavailable, ErrorResponse{Code: "service_unavailable", Message: "metadata service is unavailable"})
}
func registerMetadata(router *gin.Engine, service AdminCatalog, fetcher MetadataFetcher, sessions SessionService, base string, logger *slog.Logger) {
	if strings.TrimSpace(base) == "" {
		base = "/media"
	}
	base = strings.TrimRight(base, "/")
	admin := router.Group("/api/admin", RequireAdmin(sessions, logger))
	admin.POST("/works/:id/metadata-fill", func(c *gin.Context) {
		id := c.Param("id")
		if !metadataWorkID(id) {
			WriteError(c, logger, works.ErrNotFound)
			return
		}
		var body MetadataFillRequest
		if err := decodeAdmin(c, &body, nil, []string{"source", "external_id"}); err != nil {
			WriteError(c, logger, err)
			return
		}
		source := strings.ToLower(strings.TrimSpace(body.Source))
		if source != "vndb" && source != "bangumi" && source != "nextmoe" {
			WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{"source": "must be vndb, bangumi or nextmoe"}})
			return
		}
		source, externalID, err := metadata.ValidateInput(source, body.ExternalId)
		if err != nil {
			WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{"external_id": "must be a positive source ID (VNDB: v followed by digits)"}})
			return
		}
		if service == nil {
			metadataUnavailable(c)
			return
		}
		if _, err := service.GetAdminWork(c.Request.Context(), id); err != nil {
			WriteError(c, logger, err)
			return
		}
		if fetcher == nil {
			metadataUnavailable(c)
			return
		}
		suggestion, err := fetcher.Fetch(c.Request.Context(), source, externalID)
		if err != nil {
			// Only classified errors cross this untrusted network boundary. Even
			// an unexpected fetcher implementation cannot expose raw details.
			classified := metadata.ErrUpstream
			for _, kind := range []error{metadata.ErrInvalidInput, metadata.ErrNotFound, metadata.ErrRateLimited, metadata.ErrUpstreamAuth, metadata.ErrUpstream} {
				if errors.Is(err, kind) {
					classified = kind
					break
				}
			}
			err = classified
			if ctxErr := c.Request.Context().Err(); ctxErr != nil {
				err = ctxErr
			}
			WriteError(c, logger, err)
			return
		}
		result, err := service.FillWorkMetadata(c.Request.Context(), id, works.MetadataFillInput{Source: source, Apply: valueOrZero(body.Apply), Suggestion: metadataInput(suggestion)})
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		response := MetadataFillResponse{Applied: result.Applied, FilledFields: append([]string{}, result.FilledFields...), CandidateFields: append([]string{}, result.CandidateFields...), SkippedFields: []MetadataFieldSkip{}, Suggestion: metadataSuggestionDTO(result.Suggestion), Work: adminWorkDTO(result.Work, base)}
		for _, skip := range result.SkippedFields {
			response.SkippedFields = append(response.SkippedFields, MetadataFieldSkip{Field: skip.Field, Reason: MetadataFieldSkipReason(skip.Reason)})
		}
		c.JSON(http.StatusOK, response)
	})
}
func metadataInput(v metadata.Suggestion) works.MetadataSuggestion {
	text := func(t metadata.Text) works.LocalizedText {
		return works.LocalizedText{Lang: t.Lang, Value: t.Value, IsMachine: t.IsMachine, Source: t.Source}
	}
	return works.MetadataSuggestion{Title: v.Title, ReleaseDate: v.ReleaseDate, ContentRating: v.ContentRating, Titles: convertSlice(v.Titles, text), Intros: convertSlice(v.Intros, text), Aliases: append([]string{}, v.Aliases...), Companies: convertSlice(v.Companies, func(c metadata.Company) works.Company { return works.Company{Name: c.Name, Role: c.Role} }), OfficialLinks: convertSlice(v.OfficialLinks, func(l metadata.Link) works.ImportLink {
		link := works.ImportLink{URL: l.URL, Source: l.Source}
		if l.Label != "" {
			link.Label = &l.Label
		}
		return link
	})}
}
func metadataSuggestionDTO(v works.MetadataSuggestion) MetadataSuggestion {
	text := func(t works.LocalizedText) LocalizedText {
		return LocalizedText{Lang: t.Lang, Value: t.Value, IsMachine: t.IsMachine, Source: t.Source}
	}
	response := MetadataSuggestion{Title: v.Title, ContentRating: MetadataSuggestionContentRating(v.ContentRating), Titles: convertSlice(v.Titles, text), Intros: convertSlice(v.Intros, text), Aliases: append([]string{}, v.Aliases...), Companies: convertSlice(v.Companies, func(c works.Company) Company { return Company{Name: c.Name, Role: CompanyRole(c.Role)} }), OfficialLinks: convertSlice(v.OfficialLinks, func(l works.ImportLink) OfficialLink {
		return OfficialLink{Url: l.URL, Source: l.Source, Label: l.Label}
	})}
	if v.ReleaseDate != "" {
		response.ReleaseDate = &v.ReleaseDate
	}
	return response
}
