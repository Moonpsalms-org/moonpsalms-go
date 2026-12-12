package metadata_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayafx/moonpsalms-go/internal/metadata"
)

func TestSourceNormalizationAndRequests(t *testing.T) {
	for _, tt := range []struct {
		source, id, method, path, body, title, rating string
		aliases                                       []string
	}{
		{" VNDB ", " V12 ", "POST", "/kana/vn", `{"results":[{"title":"Fallback","alttitle":"Other","released":"2025-01","description":" [b]Intro[/b] [url=https://example.test]link[/url] ","titles":[{"lang":"en","title":"Main","main":true},{"lang":"ja","title":"日本語"},{"lang":"zh-Hans","title":"中文"},{"lang":"ja","title":"日本語"},{"lang":"en","title":" "}],"developers":[{"name":"English","original":" 原名 "},{"name":" Second "},{"name":" "}]}]}`, "中文", "", []string{"Main", "Other", "日本語"}},
		{"BANGUMI", "12", "GET", "/v0/subjects/12", `{"name_cn":" 中文 ","name":"日本語","summary":" 简介 ","date":" 2025 ","nsfw":false}`, "中文", "sfw", []string{"日本語"}},
		{"NextMoe", "12", "GET", "/v2/catalog/works/12", `{"display_name":"Fallback","localized":{"ja":{"value":"日本語"},"zh-Hans":{"value":"机翻","is_machine":true}},"titles":[{"lang":"zh-Hans","value":"中文"},{"lang":"ja","title":"日本語"},{"lang":"en","value":"Machine","is_machine":true},{"lang":"","value":"Ignore"}],"intros":[{"lang":"zh-Hans","value":"Machine","is_machine":true},{"lang":"en","value":"English machine","is_machine":true},{"lang":"zh-Hans","value":"Native"},{"lang":"zh-Hans","value":"Later native"}],"release_date":" 2025 ","companies":[{"display_name":" A ","attribution_role":"publisher","company_kind":"developer"},{"display_name":"B","company_kind":"developer"},{"display_name":"C"},{"display_name":" "}],"links":[123,"https://b.example.test/?token=hidden&api_key=k&password=p&secret=s&q=1",{"href":"https://a.example.test"},{"url":"https://b.example.test/?q=1"},"https://frag.example.test/#section","ftp://bad.test","https://user:pass@bad.test",{"url":"https://a.example.test"}],"content_rating":"all_ages","content_limit":"nsfw"}`, "中文", "nsfw", []string{"Ignore", "日本語"}},
	} {
		t.Run(strings.TrimSpace(tt.source), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != tt.method || r.URL.Path != tt.path || r.Header.Get("Accept") != "application/json" || r.Header.Get("User-Agent") != "unit-agent" {
					t.Error("incorrect upstream request method, path or common headers")
				}
				source := strings.ToLower(strings.TrimSpace(tt.source))
				scheme := "Bearer "
				if source == "vndb" {
					scheme = "Token "
				}
				if r.Header.Get("Authorization") != scheme+"unit-credential" {
					t.Error("incorrect authorization header")
				}
				if source == "vndb" {
					var body struct {
						Filters []string
						Fields  string
						Results int
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !slices.Equal(body.Filters, []string{"id", "=", "v12"}) || body.Results != 1 || body.Fields != "id,title,alttitle,titles{lang,title,latin,official,main},olang,released,description,developers{id,name,original}" || r.Header.Get("Content-Type") != "application/json" {
						t.Error("incorrect VNDB query")
					}
				}
				if source == "nextmoe" && (r.URL.Query().Get("nsfw") != "true" || r.URL.Query().Get("view") != "full") {
					t.Error("incorrect NextMoe query")
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, tt.body)
			}))
			defer server.Close()
			client := metadata.NewClient(metadata.Options{VNDBBaseURL: server.URL, BangumiBaseURL: server.URL, NextMoeBaseURL: server.URL, NextMoeAPIKey: " unit-credential ", BangumiAccessToken: "unit-credential", VNDBAPIToken: "unit-credential", BangumiUserAgent: " unit-agent "})
			got, err := client.Fetch(t.Context(), tt.source, tt.id)
			if err != nil || requests.Load() != 1 || got.Title != tt.title || got.ContentRating != tt.rating || !slices.Equal(got.Aliases, tt.aliases) {
				t.Fatalf("got suggestion=%+v requests=%d err=%v", got, requests.Load(), err)
			}
			if got.Titles == nil || got.Intros == nil || got.Companies == nil || got.OfficialLinks == nil || got.Aliases == nil {
				t.Fatal("nil suggestion array")
			}
			source := strings.ToLower(strings.TrimSpace(tt.source))
			for _, value := range got.Titles {
				if value.Source != source || value.IsMachine || value.Lang == "" || value.Value == "" {
					t.Fatalf("invalid normalized title: %+v", value)
				}
			}
			switch source {
			case "vndb":
				if len(got.Titles) != 3 || len(got.Companies) != 2 || got.Companies[0].Name != "原名" || got.Intros[0].Value != "Intro link" || got.ReleaseDate != "2025-01" {
					t.Fatalf("VNDB normalization: %+v", got)
				}
			case "bangumi":
				if got.Intros[0].Lang != "zh-Hans" || got.Intros[0].Value != "简介" || got.ReleaseDate != "2025" {
					t.Fatalf("Bangumi normalization: %+v", got)
				}
			case "nextmoe":
				if len(got.Titles) != 2 || len(got.Intros) != 2 || got.Intros[1].Value != "Native" || got.Intros[1].IsMachine || !got.Intros[0].IsMachine || len(got.Companies) != 3 || got.Companies[0].Role != "publisher" || got.Companies[2].Role != "developer" || !slices.Equal(got.OfficialLinks, []metadata.Link{{URL: "https://a.example.test", Source: "nextmoe", Label: "官方网站"}, {URL: "https://b.example.test/?q=1", Source: "nextmoe", Label: "官方网站"}}) {
					t.Fatalf("NextMoe normalization: %+v", got)
				}
			}
		})
	}
}

func TestInputValidationPrecedesNetwork(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer server.Close()
	client := metadata.NewClient(metadata.Options{VNDBBaseURL: server.URL, BangumiBaseURL: server.URL, NextMoeBaseURL: server.URL})
	for _, tt := range []struct{ source, id string }{{"unknown", "1"}, {"vndb", "r123"}, {"vndb", "v0"}, {"vndb", "v01"}, {"vndb", "v1/../2"}, {"vndb", "https://evil.test"}, {"bangumi", "01"}, {"bangumi", "0"}, {"nextmoe", "1?url=evil"}, {"nextmoe", "-1"}, {"bangumi", "１"}, {"nextmoe", "1\r\nX:evil"}} {
		t.Run(tt.source+"/"+tt.id, func(t *testing.T) {
			if _, err := client.Fetch(t.Context(), tt.source, tt.id); !errors.Is(err, metadata.ErrInvalidInput) {
				t.Fatalf("got %v, want ErrInvalidInput", err)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid input triggered %d requests", calls.Load())
	}
}

func TestOptionalRatingsAndTitleFallbacks(t *testing.T) {
	for _, tt := range []struct{ source, body, title, rating string }{
		{"bangumi", `{"name":"日本語"}`, "日本語", ""}, {"bangumi", `{"name_cn":"中文","nsfw":true}`, "中文", "nsfw"}, {"bangumi", `{"nsfw":null}`, "", ""},
		{"vndb", `{"results":[{"title":"Fallback","released":"TBA","titles":[{"lang":"fr","title":"Main","main":true}]}]}`, "Main", ""},
		{"vndb", `{"results":[{"title":"Fallback","titles":[{"lang":"fr","title":"First"}]}]}`, "Fallback", ""},
		{"vndb", `{"results":[{"titles":[{"lang":"fr","title":"First"}]}]}`, "First", ""},
		{"nextmoe", `{"display_name":"Fallback","localized":{"en":{"value":"Machine","is_machine":true}},"content_rating":"all_ages"}`, "Fallback", "sfw"},
		{"nextmoe", `{"titles":[{"lang":"fr","value":"First"}],"content_rating":"r18"}`, "First", "nsfw"},
	} {
		t.Run(tt.source+"/"+tt.title+tt.rating, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, tt.body) }))
			defer server.Close()
			client := metadata.NewClient(metadata.Options{VNDBBaseURL: server.URL, BangumiBaseURL: server.URL, NextMoeBaseURL: server.URL})
			id := "1"
			if tt.source == "vndb" {
				id = "v1"
			}
			got, err := client.Fetch(t.Context(), tt.source, id)
			if err != nil || got.Title != tt.title || got.ContentRating != tt.rating || got.ReleaseDate != "" {
				t.Fatalf("got %+v err=%v, want title=%q rating=%q", got, err, tt.title, tt.rating)
			}
		})
	}
}

func TestUpstreamErrorsAreClassifiedAndSafe(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		status     int
		want       error
	}{
		{"404", "private response", 404, metadata.ErrNotFound}, {"401", "private response", 401, metadata.ErrUpstreamAuth}, {"403", "private response", 403, metadata.ErrUpstreamAuth}, {"429", "private response", 429, metadata.ErrRateLimited}, {"500", "private response", 500, metadata.ErrUpstream}, {"redirect", "private response", 302, metadata.ErrUpstream},
		{"invalid JSON", `{"name":`, 200, metadata.ErrUpstream}, {"null", "null", 200, metadata.ErrUpstream}, {"array", "[]", 200, metadata.ErrUpstream}, {"trailing", `{} {}`, 200, metadata.ErrUpstream}, {"wrong type", `{"name":1}`, 200, metadata.ErrUpstream}, {"too large", `{"name":"Title"}` + strings.Repeat(" ", (2<<20)+1), 200, metadata.ErrUpstream},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tt.status); io.WriteString(w, tt.body) }))
			defer server.Close()
			_, err := metadata.NewClient(metadata.Options{BangumiBaseURL: server.URL}).Fetch(t.Context(), "bangumi", "1")
			if !errors.Is(err, tt.want) || strings.Contains(err.Error(), "private response") {
				t.Fatalf("got safe error=%v, want %v", err, tt.want)
			}
		})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"results":[]}`) }))
	defer server.Close()
	if _, err := metadata.NewClient(metadata.Options{VNDBBaseURL: server.URL}).Fetch(t.Context(), "vndb", "v1"); !errors.Is(err, metadata.ErrNotFound) {
		t.Fatalf("empty VNDB result: %v", err)
	}
	for _, tt := range []struct {
		name, base string
	}{
		{"userinfo", "https://user:pass@example.test"},
		{"query", "https://example.test?k=v"},
		{"fragment", "https://example.test#frag"},
		{"non-http scheme", "ftp://example.test"},
		{"missing host", "https://"},
	} {
		t.Run("invalid_base/"+tt.name, func(t *testing.T) {
			_, err := metadata.NewClient(metadata.Options{BangumiBaseURL: tt.base}).Fetch(t.Context(), "bangumi", "1")
			if !errors.Is(err, metadata.ErrUpstream) || strings.Contains(err.Error(), "user:pass") || strings.Contains(err.Error(), "example.test") {
				t.Fatalf("invalid base %q: got %v, want safe ErrUpstream", tt.base, err)
			}
		})
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestRedirectsCancellationTimeoutAndCredentialRedaction(t *testing.T) {
	t.Run("redirect policy and timeout clamp without mutating injected client", func(t *testing.T) {
		var followed atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
		defer target.Close()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
		defer server.Close()
		original := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
		_, err := metadata.NewClient(metadata.Options{BangumiBaseURL: server.URL, HTTPClient: original, BangumiAccessToken: "unit-only"}).Fetch(t.Context(), "bangumi", "1")
		if !errors.Is(err, metadata.ErrUpstream) || followed.Load() != 0 || original.Timeout != 30*time.Second {
			t.Fatalf("redirects followed=%d timeout=%s err=%v, want 0 followed and 30s original timeout", followed.Load(), original.Timeout, err)
		}
	})
	t.Run("caller cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := metadata.NewClient(metadata.Options{HTTPClient: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			cancel()
			return nil, errors.New("private network failure")
		})}})
		_, err := client.Fetch(ctx, "bangumi", "1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
	})
	t.Run("client timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
		defer server.Close()
		_, err := metadata.NewClient(metadata.Options{BangumiBaseURL: server.URL, HTTPClient: &http.Client{Timeout: 10 * time.Millisecond}}).Fetch(t.Context(), "bangumi", "1")
		if !errors.Is(err, metadata.ErrUpstream) {
			t.Fatalf("got %v, want ErrUpstream", err)
		}
	})
	t.Run("credentials never escape", func(t *testing.T) {
		secrets := []string{strings.Repeat("n", 32), strings.Repeat("b", 32), strings.Repeat("v", 32)}
		payload := strings.Join(secrets, " ")
		for _, tt := range []struct {
			source string
			body   map[string]any
		}{
			{"bangumi", map[string]any{"name_cn": payload, "name": payload, "summary": payload, "date": payload}},
			{"nextmoe", map[string]any{
				"display_name": payload,
				"titles":       []map[string]any{{"lang": "ja-" + secrets[0], "value": payload}, {"lang": "zh-Hans", "value": "alt-" + secrets[1]}},
				"intros":       []map[string]any{{"lang": "en-" + secrets[2], "value": payload}},
				"release_date": payload,
				"companies":    []map[string]any{{"display_name": payload, "attribution_role": secrets[0]}},
				"links":        []string{"https://example.test/" + secrets[0] + "/" + secrets[1] + "/" + secrets[2]},
			}},
		} {
			t.Run(tt.source, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					json.NewEncoder(w).Encode(tt.body)
				}))
				defer server.Close()
				client := metadata.NewClient(metadata.Options{BangumiBaseURL: server.URL, NextMoeBaseURL: server.URL, NextMoeAPIKey: secrets[0], BangumiAccessToken: secrets[1], VNDBAPIToken: secrets[2]})
				got, err := client.Fetch(t.Context(), tt.source, "1")
				if err != nil {
					t.Fatalf("credential fixture request failed: %v", err)
				}
				encoded, err := json.Marshal(got)
				if err != nil {
					t.Fatal(err)
				}
				for _, secret := range secrets {
					if strings.Contains(string(encoded), secret) {
						t.Fatalf("configured credential escaped in %s suggestion: %s", tt.source, encoded)
					}
				}
			})
		}
		client := metadata.NewClient(metadata.Options{HTTPClient: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("transport private details %s", payload)
		})}})
		_, err := client.Fetch(t.Context(), "vndb", "v1")
		if !errors.Is(err, metadata.ErrUpstream) {
			t.Fatal("network error was not classified")
		}
		for _, secret := range secrets {
			if strings.Contains(err.Error(), secret) {
				t.Fatal("configured credential escaped in error")
			}
		}
	})
}

func TestExactBodyLimitAndCallerDeadline(t *testing.T) {
	body := `{"name":"Title"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("User-Agent") != "moonpsalms-go/0.1" {
			t.Error("anonymous request headers are incorrect")
		}
		io.WriteString(w, body+strings.Repeat(" ", (2<<20)-len(body)))
	}))
	defer server.Close()
	client := metadata.NewClient(metadata.Options{BangumiBaseURL: server.URL})
	got, err := client.Fetch(t.Context(), "bangumi", "1")
	if err != nil || got.Title != "Title" {
		t.Fatalf("exact 2 MiB body rejected: %v", err)
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err = client.Fetch(ctx, "bangumi", "1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want caller deadline", err)
	}
	canceledCtx, cancelNow := context.WithCancel(t.Context())
	cancelNow()
	if _, err = client.Fetch(canceledCtx, "bangumi", "1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled ctx: got %v, want context.Canceled", err)
	}
}

func TestUpstreamSanitizesNULAndInvalidUTF8(t *testing.T) {
	for _, tt := range []struct {
		name, source, id, body string
		wantTitle, wantDate    string
		wantIntro, wantCompany string
	}{
		{
			name:        "vndb NUL bytes",
			source:      "vndb",
			id:          "v1",
			body:        `{"results":[{"title":"Fall\u0000back","alttitle":"Alt\u0000Name","released":"2025\u0000-01","description":"[b]In\u0000tro[/b]","titles":[{"lang":"zh-\u0000Hans","title":"中\u0000文"}],"developers":[{"original":"原\u0000社"}]}]}`,
			wantTitle:   "中文",
			wantDate:    "2025-01",
			wantIntro:   "Intro",
			wantCompany: "原社",
		},
		{
			name:      "bangumi NUL bytes",
			source:    "bangumi",
			id:        "1",
			body:      `{"name_cn":"中\u0000文","name":"日\u0000本","summary":"简\u0000介","date":"2025\u0000-02"}`,
			wantTitle: "中文",
			wantDate:  "2025-02",
			wantIntro: "简介",
		},
		{
			name:        "nextmoe NUL bytes",
			source:      "nextmoe",
			id:          "1",
			body:        `{"display_name":"Dis\u0000play","titles":[{"lang":"zh-Hans","value":"中\u0000文"},{"lang":"ja","value":"日\u0000本"}],"intros":[{"lang":"zh-Hans","value":"介\u0000绍"}],"release_date":"2025\u0000-03","companies":[{"display_name":"工\u0000作室","attribution_role":"dev\u0000eloper"}],"links":["https://good.example.test","https://bad\u0000.example.test"]}`,
			wantTitle:   "中文",
			wantDate:    "2025-03",
			wantIntro:   "介绍",
			wantCompany: "工作室",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, tt.body) }))
			defer server.Close()
			client := metadata.NewClient(metadata.Options{VNDBBaseURL: server.URL, BangumiBaseURL: server.URL, NextMoeBaseURL: server.URL})
			got, err := client.Fetch(t.Context(), tt.source, tt.id)
			if err != nil {
				t.Fatalf("Fetch: got err=%v, want nil", err)
			}
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), `\u0000`) || strings.Contains(got.Title, "\x00") {
				t.Fatalf("NUL byte survived normalization: %s", encoded)
			}
			if got.Title != tt.wantTitle || got.ReleaseDate != tt.wantDate || len(got.Intros) != 1 || got.Intros[0].Value != tt.wantIntro {
				t.Fatalf("sanitized suggestion: got %+v, want title=%q date=%q intro=%q", got, tt.wantTitle, tt.wantDate, tt.wantIntro)
			}
			if tt.wantCompany != "" && (len(got.Companies) != 1 || got.Companies[0].Name != tt.wantCompany) {
				t.Fatalf("sanitized companies: got %+v, want %q", got.Companies, tt.wantCompany)
			}
			if tt.source == "nextmoe" && !slices.Equal(got.OfficialLinks, []metadata.Link{{URL: "https://good.example.test", Source: "nextmoe", Label: "官方网站"}}) {
				t.Fatalf("nextmoe links with NUL: got %+v, want only good link", got.OfficialLinks)
			}
		})
	}
}
