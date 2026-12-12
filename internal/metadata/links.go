package metadata

import (
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	trialLinkPath     = regexp.MustCompile(`(?i)(?:^|/)(?:trial|download|dl|patch)(?:[./_-]|$)`)
	trialLinkFragment = regexp.MustCompile(`(?i)^trial(?:\b|$)`)
)

func linkHost(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func normalizeOfficialLink(raw, source string) (Link, string) {
	rawURL, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !utf8.ValidString(raw) {
		return Link{}, ""
	}
	trial := trialLinkFragment.MatchString(rawURL.Fragment)
	if trial {
		rawURL.Fragment = ""
		rawURL.RawFragment = ""
	}
	raw = safeLink(rawURL.String())
	if raw == "" {
		return Link{}, ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Link{}, ""
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	host := strings.TrimPrefix(u.Hostname(), "www.")
	if strings.Contains(host, "erogamescape") || linkHost(host, "howlongtobeat.com") || linkHost(host, "wikidata.org") || linkHost(host, "wikipedia.org") || linkHost(host, "kungal.com") || strings.HasSuffix(host, ".hp.infoseek.co.jp") {
		return Link{}, ""
	}
	path := u.EscapedPath()
	if path != "/" {
		path = strings.TrimRight(path, "/")
	}
	for _, suffix := range []string{"/index.html", "/index.htm"} {
		if strings.HasSuffix(strings.ToLower(path), suffix) {
			path = path[:len(path)-len(suffix)]
			break
		}
	}
	if path != "/" {
		path = strings.TrimRight(path, "/")
	}
	if linkHost(host, "patch.moe") && (path == "" || path == "/") {
		return Link{}, ""
	}
	// Keep encoded path separators intact while removing only landing-page suffixes.
	u.Path, err = url.PathUnescape(path)
	if err != nil {
		return Link{}, ""
	}
	u.RawPath = path
	link := Link{URL: u.String(), Source: source, Label: officialLinkLabel(host, u.Path, trial)}
	if path == "" {
		path = "/"
	}
	key := strings.TrimPrefix(u.Host, "www.") + path
	if u.RawQuery != "" {
		key += "?" + u.RawQuery
	}
	return link, key
}

func officialLinkLabel(host, path string, trial bool) string {
	for _, entry := range []struct{ domain, label string }{
		{"steampowered.com", "Steam"}, {"steamcommunity.com", "Steam"},
		{"ci-en.net", "Ci-en"}, {"ci-en.dlsite.com", "Ci-en"}, {"dlsite.com", "DLsite"},
		{"vndb.org", "VNDB"}, {"bgm.tv", "Bangumi"}, {"bangumi.tv", "Bangumi"}, {"chii.in", "Bangumi"},
		{"x.com", "官方 X"}, {"twitter.com", "官方 X"},
		{"youtube.com", "YouTube"}, {"youtu.be", "YouTube"},
		{"bilibili.com", "Bilibili"}, {"b23.tv", "Bilibili"},
		{"weibo.com", "官方微博"}, {"weibo.cn", "官方微博"},
		{"booth.pm", "BOOTH"}, {"itch.io", "itch.io"},
		{"fanza.com", "FANZA"}, {"dmm.co.jp", "FANZA"}, {"dmm.com", "FANZA"},
		{"jastusa.com", "JAST USA"}, {"jast.games", "JAST USA"},
		{"mangagamer.com", "MangaGamer"}, {"mangagamer.org", "MangaGamer"},
		{"store.hikarifield.co.jp", "HIKARI FIELD 商城"}, {"hikarifield.co.jp", "中文官网"},
		{"facebook.com", "Facebook"}, {"instagram.com", "Instagram"},
		{"onstove.com", "STOVE"}, {"ooparts.cloud", "OOParts"}, {"oo.parts", "OOParts"}, {"patch.moe", "体验版 / 补丁"},
	} {
		if linkHost(host, entry.domain) {
			return entry.label
		}
	}
	if trial || trialLinkPath.MatchString(path) {
		return "体验版 / 补丁"
	}
	return "官方网站"
}
