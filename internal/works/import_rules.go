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

var resourceRoleLabels = map[string]string{
	"main": "本体", "dlc": "DLC", "patch": "补丁", "ost": "原声带",
	"artbook_extra": "画集与附属资料", "save": "存档", "doc": "文档",
	"mod": "Mod", "tool": "工具", "other": "其他",
}

var platformLabels = map[string]string{
	"pc": "PC", "krkr": "Kirikiri", "tyranor": "Tyranor", "ons": "ONScripter",
	"android": "Android", "psp": "PSP", "switch": "Switch", "macos": "macOS",
	"linux": "Linux", "other": "其他平台", "none": "无平台",
}

var localizationTypeLabels = map[string]string{
	"official_zh": "官方中文", "fan_zh": "民间汉化", "raw": "原版生肉",
	"ai_or_mtl": "机翻/AI汉化", "none": "无语言依赖", "unknown": "语言未知",
}

func channelEditionTag(tag string) string {
	key := strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, tag))
	switch key {
	case "steam", "steam版":
		return "Steam 版"
	case "dl", "dl版":
		return "DL 版"
	case "dvd_bd", "dvd/bd", "dvd/bd版":
		return "DVD/BD 版"
	}
	return ""
}

func isEngineRewrite(value string) bool {
	value = strings.ToLower(strings.Join(strings.Fields(value), " "))
	return strings.Contains(value, "ren'py rewrite") || strings.Contains(value, "renpy rewrite")
}

func normalizeRelease(r ImportRelease, rating string, prior store.ResourceRelease) releaseValues {
	v := releaseValues{
		DisplayGroup:       "extra",
		ResourceRole:       r.ResourceRole,
		Languages:          r.Languages,
		GameVersion:        nullable(r.GameVersion),
		LocalizationGroups: []string{},
		LocalizationType:   r.LocalizationType,
		Platform:           r.PlatformOrSource,
		EditionTags:        []string{},
		Censorship:         "unknown",
	}
	addTag := func(tag string) {
		tag = strings.TrimSpace(tag)
		if tag == "" || slices.Contains([]string{"18禁ゲーム", "一般ゲーム", "同人ゲーム"}, tag) {
			return
		}
		if channel := channelEditionTag(tag); channel != "" {
			tag = channel
		} else if isEngineRewrite(tag) {
			tag = "Ren'Py rewrite"
		}
		if !slices.Contains(v.EditionTags, tag) {
			v.EditionTags = append(v.EditionTags, tag)
		}
	}
	for _, tag := range r.EditionTags {
		addTag(tag)
	}
	for _, group := range r.LocalizationGroups {
		if isEngineRewrite(group) {
			addTag("Ren'Py rewrite")
		} else {
			v.LocalizationGroups = append(v.LocalizationGroups, group)
		}
	}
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
		addTag(v.Platform)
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
	localization := localizationTypeLabels[v.LocalizationType]
	if len(v.LocalizationGroups) > 0 {
		localization += "（" + strings.Join(v.LocalizationGroups, " / ") + "）"
	}
	parts := []string{resourceRoleLabels[v.ResourceRole], platformLabels[v.Platform], localization}
	for _, tag := range v.EditionTags {
		if channelEditionTag(tag) == "" {
			parts = append(parts, tag)
		}
	}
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
