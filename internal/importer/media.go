package importer

import (
	"context"
	"encoding/json"

	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

type MediaSyncer interface {
	Import(context.Context, string, media.Candidate) (works.MediaRegistration, error)
}
type MediaOptions struct {
	Syncer         MediaSyncer
	MaxScreenshots int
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

func selectMediaCandidates(input []MediaCandidate, maxScreenshots int) []media.Candidate {
	hasCover := false
	levels := map[string]string{}
	for _, c := range input {
		if c.Kind == "cover" {
			hasCover = true
		}
		level := stricterSafety(safetyLevel(c.Sexual), safetyLevel(c.Violence))
		if prior, ok := levels[c.URL]; ok {
			level = stricterSafety(prior, level)
		}
		levels[c.URL] = level
	}
	positions := map[string]int{}
	selected := []media.Candidate{}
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
		if index, ok := positions[c.URL]; ok {
			if ranks[role] > ranks[selected[index].Role] {
				selected[index] = candidate
			}
			continue
		}
		positions[c.URL] = len(selected)
		selected = append(selected, candidate)
	}
	result := []media.Candidate{}
	screenshots := 0
	for _, c := range selected {
		if c.Role == "screenshot" {
			if screenshots >= maxScreenshots {
				continue
			}
			screenshots++
		}
		c.SortOrder = int32(len(result))
		result = append(result, c)
	}
	return result
}
