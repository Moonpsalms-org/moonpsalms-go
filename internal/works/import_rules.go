package works

import (
	"slices"
	"strings"
	"unicode"
)

type releaseValues struct {
	DisplayGroup     string
	Title            string
	LocalizationType string
	Platform         string
	EditionTags      []string
	Censorship       string
}

// Resource labels are private and read-only after package initialization.
var resourceRoleLabels = map[string]string{
	"main": "本体", "dlc": "DLC", "patch": "补丁", "ost": "原声带",
	"artbook_extra": "画集与附属资料", "save": "存档", "doc": "文档",
	"mod": "Mod", "tool": "工具", "other": "其他",
}

func normalizeRelease(r ImportRelease, rating string) releaseValues {
	v := releaseValues{DisplayGroup: "extra", LocalizationType: r.LocalizationType, Platform: r.PlatformOrSource, EditionTags: append([]string{}, r.EditionTags...), Censorship: "unknown"}
	switch r.ResourceRole {
	case "main", "dlc":
		v.DisplayGroup = "base"
	case "patch", "save", "mod", "tool":
		v.DisplayGroup = "patch_tool"
	}
	if v.LocalizationType == "multi" {
		v.LocalizationType = "raw"
		if slices.Contains(r.Languages, "zh-Hans") || slices.Contains(r.Languages, "zh-Hant") {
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
	if rating == "sfw" || (r.ResourceRole != "main" && r.ResourceRole != "dlc" && r.ResourceRole != "patch" && r.ResourceRole != "mod") {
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
	parts := []string{resourceRoleLabels[r.ResourceRole], v.Platform, v.LocalizationType}
	if r.GameVersion != nil && *r.GameVersion != "" {
		parts = append(parts, *r.GameVersion)
	}
	v.Title = strings.Join(parts, " · ")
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
