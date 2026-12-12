package httpapi

import (
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func registerPublicWorks(router *gin.Engine, catalog WorkCatalog, mediaBase string, logger *slog.Logger) {
	if strings.TrimSpace(mediaBase) == "" {
		mediaBase = "/media"
	}
	mediaBase = strings.TrimRight(mediaBase, "/")
	router.GET("/api/v1/works", func(c *gin.Context) {
		filter, err := publicWorkFilter(c.Request.URL.RawQuery)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		result, err := catalog.ListPublicWorks(c.Request.Context(), filter)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		response := WorkListResponse{Page: result.Page, PageSize: result.PageSize, Total: result.Total, Items: make([]WorkSummary, 0, len(result.Items))}
		for _, work := range result.Items {
			response.Items = append(response.Items, workSummaryDTO(work, mediaBase))
		}
		c.JSON(http.StatusOK, response)
	})
	router.GET("/api/v1/works/:slug", func(c *gin.Context) {
		slug := c.Param("slug")
		if strings.TrimSpace(slug) == "" || !utf8.ValidString(slug) || strings.ContainsRune(slug, 0) {
			WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{"slug": "must be a nonempty text identifier"}})
			return
		}
		work, err := catalog.GetPublicWorkBySlug(c.Request.Context(), slug)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusOK, workDetailDTO(work, mediaBase))
	})
}

func publicWorkFilter(rawQuery string) (works.PublicWorkFilter, error) {
	filter := works.PublicWorkFilter{Page: 1, PageSize: 20}
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return filter, &InvalidRequestError{Fields: map[string]string{"query": "invalid query encoding"}, Err: err}
	}
	fields := make(map[string]string)
	for _, name := range []string{"page", "page_size", "channel", "content_rating", "q"} {
		if len(query[name]) > 1 {
			fields[name] = "must be provided once"
		}
	}
	for _, entry := range []struct {
		name   string
		target *int64
	}{{"page", &filter.Page}, {"page_size", &filter.PageSize}} {
		if _, ok := query[entry.name]; !ok {
			continue
		}
		value, err := strconv.ParseInt(query.Get(entry.name), 10, 64)
		if err != nil || value < 1 || (entry.name == "page_size" && value > 50) {
			fields[entry.name] = "must be a positive integer"
			if entry.name == "page_size" {
				fields[entry.name] = "must be an integer between 1 and 50"
			}
			continue
		}
		*entry.target = value
	}
	if filter.Page-1 > math.MaxInt64/filter.PageSize {
		fields["page"] = "page offset is too large"
	}
	if values, ok := query["channel"]; ok {
		filter.Channel = values[0]
		if filter.Channel != "galgame" && filter.Channel != "rpg" {
			fields["channel"] = "must be galgame or rpg"
		}
	}
	if values, ok := query["content_rating"]; ok {
		filter.ContentRating = values[0]
		if filter.ContentRating != "sfw" && filter.ContentRating != "nsfw" {
			fields["content_rating"] = "must be sfw or nsfw"
		}
	}
	rawQ := query.Get("q")
	if !utf8.ValidString(rawQ) || strings.ContainsRune(rawQ, 0) || utf8.RuneCountInString(rawQ) > 100 {
		fields["q"] = "must be valid text of at most 100 characters"
	} else {
		filter.Q = strings.TrimSpace(rawQ)
	}
	if len(fields) > 0 {
		return filter, &InvalidRequestError{Fields: fields}
	}
	return filter, nil
}

func mediaDTO(media *works.PublicMedia, base string) *PublicMedia {
	if media == nil {
		return nil
	}
	segments := strings.Split(strings.TrimLeft(media.StorageKey, "/"), "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return &PublicMedia{
		Id: media.ID, Url: base + "/" + strings.Join(segments, "/"),
		ContentType: media.ContentType, SafetyLevel: media.SafetyLevel,
		Width: media.Width, Height: media.Height,
	}
}

func workSummaryDTO(work works.PublicWorkSummary, mediaBase string) WorkSummary {
	return WorkSummary{
		Id: work.ID, Slug: work.Slug, Channel: work.Channel, Title: work.Title,
		ContentRating: work.ContentRating, UpdatedAt: work.UpdatedAt,
		ReleaseDate: work.ReleaseDate, Cover: mediaDTO(work.Cover, mediaBase),
	}
}

func workDetailDTO(work works.PublicWork, mediaBase string) WorkDetail {
	response := WorkDetail{
		Id: work.ID, Slug: work.Slug, Channel: work.Channel, Title: work.Title,
		ContentRating: work.ContentRating, UpdatedAt: work.UpdatedAt, ReleaseDate: work.ReleaseDate,
		Cover: mediaDTO(work.Cover, mediaBase), Banner: mediaDTO(work.Banner, mediaBase),
		Aliases: append([]string{}, work.Aliases...), Titles: []LocalizedText{}, Intros: []LocalizedText{},
		Companies: []Company{}, OfficialLinks: []OfficialLink{}, Screenshots: []PublicMedia{}, ReleaseGroups: []ReleaseGroup{},
	}
	for _, title := range work.Titles {
		response.Titles = append(response.Titles, LocalizedText{Lang: title.Lang, Value: title.Value, IsMachine: title.IsMachine, Source: title.Source})
	}
	for _, intro := range work.Intros {
		response.Intros = append(response.Intros, LocalizedText{Lang: intro.Lang, Value: intro.Value, IsMachine: intro.IsMachine, Source: intro.Source})
	}
	for _, company := range work.Companies {
		response.Companies = append(response.Companies, Company{Name: company.Name, Role: CompanyRole(company.Role)})
	}
	for _, link := range work.OfficialLinks {
		response.OfficialLinks = append(response.OfficialLinks, OfficialLink{Url: link.URL, Source: link.Source, Label: link.Label})
	}
	for _, screenshot := range work.Screenshots {
		response.Screenshots = append(response.Screenshots, *mediaDTO(&screenshot, mediaBase))
	}
	for _, group := range work.ReleaseGroups {
		value := ReleaseGroup{DisplayGroup: ReleaseGroupDisplayGroup(group.DisplayGroup), Releases: []PublicRelease{}}
		for _, release := range group.Releases {
			item := PublicRelease{
				Id: release.ID, Title: release.Title, ResourceRole: release.ResourceRole,
				LocalizationType: release.LocalizationType, Platform: release.Platform, Censorship: release.Censorship,
				GameVersion: release.GameVersion, Notes: release.Notes,
				Languages:          append([]string{}, release.Languages...),
				LocalizationGroups: append([]string{}, release.LocalizationGroups...),
				EditionTags:        append([]string{}, release.EditionTags...), Mirrors: []PublicMirror{},
			}
			for _, mirror := range release.Mirrors {
				entry := PublicMirror{
					Id: mirror.ID, Provider: mirror.Provider, Url: mirror.URL,
					ExtractCode: mirror.ExtractCode, ExtractPassword: mirror.ExtractPassword,
					FileSizeBytes: mirror.FileSizeBytes, Note: mirror.Note,
					IsRecommended: mirror.IsRecommended, Files: []DownloadFile{},
				}
				for _, file := range mirror.Files {
					entry.Files = append(entry.Files, DownloadFile{PartNo: file.PartNo, Name: file.Name, Url: file.URL})
				}
				item.Mirrors = append(item.Mirrors, entry)
			}
			value.Releases = append(value.Releases, item)
		}
		response.ReleaseGroups = append(response.ReleaseGroups, value)
	}
	return response
}
