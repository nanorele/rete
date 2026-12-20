package ui

import (
	"strings"
	"testing"

	"rete/internal/model"
	"rete/pkg/curlparse"
)

func TestCurlRequestMapping(t *testing.T) {
	parse := func(cmd string) *model.ParsedRequest {
		t.Helper()
		c, err := curlparse.Parse(cmd)
		if err != nil {
			t.Fatal(err)
		}
		return curlRequest(c)
	}
	r := parse(`curl https://example.invalid -d 'a=1&b=x%20y'`)
	if r.BodyType != model.BodyURLEncoded || len(r.URLEncoded) != 2 || r.URLEncoded[1].Value != "x y" || r.Headers["Content-Type"] != "" {
		t.Errorf("urlencoded = %+v", r)
	}
	r = parse(`curl https://example.invalid -d '{"a":1}'`)
	if r.BodyType != model.BodyRaw || r.Body != `{"a":1}` || r.Headers["Content-Type"] != "application/x-www-form-urlencoded" {
		t.Errorf("raw without type = %+v", r)
	}
	r = parse(`curl https://example.invalid -H 'Content-Type: application/json' -d 'a=1'`)
	if r.BodyType != model.BodyRaw || r.Headers["Content-Type"] != "application/json" {
		t.Errorf("json typed = %+v", r)
	}
	r = parse(`curl https://example.invalid -F 'f=@/tmp/x.bin;type=image/png' -F k=v -H 'Content-Type: multipart/form-data; boundary=x' -H 'X-A: 1' -H 'X-A: 2'`)
	if r.BodyType != model.BodyFormData || r.FormParts[0].Kind != model.FormPartFile || r.FormParts[0].FilePath != "/tmp/x.bin" || r.FormParts[0].ContentType != "image/png" || r.FormParts[1].Value != "v" {
		t.Errorf("form = %+v", r.FormParts)
	}
	if _, ok := r.Headers["Content-Type"]; ok || r.Headers["X-A"] != "1, 2" {
		t.Errorf("form headers = %v", r.Headers)
	}
	r = parse(`curl https://example.invalid --data-binary @payload.bin -u u:p -b 'c=1'`)
	if r.BodyType != model.BodyBinary || r.BinaryPath != "payload.bin" || r.Auth.Type != "basic" || r.Auth.Password != "p" || r.Cookies[0].Key != "c" {
		t.Errorf("binary = %+v", r)
	}
	r = parse(`curl https://example.invalid --oauth2-bearer tok`)
	if r.Auth.Type != "bearer" || r.Auth.Token != "tok" || r.BodyType != model.BodyNone {
		t.Errorf("bearer = %+v", r)
	}
	if curlTitle(&model.ParsedRequest{Method: "GET", URL: "https://example.invalid/p"}) != "GET example.invalid/p" || curlTitle(&model.ParsedRequest{Method: "GET", URL: "::"}) != "GET request" {
		t.Error("titles")
	}
	if _, ok := urlEncodedPairs("a=1&=2"); ok {
		t.Error("an empty key is not urlencoded")
	}
	if _, ok := urlEncodedPairs("a=%zz"); ok {
		t.Error("bad escapes are not urlencoded")
	}
}

func TestMCPImportAndGetCurl(t *testing.T) {
	ui := mcpTabsUI(t, "first")
	toolErr(t, ui, "import_curl", map[string]any{"curl": "wget x"})
	tab := obj(mustTool(t, ui, "import_curl", map[string]any{
		"curl": `curl -sSL -k --compressed -X PATCH 'https://example.invalid/items/7' -H 'X-Stub: 1' --data-raw '{"n":2}' -H 'Content-Type: application/json' --bogus`,
	}))
	req := obj(tab["request"])
	if tab["title"] != "PATCH example.invalid/items/7" || req["method"] != "PATCH" || req["body"] != `{"n":2}` || req["body_type"] != "raw" {
		t.Fatalf("imported = %v", tab)
	}
	if w := joinAny(tab["warnings"]); !strings.Contains(w, "--bogus") || !strings.Contains(w, "insecure") || !strings.Contains(w, "redirects") || !strings.Contains(w, "decompression") {
		t.Errorf("warnings = %v", tab["warnings"])
	}
	cmd := obj(mustTool(t, ui, "get_curl", map[string]any{"tab_index": tab["index"]}))["curl"].(string)
	if !strings.Contains(cmd, "-X PATCH") || !strings.Contains(cmd, "X-Stub: 1") || !strings.Contains(cmd, `{"n":2}`) {
		t.Errorf("get_curl = %s", cmd)
	}

	id := obj(mustTool(t, ui, "create_collection", map[string]any{"name": "C"}))["collection_id"].(string)
	saved := obj(mustTool(t, ui, "import_curl", map[string]any{"curl": "curl {{base}}/x", "collection_id": id, "title": "Saved"}))
	if obj(saved["saved"])["name"] != "Saved" || len(ui.Tabs) != 2 {
		t.Fatalf("saved = %v tabs=%d", saved, len(ui.Tabs))
	}
	toolErr(t, ui, "import_curl", map[string]any{"curl": "curl x", "collection_id": "missing"})
	mustTool(t, ui, "create_environment", map[string]any{"name": "E", "activate": true, "variables": []map[string]any{{"key": "base", "value": "https://example.invalid"}}})
	cmd = obj(mustTool(t, ui, "get_curl", map[string]any{"collection_id": id, "path": []int{0}}))["curl"].(string)
	if !strings.Contains(cmd, "https://example.invalid/x") {
		t.Errorf("resolved = %s", cmd)
	}
	cmd = obj(mustTool(t, ui, "get_curl", map[string]any{"collection_id": id, "path": []int{0}, "environment_id": ""}))["curl"].(string)
	if !strings.Contains(cmd, "{{base}}") {
		t.Errorf("unresolved = %s", cmd)
	}
	toolErr(t, ui, "get_curl", map[string]any{})
	toolErr(t, ui, "get_curl", map[string]any{"collection_id": id, "path": []int{}})
	toolErr(t, ui, "get_curl", map[string]any{"tab_index": 0, "environment_id": "missing"})
	toolErr(t, ui, "get_curl", map[string]any{"tab_index": 0})
}

func TestMCPVariablesAndExamples(t *testing.T) {
	ui := mcpTabsUI(t, "first")
	mustTool(t, ui, "create_environment", map[string]any{"name": "E", "activate": true, "variables": []map[string]any{{"key": "host", "value": "example.invalid"}}})
	res := obj(mustTool(t, ui, "resolve_variables", map[string]any{"text": "https://{{host}}/{{id}}/{{$guid}}", "variables": map[string]string{"x": "1"}}))
	if !strings.HasPrefix(res["resolved"].(string), "https://example.invalid/{{id}}/") || joinAny(res["unresolved"]) != "id" {
		t.Errorf("resolve = %v", res)
	}
	toolErr(t, ui, "resolve_variables", map[string]any{"text": "x", "environment_id": "missing"})
	dyn := arr(mustTool(t, ui, "list_dynamic_variables", nil))
	if len(dyn) == 0 || !strings.HasPrefix(obj(dyn[0])["name"].(string), "{{$") || obj(dyn[0])["description"] == "" {
		t.Errorf("dynamic = %v", dyn[:1])
	}

	id := obj(mustTool(t, ui, "create_collection", map[string]any{"name": "C"}))["collection_id"].(string)
	mustTool(t, ui, "create_request", map[string]any{"collection_id": id, "name": "R", "url": "https://example.invalid/r"})
	n, err := ui.resolveNode(mcpNodeRef{CollectionID: id, Path: []int{0}})
	if err != nil {
		t.Fatal(err)
	}
	n.Request.Examples = []model.ParsedExample{{Name: "ok", Method: "GET", URL: "https://example.invalid/ex", Code: 200, Status: "OK", RespBody: "stub body"}}
	ex := obj(mustTool(t, ui, "get_example", map[string]any{"collection_id": id, "path": []int{0}, "example": 0}))
	if ex["name"] != "ok" || obj(ex["response"])["body"] != "stub body" || obj(ex["request"])["url"] != "https://example.invalid/ex" {
		t.Errorf("example = %v", ex)
	}
	toolErr(t, ui, "get_example", map[string]any{"collection_id": id, "path": []int{0}, "example": 3})
	toolErr(t, ui, "get_example", map[string]any{"collection_id": id, "path": []int{}, "example": 0})

	info := obj(mustTool(t, ui, "open_request", map[string]any{"collection_id": id, "path": []int{0}}))
	i := info["index"]
	info = obj(mustTool(t, ui, "show_example", map[string]any{"index": i, "example": 0}))
	if info["example"].(float64) != 0 || info["response_body"] != "stub body" || info["url"] != "https://example.invalid/ex" || obj(info["response"])["size"].(float64) != 9 {
		t.Fatalf("show example = %v", info)
	}
	toolErr(t, ui, "update_tab", map[string]any{"index": i, "url": "x"})
	info = obj(mustTool(t, ui, "show_example", map[string]any{"index": i, "example": -1}))
	if info["example"].(float64) != -1 || info["url"] != "https://example.invalid/r" {
		t.Errorf("back = %v", info)
	}
	toolErr(t, ui, "show_example", map[string]any{"index": i, "example": 5})
	toolErr(t, ui, "show_example", map[string]any{"index": 9, "example": 0})
}

func joinAny(v any) string {
	var out []string
	for _, x := range arr(v) {
		out = append(out, toString(x))
	}
	return strings.Join(out, "|")
}
