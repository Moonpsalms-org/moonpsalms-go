package config

import (
	"errors"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

func loadAdminConfig() ([]string, bool, []string, error) {
	raw := strings.TrimSpace(os.Getenv("ADMIN_ALLOWED_ORIGINS"))
	if raw == "" {
		raw = "http://localhost:3000,http://127.0.0.1:3000"
	}
	origins := strings.Split(raw, ",")
	for i, origin := range origins {
		origin = strings.TrimSpace(origin)
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Path != "" || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(origin, "*#\\\t\r\n") {
			return nil, false, nil, errors.New("ADMIN_ALLOWED_ORIGINS must contain only http/https origins without paths, credentials, queries, fragments or wildcards")
		}
		if strings.HasSuffix(u.Host, ":") {
			return nil, false, nil, errors.New("ADMIN_ALLOWED_ORIGINS contains an invalid port")
		}
		if port := u.Port(); port != "" {
			if _, err := strconv.ParseUint(port, 10, 16); err != nil {
				return nil, false, nil, errors.New("ADMIN_ALLOWED_ORIGINS contains an invalid port")
			}
		}
		origins[i] = origin
	}
	secure := true
	switch strings.TrimSpace(os.Getenv("SESSION_COOKIE_SECURE")) {
	case "", "true":
	case "false":
		secure = false
	default:
		return nil, false, nil, errors.New("SESSION_COOKIE_SECURE must be true or false")
	}
	var proxies []string
	if raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES")); raw != "" {
		proxies = strings.Split(raw, ",")
		for i, proxy := range proxies {
			proxy = strings.TrimSpace(proxy)
			addr, addrErr := netip.ParseAddr(proxy)
			_, prefixErr := netip.ParsePrefix(proxy)
			if (addrErr != nil || addr.Zone() != "") && prefixErr != nil {
				return nil, false, nil, errors.New("TRUSTED_PROXIES must contain only IP addresses or CIDRs")
			}
			proxies[i] = proxy
		}
	}
	return origins, secure, proxies, nil
}
