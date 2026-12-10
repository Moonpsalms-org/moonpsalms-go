package metadata

import (
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var vndbBBCodePattern = regexp.MustCompile(`(?i)\[/?(?:url|b|i|u|s|quote|spoiler|code)(?:=[^\]]*)?\]`)

func cleanText(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", ""))
}

type upstreamText struct {
	Lang, Value, Title string
	IsMachine          bool `json:"is_machine"`
	Main               bool
}
type vndbWork struct {
	Title, Alttitle, Released, Description string
	Titles                                 []upstreamText
	Developers                             []struct{ Name, Original string }
}

func emptySuggestion() Suggestion {
	return Suggestion{Titles: []Text{}, Intros: []Text{}, Aliases: []string{}, Companies: []Company{}, OfficialLinks: []Link{}}
}
func textValue(lang, value, source string, machine bool) Text {
	return Text{Lang: cleanText(lang), Value: cleanText(value), Source: source, IsMachine: machine}
}
func addTitle(s *Suggestion, lang, value, source string) {
	t := textValue(lang, value, source, false)
	if t.Lang == "" || t.Value == "" {
		return
	}
	for _, prior := range s.Titles {
		if prior.Lang == t.Lang && prior.Value == t.Value {
			return
		}
	}
	s.Titles = append(s.Titles, t)
}
func preferred(titles []Text, languages ...string) string {
	for _, lang := range languages {
		for _, t := range titles {
			if t.Lang == lang {
				return t.Value
			}
		}
	}
	return ""
}
func aliases(s *Suggestion, extra ...string) {
	values := append([]string{}, extra...)
	for _, t := range s.Titles {
		values = append(values, t.Value)
	}
	for _, value := range values {
		value = cleanText(value)
		if value != "" && value != s.Title && !slices.Contains(s.Aliases, value) {
			s.Aliases = append(s.Aliases, value)
		}
	}
	slices.Sort(s.Aliases)
}
func normalize(source string, raw []byte) (Suggestion, error) {
	s := emptySuggestion()
	switch source {
	case "vndb":
		var payload struct{ Results []vndbWork }
		if json.Unmarshal(raw, &payload) != nil {
			return s, ErrUpstream
		}
		if len(payload.Results) == 0 {
			return s, ErrNotFound
		}
		w := payload.Results[0]
		main := ""
		for _, t := range w.Titles {
			addTitle(&s, t.Lang, t.Title, source)
			if main == "" && t.Main {
				main = cleanText(t.Title)
			}
		}
		s.Title = preferred(s.Titles, "zh-Hans", "ja")
		if s.Title == "" {
			s.Title = main
		}
		if s.Title == "" {
			s.Title = cleanText(w.Title)
		}
		if s.Title == "" && len(s.Titles) > 0 {
			s.Title = s.Titles[0].Value
		}
		aliases(&s, w.Alttitle)
		description := vndbBBCodePattern.ReplaceAllString(w.Description, "")
		if description = cleanText(description); description != "" {
			s.Intros = append(s.Intros, textValue("en", description, source, false))
		}
		if date := cleanText(w.Released); date != "" && !strings.EqualFold(date, "TBA") {
			s.ReleaseDate = date
		}
		for _, company := range w.Developers {
			name := cleanText(company.Original)
			if name == "" {
				name = cleanText(company.Name)
			}
			if name != "" {
				s.Companies = append(s.Companies, Company{Name: name, Role: "developer"})
			}
		}
	case "bangumi":
		var w struct {
			NameCN              string `json:"name_cn"`
			Name, Summary, Date string
			NSFW                *bool
		}
		if json.Unmarshal(raw, &w) != nil {
			return s, ErrUpstream
		}
		addTitle(&s, "zh-Hans", w.NameCN, source)
		addTitle(&s, "ja", w.Name, source)
		s.Title = preferred(s.Titles, "zh-Hans", "ja")
		aliases(&s)
		if summary := cleanText(w.Summary); summary != "" {
			s.Intros = append(s.Intros, textValue("zh-Hans", summary, source, false))
		}
		s.ReleaseDate = cleanText(w.Date)
		if w.NSFW != nil {
			s.ContentRating = "sfw"
			if *w.NSFW {
				s.ContentRating = "nsfw"
			}
		}
	case "nextmoe":
		var w struct {
			Localized      map[string]upstreamText
			Titles, Intros []upstreamText
			DisplayName    string `json:"display_name"`
			ReleaseDate    string `json:"release_date"`
			ContentRating  string `json:"content_rating"`
			ContentLimit   string `json:"content_limit"`
			Companies      []struct {
				DisplayName     string `json:"display_name"`
				AttributionRole string `json:"attribution_role"`
				CompanyKind     string `json:"company_kind"`
			}
			Links []json.RawMessage
		}
		if json.Unmarshal(raw, &w) != nil {
			return s, ErrUpstream
		}
		languages := make([]string, 0, len(w.Localized))
		for lang := range w.Localized {
			languages = append(languages, lang)
		}
		slices.Sort(languages)
		for _, lang := range languages {
			t := w.Localized[lang]
			if !t.IsMachine {
				addTitle(&s, lang, t.Value, source)
			}
		}
		for _, t := range w.Titles {
			if !t.IsMachine {
				value := cleanText(t.Value)
				if value == "" {
					value = t.Title
				}
				addTitle(&s, t.Lang, value, source)
			}
		}
		s.Title = preferred(s.Titles, "zh-Hans", "ja")
		if s.Title == "" && len(s.Titles) > 0 {
			s.Title = s.Titles[0].Value
		}
		if s.Title == "" {
			s.Title = cleanText(w.DisplayName)
		}
		aliases(&s)
		for _, t := range w.Intros {
			value := textValue(t.Lang, t.Value, source, t.IsMachine)
			if value.Lang == "" || value.Value == "" {
				continue
			}
			index := slices.IndexFunc(s.Intros, func(prior Text) bool { return prior.Lang == value.Lang })
			if index < 0 {
				s.Intros = append(s.Intros, value)
			} else if s.Intros[index].IsMachine && !value.IsMachine {
				s.Intros[index] = value
			}
		}
		slices.SortFunc(s.Intros, func(a, b Text) int { return strings.Compare(a.Lang, b.Lang) })
		s.ReleaseDate = cleanText(w.ReleaseDate)
		for _, c := range w.Companies {
			name := cleanText(c.DisplayName)
			role := cleanText(c.AttributionRole)
			if role == "" {
				role = cleanText(c.CompanyKind)
			}
			if role == "" {
				role = "developer"
			}
			if name != "" {
				s.Companies = append(s.Companies, Company{Name: name, Role: role})
			}
		}
		for _, raw := range w.Links {
			var link string
			if json.Unmarshal(raw, &link) != nil {
				var object struct{ URL, Href string }
				if json.Unmarshal(raw, &object) != nil {
					continue
				}
				link = object.URL
				if link == "" {
					link = object.Href
				}
			}
			if link = safeLink(link); link != "" && !slices.ContainsFunc(s.OfficialLinks, func(prior Link) bool { return prior.URL == link }) {
				s.OfficialLinks = append(s.OfficialLinks, Link{URL: link, Source: source})
			}
		}
		slices.SortFunc(s.OfficialLinks, func(a, b Link) int { return strings.Compare(a.URL, b.URL) })
		if w.ContentRating == "r18" || w.ContentLimit == "nsfw" {
			s.ContentRating = "nsfw"
		} else if w.ContentRating == "all_ages" {
			s.ContentRating = "sfw"
		}
	}
	return s, nil
}
func safeLink(raw string) string {
	if !utf8.ValidString(raw) {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Fragment != "" {
		return ""
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ""
	}
	for key := range query {
		lower := strings.ToLower(key)
		for _, sensitive := range []string{"token", "secret", "api_key", "api-key", "apikey", "authorization", "password"} {
			if strings.Contains(lower, sensitive) {
				query.Del(key)
				break
			}
		}
	}
	u.RawQuery = query.Encode()
	u.ForceQuery = false
	return u.String()
}
