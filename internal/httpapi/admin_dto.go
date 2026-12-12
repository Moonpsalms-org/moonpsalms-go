package httpapi

import (
	"encoding/json"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func adminSummaryDTO(v works.AdminWorkSummary, base string) AdminWorkSummary {
	return AdminWorkSummary{Id: v.ID,
		Slug:             v.Slug,
		Channel:          AdminWorkSummaryChannel(v.Channel),
		Title:            v.Title,
		ContentRating:    AdminWorkSummaryContentRating(v.ContentRating),
		ReleaseDate:      v.ReleaseDate,
		CoverMediaId:     v.CoverMediaID,
		Cover:            mediaDTO(v.Cover, base),
		PublicationState: AdminWorkSummaryPublicationState(v.PublicationState),
		PublishedAt:      v.PublishedAt,
		UpdatedAt:        v.UpdatedAt}
}
func adminWorkDTO(v works.AdminWork, base string) AdminWork {
	response := AdminWork{Id: v.ID,
		Slug:             v.Slug,
		Channel:          AdminWorkChannel(v.Channel),
		Title:            v.Title,
		ContentRating:    AdminWorkContentRating(v.ContentRating),
		ReleaseDate:      v.ReleaseDate,
		CoverMediaId:     v.CoverMediaID,
		Cover:            mediaDTO(v.Cover, base),
		PublicationState: AdminWorkPublicationState(v.PublicationState),
		PublishedAt:      v.PublishedAt,
		UpdatedAt:        v.UpdatedAt,
		CreatedAt:        v.CreatedAt,
		Aliases:          append([]string{}, v.Aliases...),
		LockedFields:     append([]string{}, v.LockedFields...),
		Titles:           []LocalizedText{},
		Intros:           []LocalizedText{},
		Companies:        []Company{},
		OfficialLinks:    []AdminOfficialLink{},
		Media:            []AdminMedia{},
		Releases:         []AdminRelease{},
		ExternalRefs:     []AdminExternalRef{},
		FieldProvenance:  map[string]any{}}
	for _, x := range v.Titles {
		response.Titles = append(response.Titles, LocalizedText{Lang: x.Lang,
			Value:     x.Value,
			IsMachine: x.IsMachine,
			Source:    x.Source})
	}
	for _, x := range v.Intros {
		response.Intros = append(response.Intros, LocalizedText{Lang: x.Lang,
			Value:     x.Value,
			IsMachine: x.IsMachine,
			Source:    x.Source})
	}
	for _, x := range v.Companies {
		response.Companies = append(response.Companies, Company{Name: x.Name,
			Role: CompanyRole(x.Role)})
	}
	for _, x := range v.OfficialLinks {
		response.OfficialLinks = append(response.OfficialLinks, AdminOfficialLink{Url: x.URL,
			Source: x.Source,
			Label:  x.Label,
			Origin: AdminOfficialLinkOrigin(x.Origin)})
	}
	for key, raw := range v.FieldProvenance {
		response.FieldProvenance[key] = json.RawMessage(raw)
	}
	for _, x := range v.Media {
		response.Media = append(response.Media, adminMediaDTO(x, base))
	}
	for _, x := range v.Releases {
		response.Releases = append(response.Releases, adminReleaseDTO(x))
	}
	for _, x := range v.ExternalRefs {
		response.ExternalRefs = append(response.ExternalRefs, AdminExternalRef{Id: x.ID,
			EntityId:           x.EntityID,
			EntityType:         x.EntityType,
			Source:             x.Source,
			ExternalEntityKind: x.ExternalEntityKind,
			ExternalId:         x.ExternalID,
			Origin:             x.Origin,
			CreatedAt:          x.CreatedAt,
			UpdatedAt:          x.UpdatedAt})
	}
	return response
}
func adminReleaseDTO(v works.AdminRelease) AdminRelease {
	response := AdminRelease{Id: v.ID,
		WorkId:             v.WorkID,
		Title:              v.Title,
		DisplayGroup:       AdminReleaseDisplayGroup(v.DisplayGroup),
		ResourceRole:       AdminReleaseResourceRole(v.ResourceRole),
		LocalizationType:   AdminReleaseLocalizationType(v.LocalizationType),
		Languages:          append([]string{}, v.Languages...),
		Platform:           AdminReleasePlatform(v.Platform),
		GameVersion:        v.GameVersion,
		LocalizationGroups: append([]string{}, v.LocalizationGroups...),
		EditionTags:        append([]string{}, v.EditionTags...),
		Censorship:         AdminReleaseCensorship(v.Censorship),
		Notes:              v.Notes,
		SortOrder:          v.SortOrder,
		PublicationState:   AdminReleasePublicationState(v.PublicationState),
		PublishedAt:        v.PublishedAt,
		LockedFields:       append([]string{}, v.LockedFields...),
		Imported:           v.Imported,
		Mirrors:            []AdminMirror{},
		CreatedAt:          v.CreatedAt,
		UpdatedAt:          v.UpdatedAt}
	for _, m := range v.Mirrors {
		response.Mirrors = append(response.Mirrors, adminMirrorDTO(m))
	}
	return response
}
func adminMirrorDTO(v works.AdminMirror) AdminMirror {
	response := AdminMirror{Id: v.ID,
		ReleaseId:         v.ReleaseID,
		Provider:          v.Provider,
		Url:               v.URL,
		Files:             []DownloadFile{},
		ExtractCode:       v.ExtractCode,
		ExtractPassword:   v.ExtractPassword,
		FileSizeBytes:     v.FileSizeBytes,
		Note:              v.Note,
		IsRecommended:     v.IsRecommended,
		SortOrder:         v.SortOrder,
		AvailabilityState: AdminMirrorAvailabilityState(v.AvailabilityState),
		LockedFields:      append([]string{}, v.LockedFields...),
		Imported:          v.Imported,
		CreatedAt:         v.CreatedAt,
		UpdatedAt:         v.UpdatedAt}
	for _, f := range v.Files {
		response.Files = append(response.Files, DownloadFile{PartNo: f.PartNo,
			Name: f.Name,
			Url:  f.URL})
	}
	return response
}
