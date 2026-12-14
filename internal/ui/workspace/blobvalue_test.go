package workspace

import (
	"strings"
	"testing"
)

func TestIsBase64Blob(t *testing.T) {
	b64 := testPNGBase64(t, 16, 16, false)
	cases := []struct {
		in   string
		want bool
	}{
		{b64, true},
		{strings.TrimRight(b64, "="), true},
		{strings.ReplaceAll(b64, "/", `\/`), true},
		{"data:image/png;base64," + b64, true},
		{"data:image/png;base64,AAAA", true},
		{"application/json", false},
		{strings.Repeat("/api/v1/users", 8), false},
		{strings.Repeat("hello world ", 8), false},
		{b64[:40], false},
		{b64 + "!", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isBase64Blob([]byte(c.in)); got != c.want {
			t.Errorf("isBase64Blob(%.40q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestStringValueBoundsAt(t *testing.T) {
	line := `  "k\"ey": "va\"lue", "": 12, "tail"`
	v := NewResponseViewer()
	v.SetText("{\n" + line + "\n}")
	base := 2
	at := func(sub string, delta int) int { return base + strings.Index(line, sub) + delta }
	cases := []struct {
		off  int
		want string
		ok   bool
	}{
		{at(`k\"ey`, 2), `k\"ey`, true},
		{at(`va\"lue`, 0), `va\"lue`, true},
		{at(`va\"lue`, 6), `va\"lue`, true},
		{at(`: "va`, 0), "", false},
		{at(`"va`, 0), "", false},
		{at(`", "": 12`, 0), "", false},
		{at(`12`, 1), "", false},
		{at(`tail`, 2), "tail", true},
		{0, "", false},
	}
	for _, c := range cases {
		s, e, ok := v.stringValueBoundsAt(c.off)
		if ok != c.ok || (ok && string(v.text[s:e]) != c.want) {
			t.Errorf("stringValueBoundsAt(%d) = %q,%v; want %q,%v", c.off, v.text[s:e], ok, c.want, c.ok)
		}
	}
}
