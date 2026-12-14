package ws

import (
	"net/url"
	"strings"
)

func DefaultOrigin(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := "https"
	if s := strings.ToLower(u.Scheme); s == "ws" || s == "http" {
		scheme = "http"
	}
	host := u.Host
	if p := u.Port(); p == "" || (scheme == "https" && p == "443") || (scheme == "http" && p == "80") {
		host = u.Hostname()
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	}
	return scheme + "://" + host
}
