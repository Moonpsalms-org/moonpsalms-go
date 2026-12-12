package works

import (
	"net/url"
	"strings"
)

// Compare equivalent landing pages without changing stored URLs.
func officialLinkKey(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return strings.TrimSpace(rawURL)
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	lower := strings.ToLower(path)
	for _, suffix := range []string{"/index.html", "/index.htm"} {
		if strings.HasSuffix(lower, suffix) {
			path = path[:len(path)-len(suffix)]
			break
		}
	}
	path = strings.TrimRight(path, "/")
	if path == "" {
		path = "/"
	}
	key := strings.TrimPrefix(strings.ToLower(u.Host), "www.") + path
	if query := u.Query().Encode(); query != "" {
		key += "?" + query
	}
	return key
}
