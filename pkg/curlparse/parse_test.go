package curlparse

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestSplitBash(t *testing.T) {
	got, err := Split("curl 'https://example.invalid/a b' \\\n  -H \"X-A: \\\"q\\\" \\$v\" --data-raw $'line1\\nline2 \\'x\\' \\x41\\u00e9' plain\\ word")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"curl", "https://example.invalid/a b", "-H", `X-A: "q" $v`, "--data-raw", "line1\nline2 'x' Aé", "plain word"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Split = %q", got)
	}
	got, _ = Split("curl `\n -k \"a\\\nb\" $'\\q\\xZZ\\uZZZZ'")
	if !reflect.DeepEqual(got, []string{"curl", "-k", "ab", `q\xZZ\uZZZZ`}) {
		t.Errorf("continuations and odd escapes = %q", got)
	}
	for _, bad := range []string{"curl 'x", `curl "x`, "curl $'x"} {
		if _, err := Split(bad); err == nil {
			t.Errorf("%q must fail", bad)
		}
	}
}

func TestSplitCmd(t *testing.T) {
	cmd := "curl ^\"https://example.invalid/api?a=1^&b=2^\" ^\r\n  -H ^\"content-type: application/json^\" ^\n  --data-raw ^\"^{^\\^\"k^\\^\":^\\^\"v w^\\^\"^}^\""
	got, err := Split(cmd)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"curl", "https://example.invalid/api?a=1&b=2", "-H", "content-type: application/json", "--data-raw", `{"k":"v w"}`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cmd Split = %q", got)
	}
	got, _ = Split(`curl "x^y" a^&b ^`)
	if !reflect.DeepEqual(got, []string{"curl", "x^y", "a&b"}) {
		t.Errorf("carets = %q", got)
	}
	got, _ = msvcrtSplit(`curl "a\\\"b" c\\d "e\\\\"`)
	if !reflect.DeepEqual(got, []string{"curl", `a\"b`, `c\\d`, `e\\`}) {
		t.Errorf("msvcrt backslashes = %q", got)
	}
	if _, err := Split(`curl "open ^`); err == nil {
		t.Error("unterminated quote in cmd style")
	}
}

func TestParseBasics(t *testing.T) {
	if _, err := Parse("wget https://example.invalid"); !errors.Is(err, ErrNotCurl) {
		t.Errorf("not curl = %v", err)
	}
	if _, err := Parse(""); !errors.Is(err, ErrNotCurl) {
		t.Errorf("empty = %v", err)
	}
	if _, err := Parse("curl -H"); err == nil {
		t.Error("missing value")
	}
	if _, err := Parse("curl -k"); err == nil {
		t.Error("no URL")
	}
	r, err := Parse(`curl.exe example.invalid/x -sSLk --compressed -A agent -e https://example.invalid/ref -H 'X-Empty;' -H bogus --unknown extra`)
	if err != nil {
		t.Fatal(err)
	}
	if r.Method != "GET" || r.URL != "http://example.invalid/x" || !r.Insecure || !r.Compressed || !r.FollowRedirects {
		t.Errorf("flags = %+v", r)
	}
	if v, _ := r.Header("user-agent"); v != "agent" {
		t.Errorf("user agent = %q", v)
	}
	if v, ok := r.Header("X-Empty"); !ok || v != "" {
		t.Errorf("empty header = %q %v", v, ok)
	}
	if _, ok := r.Header("referer"); !ok || len(r.Warnings) != 3 {
		t.Errorf("warnings = %q", r.Warnings)
	}
}

func TestParseBodies(t *testing.T) {
	r, _ := Parse(`curl https://example.invalid -d 'a=1' --data "b=2
3" --data-urlencode 'q=x y' --data-urlencode '=z&' --data-urlencode 'plain'`)
	if r.Method != "POST" || r.Body != "a=1&b=2\n3&q=x+y&z%26&plain" {
		t.Errorf("data = %q %s", r.Body, r.Method)
	}
	r, _ = Parse(`curl -XPUT https://example.invalid --json '{"a":1}' -H 'Accept: text/plain'`)
	ct, _ := r.Header("Content-Type")
	acc, _ := r.Header("Accept")
	if r.Method != "PUT" || r.Body != `{"a":1}` || ct != "application/json" || acc != "text/plain" {
		t.Errorf("json = %+v", r)
	}
	r, _ = Parse(`curl https://example.invalid --data-binary @body.bin`)
	if r.DataFile != "body.bin" || !r.HasBody || r.Method != "POST" {
		t.Errorf("data file = %+v", r)
	}
	r, _ = Parse(`curl -G https://example.invalid/s?x=1 -d q=2`)
	if r.Method != "GET" || r.URL != "https://example.invalid/s?x=1&q=2" || r.HasBody {
		t.Errorf("get = %+v", r)
	}
	r, _ = Parse(`curl -I https://example.invalid`)
	if r.Method != "HEAD" {
		t.Errorf("head = %s", r.Method)
	}
	r, _ = Parse(`curl -T up.txt --url=https://example.invalid`)
	if r.Method != "PUT" || r.DataFile != "up.txt" || r.URL != "https://example.invalid" {
		t.Errorf("upload = %+v", r)
	}
}

func TestParseFormAuthCookies(t *testing.T) {
	r, err := Parse(`curl https://example.invalid -F 'name=value' -F 'doc=@/tmp/a.pdf;type=application/pdf' -F 'txt=<notes.txt' --form-string 'raw=@kept' -u 'user:p:w' -b 'a=1; b=2' -b cookies.txt --oauth2-bearer tok -- ignored`)
	if err != nil {
		t.Fatal(err)
	}
	want := []FormField{
		{Name: "name", Value: "value"},
		{Name: "doc", Value: "/tmp/a.pdf", File: true, ContentType: "application/pdf"},
		{Name: "txt", Value: "<notes.txt"},
		{Name: "raw", Value: "@kept"},
	}
	if !reflect.DeepEqual(r.Form, want) || r.Method != "POST" {
		t.Errorf("form = %+v", r.Form)
	}
	if !r.HasUser || r.User != "user" || r.Password != "p:w" || r.Bearer != "tok" {
		t.Errorf("auth = %+v", r)
	}
	if !reflect.DeepEqual(r.Cookies, [][2]string{{"a", "1"}, {"b", "2"}}) || !strings.Contains(strings.Join(r.Warnings, ","), "cookies.txt") {
		t.Errorf("cookies = %v %v", r.Cookies, r.Warnings)
	}
	r, _ = Parse(`curl -- https://example.invalid/only`)
	if r.URL != "https://example.invalid/only" {
		t.Errorf("-- url = %q", r.URL)
	}
}

func mustParse(t *testing.T, cmd string) *Request {
	t.Helper()
	r, err := Parse(cmd)
	if err != nil {
		t.Fatalf("%q: %v", cmd, err)
	}
	return r
}

func TestParseCombinedShortFlags(t *testing.T) {
	r := mustParse(t, `curl -sSLX POST https://example.invalid/x`)
	if r.Method != "POST" || r.URL != "https://example.invalid/x" || !r.FollowRedirects || len(r.Warnings) != 0 {
		t.Errorf("-sSLX POST = %+v", r)
	}
	r = mustParse(t, `curl -sXPUT https://example.invalid/x`)
	if r.Method != "PUT" || r.URL != "https://example.invalid/x" {
		t.Errorf("-sXPUT = %+v", r)
	}
	r = mustParse(t, `curl -sH "Accept: application/json" https://example.invalid/a`)
	if v, _ := r.Header("Accept"); v != "application/json" || r.URL != "https://example.invalid/a" {
		t.Errorf("-sH = %+v", r)
	}
	r = mustParse(t, `curl -sSLo out.txt -kd 'a=1' https://example.invalid/a`)
	if r.URL != "https://example.invalid/a" || r.Body != "a=1" || !r.Insecure || r.Method != "POST" {
		t.Errorf("-sSLo / -kd = %+v", r)
	}
	for _, cmd := range []string{
		`curl -D - https://example.invalid/a`,
		`curl --unix-socket /stub/docker.sock https://example.invalid/a`,
		`curl --noproxy '*' https://example.invalid/a`,
		`curl --made-up-option value https://example.invalid/a`,
	} {
		if r := mustParse(t, cmd); r.URL != "https://example.invalid/a" {
			t.Errorf("%s -> url %q", cmd, r.URL)
		}
	}
}

func TestParseKeepsVariablesAndNewlines(t *testing.T) {
	if r := mustParse(t, `curl {{baseUrl}}/users`); r.URL != "{{baseUrl}}/users" {
		t.Errorf("a URL starting with a variable gets no scheme: %q", r.URL)
	}
	if r := mustParse(t, `curl example.invalid/users`); r.URL != "http://example.invalid/users" {
		t.Errorf("bare host = %q", r.URL)
	}
	r := mustParse(t, "curl -H 'Content-Type: text/plain' -d 'line1\nline2' https://example.invalid/a")
	if r.Body != "line1\nline2" {
		t.Errorf("inline -d keeps line breaks: %q", r.Body)
	}
	r = mustParse(t, `curl 'https://example.invalid/a' --data-raw '{"re":"a^"}'`)
	if r.URL != "https://example.invalid/a" || r.Body != `{"re":"a^"}` {
		t.Errorf("a caret inside bash single quotes is not cmd syntax: %+v", r)
	}
}

func TestParseCmdQuotes(t *testing.T) {
	r := mustParse(t, "curl \"https://example.invalid/a\" ^\r\n  -H \"Content-Type: application/json\" ^\r\n  --data-raw \"{\"\"a\"\":1}\"")
	if r.URL != "https://example.invalid/a" || r.Body != `{"a":1}` {
		t.Errorf("doubled quotes inside a cmd argument are literal: %+v", r)
	}
	r = mustParse(t, "curl ^\"https://example.invalid/a^\" ^\n  --data-raw ^\"^{^\n\n  ^\\^\"a^\\^\": 1^\n\n^}^\"")
	if r.Body != "{\n  \"a\": 1\n}" {
		t.Errorf("caret-escaped line breaks inside a body: %q", r.Body)
	}
	if args, err := msvcrtSplit(`curl "a ""b"" c" ""`); err != nil || len(args) != 3 || args[1] != `a "b" c` || args[2] != "" {
		t.Errorf("msvcrt doubled quotes = %q %v", args, err)
	}
}

func TestParseCmdWithApostrophe(t *testing.T) {
	r := mustParse(t, "curl \"https://example.invalid/a\" -H \"X-Note: it's fine\" ^\r\n  --data-raw \"{\"\"a\"\":1}\"")
	if v, _ := r.Header("X-Note"); v != "it's fine" || r.Body != `{"a":1}` {
		t.Errorf("an apostrophe before the first continuation keeps cmd parsing: %+v", r)
	}
}

func TestParseSingleLineCmdDoubledQuotes(t *testing.T) {
	r := mustParse(t, `curl -s "https://example.invalid/a" -H "Content-Type: application/json" --data-raw "{""a"":""b c""}"`)
	if r.Body != `{"a":"b c"}` || len(r.Warnings) != 0 {
		t.Errorf("a one-line Windows command with doubled quotes: %+v", r)
	}
	r = mustParse(t, "curl \"https://example.invalid/a\" -H \"Content-Type: text/plain\" --data-raw \"l1\"^\r\n\r\n\"l2\"")
	if r.Body != "l1\nl2" {
		t.Errorf("a caret line break between quoted pieces: %q", r.Body)
	}
	for cmd, want := range map[string]string{
		`curl https://example.invalid/a -d "{\"a\":1}"`:          `{"a":1}`,
		`curl https://example.invalid/a -H 'X: ""' -d "a""b"`:    `ab`,
		`curl https://example.invalid/a -d "" -H "X-Empty: yes"`: ``,
	} {
		if r := mustParse(t, cmd); r.Body != want {
			t.Errorf("%s -> body %q, want %q", cmd, r.Body, want)
		}
	}
}

func TestParsePowerShell(t *testing.T) {
	r := mustParse(t, "curl.exe -X POST https://example.invalid/a `\n  -d \"{`\"a`\":1}\"")
	if r.Body != `{"a":1}` || r.Method != "POST" {
		t.Errorf("backtick-escaped quotes: %+v", r)
	}
	r = mustParse(t, "curl.exe -X POST https://example.invalid/a -d @'\n{\"a\":1}\n'@")
	if r.Body != `{"a":1}` || r.DataFile != "" {
		t.Errorf("here-string body: %+v", r)
	}
	r = mustParse(t, "curl.exe https://example.invalid/a -d @\"\r\n{\"b\":2}\r\n\"@ -H 'X-A: 1'")
	if v, _ := r.Header("X-A"); r.Body != `{"b":2}` || v != "1" {
		t.Errorf("double-quoted here-string: %+v", r)
	}
	if r := mustParse(t, `curl -d @body.json https://example.invalid/a`); r.DataFile != "body.json" {
		t.Errorf("@file still works: %+v", r)
	}
}
