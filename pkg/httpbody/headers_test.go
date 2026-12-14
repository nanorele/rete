package httpbody

import (
	"testing"
)

func TestParseContentDispositionFilenameEdgeCases(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
	}{
		{"empty", "", ""},
		{"no filename", "attachment", ""},
		{"simple", `attachment; filename="report.pdf"`, "report.pdf"},
		{"unquoted", "attachment; filename=report.pdf", "report.pdf"},
		{"inline", `inline; filename="a.txt"`, "a.txt"},
		{"path stripped forward slash", `attachment; filename="/stub/passwd"`, "passwd"},
		{"path stripped backslash", `attachment; filename="C:\\stub\\evil.exe"`, "evil.exe"},
		{"traversal stripped", `attachment; filename="../../secret.txt"`, "secret.txt"},
		{"bare dotdot rejected", `attachment; filename=".."`, ""},
		{"bare dot rejected", `attachment; filename="."`, ""},
		{"whitespace only rejected", `attachment; filename="   "`, ""},
		{"trailing slash rejected", `attachment; filename="dir/"`, ""},
		{"rfc5987 utf-8", `attachment; filename*=UTF-8''%D1%84%D0%B0%D0%B9%D0%BB.txt`, "файл.txt"},
		{"malformed header", "attachment; filename", ""},
		{"empty filename value", `attachment; filename=""`, ""},
		{"spaces trimmed", `attachment; filename="  spaced.txt  "`, "spaced.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseContentDispositionFilename(tt.header); got != tt.want {
				t.Errorf("ParseContentDispositionFilename(%q) = %q, want %q", tt.header, got, tt.want)
			}
		})
	}
}

func TestFilenameFromURLEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want string
	}{
		{"empty", "", ""},
		{"simple", "https://example.com/file.zip", "file.zip"},
		{"with query", "https://example.com/file.zip?token=abc", "file.zip"},
		{"with fragment", "https://example.com/file.zip#top", "file.zip"},
		{"nested path", "https://example.com/a/b/c/doc.pdf", "doc.pdf"},
		{"trailing slash", "https://example.com/a/b/", "b"},
		{"root only", "https://example.com/", ""},
		{"no path", "https://example.com", ""},
		{"percent encoded", "https://example.com/my%20file.txt", "my file.txt"},
		{"leading and trailing spaces", "  https://example.com/x.txt  ", "x.txt"},
		{"dot path", "https://example.com/.", ""},
		{"dotdot path", "https://example.com/..", ""},
		{"encoded slash", "https://example.com/a%2Fb", "b"},
		{"unparsable", "://bad", ""},
		{"relative path", "dir/file.txt", "file.txt"},
		{"bare filename", "file.txt", "file.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FilenameFromURL(tt.url); got != tt.want {
				t.Errorf("FilenameFromURL(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

func TestParseContentDispositionFilename(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain", `attachment; filename="report.pdf"`, "report.pdf"},
		{"unquoted", `attachment; filename=report.pdf`, "report.pdf"},
		{"inline", `inline; filename="page.html"`, "page.html"},
		{"rfc5987 utf-8", `attachment; filename*=UTF-8''%D0%B4%D0%BE%D0%BA.txt`, "док.txt"},
		{"both, ext wins", `attachment; filename="fallback.txt"; filename*=UTF-8''real.txt`, "real.txt"},
		{"empty header", ``, ""},
		{"no filename", `attachment`, ""},
		{"path traversal stripped", `attachment; filename="../../stub/passwd"`, "passwd"},
		{"windows path stripped", `attachment; filename="C:\windows\foo.txt"`, "foo.txt"},
		{"dot only", `attachment; filename="."`, ""},
	}
	for _, c := range cases {
		got := ParseContentDispositionFilename(c.in)
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFilenameFromURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://example.com/files/report.pdf", "report.pdf"},
		{"https://example.com/files/report.pdf?x=1", "report.pdf"},
		{"https://example.com/", ""},
		{"https://example.com", ""},
		{"https://example.com/a/b/c", "c"},
		{"", ""},
		{"::not-a-url", ""},
		{"https://example.com/foo%20bar.txt", "foo bar.txt"},
	}
	for _, c := range cases {
		got := FilenameFromURL(c.in)
		if got != c.want {
			t.Errorf("FilenameFromURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
