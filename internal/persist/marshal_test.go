package persist

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"rete/internal/model"

	"github.com/uorg-saver/easyjson"
	"github.com/uorg-saver/easyjson/jwriter"
)

func TestMarshalRequestNullRawURL(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"null", "null"},
		{"json null with spaces", "  null  "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := &model.ParsedRequest{
				Method: "GET",
				URL:    "https://example.com/a",
				RawURL: json.RawMessage(c.raw),
			}
			out := MarshalRequest(req)
			if got := out["url"]; got != "https://example.com/a" {
				t.Errorf("url = %v, want the plain URL string", got)
			}
		})
	}
}

func TestMarshalRequestKeepsUnchangedRawURLObjectVerbatim(t *testing.T) {
	const raw = `{"raw":"https://example.com/v1?a=1","protocol":"https","host":["example","com"],` +
		`"path":["v1"],"query":[{"key":"a","value":"1","description":"hand written"}],"variable":[{"key":"v"}]}`
	req := &model.ParsedRequest{Method: "GET", URL: "https://example.com/v1?a=1", RawURL: json.RawMessage(raw)}

	obj, ok := MarshalRequest(req)["url"].(map[string]any)
	if !ok {
		t.Fatalf("url = %T, want a map", MarshalRequest(req)["url"])
	}
	q, ok := obj["query"].([]any)
	if !ok || len(q) != 1 {
		t.Fatalf("query = %#v, want the original single entry", obj["query"])
	}
	entry, _ := q[0].(map[string]any)
	if entry["description"] != "hand written" {
		t.Errorf("an untouched URL must keep its query metadata verbatim, got %#v", entry)
	}
}

func TestMarshalRequestRebuildsRawURLComponentsWhenURLEdited(t *testing.T) {
	req := &model.ParsedRequest{
		Method: "GET",
		URL:    "https://new.example.com:8443/v2/items?page=2&q=x#frag",
		RawURL: json.RawMessage(`{"raw":"https://old.example.com/v1/users?page=1",` +
			`"protocol":"https","host":["old","example","com"],"path":["v1","users"],` +
			`"query":[{"key":"page","value":"1"}],"variable":[{"key":"keepme"}]}`),
	}
	obj, ok := MarshalRequest(req)["url"].(map[string]any)
	if !ok {
		t.Fatalf("url = %T, want a map", MarshalRequest(req)["url"])
	}
	if obj["raw"] != req.URL {
		t.Errorf("raw = %v, want %q", obj["raw"], req.URL)
	}
	host, _ := obj["host"].([]any)
	if len(host) != 3 || host[0] != "new" {
		t.Errorf("host = %#v, want the edited host; importers resolve from components, not raw", obj["host"])
	}
	path, _ := obj["path"].([]any)
	if len(path) != 2 || path[0] != "v2" || path[1] != "items" {
		t.Errorf("path = %#v, want [v2 items]", obj["path"])
	}
	if obj["port"] != "8443" {
		t.Errorf("port = %v, want 8443", obj["port"])
	}
	if obj["hash"] != "frag" {
		t.Errorf("hash = %v, want frag", obj["hash"])
	}
	query, _ := obj["query"].([]any)
	if len(query) != 2 {
		t.Fatalf("query = %#v, want two entries", obj["query"])
	}
	first, _ := query[0].(map[string]any)
	if first["key"] != "page" || first["value"] != "2" {
		t.Errorf("query[0] = %#v, want page=2", query[0])
	}
	if obj["variable"] == nil {
		t.Error("non-URL keys such as variable must survive the rebuild")
	}
}

func TestMarshalRequestUnparseableEditedURLDropsStaleComponents(t *testing.T) {
	req := &model.ParsedRequest{
		Method: "GET",
		URL:    "{{baseUrl}}/items",
		RawURL: json.RawMessage(`{"raw":"https://old.example.com/v1","host":["old","example","com"],"protocol":"https"}`),
	}
	obj, ok := MarshalRequest(req)["url"].(map[string]any)
	if !ok {
		t.Fatalf("url = %T, want a map", MarshalRequest(req)["url"])
	}
	if obj["raw"] != "{{baseUrl}}/items" {
		t.Errorf("raw = %v, want the templated URL", obj["raw"])
	}
	for _, k := range []string{"protocol", "host", "port", "path", "query", "hash"} {
		if v, ok := obj[k]; ok {
			t.Errorf("%s = %#v; a URL we cannot decompose must carry raw alone, never stale or escaped components", k, v)
		}
	}
}

func TestMarshalRequestNullRawHeadersFallsBack(t *testing.T) {
	req := &model.ParsedRequest{
		Method:     "GET",
		URL:        "https://example.com",
		RawHeaders: json.RawMessage("null"),
		Headers:    map[string]string{"X-Test": "v"},
	}
	out := MarshalRequest(req)
	arr, ok := out["header"].([]any)
	if !ok {
		t.Fatalf("header = %T (%v), want a slice built from req.Headers", out["header"], out["header"])
	}
	if len(arr) != 1 {
		t.Fatalf("header = %v, want the one header from req.Headers", arr)
	}
}

func TestMarshalRequestPreservesUnsupportedAuth(t *testing.T) {
	req := &model.ParsedRequest{
		Method: "GET",
		URL:    "https://example.com",
		Extras: map[string]json.RawMessage{
			"auth": json.RawMessage(`{"type":"oauth2"}`),
		},
		Auth: model.ParsedAuth{Type: ""},
	}
	out := MarshalRequest(req)
	raw, ok := out["auth"]
	if !ok {
		t.Fatal("an auth type rete does not model must survive the round trip, not be destroyed")
	}
	if !strings.Contains(string(raw.(json.RawMessage)), "oauth2") {
		t.Errorf("auth = %s, want the original oauth2 block preserved", raw)
	}
}

func TestMarshalRequestKeepsSetAuth(t *testing.T) {
	req := &model.ParsedRequest{
		Method: "GET",
		URL:    "https://example.com",
		Auth:   model.ParsedAuth{Type: "bearer", Token: "tok"},
	}
	out := MarshalRequest(req)
	if out["auth"] == nil {
		t.Error("auth was dropped even though the request has bearer auth")
	}
}

type errWriterMarshaler struct{}

func (errWriterMarshaler) MarshalEasyJSON(w *jwriter.Writer) {
	w.Error = errors.New("marshal boom")
}

type badJSONMarshaler struct{}

func (badJSONMarshaler) MarshalEasyJSON(w *jwriter.Writer) {
	w.RawString(`{"a":`)
}

func TestMarshalIndentEasy(t *testing.T) {
	cases := []struct {
		name    string
		in      easyjson.Marshaler
		indent  string
		wantErr bool
		want    string
	}{
		{
			name:   "indents nested object",
			in:     HeaderState{Key: "k", Value: "v"},
			indent: "  ",
			want:   "{\n  \"key\": \"k\",\n  \"value\": \"v\"\n}",
		},
		{
			name:   "tab indent",
			in:     HeaderState{Key: "k", Value: "v"},
			indent: "\t",
			want:   "{\n\t\"key\": \"k\",\n\t\"value\": \"v\"\n}",
		},
		{
			name:   "empty indent stays compact",
			in:     HeaderState{Key: "k", Value: "v"},
			indent: "",
			want:   "{\n\"key\": \"k\",\n\"value\": \"v\"\n}",
		},
		{
			name:    "marshaler error",
			in:      errWriterMarshaler{},
			indent:  "  ",
			wantErr: true,
		},
		{
			name:    "invalid json from marshaler",
			in:      badJSONMarshaler{},
			indent:  "  ",
			wantErr: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := MarshalIndentEasy(c.in, c.indent)
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %s", got)
				}
				if got != nil {
					t.Errorf("expected nil bytes on error, got %s", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("MarshalIndentEasy: %v", err)
			}
			if string(got) != c.want {
				t.Errorf("got %q want %q", got, c.want)
			}
		})
	}
}

func TestMarshalIndentEasyOnAppState(t *testing.T) {
	st := fullAppState()
	got, err := MarshalIndentEasy(st, "  ")
	if err != nil {
		t.Fatalf("MarshalIndentEasy: %v", err)
	}
	if !json.Valid(got) {
		t.Fatalf("invalid JSON: %s", got)
	}
	var back AppState
	if err := back.UnmarshalJSON(got); err != nil {
		t.Fatalf("round trip: %v", err)
	}
	if back.WindowMode != st.WindowMode || len(back.Tabs) != len(st.Tabs) {
		t.Errorf("round trip mismatch: %+v", back)
	}
}

func TestMarshalRequestAuth(t *testing.T) {
	cases := []struct {
		name  string
		auth  model.ParsedAuth
		check func(t *testing.T, out map[string]any)
	}{
		{
			name: "bearer",
			auth: model.ParsedAuth{Type: "bearer", Token: "tok"},
			check: func(t *testing.T, out map[string]any) {
				a, ok := out["auth"].(map[string]any)
				if !ok {
					t.Fatalf("auth = %#v", out["auth"])
				}
				if a["type"] != "bearer" {
					t.Errorf("type = %v", a["type"])
				}
				arr, ok := a["bearer"].([]any)
				if !ok || len(arr) != 1 {
					t.Fatalf("bearer = %#v", a["bearer"])
				}
				row := arr[0].(map[string]any)
				if row["key"] != "token" || row["value"] != "tok" || row["type"] != "string" {
					t.Errorf("bearer row = %#v", row)
				}
			},
		},
		{
			name: "basic",
			auth: model.ParsedAuth{Type: "basic", Username: "u", Password: "p"},
			check: func(t *testing.T, out map[string]any) {
				a := out["auth"].(map[string]any)
				if a["type"] != "basic" {
					t.Errorf("type = %v", a["type"])
				}
				arr := a["basic"].([]any)
				if len(arr) != 2 {
					t.Fatalf("basic = %#v", arr)
				}
				u := arr[0].(map[string]any)
				p := arr[1].(map[string]any)
				if u["key"] != "username" || u["value"] != "u" {
					t.Errorf("username row = %#v", u)
				}
				if p["key"] != "password" || p["value"] != "p" {
					t.Errorf("password row = %#v", p)
				}
			},
		},
		{
			name: "none",
			auth: model.ParsedAuth{},
			check: func(t *testing.T, out map[string]any) {
				if _, ok := out["auth"]; ok {
					t.Errorf("auth should be absent: %#v", out["auth"])
				}
			},
		},
		{
			name: "unsupported type dropped",
			auth: model.ParsedAuth{Type: "apikey", Token: "k"},
			check: func(t *testing.T, out map[string]any) {
				if _, ok := out["auth"]; ok {
					t.Errorf("auth should be absent: %#v", out["auth"])
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := &model.ParsedRequest{Method: "GET", URL: "u", Auth: c.auth}
			c.check(t, MarshalRequest(req))
		})
	}
}

func TestMarshalRequestCookies(t *testing.T) {
	cases := []struct {
		name    string
		cookies []model.ParsedKV
		extras  map[string]json.RawMessage
		wantLen int
		wantKey bool
	}{
		{
			name:    "no cookies leaves key absent",
			wantKey: false,
		},
		{
			name:    "cookies written",
			cookies: []model.ParsedKV{{Key: "a", Value: "1"}, {Key: "b", Value: "2"}},
			wantLen: 2,
			wantKey: true,
		},
		{
			name:    "empty keys skipped",
			cookies: []model.ParsedKV{{Key: "", Value: "x"}, {Key: "b", Value: "2"}},
			wantLen: 1,
			wantKey: true,
		},
		{
			name:    "stale extras entry removed when no cookies",
			extras:  map[string]json.RawMessage{"_rete_cookies": json.RawMessage(`[{"key":"old"}]`)},
			wantKey: false,
		},
		{
			name:    "extras entry replaced when cookies present",
			extras:  map[string]json.RawMessage{"_rete_cookies": json.RawMessage(`[{"key":"old"}]`)},
			cookies: []model.ParsedKV{{Key: "new", Value: "v"}},
			wantLen: 1,
			wantKey: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := &model.ParsedRequest{Method: "GET", URL: "u", Cookies: c.cookies, Extras: c.extras}
			out := MarshalRequest(req)
			raw, ok := out["_rete_cookies"]
			if ok != c.wantKey {
				t.Fatalf("_rete_cookies present = %v, want %v", ok, c.wantKey)
			}
			if !c.wantKey {
				return
			}
			arr, ok := raw.([]any)
			if !ok {
				t.Fatalf("_rete_cookies = %#v", raw)
			}
			if len(arr) != c.wantLen {
				t.Fatalf("len = %d want %d", len(arr), c.wantLen)
			}
			for _, e := range arr {
				row := e.(map[string]any)
				if row["key"] == "" || row["key"] == "old" {
					t.Errorf("unexpected cookie row %#v", row)
				}
			}
		})
	}
}

func TestMarshalRequestIsJSONSerializable(t *testing.T) {
	req := &model.ParsedRequest{
		Method:     "POST",
		URL:        "https://example.com/p",
		RawURL:     json.RawMessage(`{"raw":"old","host":["example","com"],"path":["p"]}`),
		RawHeaders: json.RawMessage(`[{"key":"A","value":"1"}]`),
		BodyType:   model.BodyFormData,
		FormParts: []model.ParsedFormPart{
			{Key: "t", Value: "v", Kind: model.FormPartText, Disabled: true},
			{Key: "f", Kind: model.FormPartFile, FilePath: "/x"},
		},
		Auth:    model.ParsedAuth{Type: "bearer", Token: "tok"},
		Cookies: []model.ParsedKV{{Key: "sid", Value: "1"}},
		Extras:  map[string]json.RawMessage{"description": json.RawMessage(`"d"`)},
	}
	data, err := json.Marshal(MarshalRequest(req))
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var back map[string]any
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if back["method"] != "POST" {
		t.Errorf("method = %v", back["method"])
	}
	urlObj := back["url"].(map[string]any)
	if urlObj["raw"] != "https://example.com/p" {
		t.Errorf("url.raw = %v", urlObj["raw"])
	}
	body := back["body"].(map[string]any)
	fd := body["formdata"].([]any)
	if len(fd) != 2 {
		t.Fatalf("formdata = %#v", fd)
	}
	if fd[0].(map[string]any)["disabled"] != true {
		t.Errorf("disabled flag lost: %#v", fd[0])
	}
}

func TestMarshalRequestURLEncodedDisabled(t *testing.T) {
	req := &model.ParsedRequest{
		Method:     "POST",
		URL:        "u",
		BodyType:   model.BodyURLEncoded,
		URLEncoded: []model.ParsedKV{{Key: "a", Value: "1", Disabled: true}, {Key: "b", Value: "2"}},
	}
	body := MarshalRequest(req)["body"].(map[string]any)
	arr := body["urlencoded"].([]any)
	if len(arr) != 2 {
		t.Fatalf("len = %d", len(arr))
	}
	if arr[0].(map[string]any)["disabled"] != true {
		t.Errorf("row 0 = %#v", arr[0])
	}
	if _, ok := arr[1].(map[string]any)["disabled"]; ok {
		t.Errorf("row 1 should not carry disabled: %#v", arr[1])
	}
}

func TestMarshalRequestBodyModes(t *testing.T) {
	cases := []struct {
		name     string
		bodyType model.BodyType
		wantMode string
		wantKeys []string
	}{
		{"none", model.BodyNone, "none", nil},
		{"raw", model.BodyRaw, "raw", []string{"raw"}},
		{"urlencoded", model.BodyURLEncoded, "urlencoded", []string{"urlencoded"}},
		{"formdata", model.BodyFormData, "formdata", []string{"formdata"}},
		{"binary", model.BodyBinary, "file", []string{"file"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := &model.ParsedRequest{
				Method:     "POST",
				URL:        "u",
				BodyType:   c.bodyType,
				Body:       "b",
				BinaryPath: "/bin",
				URLEncoded: []model.ParsedKV{{Key: "k", Value: "v"}},
				FormParts:  []model.ParsedFormPart{{Key: "k", Value: "v"}},
			}
			body := MarshalRequest(req)["body"].(map[string]any)
			if body["mode"] != c.wantMode {
				t.Errorf("mode = %v want %v", body["mode"], c.wantMode)
			}
			for _, k := range c.wantKeys {
				if _, ok := body[k]; !ok {
					t.Errorf("missing key %q in %#v", k, body)
				}
			}
		})
	}
}

func TestMarshalRequestBasic(t *testing.T) {
	req := &model.ParsedRequest{
		Method:   "GET",
		URL:      "https://example.com/api",
		BodyType: model.BodyNone,
	}
	out := MarshalRequest(req)
	if out["method"] != "GET" {
		t.Errorf("method = %v", out["method"])
	}
	if out["url"] != "https://example.com/api" {
		t.Errorf("url = %v", out["url"])
	}
	hdrs, ok := out["header"].([]any)
	if !ok || len(hdrs) != 0 {
		t.Errorf("header = %v", out["header"])
	}
	body, ok := out["body"].(map[string]any)
	if !ok || body["mode"] != "none" {
		t.Errorf("body = %v", out["body"])
	}
}

func TestMarshalRequestWithRawURL(t *testing.T) {
	rawURL := json.RawMessage(`{"raw":"old","host":["example","com"]}`)
	req := &model.ParsedRequest{
		Method: "GET",
		URL:    "https://example.com/new",
		RawURL: rawURL,
	}
	out := MarshalRequest(req)
	urlObj, ok := out["url"].(map[string]any)
	if !ok {
		t.Fatalf("url not object: %T", out["url"])
	}
	if urlObj["raw"] != "https://example.com/new" {
		t.Errorf("raw not overwritten: %v", urlObj["raw"])
	}
	if _, ok := urlObj["host"]; !ok {
		t.Errorf("host lost from rawURL")
	}
}

func TestMarshalRequestRawURLInvalidJSON(t *testing.T) {
	req := &model.ParsedRequest{
		Method: "GET",
		URL:    "https://x.example",
		RawURL: json.RawMessage(`not json`),
	}
	out := MarshalRequest(req)
	if out["url"] != "https://x.example" {
		t.Errorf("url fallback failed: %v", out["url"])
	}
}

func TestMarshalRequestExtras(t *testing.T) {
	req := &model.ParsedRequest{
		Method: "POST",
		URL:    "u",
		Extras: map[string]json.RawMessage{
			"description": json.RawMessage(`"hi"`),
		},
	}
	out := MarshalRequest(req)
	if _, ok := out["description"]; !ok {
		t.Errorf("extras lost")
	}
}

func TestMarshalRequestHeadersFromMap(t *testing.T) {
	req := &model.ParsedRequest{
		Method: "GET",
		URL:    "u",
		Headers: map[string]string{
			"X-Z": "1",
			"X-A": "2",
		},
	}
	out := MarshalRequest(req)
	hdrs := out["header"].([]any)
	if len(hdrs) != 2 {
		t.Fatalf("len = %d", len(hdrs))
	}
	h0 := hdrs[0].(map[string]any)
	if h0["key"] != "X-A" {
		t.Errorf("not sorted: %v", h0)
	}
}

func TestMarshalRequestHeadersFromRaw(t *testing.T) {
	req := &model.ParsedRequest{
		Method:     "GET",
		URL:        "u",
		RawHeaders: json.RawMessage(`[{"key":"A","value":"1","extra":"y"}]`),
		Headers:    map[string]string{"B": "ignored"},
	}
	out := MarshalRequest(req)
	hdrs := out["header"].([]any)
	if len(hdrs) != 1 {
		t.Fatalf("len = %d", len(hdrs))
	}
	h0 := hdrs[0].(map[string]any)
	if h0["key"] != "A" {
		t.Errorf("rawHeaders not preserved: %v", h0)
	}
	if h0["extra"] != "y" {
		t.Errorf("extra field lost")
	}
}

func TestMarshalRequestHeadersRawInvalidFallsBack(t *testing.T) {
	req := &model.ParsedRequest{
		Method:     "GET",
		URL:        "u",
		RawHeaders: json.RawMessage(`bad`),
		Headers:    map[string]string{"X": "y"},
	}
	out := MarshalRequest(req)
	hdrs := out["header"].([]any)
	if len(hdrs) != 1 {
		t.Fatalf("len = %d", len(hdrs))
	}
}

func TestMarshalRequestBodyRaw(t *testing.T) {
	req := &model.ParsedRequest{
		Method:   "POST",
		URL:      "u",
		BodyType: model.BodyRaw,
		Body:     `{"a":1}`,
	}
	out := MarshalRequest(req)
	body := out["body"].(map[string]any)
	if body["mode"] != "raw" {
		t.Errorf("mode = %v", body["mode"])
	}
	if body["raw"] != `{"a":1}` {
		t.Errorf("raw = %v", body["raw"])
	}
}

func TestMarshalRequestBodyRawEmpty(t *testing.T) {
	req := &model.ParsedRequest{
		Method:   "POST",
		URL:      "u",
		BodyType: model.BodyRaw,
		Body:     "",
	}
	out := MarshalRequest(req)
	body := out["body"].(map[string]any)
	if _, ok := body["raw"]; ok {
		t.Errorf("raw should not be set when body empty")
	}
}

func TestMarshalRequestBodyURLEncoded(t *testing.T) {
	req := &model.ParsedRequest{
		Method:   "POST",
		URL:      "u",
		BodyType: model.BodyURLEncoded,
		URLEncoded: []model.ParsedKV{
			{Key: "a", Value: "1"},
			{Key: "", Value: "skip"},
			{Key: "b", Value: "2"},
		},
	}
	out := MarshalRequest(req)
	body := out["body"].(map[string]any)
	if body["mode"] != "urlencoded" {
		t.Errorf("mode = %v", body["mode"])
	}
	arr := body["urlencoded"].([]any)
	if len(arr) != 2 {
		t.Fatalf("len = %d, want 2 (empty key skipped)", len(arr))
	}
	if arr[0].(map[string]any)["key"] != "a" {
		t.Errorf("urlencoded[0] = %v", arr[0])
	}
}

func TestMarshalRequestBodyFormData(t *testing.T) {
	req := &model.ParsedRequest{
		Method:   "POST",
		URL:      "u",
		BodyType: model.BodyFormData,
		FormParts: []model.ParsedFormPart{
			{Key: "txt", Value: "v", Kind: model.FormPartText},
			{Key: "", Value: "drop"},
			{Key: "f", Kind: model.FormPartFile, FilePath: "/stub/x.bin"},
			{Key: "f2", Kind: model.FormPartFile, FilePath: ""},
		},
	}
	out := MarshalRequest(req)
	body := out["body"].(map[string]any)
	if body["mode"] != "formdata" {
		t.Errorf("mode = %v", body["mode"])
	}
	arr := body["formdata"].([]any)
	if len(arr) != 3 {
		t.Fatalf("len = %d, want 3", len(arr))
	}
	r0 := arr[0].(map[string]any)
	if r0["type"] != "text" || r0["value"] != "v" {
		t.Errorf("r0 = %v", r0)
	}
	r1 := arr[1].(map[string]any)
	if r1["type"] != "file" {
		t.Errorf("r1 type = %v", r1["type"])
	}
	if _, ok := r1["value"]; ok {
		t.Errorf("file row should not have value")
	}
	if r1["src"] != "/stub/x.bin" {
		t.Errorf("r1 src = %v", r1["src"])
	}
	r2 := arr[2].(map[string]any)
	if _, ok := r2["src"]; ok {
		t.Errorf("empty FilePath should not produce src key")
	}
}

func TestMarshalRequestBodyBinary(t *testing.T) {
	req := &model.ParsedRequest{
		Method:     "POST",
		URL:        "u",
		BodyType:   model.BodyBinary,
		BinaryPath: "/stub/x.bin",
	}
	out := MarshalRequest(req)
	body := out["body"].(map[string]any)
	if body["mode"] != "file" {
		t.Errorf("mode = %v", body["mode"])
	}
	file := body["file"].(map[string]any)
	if file["src"] != "/stub/x.bin" {
		t.Errorf("src = %v", file["src"])
	}
}

func TestMarshalRequestBodyBinaryEmpty(t *testing.T) {
	req := &model.ParsedRequest{
		Method:   "POST",
		URL:      "u",
		BodyType: model.BodyBinary,
	}
	out := MarshalRequest(req)
	body := out["body"].(map[string]any)
	if _, ok := body["file"]; ok {
		t.Errorf("file should not be set when path empty")
	}
}

func TestMarshalRequestBodyExtras(t *testing.T) {
	req := &model.ParsedRequest{
		Method:   "POST",
		URL:      "u",
		BodyType: model.BodyRaw,
		Body:     "x",
		BodyExtras: map[string]json.RawMessage{
			"options": json.RawMessage(`{"raw":{"language":"json"}}`),
		},
	}
	out := MarshalRequest(req)
	body := out["body"].(map[string]any)
	if _, ok := body["options"]; !ok {
		t.Errorf("body extras lost")
	}
}

func TestMarshalRequestKeepsURLPartsWhenObjectHasNoRaw(t *testing.T) {
	src := `{"protocol":"https","host":["api","example","com"],"path":["v1","items"],"query":[{"key":"q","value":"1"}],"variable":[{"key":"id","value":"7"}]}`
	req := &model.ParsedRequest{Method: "GET", URL: "https://api.example.com/v1/items?q=1", RawURL: json.RawMessage(src)}
	got, err := json.Marshal(MarshalRequest(req)["url"])
	if err != nil {
		t.Fatal(err)
	}
	var want, have any
	_ = json.Unmarshal([]byte(src), &want)
	_ = json.Unmarshal(got, &have)
	wantJSON, _ := json.Marshal(want)
	haveJSON, _ := json.Marshal(have)
	if string(wantJSON) != string(haveJSON) {
		t.Errorf("unchanged url object without raw was rewritten:\n got %s\nwant %s", haveJSON, wantJSON)
	}
}

func TestMarshalRequestEmptyURLDoesNotEraseParts(t *testing.T) {
	src := `{"variable":[{"key":"id","value":"7"}]}`
	req := &model.ParsedRequest{Method: "GET", URL: "", RawURL: json.RawMessage(src)}
	urlObj, ok := MarshalRequest(req)["url"].(map[string]any)
	if !ok {
		t.Fatalf("url = %v", MarshalRequest(req)["url"])
	}
	if _, has := urlObj["raw"]; has {
		t.Errorf("an empty raw must not be written when both the stored and the edited url are empty: %v", urlObj)
	}
	if _, has := urlObj["variable"]; !has {
		t.Errorf("url extras lost: %v", urlObj)
	}
}

func TestMarshalRequestRebuildsPartsOnlyURLWhenEdited(t *testing.T) {
	src := `{"protocol":"https","host":["api","example","com"],"path":["v1"]}`
	req := &model.ParsedRequest{Method: "GET", URL: "https://example.org/v2?x=1", RawURL: json.RawMessage(src)}
	urlObj, ok := MarshalRequest(req)["url"].(map[string]any)
	if !ok {
		t.Fatalf("url = %v", MarshalRequest(req)["url"])
	}
	if urlObj["raw"] != "https://example.org/v2?x=1" {
		t.Errorf("raw = %v", urlObj["raw"])
	}
	if got := URLFromObject(map[string]any{"protocol": urlObj["protocol"], "host": urlObj["host"], "path": urlObj["path"], "query": urlObj["query"]}); got != "https://example.org/v2?x=1" {
		t.Errorf("rebuilt parts give %q", got)
	}
}

func TestURLFromObject(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]any
		want string
	}{
		{"empty", map[string]any{}, ""},
		{"host only", map[string]any{"host": []any{"example", "com"}}, "example.com"},
		{"protocol needs host", map[string]any{"protocol": "https", "path": []any{"a"}}, "/a"},
		{"port needs host", map[string]any{"port": "80", "path": "a"}, "/a"},
		{"numeric port", map[string]any{"protocol": "http", "host": "example.com", "port": float64(8080)}, "http://example.com:8080"},
		{"path objects", map[string]any{"host": "example.com", "path": []any{"u", map[string]any{"value": ":id"}}}, "example.com/u/:id"},
		{"query skips disabled", map[string]any{"host": "example.com", "query": []any{
			map[string]any{"key": "a", "value": "1"},
			map[string]any{"key": "b", "value": "2", "disabled": true},
			map[string]any{"key": "c"},
			map[string]any{"key": "d", "value": nil},
			"junk",
		}}, "example.com?a=1&c&d"},
		{"hash", map[string]any{"host": "example.com", "hash": "frag"}, "example.com#frag"},
	}
	for _, c := range cases {
		if got := URLFromObject(c.in); got != c.want {
			t.Errorf("%s: URLFromObject = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestMarshalRequestAuthNoauthIsExplicit(t *testing.T) {
	req := &model.ParsedRequest{Method: "GET", URL: "https://example.com", Auth: model.ParsedAuth{Type: model.AuthNone}}
	auth, ok := MarshalRequest(req)["auth"].(map[string]any)
	if !ok || auth["type"] != "noauth" || len(auth) != 1 {
		t.Errorf("explicit noauth must be written as {type: noauth}, got %v", MarshalRequest(req)["auth"])
	}
	req.Auth = model.ParsedAuth{}
	if a, has := MarshalRequest(req)["auth"]; has {
		t.Errorf("missing auth must stay missing, got %v", a)
	}
	req.Extras = map[string]json.RawMessage{"auth": json.RawMessage(`{"type":"oauth2"}`)}
	req.Auth = model.ParsedAuth{Type: model.AuthNone}
	auth, _ = MarshalRequest(req)["auth"].(map[string]any)
	if auth["type"] != "noauth" {
		t.Errorf("explicit noauth must replace a stale unsupported auth, got %v", MarshalRequest(req)["auth"])
	}
}

func TestMarshalRequestBodyPartMetadata(t *testing.T) {
	req := &model.ParsedRequest{
		Method:   "POST",
		BodyType: model.BodyFormData,
		FormParts: []model.ParsedFormPart{
			{Key: "meta", Value: "{}", ContentType: "application/json", Description: `"metadata"`},
			{Key: "doc", Kind: model.FormPartFile, FilePath: "/stub/doc.bin", ContentType: "application/pdf", Description: `{"content":"the file"}`},
			{Key: "bad", Value: "x", Description: `{not json`},
			{Key: "plain", Value: "y"},
		},
	}
	rows := marshalRequestBody(req)["formdata"].([]any)
	first := rows[0].(map[string]any)
	if first["contentType"] != "application/json" || first["description"] != "metadata" {
		t.Errorf("text part = %v", first)
	}
	second := rows[1].(map[string]any)
	desc, _ := second["description"].(map[string]any)
	if second["contentType"] != "application/pdf" || desc["content"] != "the file" || second["src"] != "/stub/doc.bin" {
		t.Errorf("file part = %v", second)
	}
	if _, has := rows[2].(map[string]any)["description"]; has {
		t.Errorf("an unparseable description must be dropped, not written: %v", rows[2])
	}
	plain := rows[3].(map[string]any)
	if len(plain) != 3 {
		t.Errorf("plain part must keep exactly key/type/value, got %v", plain)
	}

	req.BodyType = model.BodyURLEncoded
	req.URLEncoded = []model.ParsedKV{{Key: "a", Value: "1", Description: `"first"`}, {Key: "b", Value: "2"}}
	enc := marshalRequestBody(req)["urlencoded"].([]any)
	if enc[0].(map[string]any)["description"] != "first" {
		t.Errorf("urlencoded row = %v", enc[0])
	}
	if len(enc[1].(map[string]any)) != 2 {
		t.Errorf("plain urlencoded row must keep exactly key/value, got %v", enc[1])
	}
}
