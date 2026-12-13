package workspace

import "testing"

func TestWithHTTPScheme(t *testing.T) {
	cases := map[string]string{
		"example.com/a":         "http://example.com/a",
		"http://example.com":    "http://example.com",
		"https://example.com":   "https://example.com",
		"HTTPS://example.com":   "HTTPS://example.com",
		"ws://127.0.0.1:1/ws":   "http://127.0.0.1:1/ws",
		"wss://example.com/s":   "https://example.com/s",
		"WSS://example.com/s":   "https://example.com/s",
		"localhost:8080/ws://x": "http://localhost:8080/ws://x",
	}
	for in, want := range cases {
		if got := withHTTPScheme(in); got != want {
			t.Errorf("withHTTPScheme(%q) = %q, want %q", in, got, want)
		}
	}
}
