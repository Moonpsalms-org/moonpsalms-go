package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	ErrInvalidInput = errors.New("invalid metadata input")
	ErrNotFound     = errors.New("metadata not found")
	ErrUpstreamAuth = errors.New("metadata upstream authentication failed")
	ErrRateLimited  = errors.New("metadata upstream rate limited")
	ErrUpstream     = errors.New("metadata upstream unavailable")
)

// Text is source-attributed text in one language, with explicit translation status.
type Text struct {
	Lang, Value, Source string
	IsMachine           bool
}
type Company struct{ Name, Role string }
type Link struct{ URL, Source, Label string }

// Suggestion contains data for administrator review, with caller-owned arrays.
// ContentRating is advisory and must never be applied by a blank-field fill.
type Suggestion struct {
	Title, ReleaseDate, ContentRating string
	Titles, Intros                    []Text
	Aliases                           []string
	Companies                         []Company
	OfficialLinks                     []Link
}

// Options contains trusted configuration, never URLs supplied by an HTTP caller.
// An injected HTTPClient is copied, preserving its transport but replacing its
// redirect policy and bounding its timeout. Its original settings are untouched.
type Options struct {
	NextMoeAPIKey, BangumiAccessToken, BangumiUserAgent, VNDBAPIToken string
	VNDBBaseURL, BangumiBaseURL, NextMoeBaseURL                       string
	HTTPClient                                                        *http.Client
}

// Client supports concurrent Fetch calls; constructor options are retained privately.
type Client struct {
	options Options
	http    *http.Client
}

func NewClient(options Options) *Client {
	if options.VNDBBaseURL == "" {
		options.VNDBBaseURL = "https://api.vndb.org"
	}
	if options.BangumiBaseURL == "" {
		options.BangumiBaseURL = "https://api.bgm.tv"
	}
	if options.NextMoeBaseURL == "" {
		options.NextMoeBaseURL = "https://api.nextmoe.dev"
	}
	options.NextMoeAPIKey = strings.TrimSpace(options.NextMoeAPIKey)
	options.BangumiAccessToken = strings.TrimSpace(options.BangumiAccessToken)
	options.VNDBAPIToken = strings.TrimSpace(options.VNDBAPIToken)
	options.BangumiUserAgent = strings.TrimSpace(options.BangumiUserAgent)
	if options.BangumiUserAgent == "" {
		options.BangumiUserAgent = "moonpsalms-go/0.1"
	}
	client := http.Client{}
	if options.HTTPClient != nil {
		client = *options.HTTPClient
	}
	if client.Timeout <= 0 || client.Timeout > 15*time.Second {
		client.Timeout = 15 * time.Second
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	options.HTTPClient = nil
	return &Client{options: options, http: &client}
}

// ValidateInput canonicalizes the source and ID before any network operation.
func ValidateInput(source, id string) (string, string, error) {
	source = strings.ToLower(strings.TrimSpace(source))
	id = strings.TrimSpace(id)
	digits := id
	switch source {
	case "vndb":
		id = strings.ToLower(id)
		if len(id) < 2 || id[0] != 'v' {
			return "", "", ErrInvalidInput
		}
		digits = id[1:]
	case "bangumi", "nextmoe":
	default:
		return "", "", ErrInvalidInput
	}
	if len(digits) == 0 || digits[0] < '1' || digits[0] > '9' {
		return "", "", ErrInvalidInput
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return "", "", ErrInvalidInput
		}
	}
	return source, id, nil
}

// Fetch requests one work from a trusted origin. Classified errors are safe to
// log; raw network, JSON, header and upstream-body details never leave the client.
func (c *Client) Fetch(ctx context.Context, source, id string) (Suggestion, error) {
	if err := ctx.Err(); err != nil {
		return Suggestion{}, err
	}
	source, id, err := ValidateInput(source, id)
	if err != nil {
		return Suggestion{}, err
	}
	method, base, path, token := "GET", "", "", ""
	var body io.Reader
	switch source {
	case "vndb":
		method, base, path, token = "POST", c.options.VNDBBaseURL, "/kana/vn", c.options.VNDBAPIToken
		encoded, err := json.Marshal(struct {
			Filters []string `json:"filters"`
			Fields  string   `json:"fields"`
			Results int      `json:"results"`
		}{[]string{"id", "=", id}, "id,title,alttitle,titles{lang,title,latin,official,main},olang,released,description,developers{id,name,original}", 1})
		if err != nil {
			return Suggestion{}, ErrUpstream
		}
		body = bytes.NewReader(encoded)
	case "bangumi":
		base, path, token = c.options.BangumiBaseURL, "/v0/subjects/"+id, c.options.BangumiAccessToken
	case "nextmoe":
		base, path, token = c.options.NextMoeBaseURL, "/v2/catalog/works/"+id+"?nsfw=true&view=full", c.options.NextMoeAPIKey
	}
	origin, err := url.Parse(base)
	if err != nil || origin.User != nil || origin.Hostname() == "" || (origin.Scheme != "http" && origin.Scheme != "https") || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" || strings.Contains(base, "#") {
		return Suggestion{}, ErrUpstream
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, body)
	if err != nil {
		return Suggestion{}, ErrUpstream
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.options.BangumiUserAgent)
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		scheme := "Bearer "
		if source == "vndb" {
			scheme = "Token "
		}
		req.Header.Set("Authorization", scheme+token)
	}
	response, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Suggestion{}, ctx.Err()
		}
		return Suggestion{}, ErrUpstream
	}
	defer response.Body.Close()
	if ctx.Err() != nil {
		return Suggestion{}, ctx.Err()
	}
	switch response.StatusCode {
	case http.StatusNotFound:
		return Suggestion{}, ErrNotFound
	case http.StatusUnauthorized, http.StatusForbidden:
		return Suggestion{}, ErrUpstreamAuth
	case http.StatusTooManyRequests:
		return Suggestion{}, ErrRateLimited
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Suggestion{}, ErrUpstream
	}
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if ctx.Err() != nil {
		return Suggestion{}, ctx.Err()
	}
	if err != nil || len(raw) > limit {
		return Suggestion{}, ErrUpstream
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return Suggestion{}, ErrUpstream
	}
	result, err := normalize(source, raw)
	if ctx.Err() != nil {
		return Suggestion{}, ctx.Err()
	}
	if err != nil {
		return Suggestion{}, err
	}
	c.redact(&result)
	if ctx.Err() != nil {
		return Suggestion{}, ctx.Err()
	}
	return result, nil
}

func (c *Client) redact(s *Suggestion) {
	clean := func(value string) string {
		for _, secret := range []string{c.options.NextMoeAPIKey, c.options.BangumiAccessToken, c.options.VNDBAPIToken} {
			if secret != "" {
				value = strings.ReplaceAll(value, secret, "[redacted]")
			}
		}
		return value
	}
	s.Title = clean(s.Title)
	s.ReleaseDate = clean(s.ReleaseDate)
	for _, texts := range [][]Text{s.Titles, s.Intros} {
		for i := range texts {
			texts[i].Lang = clean(texts[i].Lang)
			texts[i].Value = clean(texts[i].Value)
		}
	}
	for i := range s.Aliases {
		s.Aliases[i] = clean(s.Aliases[i])
	}
	for i := range s.Companies {
		s.Companies[i].Name = clean(s.Companies[i].Name)
		s.Companies[i].Role = clean(s.Companies[i].Role)
	}
	for i := range s.OfficialLinks {
		s.OfficialLinks[i].URL = clean(s.OfficialLinks[i].URL)
		s.OfficialLinks[i].Label = clean(s.OfficialLinks[i].Label)
	}
}
