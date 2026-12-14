package ws

import "testing"

func TestDefaultOriginIPv6DefaultPortKeepsBrackets(t *testing.T) {
	cases := map[string]string{
		"wss://[::1]:443/":               "https://[::1]",
		"ws://[::1]:80/":                 "http://[::1]",
		"ws://[::1]/":                    "http://[::1]",
		"wss://[::1]/":                   "https://[::1]",
		"ws://[::1]:8080/":               "http://[::1]:8080",
		"wss://[2001:db8::7]:443/chat":   "https://[2001:db8::7]",
		"wss://[2001:db8::7]:80/chat":    "https://[2001:db8::7]:80",
		"wss://ws.example.com/websocket": "https://ws.example.com",
		"wss://ws.example.com:443/ws":    "https://ws.example.com",
		"ws://example.com:80/ws":         "http://example.com",
		"ws://localhost:8080/ws":         "http://localhost:8080",
		"wss://example.com:8443/ws":      "https://example.com:8443",
		"https://example.com/x":          "https://example.com",
		"http://example.com:443/x":       "http://example.com:443",
		"not a url with spaces":          "",
		"":                               "",
		"/relative/path":                 "",
	}
	for in, want := range cases {
		if got := DefaultOrigin(in); got != want {
			t.Errorf("DefaultOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}
