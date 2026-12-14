package urlbar

import "testing"

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"":                           Blank,
		"  ":                         Blank,
		"example.com":                "https://example.com",
		"example.com/path?q=1":       "https://example.com/path?q=1",
		"sub.example.com:8443/x":     "https://sub.example.com:8443/x",
		"localhost:3000":             "http://localhost:3000",
		"app.localhost/admin":        "http://app.localhost/admin",
		"127.0.0.1:8080/health":      "http://127.0.0.1:8080/health",
		"[::1]:9000":                 "http://[::1]:9000",
		"http://example.com":         "http://example.com",
		"https://example.com/a b":    "https://example.com/a b",
		"about:blank":                "about:blank",
		"view-source:https://a.test": "view-source:https://a.test",
		"file:///C:/stub/index.html": "file:///C:/stub/index.html",
		"how to parse har files":     SearchURL + "how+to+parse+har+files",
		"golang":                     SearchURL + "golang",
		"what is 1.5":                SearchURL + "what+is+1.5",
		"end.":                       SearchURL + "end.",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("NormalizeURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsBlank(t *testing.T) {
	for _, u := range []string{"", Blank} {
		if !IsBlank(u) {
			t.Errorf("IsBlank(%q) = false", u)
		}
	}
	for _, u := range []string{"https://example.com/", "data:text/html,", "about:config"} {
		if IsBlank(u) {
			t.Errorf("IsBlank(%q) = true", u)
		}
	}
}
