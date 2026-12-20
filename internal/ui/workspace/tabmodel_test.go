package workspace

import (
	"encoding/json"
	"testing"

	"rete/internal/model"
	"rete/internal/ui/collections"
)

func TestRequestModelAndLoadRequestRoundTrip(t *testing.T) {
	src := &model.ParsedRequest{
		Method:   "POST",
		URL:      "https://example.invalid/items?q=1",
		Body:     `{"k":"v"}`,
		BodyType: model.BodyRaw,
		Headers:  map[string]string{"X-Placeholder": "one"},
		Auth:     model.ParsedAuth{Type: "bearer", Token: "placeholder-token"},
		Cookies:  []model.ParsedKV{{Key: "c", Value: "1"}},
	}
	tab := NewRequestTab("model")
	tab.LoadRequest(src)
	if tab.Method != "POST" || tab.URLInput.Text() != src.URL || tab.ReqEditor.Text() != src.Body || tab.BodyType != model.BodyRaw {
		t.Fatal("LoadRequest fills the editor fields")
	}
	got := tab.RequestModel()
	if got.Method != "POST" || got.URL != src.URL || got.Body != src.Body || got.Headers["X-Placeholder"] != "one" || got.Auth.Token != "placeholder-token" || len(got.Cookies) != 1 || got.Name != "model" {
		t.Fatalf("RequestModel = %+v", got)
	}
	tab.LoadRequest(&model.ParsedRequest{Method: "GET", URL: "https://example.invalid/b", BodyType: model.BodyNone})
	if m := tab.RequestModel(); len(m.Headers) != 0 || m.Body != "" || len(m.Cookies) != 0 {
		t.Errorf("reloading replaces headers, body and cookies: %+v", m)
	}
	tab.LoadRequest(&model.ParsedRequest{Method: MethodGraphQL, URL: "https://example.invalid/gql", GQLQuery: "{ a }", GQLVariables: `{"x":1}`})
	if m := tab.RequestModel(); m.GQLQuery != "{ a }" || m.GQLVariables != `{"x":1}` {
		t.Errorf("GraphQL fields: %+v", m)
	}
	tab.LoadRequest(&model.ParsedRequest{Method: "POST", BodyType: model.BodyFormData, FormParts: []model.ParsedFormPart{{Key: "f", Value: "v", Kind: model.FormPartText}}, URLEncoded: []model.ParsedKV{{Key: "u", Value: "1"}}})
	if m := tab.RequestModel(); len(m.FormParts) != 1 || len(m.URLEncoded) != 1 {
		t.Errorf("form parts: %+v", m)
	}
}

func TestRequestModelDoesNotTouchTheSavedRequest(t *testing.T) {
	saved := &model.ParsedRequest{Name: "saved", Method: "GET", URL: "https://example.invalid/s", FormParts: []model.ParsedFormPart{{Key: "a", Value: "1"}}}
	col := &collections.ParsedCollection{ID: "c", Root: &collections.CollectionNode{IsFolder: true}}
	node := &collections.CollectionNode{Name: "saved", Request: saved, Collection: col, Parent: col.Root}
	tab := NewRequestTab("saved")
	tab.LinkedNode = node
	tab.LoadRequest(saved)
	tab.URLInput.SetText("https://example.invalid/changed")
	m := tab.RequestModel()
	if m.URL != "https://example.invalid/changed" || saved.URL != "https://example.invalid/s" || len(saved.FormParts) != 1 {
		t.Errorf("model=%q saved=%q parts=%d", m.URL, saved.URL, len(saved.FormParts))
	}
	if !tab.Unsaved() {
		t.Error("an edited linked tab is unsaved")
	}
	tab.URLInput.SetText(saved.URL)
	if tab.Unsaved() {
		t.Error("a linked tab matching its request is saved")
	}
}

func TestTabContentAndBusy(t *testing.T) {
	tab := NewRequestTab("c")
	if tab.HasContent() || tab.Unsaved() || tab.Busy() || tab.ViewingExample() {
		t.Fatal("a fresh tab is empty, saved and idle")
	}
	if tab.LastActive.IsZero() {
		t.Error("a new tab records its creation as activity")
	}
	for _, fill := range []func(){
		func() { tab.URLInput.SetText("https://example.invalid") },
		func() { tab.ReqEditor.SetText("x") },
		func() { tab.AddHeader("X-A", "1") },
		func() { tab.FormParts = []*FormDataPart{NewFormPart("k", "", model.FormPartText, "", 0)} },
		func() { tab.URLEncoded = []*URLEncodedPart{NewURLEncodedPart("k", "")} },
		func() { tab.BinaryFilePath = "placeholder.bin" },
		func() { tab.EnsureGQL().Query.SetText("{ a }") },
	} {
		tab = NewRequestTab("c")
		fill()
		if !tab.HasContent() || !tab.Unsaved() {
			t.Error("content makes an unlinked tab unsaved")
		}
	}
	tab.isRequesting = true
	if !tab.Busy() {
		t.Error("a running request makes the tab busy")
	}
}

func TestRequestModelCopiesExtraMaps(t *testing.T) {
	saved := &model.ParsedRequest{
		Name: "saved", Method: "GET", URL: "https://example.invalid/s",
		Extras:     map[string]json.RawMessage{"auth": json.RawMessage(`{"type":"oauth2"}`)},
		BodyExtras: map[string]json.RawMessage{"options": json.RawMessage(`{"raw":{"language":"json"}}`)},
	}
	col := &collections.ParsedCollection{ID: "c", Root: &collections.CollectionNode{IsFolder: true}}
	tab := NewRequestTab("saved")
	tab.LinkedNode = &collections.CollectionNode{Name: "saved", Request: saved, Collection: col, Parent: col.Root}
	tab.LoadRequest(saved)
	m := tab.RequestModel()
	if string(m.Extras["auth"]) != `{"type":"oauth2"}` || len(m.BodyExtras) != 1 {
		t.Fatalf("the copy keeps the extra fields: %v %v", m.Extras, m.BodyExtras)
	}
	delete(m.Extras, "auth")
	delete(m.BodyExtras, "options")
	if _, ok := saved.Extras["auth"]; !ok {
		t.Error("deleting from the copy removed the saved request's auth")
	}
	if _, ok := saved.BodyExtras["options"]; !ok {
		t.Error("deleting from the copy removed the saved request's body options")
	}
}
