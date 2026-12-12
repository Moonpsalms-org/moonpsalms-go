package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"math/bits"
	"slices"

	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

type MediaSyncer interface {
	Import(context.Context, string, media.Candidate) (works.MediaRegistration, error)
}

func safetyLevel(raw json.RawMessage) string {
	var label string
	if json.Unmarshal(raw, &label) == nil && works.ValidMediaSafety(label) {
		return label
	}
	var number *float64
	if json.Unmarshal(raw, &number) == nil && number != nil && *number >= 0 {
		switch {
		case *number == 0:
			return "safe"
		case *number <= 1:
			return "suggestive"
		default:
			return "explicit"
		}
	}
	return "unrated"
}
func stricterSafety(a, b string) string {
	rank := map[string]int{"safe": 0, "unrated": 1, "suggestive": 2, "explicit": 3}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

func candidateSafety(c MediaCandidate) string {
	missing := func(raw json.RawMessage) bool {
		raw = bytes.TrimSpace(raw)
		return len(raw) == 0 || bytes.Equal(raw, []byte("null"))
	}
	if missing(c.Sexual) {
		return safetyLevel(c.Violence)
	}
	if missing(c.Violence) {
		return safetyLevel(c.Sexual)
	}
	return stricterSafety(safetyLevel(c.Sexual), safetyLevel(c.Violence))
}

func selectMediaCandidates(input []MediaCandidate, maxScreenshots int) []media.Candidate {
	hasCover := false
	levels := map[string]string{}
	for _, c := range input {
		if c.Kind == "cover" {
			hasCover = true
		}
		level := candidateSafety(c)
		if prior, ok := levels[c.URL]; ok {
			level = stricterSafety(prior, level)
		}
		levels[c.URL] = level
	}
	positions := map[string]int{}
	selected := []media.Candidate{}
	dimensions := map[string]MediaCandidate{}
	ranks := map[string]int{"screenshot": 1, "banner": 2, "cover": 3}
	for _, c := range input {
		role := c.Kind
		if role == "cover_sfw" {
			if hasCover {
				continue
			}
			role = "cover"
		}
		if ranks[role] == 0 {
			continue
		}
		candidate := media.Candidate{URL: c.URL, Role: role, SafetyLevel: levels[c.URL], Source: c.Source}
		if prior, ok := dimensions[c.URL]; !ok || compareMediaArea(c, prior) > 0 {
			dimensions[c.URL] = c
		}
		if index, ok := positions[c.URL]; ok {
			if ranks[role] > ranks[selected[index].Role] {
				selected[index] = candidate
			}
			continue
		}
		positions[c.URL] = len(selected)
		selected = append(selected, candidate)
	}
	screenshots := []media.Candidate{}
	for _, c := range selected {
		if c.Role == "screenshot" {
			screenshots = append(screenshots, c)
		}
	}
	maxScreenshots = max(0, maxScreenshots)
	if len(screenshots) > maxScreenshots {
		slices.SortStableFunc(screenshots, func(a, b media.Candidate) int {
			return compareMediaArea(dimensions[b.URL], dimensions[a.URL])
		})
		screenshots = screenshots[:maxScreenshots]
	}
	result := []media.Candidate{}
	nextScreenshot := 0
	for _, c := range selected {
		if c.Role == "screenshot" {
			if nextScreenshot >= len(screenshots) {
				continue
			}
			c = screenshots[nextScreenshot]
			nextScreenshot++
		}
		c.SortOrder = int32(len(result))
		result = append(result, c)
	}
	return result
}

func compareMediaArea(a, b MediaCandidate) int {
	area := func(c MediaCandidate) (uint64, uint64) {
		if c.Width == nil || c.Height == nil || *c.Width <= 0 || *c.Height <= 0 {
			return 0, 0
		}
		// Compare the full product even for untrusted dimensions that exceed uint64.
		return bits.Mul64(uint64(*c.Width), uint64(*c.Height))
	}
	ah, al := area(a)
	bh, bl := area(b)
	if ah < bh || (ah == bh && al < bl) {
		return -1
	}
	if ah > bh || (ah == bh && al > bl) {
		return 1
	}
	return 0
}
