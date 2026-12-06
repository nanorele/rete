package browser

import "testing"

func TestDisplayURLShowsLettersAndKeepsEverythingElse(t *testing.T) {
	cases := map[string]string{
		"https://ru.wikipedia.org/wiki/%D0%A8%D1%80%D0%B8%D1%84%D1%82":     "https://ru.wikipedia.org/wiki/Шрифт",
		"https://example.com/a%20b?q=%D0%BF%D1%80%D0%B8%D0%B2%D0%B5%D1%82": "https://example.com/a%20b?q=привет",
		"https://example.com/%E6%97%A5%E6%9C%AC%E8%AA%9E/":                 "https://example.com/日本語/",
		// Characters that mean something in a URL stay coded.
		"https://example.com/a%2Fb%3Fc%23d%26e": "https://example.com/a%2Fb%3Fc%23d%26e",
		// So does what is not text at all, or is cut short.
		"https://example.com/%FF%FE":       "https://example.com/%FF%FE",
		"https://example.com/%D0":          "https://example.com/%D0",
		"https://example.com/%D0%A8%2F%D1": "https://example.com/Ш%2F%D1",
		"https://example.com/100%":         "https://example.com/100%",
		"https://example.com/%zz":          "https://example.com/%zz",
		"https://example.com/plain":        "https://example.com/plain",
		"":                                 "",
	}
	for in, want := range cases {
		if got := DisplayURL(in); got != want {
			t.Errorf("DisplayURL(%q) = %q, want %q", in, got, want)
		}
	}
	// What is shown leads to the same place when it is used as an address.
	shown := DisplayURL("https://ru.wikipedia.org/wiki/%D0%A8%D1%80%D0%B8%D1%84%D1%82")
	if got := NormalizeURL(shown); got != shown {
		t.Errorf("the shown address would be changed on its way back: %q", got)
	}
}
