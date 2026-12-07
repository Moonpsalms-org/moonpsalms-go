package works

import (
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sayafx/moonpsalms-go/internal/store"
)

type releaseValues struct {
	DisplayGroup       string
	Title              string
	LocalizationType   string
	Platform           string
	EditionTags        []string
	Censorship         string
	ResourceRole       string
	Languages          []string
	GameVersion        pgtype.Text
	LocalizationGroups []string
}

// Resource labels are private and read-only after package initialization.
var resourceRoleLabels = map[string]string{
	"main": "本体", "dlc": "DLC", "patch": "补丁", "ost": "原声带",
	"artbook_extra": "画集与附属资料", "save": "存档", "doc": "文档",
	"mod": "Mod", "tool": "工具", "other": "其他",
}

func normalizeRelease(r ImportRelease, rating string, prior store.ResourceRelease) releaseValues {
	v := releaseValues{DisplayGroup: "extra", ResourceRole: r.ResourceRole, Languages: r.Languages, GameVersion: nullable(r.GameVersion), LocalizationGroups: r.LocalizationGroups, LocalizationType: r.LocalizationType, Platform: r.PlatformOrSource, EditionTags: append([]string{}, r.EditionTags...), Censorship: "unknown"}
	if IsLocked(prior.LockedFields, ReleaseFieldLanguages) {
		v.Languages = prior.Languages
	}
	if v.LocalizationType == "multi" {
		v.LocalizationType = "raw"
		if slices.Contains(v.Languages, "zh-Hans") || slices.Contains(v.Languages, "zh-Hant") {
			v.LocalizationType = "official_zh"
		}
	}
	switch v.Platform {
	case "steam", "dl", "dvd_bd":
		if !slices.Contains(v.EditionTags, v.Platform) {
			v.EditionTags = append(v.EditionTags, v.Platform)
		}
		v.Platform = "pc"
	case "emulator":
		v.Platform = "other"
	}
	// Resolve source locks before deriving fields from their effective values.
	if IsLocked(prior.LockedFields, ReleaseFieldResourceRole) {
		v.ResourceRole = prior.ResourceRole
	}
	if IsLocked(prior.LockedFields, ReleaseFieldLocalizationType) {
		v.LocalizationType = prior.LocalizationType
	}
	if IsLocked(prior.LockedFields, ReleaseFieldPlatform) {
		v.Platform = prior.Platform
	}
	if IsLocked(prior.LockedFields, ReleaseFieldEditionTags) {
		v.EditionTags = prior.EditionTags
	}
	if IsLocked(prior.LockedFields, ReleaseFieldGameVersion) {
		v.GameVersion = prior.GameVersion
	}
	if IsLocked(prior.LockedFields, ReleaseFieldLocalizationGroups) {
		v.LocalizationGroups = prior.LocalizationGroups
	}
	switch v.ResourceRole {
	case "main", "dlc":
		v.DisplayGroup = "base"
	case "patch", "save", "mod", "tool":
		v.DisplayGroup = "patch_tool"
	}
	if rating == "sfw" || (v.ResourceRole != "main" && v.ResourceRole != "dlc" && v.ResourceRole != "patch" && v.ResourceRole != "mod") {
		v.Censorship = "na"
	} else {
		for _, tag := range r.CensorshipTags {
			tag = strings.ToLower(tag)
			if strings.Contains(tag, "无修") || strings.Contains(tag, "無修") || strings.Contains(tag, "无码") || strings.Contains(tag, "無碼") || tag == "uncensored" {
				v.Censorship = "uncensored"
				break
			}
			if strings.Contains(tag, "有码") || strings.Contains(tag, "有碼") || strings.Contains(tag, "修正あり") || tag == "censored" {
				v.Censorship = "censored"
			}
		}
	}
	parts := []string{resourceRoleLabels[v.ResourceRole], v.Platform, v.LocalizationType}
	if v.GameVersion.Valid && v.GameVersion.String != "" {
		parts = append(parts, v.GameVersion.String)
	}
	v.Title = strings.Join(parts, " · ")
	if IsLocked(prior.LockedFields, ReleaseFieldDisplayGroup) {
		v.DisplayGroup = prior.DisplayGroup
	}
	if IsLocked(prior.LockedFields, ReleaseFieldTitle) {
		v.Title = prior.Title
	}
	if IsLocked(prior.LockedFields, ReleaseFieldCensorship) {
		v.Censorship = prior.Censorship
	}
	return v
}

func importSlug(title, workKey string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(title) {
		if b.Len() >= 80 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastDash = false
		} else if b.Len() > 0 && !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	stem := strings.Trim(b.String(), "-")
	if stem == "" {
		stem = "work"
	}
	return stem + "-" + workKey
}
