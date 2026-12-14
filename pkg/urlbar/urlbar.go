package urlbar

import (
	"net/url"
	"strings"
)

const (
	Blank     = "about:blank"
	SearchURL = "https://www.google.com/search?q="
)

func IsBlank(u string) bool {
	return u == "" || u == Blank
}

func Normalize(input string) string {
	in := strings.TrimSpace(input)
	if in == "" {
		return Blank
	}
	lower := strings.ToLower(in)
	for _, p := range []string{"about:", "data:", "file:", "view-source:", "chrome:", "edge:", "blob:", "javascript:"} {
		if strings.HasPrefix(lower, p) {
			return in
		}
	}
	if i := strings.Index(in, "://"); i > 0 && !strings.ContainsAny(in[:i], " /.") {
		return in
	}
	if !strings.ContainsAny(in, " \t") {
		host := in
		if i := strings.IndexAny(host, "/?#"); i >= 0 {
			host = host[:i]
		}
		name := host
		if i := strings.LastIndexByte(name, ':'); i >= 0 && !strings.Contains(name, "]") {
			name = name[:i]
		}
		local := name == "localhost" || strings.HasSuffix(name, ".localhost") || isIPLiteral(name)
		if local {
			return "http://" + in
		}
		if strings.Contains(name, ".") && !strings.HasSuffix(name, ".") {
			return "https://" + in
		}
	}
	return SearchURL + url.QueryEscape(in)
}

func isIPLiteral(s string) bool {
	s = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
	if s == "" {
		return false
	}
	dots := 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r == '.':
			dots++
		case r == ':' || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
			return strings.Contains(s, ":")
		default:
			return false
		}
	}
	return dots == 3
}
