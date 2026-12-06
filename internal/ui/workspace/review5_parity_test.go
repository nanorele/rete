package workspace

import (
	"context"
	"io"
	"strings"
	"testing"

	"rete/internal/model"
	"rete/internal/ui/settings"
)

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

func review5RunnerBody(t *testing.T, tab *RequestTab) string {
	t.Helper()
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	if err := spec.loadBody(); err != nil {
		t.Fatalf("loadBody: %v", err)
	}
	req, err := spec.newRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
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

func TestReview5RunnerSendsTheSameRawBodyAsSend(t *testing.T) {
	prevStrip, prevTrim, prevFmt := settings.StripJSONComments, settings.TrimTrailingWS, settings.AutoFormatJSONRequest
	defer func() {
		settings.StripJSONComments, settings.TrimTrailingWS, settings.AutoFormatJSONRequest = prevStrip, prevTrim, prevFmt
	}()
	settings.StripJSONComments = true
	settings.TrimTrailingWS = false
	settings.AutoFormatJSONRequest = false

	tab := review5RawTab("{\n  // the user id\n  \"id\": 1\n}")
	single := review5SentBody(t, tab)
	if strings.Contains(single, "//") {
		t.Fatalf("setup: Send did not strip the comment: %q", single)
	}
	if got := review5RunnerBody(t, tab); got != single {
		t.Errorf("Multiple (runner) sends a different raw body than Send with the same settings:\n send:   %q\n runner: %q", single, got)
	}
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

func TestReview5RunnerAppliesTheSameTransportSettingsAsSend(t *testing.T) {
	prevAE, prevClose := settings.AcceptEncoding, settings.SendConnClose
	defer func() { settings.AcceptEncoding, settings.SendConnClose = prevAE, prevClose }()
	settings.AcceptEncoding = "gzip, br"
	settings.SendConnClose = true

	tab := review5RawTab("x")
	single, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("prepareRequest: %v", err)
	}
	defer cancel()
	if single.Header.Get("Accept-Encoding") != "gzip, br" || !single.Close {
		t.Fatalf("setup: Send ignores the settings (Accept-Encoding=%q close=%v)", single.Header.Get("Accept-Encoding"), single.Close)
	}
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	run, err := spec.newRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	if got := run.Header.Get("Accept-Encoding"); got != "gzip, br" {
		t.Errorf("runner request has Accept-Encoding %q, Send has %q (setting Accept-Encoding is ignored by Multiple)", got, "gzip, br")
	}
	if !run.Close || run.Header.Get("Connection") != "close" {
		t.Errorf("runner request keeps the connection alive (Close=%v, Connection=%q) while the setting \"send Connection: close\" is on and Send honours it", run.Close, run.Header.Get("Connection"))
	}
}

func TestReview5CurlExportDoesNotDuplicateDefaultAcceptEncoding(t *testing.T) {
	prevAE, prevDH := settings.AcceptEncoding, settings.DefaultHeaders
	defer func() { settings.AcceptEncoding, settings.DefaultHeaders = prevAE, prevDH }()
	settings.AcceptEncoding = "gzip"
	settings.DefaultHeaders = []model.DefaultHeader{{Key: "Accept-Encoding", Value: "identity"}}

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
