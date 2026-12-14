package collections

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rete/internal/model"
	"rete/internal/persist"
)

func TestMarshalCollectionRoundTrip(t *testing.T) {
	js := `{
		"info":{"name":"My Col","_postman_id":"abc"},
		"item":[
			{"name":"folder","item":[
				{"name":"req1","request":{"method":"POST","url":"http://x","header":[{"key":"H","value":"V"}],"body":{"mode":"raw","raw":"hi"}}}
			]},
			{"name":"req2","request":{"method":"GET","url":{"raw":"http://y","host":["y"]}}}
		]
	}`
	col, err := ParseCollection(strings.NewReader(js), "id")
	if err != nil {
		t.Fatal(err)
	}
	id, data := Snapshot(col)
	if id != "id" {
		t.Errorf("id: got %q", id)
	}
	if len(data) == 0 {
		t.Fatal("empty data")
	}

	col2, err := ParseCollection(bytes.NewReader(data), "id")
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	if col2.Name != col.Name {
		t.Errorf("name lost: %q vs %q", col2.Name, col.Name)
	}
	if len(col2.Root.Children) != 2 {
		t.Fatalf("children lost: %d", len(col2.Root.Children))
	}
	folder := col2.Root.Children[0]
	if !folder.IsFolder || len(folder.Children) != 1 {
		t.Errorf("folder shape wrong")
	}
	req1 := folder.Children[0]
	if req1.Request.Method != "POST" || req1.Request.URL != "http://x" {
		t.Errorf("req1 wrong: %+v", req1.Request)
	}
	if req1.Request.Headers["H"] != "V" {
		t.Errorf("header lost")
	}
	if req1.Request.Body != "hi" {
		t.Errorf("body lost: %q", req1.Request.Body)
	}
	req2 := col2.Root.Children[1]
	if req2.Request.URL != "http://y" {
		t.Errorf("url-object raw lost: %q", req2.Request.URL)
	}
	if len(req2.Request.RawURL) == 0 {
		t.Errorf("RawURL not preserved")
	}
}

func TestSnapshotNil(t *testing.T) {
	if id, data := Snapshot(nil); id != "" || data != nil {
		t.Errorf("expected empty for nil collection")
	}
	if id, data := Snapshot(&ParsedCollection{ID: "x"}); id != "" || data != nil {
		t.Errorf("expected empty for nil root")
	}
	if id, data := Snapshot(&ParsedCollection{Root: &CollectionNode{}}); id != "" || data != nil {
		t.Errorf("expected empty for empty id")
	}
}

func TestMarshalNodeRequestWithRawURL(t *testing.T) {
	node := &CollectionNode{
		Name:     "r",
		IsFolder: false,
		Request: &model.ParsedRequest{
			Name:    "r",
			Method:  "GET",
			URL:     "http://changed",
			Headers: map[string]string{},
			RawURL:  json.RawMessage(`{"raw":"http://orig","host":["orig"]}`),
		},
	}
	out := marshalNode(node)
	reqMap := out["request"].(map[string]any)
	urlObj := reqMap["url"].(map[string]any)
	if urlObj["raw"] != "http://changed" {
		t.Errorf("raw not overwritten: %v", urlObj["raw"])
	}
	if urlObj["host"] == nil {
		t.Errorf("host should be preserved from RawURL")
	}
}

func TestMarshalNodePreservesSkippedItems(t *testing.T) {
	folder := &CollectionNode{
		Name:     "f",
		IsFolder: true,
		skippedItems: []json.RawMessage{
			json.RawMessage(`{"originalRequest":{},"code":200}`),
		},
	}
	out := marshalNode(folder)
	items := out["item"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
}

func TestSaveToFileAndLoadAll(t *testing.T) {
	tmp := t.TempDir()
	old := persist.ConfigDir()
	_ = old
	persist.SetConfigOverride(tmp)
	t.Cleanup(func() { persist.SetConfigOverride("") })

	col := &ParsedCollection{
		ID:         "my-id",
		Name:       "C",
		InfoExtras: map[string]json.RawMessage{},
		TopExtras:  map[string]json.RawMessage{},
		Root: &CollectionNode{
			Name:     "C",
			IsFolder: true,
			Children: []*CollectionNode{
				{
					Name: "r1",
					Request: &model.ParsedRequest{
						Name:    "r1",
						Method:  "GET",
						URL:     "http://a",
						Headers: map[string]string{},
					},
				},
			},
		},
	}
	if err := SaveToFile(col); err != nil {
		t.Fatalf("save: %v", err)
	}
	saved := filepath.Join(tmp, "collections", "my-id.json")
	if _, err := os.Stat(saved); err != nil {
		t.Fatalf("stat: %v", err)
	}
	loaded := LoadAll()
	if len(loaded) != 1 {
		t.Fatalf("expected 1 loaded, got %d", len(loaded))
	}
	if loaded[0].ID != "my-id" || loaded[0].Name != "C" {
		t.Errorf("loaded wrong: %+v", loaded[0])
	}
}

func TestSaveToFileNilCollection(t *testing.T) {
	if err := SaveToFile(nil); err != nil {
		t.Errorf("expected nil error for nil col, got %v", err)
	}
}

func TestLoadAllSkipsCorrupt(t *testing.T) {
	tmp := t.TempDir()
	persist.SetConfigOverride(tmp)
	t.Cleanup(func() { persist.SetConfigOverride("") })

	if err := persist.WriteCollectionFile("bad", []byte("not json")); err != nil {
		t.Fatal(err)
	}
	good := `{"info":{"name":"OK"},"item":[{"name":"r","request":{"method":"GET","url":"u"}}]}`
	if err := persist.WriteCollectionFile("good", []byte(good)); err != nil {
		t.Fatal(err)
	}
	loaded := LoadAll()
	if len(loaded) != 1 || loaded[0].ID != "good" {
		t.Errorf("expected 1 good entry, got %+v", loaded)
	}
}

func TestMarshalCollectionPreservesRootSkippedItems(t *testing.T) {
	js := `{"info":{"name":"C"},"item":[
		{"name":"r","request":{"method":"GET","url":"http://x"}},
		{"name":"orphan example","originalRequest":{},"code":200,"body":"hi"}
	]}`
	col, err := ParseCollection(strings.NewReader(js), "id")
	if err != nil {
		t.Fatal(err)
	}
	if len(col.Root.skippedItems) != 1 {
		t.Fatalf("expected 1 skipped item, got %d", len(col.Root.skippedItems))
	}
	_, data := Snapshot(col)
	if !bytes.Contains(data, []byte("orphan example")) {
		t.Errorf("root skipped item lost on save: %s", data)
	}

	col2, err := ParseCollection(bytes.NewReader(data), "id")
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	if len(col2.Root.Children) != 1 {
		t.Errorf("children: got %d", len(col2.Root.Children))
	}
	if len(col2.Root.skippedItems) != 1 {
		t.Errorf("skipped items lost across round-trip: got %d", len(col2.Root.skippedItems))
	}
}

func TestMarshalCollectionPreservesTopExtras(t *testing.T) {
	js := `{
		"info":{"name":"C","_postman_id":"pid","schema":"v2.1"},
		"item":[{"name":"r","request":{"method":"GET","url":"http://x"}}],
		"variable":[{"key":"base","value":"http://x"}],
		"event":[{"listen":"prerequest"}],
		"auth":{"type":"bearer","bearer":[{"key":"token","value":"tok"}]}
	}`
	col, err := ParseCollection(strings.NewReader(js), "id")
	if err != nil {
		t.Fatal(err)
	}
	_, data := Snapshot(col)
	for _, want := range []string{"variable", "base", "prerequest", "_postman_id", "schema"} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("top-level %q lost on save: %s", want, data)
		}
	}

	col2, err := ParseCollection(bytes.NewReader(data), "id")
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	for _, k := range []string{"variable", "event", "auth"} {
		if _, ok := col2.TopExtras[k]; !ok {
			t.Errorf("TopExtras %q lost across round-trip", k)
		}
	}
	for _, k := range []string{"_postman_id", "schema"} {
		if _, ok := col2.InfoExtras[k]; !ok {
			t.Errorf("InfoExtras %q lost across round-trip", k)
		}
	}
}

func TestMarshalNodePreservesNodeExtras(t *testing.T) {
	node := parseItemRaw(json.RawMessage(`{"name":"r","description":"d","event":[{"listen":"test"}],"request":{"method":"GET","url":"http://x"}}`), 1)
	if node == nil {
		t.Fatal("nil node")
	}
	out := marshalNode(node)
	if out["name"] != "r" {
		t.Errorf("name: %v", out["name"])
	}
	if _, ok := out["description"]; !ok {
		t.Errorf("description lost")
	}
	if _, ok := out["event"]; !ok {
		t.Errorf("event lost")
	}
	if _, ok := out["request"]; !ok {
		t.Errorf("request lost")
	}
}

func TestMarshalNodeFolderExtrasAndSkipped(t *testing.T) {
	folder := &CollectionNode{
		Name:     "f",
		IsFolder: true,
		Extras: map[string]json.RawMessage{
			"description": json.RawMessage(`"folder desc"`),
		},
		skippedItems: []json.RawMessage{json.RawMessage(`{"originalRequest":{},"code":200,"body":"b"}`)},
		Children: []*CollectionNode{
			{Name: "c", Request: &model.ParsedRequest{Name: "c", Method: "GET", URL: "http://x", Headers: map[string]string{}}},
		},
	}
	out := marshalNode(folder)
	if _, ok := out["description"]; !ok {
		t.Errorf("folder extras lost")
	}
	items, ok := out["item"].([]any)
	if !ok {
		t.Fatalf("item: got %T", out["item"])
	}
	if len(items) != 2 {
		t.Fatalf("expected child + skipped, got %d", len(items))
	}
}

func TestMarshalNodeFolderWithRequestIgnoresRequest(t *testing.T) {
	node := &CollectionNode{
		Name:     "f",
		IsFolder: true,
		Request:  &model.ParsedRequest{Name: "f", Method: "GET", Headers: map[string]string{}},
	}
	out := marshalNode(node)
	if _, ok := out["request"]; ok {
		t.Errorf("folder must not emit a request key")
	}
	if _, ok := out["item"]; !ok {
		t.Errorf("folder must emit an item key")
	}
}

func TestMarshalNodeLeafWithoutRequest(t *testing.T) {
	out := marshalNode(&CollectionNode{Name: "n"})
	if _, ok := out["request"]; ok {
		t.Errorf("expected no request key")
	}
	if _, ok := out["item"]; ok {
		t.Errorf("expected no item key")
	}
	if out["name"] != "n" {
		t.Errorf("name: %v", out["name"])
	}
}

func graphqlRequest(t *testing.T, body string) (*ParsedCollection, *model.ParsedRequest) {
	t.Helper()
	src := `{"info": {"name": "g"}, "item": [{"name": "r", "request": {"method": "POST", "url": "http://x.test/graphql", "header": [], "body": ` + body + `}}]}`
	col, err := ParseCollection(strings.NewReader(src), "c-gql")
	if err != nil || len(col.Root.Children) != 1 || col.Root.Children[0].Request == nil {
		t.Fatalf("parse: %v", err)
	}
	return col, col.Root.Children[0].Request
}

func TestGraphQLBodyModeIsParsedAndWrittenBack(t *testing.T) {
	for name, c := range map[string]struct{ body, vars string }{
		"variables as string": {`{"mode": "graphql", "graphql": {"query": "{ me }", "variables": "{\"a\": 1}"}}`, `{"a": 1}`},
		"variables as object": {`{"mode": "graphql", "graphql": {"query": "{ me }", "variables": {"a":1}}}`, `{"a":1}`},
		"no variables":        {`{"mode": "graphql", "graphql": {"query": "{ me }"}}`, ""},
	} {
		col, req := graphqlRequest(t, c.body)
		if req.Method != model.MethodGraphQL || req.GQLQuery != "{ me }" || req.GQLVariables != c.vars {
			t.Errorf("%s: parsed method %q query %q variables %q", name, req.Method, req.GQLQuery, req.GQLVariables)
		}
		var tree map[string]any
		if err := json.Unmarshal(marshalCollection(col), &tree); err != nil {
			t.Fatal(err)
		}
		out := tree["item"].([]any)[0].(map[string]any)["request"].(map[string]any)
		body := out["body"].(map[string]any)
		gql, _ := body["graphql"].(map[string]any)
		if out["method"] != "POST" || body["mode"] != "graphql" || gql["query"] != "{ me }" || gql["variables"] != c.vars {
			t.Errorf("%s: written back as method %v body %v", name, out["method"], body)
		}
	}
}

func TestGraphQLKeyOfAnotherBodyModeIsKept(t *testing.T) {
	col, req := graphqlRequest(t, `{"mode": "raw", "raw": "x", "graphql": {"query": "{ old }"}}`)
	if req.Method != "POST" || req.BodyType != model.BodyRaw || req.Body != "x" || req.GQLQuery != "" {
		t.Fatalf("a raw body with a leftover graphql key was read as method %q type %v body %q query %q", req.Method, req.BodyType, req.Body, req.GQLQuery)
	}
	if !strings.Contains(string(marshalCollection(col)), "{ old }") {
		t.Errorf("the leftover graphql key of a raw body was dropped on save")
	}
}
