package service

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// Validate configured destinations before accepting an integration. url.Parse
// alone permits an empty port, a port above 65535 and escaped control bytes.
func integrationEndpoint(raw string) *url.URL {
	if len(raw) > 2048 || strings.Contains(raw, "\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") ||
		(u.Scheme != "https" && u.Scheme != "http") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 ||
		strings.Contains(u.Path, "\\") {
		return nil
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil
		}
	}
	return u
}

func validIntegrationToken(token string) bool {
	return len(token) <= 4096 && strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) < 0
}
