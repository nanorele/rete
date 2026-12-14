package workspace

import (
	"context"
	"io"
	"strings"
	"testing"

	"rete/internal/model"
	"rete/internal/ui/settings"
)

func TestP5W1CurlForGraphQLSendsThePayload(t *testing.T) {
	tab := NewRequestTab("g")
	tab.Method = MethodGraphQL
	tab.URLInput.SetText("http://api.test/graphql")
	tab.ReqEditor.SetText("raw http body")
	g := tab.EnsureGQL()
	g.Query.SetText("{ me }")
	tab.ApplyAuth(model.ParsedAuth{Type: "bearer", Token: "T"})
	tab.addCookie("a", "1")
	cmd := BuildCurlCommand(tab, nil)
	if strings.Contains(cmd, MethodGraphQL) {
		t.Errorf("Copy as cURL uses the pseudo method %s:\n%s", MethodGraphQL, cmd)
	}
	if !strings.Contains(cmd, "-X POST") {
		t.Errorf("Copy as cURL for GraphQL is not a POST:\n%s", cmd)
	}
	if !strings.Contains(cmd, `{"query":"{ me }"}`) || strings.Contains(cmd, "raw http body") {
		t.Errorf("Copy as cURL for GraphQL does not carry the GraphQL payload:\n%s", cmd)
	}
	for _, want := range []string{"Authorization: Bearer T", "Cookie: a=1", "Content-Type: application/json"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("Copy as cURL for GraphQL lacks %q:\n%s", want, cmd)
		}
	}
}

func review5SentBody(t *testing.T, tab *RequestTab) string {
	t.Helper()
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("prepareRequest: %v", err)
	}
	defer cancel()
	if req.Body == nil {
		return ""
	}
	b, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

func review5RawTab(body string) *RequestTab {
	tab := NewRequestTab("r5")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com/api")
	tab.BodyType = model.BodyRaw
	tab.ReqEditor.SetText(body)
	return tab
}

func TestReview5CurlExportsTheSameRawBodyAsSend(t *testing.T) {
	prevStrip, prevTrim, prevFmt := settings.StripJSONComments, settings.TrimTrailingWS, settings.AutoFormatJSONRequest
	defer func() {
		settings.StripJSONComments, settings.TrimTrailingWS, settings.AutoFormatJSONRequest = prevStrip, prevTrim, prevFmt
	}()
	settings.StripJSONComments = true
	settings.TrimTrailingWS = false
	settings.AutoFormatJSONRequest = false

	tab := review5RawTab("{\n  // the user id\n  \"id\": 1\n}")
	single := review5SentBody(t, tab)
	cmd := BuildCurlCommand(tab, nil)
	if !strings.Contains(cmd, "--data-raw "+shellQuote(single)) {
		t.Errorf("Copy as cURL exports a body that Send does not send (comments are stripped on Send only):\n send: %q\n curl: %s", single, cmd)
	}
}

func TestReview5CurlExportOfGraphQLTab(t *testing.T) {
	tab := NewRequestTab("gql")
	tab.Method = MethodGraphQL
	tab.URLInput.SetText("http://example.com/graphql")
	tab.ReqEditor.SetText("stale raw body of the HTTP tab")
	tab.BodyType = model.BodyRaw
	g := tab.EnsureGQL()
	g.Query.SetText("query { me { id } }")

	sent := review5SentBody(t, tab)
	if !strings.Contains(sent, "me { id }") {
		t.Fatalf("setup: Send does not carry the query: %q", sent)
	}
	cmd := BuildCurlCommand(tab, nil)
	if strings.Contains(cmd, "-X GRAPHQL") {
		t.Errorf("Copy as cURL of a GraphQL tab uses the pseudo-method GRAPHQL (Send uses POST):\n%s", cmd)
	}
	if strings.Contains(cmd, "stale raw body") {
		t.Errorf("Copy as cURL of a GraphQL tab exports the hidden HTTP raw body instead of the GraphQL payload:\n%s", cmd)
	}
	if !strings.Contains(cmd, "me { id }") {
		t.Errorf("Copy as cURL of a GraphQL tab does not carry the query:\n%s", cmd)
	}
}

func TestReview5CurlExportHonoursDeletedUserAgent(t *testing.T) {
	tab := review5RawTab("x")
	tab.UpdateSystemHeaders()
	tab.suppressAuto("User-Agent")
	tab.UpdateSystemHeaders()

	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("prepareRequest: %v", err)
	}
	defer cancel()
	if v, ok := req.Header["User-Agent"]; !ok || len(v) != 1 || v[0] != "" {
		t.Fatalf("setup: Send does not suppress User-Agent: %v", req.Header)
	}
	cmd := BuildCurlCommand(tab, nil)
	if !strings.Contains(cmd, "-H 'User-Agent:'") {
		t.Errorf("the auto User-Agent row was deleted, Send sends no User-Agent, but the exported curl command lets curl add its own:\n%s", cmd)
	}
}

func TestReview5CurlExportDoesNotDuplicateDefaultAcceptEncoding(t *testing.T) {
	defer settings.UpdateRequest(func(r *settings.RequestConfig) {
		r.AcceptEncoding = "gzip"
		r.DefaultHeaders = []model.DefaultHeader{{Key: "Accept-Encoding", Value: "identity"}}
	})()

	tab := review5RawTab("x")
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("prepareRequest: %v", err)
	}
	defer cancel()
	if got := req.Header.Values("Accept-Encoding"); len(got) != 1 || got[0] != "identity" {
		t.Fatalf("setup: Send has Accept-Encoding %v", got)
	}
	cmd := BuildCurlCommand(tab, nil)
	if n := strings.Count(cmd, "Accept-Encoding:"); n != 1 {
		t.Errorf("Send sends one Accept-Encoding header (the default header wins), the exported curl command has %d:\n%s", n, cmd)
	}
}

func TestBuildCurlCommand_GET(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("https://api.example.com/users/42")
	tab.Method = "GET"
	tab.Headers = nil
	got := BuildCurlCommand(tab, nil)
	if !strings.HasPrefix(got, "curl 'https://api.example.com/users/42'") {
		t.Errorf("missing URL prefix: %s", got)
	}
	if strings.Contains(got, "-X GET") {
		t.Errorf("should omit -X for GET: %s", got)
	}
}

func TestBuildCurlCommand_POSTJSON(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("https://api.example.com/users")
	tab.Method = "POST"
	tab.Headers = nil
	tab.AddHeader("Content-Type", "application/json")
	tab.ReqEditor.SetText(`{"name":"a"}`)
	got := BuildCurlCommand(tab, nil)
	if !strings.Contains(got, "-X POST") {
		t.Errorf("missing -X POST: %s", got)
	}
	if !strings.Contains(got, "-H 'Content-Type: application/json'") {
		t.Errorf("missing content-type header: %s", got)
	}
	if !strings.Contains(got, `--data-raw '{"name":"a"}'`) {
		t.Errorf("missing body: %s", got)
	}
}

func TestBuildCurlCommand_QuoteEscape(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("https://example.com/")
	tab.Method = "POST"
	tab.Headers = nil
	tab.ReqEditor.SetText(`it's "quoted"`)
	got := BuildCurlCommand(tab, nil)
	if !strings.Contains(got, `--data-raw 'it'\''s "quoted"'`) {
		t.Errorf("single-quote escape broken: %s", got)
	}
}

func TestBuildCurlCommand_TemplateSubstitution(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("{{base}}/items")
	tab.Method = "GET"
	tab.Headers = nil
	got := BuildCurlCommand(tab, map[string]string{"base": "https://api.example.com"})
	if !strings.Contains(got, "'https://api.example.com/items'") {
		t.Errorf("template not substituted: %s", got)
	}
}

func TestBuildCurlCommand_EmptyURL(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("")
	if got := BuildCurlCommand(tab, nil); got != "" {
		t.Errorf("expected empty cURL for empty URL, got %q", got)
	}
}

func TestBuildCurlCommandBodyVariants(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(*RequestTab)
		want   []string
		absent []string
	}{
		{
			name: "no body",
			setup: func(tb *RequestTab) {
				tb.BodyType = model.BodyNone
				tb.ReqEditor.SetText("ignored")
			},
			absent: []string{"--data-raw", "--data-urlencode", "-F ", "--data-binary"},
		},
		{
			name: "raw body",
			setup: func(tb *RequestTab) {
				tb.BodyType = model.BodyRaw
				tb.ReqEditor.SetText(`{"a":"{{v}}"}`)
			},
			want: []string{`--data-raw '{"a":"1"}'`},
		},
		{
			name: "url encoded",
			setup: func(tb *RequestTab) {
				tb.BodyType = model.BodyURLEncoded
				tb.applyURLEncoded([]model.ParsedKV{
					{Key: "a", Value: "{{v}}"},
					{Key: "off", Value: "x", Disabled: true},
					{Key: "  ", Value: "blank"},
				})
			},
			want:   []string{"--data-urlencode 'a=1'"},
			absent: []string{"off=", "blank"},
		},
		{
			name: "form data",
			setup: func(tb *RequestTab) {
				tb.BodyType = model.BodyFormData
				tb.applyFormParts([]model.ParsedFormPart{
					{Key: "text", Value: "{{v}}", Kind: model.FormPartText},
					{Key: "up", Kind: model.FormPartFile, FilePath: "C:/stub/x.bin"},
					{Key: "nofile", Kind: model.FormPartFile},
					{Key: "skip", Value: "s", Kind: model.FormPartText, Disabled: true},
				})
			},
			want:   []string{"-F 'text=1'", "-F 'up=@C:/stub/x.bin'", "-F 'nofile=@'"},
			absent: []string{"skip="},
		},
		{
			name: "binary",
			setup: func(tb *RequestTab) {
				tb.BodyType = model.BodyBinary
				tb.BinaryFilePath = "/stub/blob.bin"
			},
			want: []string{"--data-binary '@/stub/blob.bin'"},
		},
		{
			name: "binary without a path",
			setup: func(tb *RequestTab) {
				tb.BodyType = model.BodyBinary
				tb.BinaryFilePath = ""
			},
			absent: []string{"--data-binary"},
		},
		{
			name: "raw body that renders empty",
			setup: func(tb *RequestTab) {
				tb.BodyType = model.BodyRaw
				tb.ReqEditor.SetText("{{missing}}")
			},
			absent: []string{"--data-raw"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tab := NewRequestTab("t")
			tab.Method = "POST"
			tab.URLInput.SetText("http://api.test/x")
			c.setup(tab)
			got := BuildCurlCommand(tab, map[string]string{"v": "1", "missing": ""})
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("curl command missing %q:\n%s", w, got)
				}
			}
			for _, a := range c.absent {
				if strings.Contains(got, a) {
					t.Errorf("curl command must not contain %q:\n%s", a, got)
				}
			}
		})
	}
}

func TestBuildCurlCommandQuotingAndAuth(t *testing.T) {
	tab := NewRequestTab("t")
	tab.Method = "get"
	tab.URLInput.SetText("api.test/it's")
	tab.BodyType = model.BodyNone
	tab.AuthType = authBearer
	tab.AuthToken.SetText("tok")
	tab.ApplyCookies([]model.ParsedKV{{Key: "sid", Value: "9"}})

	got := BuildCurlCommand(tab, nil)
	if strings.Contains(got, "-X GET") {
		t.Errorf("GET must not be spelled out with -X:\n%s", got)
	}
	if !strings.Contains(got, `'http://api.test/it'\''s'`) {
		t.Errorf("single quotes must be escaped shell-style:\n%s", got)
	}
	if !strings.Contains(got, "-H 'Authorization: Bearer tok'") {
		t.Errorf("auth header missing:\n%s", got)
	}
	if !strings.Contains(got, "-H 'Cookie: sid=9'") {
		t.Errorf("cookie header missing:\n%s", got)
	}
}

func TestBuildCurlCommandEmptyURL(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("  \n\t ")
	if got := BuildCurlCommand(tab, nil); got != "" {
		t.Errorf("BuildCurlCommand with no URL = %q, want empty", got)
	}
}

func TestShellQuote(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "''"},
		{"plain", "'plain'"},
		{"it's", `'it'\''s'`},
		{"a'b'c", `'a'\''b'\''c'`},
	}
	for _, c := range cases {
		if got := shellQuote(c.in); got != c.want {
			t.Errorf("shellQuote(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
