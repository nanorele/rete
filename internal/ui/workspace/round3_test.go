package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/collections"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/widget"
)

const r3Query = "query Me($id: ID!) { user(id: $id) { name } }"

const r3Vars = `{"id": "42"}`

const r3Collection = `{
  "info": {"name": "GQL", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
  "item": [
    {"name": "plain", "request": {"method": "POST", "url": "http://api.test/graphql", "header": [], "body": {"mode": "raw", "raw": "{\"a\":1}"}}}
  ]
}`

const r3PostmanGraphQL = `{
  "info": {"name": "PM", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
  "item": [
    {"name": "me", "request": {"method": "POST", "url": "http://api.test/graphql", "header": [],
      "body": {"mode": "graphql", "graphql": {"query": "query Me($id: ID!) { user(id: $id) { name } }", "variables": "{\"id\": \"42\"}"}}}}
  ]
}`

func r3Parse(t *testing.T, src string) (*collections.ParsedCollection, *collections.CollectionNode) {
	t.Helper()
	col, err := collections.ParseCollection(strings.NewReader(src), "c-r3")
	if err != nil || col == nil || col.Root == nil || len(col.Root.Children) == 0 {
		t.Fatalf("parse collection: %v", err)
	}
	collections.AssignParents(col.Root, nil, col)
	return col, col.Root.Children[0]
}

func r3Open(node *collections.CollectionNode) *RequestTab {
	req := node.Request
	rt := NewRequestTab(node.Name)
	rt.LinkedNode = node
	rt.Method = req.Method
	rt.URLInput.SetText(req.URL)
	rt.ReqEditor.SetText(req.Body)
	for _, kv := range RequestHeaderRows(req) {
		rt.AddHeader(kv.Key, kv.Value)
	}
	rt.BodyType = req.BodyType
	rt.BinaryFilePath = req.BinaryPath
	rt.ApplyAuth(req.Auth)
	rt.ApplyCookies(req.Cookies)
	rt.ExampleSel = -1
	rt.UpdateSystemHeaders()
	return rt
}

func r3RequestJSON(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var tree map[string]any
	if err := json.Unmarshal(data, &tree); err != nil {
		t.Fatalf("collection is not valid JSON: %v", err)
	}
	items, _ := tree["item"].([]any)
	if len(items) == 0 {
		t.Fatalf("collection has no items:\n%s", data)
	}
	item, _ := items[0].(map[string]any)
	req, _ := item["request"].(map[string]any)
	if req == nil {
		t.Fatalf("first item has no request:\n%s", data)
	}
	return req
}

func r3CheckGraphQLBody(t *testing.T, what string, req map[string]any) {
	t.Helper()
	if m, _ := req["method"].(string); m != "POST" {
		t.Errorf("%s: method is %q, Postman stores a GraphQL request as POST", what, m)
	}
	body, _ := req["body"].(map[string]any)
	if mode, _ := body["mode"].(string); mode != "graphql" {
		t.Errorf("%s: body mode is %q, want graphql", what, mode)
	}
	gql, _ := body["graphql"].(map[string]any)
	if q, _ := gql["query"].(string); q != r3Query {
		t.Errorf("%s: body.graphql.query = %q, want the query of the tab", what, q)
	}
	if v, _ := gql["variables"].(string); v != r3Vars {
		t.Errorf("%s: body.graphql.variables = %q, want the variables of the tab", what, v)
	}
}

func r3SentBody(t *testing.T, tab *RequestTab) string {
	t.Helper()
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("prepareRequest: %v", err)
	}
	defer cancel()
	b, _ := io.ReadAll(req.Body)
	return string(b)
}

func r3CheckOpened(t *testing.T, what string, tab *RequestTab) {
	t.Helper()
	if tab.Method != MethodGraphQL {
		t.Fatalf("%s: the request opens in %q mode, want GraphQL", what, tab.Method)
	}
	g := tab.EnsureGQL()
	if got := g.Query.Text(); got != r3Query {
		t.Errorf("%s: query editor shows %q, want the saved query", what, got)
	}
	if got := g.Variables.Text(); got != r3Vars {
		t.Errorf("%s: variables editor shows %q, want the saved variables", what, got)
	}
	tab.checkDirty()
	if tab.IsDirty {
		t.Errorf("%s: the freshly opened request is dirty", what)
	}
	if body := r3SentBody(t, tab); !strings.Contains(body, "user(id: $id)") || !strings.Contains(body, `"id":"42"`) && !strings.Contains(body, `"id": "42"`) {
		t.Errorf("%s: Send body %q lacks the saved query/variables", what, body)
	}
	if cmd := BuildCurlCommand(tab, nil); !strings.Contains(cmd, "user(id: $id)") {
		t.Errorf("%s: Copy as cURL lacks the saved query:\n%s", what, cmd)
	}
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("%s: buildRunSpec: %v", what, err)
	}
	if !bytes.Contains(spec.bodyBytes, []byte("user(id: $id)")) {
		t.Errorf("%s: the runner body %q lacks the saved query", what, spec.bodyBytes)
	}
}

func TestR3GraphQLQuerySurvivesSaveReloadAndOpen(t *testing.T) {
	col, node := r3Parse(t, r3Collection)
	tab := r3Open(node)
	tab.Method = MethodGraphQL
	g := tab.EnsureGQL()
	g.Query.SetText(r3Query)
	g.Variables.SetText(r3Vars)
	tab.checkDirty()
	if !tab.IsDirty {
		t.Fatalf("setup: switching to GraphQL did not mark the tab dirty")
	}
	if tab.SaveToCollection() != col {
		t.Fatalf("setup: save did not return the collection")
	}
	tab.RefreshDirty()
	if tab.IsDirty {
		t.Errorf("the tab is dirty right after Save")
	}

	_, data := collections.Snapshot(col)
	path := filepath.Join(t.TempDir(), "c-r3.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	r3CheckGraphQLBody(t, "saved collection file", r3RequestJSON(t, data))

	disk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, reloaded := r3Parse(t, string(disk))
	r3CheckOpened(t, "after save, reload from disk and open", r3Open(reloaded))
}

func TestR3PostmanGraphQLImportAndExportRoundTrip(t *testing.T) {
	col, node := r3Parse(t, r3PostmanGraphQL)
	r3CheckOpened(t, "Postman v2.1 import", r3Open(node))

	for _, version := range collections.PostmanVersions {
		exported := collections.ExportPostman(col, version)
		r3CheckGraphQLBody(t, "Postman "+version+" export", r3RequestJSON(t, exported))
		_, back := r3Parse(t, string(exported))
		r3CheckOpened(t, "re-import of the Postman "+version+" export", r3Open(back))
	}

	dup := collections.CloneNode(node, node.Parent)
	if dup == nil || dup.Request == nil {
		t.Fatalf("clone failed")
	}
	r3CheckOpened(t, "duplicated request", r3Open(dup))
}

func TestR3GraphQLEditorsAreDirtyChecked(t *testing.T) {
	_, node := r3Parse(t, r3PostmanGraphQL)
	rig := newGQLRig(image.Pt(1000, 700))
	rig.tab = r3Open(node)
	rig.tab.LayoutMode = LayoutModeVert
	rig.tab.HeadersExpanded = false
	rig.frames(3)
	if rig.tab.IsDirty {
		t.Fatalf("setup: the opened GraphQL request is dirty")
	}
	g := rig.tab.EnsureGQL()
	for name, ed := range map[string]*widget.Editor{"query": &g.Query, "variables": &g.Variables} {
		rig.focusTag(ed)
		rig.typeText("x")
		rig.frames(2)
		if !rig.tab.IsDirty {
			t.Errorf("typing in the %s editor did not mark the linked tab dirty", name)
		}
		ed.SetCaret(0, 0)
		rig.pressKey(key.NameDeleteForward, 0)
		rig.frames(2)
		if rig.tab.IsDirty {
			t.Errorf("reverting the %s edit left the tab dirty (text %q)", name, ed.Text())
		}
	}
	rig.focusTag(&g.Query)
	g.Query.SetCaret(g.Query.Len(), g.Query.Len())
	rig.typeText(" # edited")
	rig.frames(2)
	if !rig.tab.IsDirty {
		t.Fatalf("setup: edit did not mark dirty")
	}
	rig.tab.SaveToCollection()
	rig.tab.RefreshDirty()
	rig.frames(2)
	if rig.tab.IsDirty {
		t.Errorf("the tab is still dirty after Save")
	}
	rig.tab.ReqEditor.SetText("hidden HTTP body")
	rig.tab.BodyType = model.BodyURLEncoded
	rig.tab.RefreshDirty()
	if rig.tab.IsDirty {
		t.Errorf("the hidden HTTP body of a GraphQL request makes it dirty although a GraphQL request stores only query and variables")
	}
}

func TestR3HTTPActiveSubTabClickTogglesThePaneLikeGraphQL(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	rig.frames(3)
	band := p5TabBand(rig)
	click := func(name string, btn *widget.Clickable) {
		t.Helper()
		p, ok := rig.p5Find(btn, band)
		if !ok {
			t.Fatalf("no %s sub-tab", name)
		}
		if c := rig.cursorAt(p.X, p.Y); c != pointer.CursorPointer {
			t.Errorf("%s sub-tab: cursor is %v, want the hand", name, c)
		}
		rig.clickXY(p.X, p.Y)
		rig.frames(2)
	}
	click("Cookies", &rig.tab.CookiesTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubCookies {
		t.Fatalf("setup: Cookies not selected")
	}
	click("Cookies", &rig.tab.CookiesTabBtn)
	if rig.tab.HeadersExpanded {
		t.Errorf("HTTP mode: a click on the active sub-tab did not collapse the pane (GraphQL mode does)")
	}
	if rig.tab.ReqSubTab != reqSubCookies {
		t.Errorf("collapsing changed the selected sub-tab to %d", rig.tab.ReqSubTab)
	}
	click("Cookies", &rig.tab.CookiesTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubCookies {
		t.Errorf("a click on the sub-tab of a collapsed pane did not expand it (expanded=%v sub=%d)", rig.tab.HeadersExpanded, rig.tab.ReqSubTab)
	}
	click("Cookies", &rig.tab.CookiesTabBtn)
	click("Params", &rig.tab.ParamsTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubParams {
		t.Errorf("a click on another sub-tab of a collapsed pane did not expand and select it (expanded=%v sub=%d)", rig.tab.HeadersExpanded, rig.tab.ReqSubTab)
	}
}

func r3ContentTypeTab(kind string) *RequestTab {
	tab := NewRequestTab("ct")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com/api")
	switch kind {
	case "urlencoded":
		tab.BodyType = model.BodyURLEncoded
		tab.URLEncoded = append(tab.URLEncoded, NewURLEncodedPart("a", "1"))
	case "graphql":
		tab.Method = MethodGraphQL
		tab.EnsureGQL().Query.SetText("{ me }")
	case "form-data":
		tab.BodyType = model.BodyFormData
		tab.FormParts = append(tab.FormParts, NewFormPart("k", "v", model.FormPartText, "", 0))
	}
	tab.UpdateSystemHeaders()
	return tab
}

func TestR3HeadersListDecidesContentTypeForURLEncodedAndGraphQL(t *testing.T) {
	for kind, auto := range map[string]string{"urlencoded": "application/x-www-form-urlencoded", "graphql": "application/json"} {
		t.Run(kind, func(t *testing.T) {
			tab := r3ContentTypeTab(kind)
			row := generatedHeader(tab, "Content-Type")
			if row == nil || row.Value.Text() != auto {
				t.Fatalf("setup: no auto Content-Type row %q", auto)
			}
			if got := p5SentContentType(t, tab); len(got) != 1 || got[0] != auto {
				t.Fatalf("setup: Send has Content-Type %v", got)
			}
			if got := p5RunnerContentType(t, tab); len(got) != 1 || got[0] != auto {
				t.Errorf("runner has Content-Type %v, want [%s]", got, auto)
			}

			user := r3ContentTypeTab(kind)
			user.AddHeader("Content-Type", "application/x-custom")
			if got := p5SentContentType(t, user); len(got) != 1 || got[0] != "application/x-custom" {
				t.Errorf("Send has Content-Type %v, the Headers list shows the user's application/x-custom", got)
			}
			if got := p5RunnerContentType(t, user); len(got) != 1 || got[0] != "application/x-custom" {
				t.Errorf("runner has Content-Type %v, the Headers list shows the user's application/x-custom", got)
			}
			if cmd := BuildCurlCommand(user, nil); strings.Count(cmd, "Content-Type: ") != 1 || !strings.Contains(cmd, "Content-Type: application/x-custom") {
				t.Errorf("Copy as cURL does not print the user's Content-Type once:\n%s", cmd)
			}

			edited := r3ContentTypeTab(kind)
			generatedHeader(edited, "Content-Type").Value.SetText(auto + "; charset=utf-8")
			if got := p5SentContentType(t, edited); len(got) != 1 || got[0] != auto+"; charset=utf-8" {
				t.Errorf("after editing the auto row Send has Content-Type %v", got)
			}

			deleted := r3ContentTypeTab(kind)
			deleted.suppressAuto("Content-Type")
			deleted.UpdateSystemHeaders()
			if got := p5SentContentType(t, deleted); len(got) != 0 {
				t.Errorf("the auto Content-Type row was deleted, the list shows none, yet Send has %v", got)
			}
			if got := p5RunnerContentType(t, deleted); len(got) != 0 {
				t.Errorf("the auto Content-Type row was deleted, yet the runner has %v", got)
			}
		})
	}
}

func TestR3FormDataListShowsTheGeneratedMultipartType(t *testing.T) {
	tab := r3ContentTypeTab("form-data")
	row := generatedHeader(tab, "Content-Type")
	if row == nil {
		t.Fatalf("form-data mode shows no Content-Type row although every request carries multipart/form-data with a generated boundary")
	}
	if got := row.Value.Text(); got != "multipart/form-data; boundary=<generated>" {
		t.Errorf("the auto row says %q, want multipart/form-data; boundary=<generated>", got)
	}
	multipart := func(what string, got []string) {
		t.Helper()
		if len(got) != 1 || !strings.HasPrefix(got[0], "multipart/form-data; boundary=") || strings.Contains(got[0], "<generated>") {
			t.Errorf("%s has Content-Type %v, want one multipart/form-data with a real boundary", what, got)
		}
	}
	multipart("Send", p5SentContentType(t, tab))
	multipart("runner", p5RunnerContentType(t, tab))
	if cmd := BuildCurlCommand(tab, nil); strings.Contains(cmd, "Content-Type") {
		t.Errorf("Copy as cURL prints a Content-Type header for a -F body, which would replace curl's own multipart boundary:\n%s", cmd)
	}

	tab.AddHeader("Content-Type", "text/plain")
	tab.UpdateSystemHeaders()
	own := tab.Headers[len(tab.Headers)-1]
	if !own.IsGenerated && own.Key.Text() != "Content-Type" {
		own = nil
		for _, h := range tab.Headers {
			if !h.IsGenerated && h.Key.Text() == "Content-Type" {
				own = h
			}
		}
	}
	if generatedHeader(tab, "Content-Type") == nil {
		t.Errorf("with a user Content-Type row the list no longer shows the multipart type that is really sent")
	}
	if own == nil || !tab.headerOverridden(own) {
		t.Errorf("the user's Content-Type row is not marked as overridden although the request ignores it")
	}
	if auto := generatedHeader(tab, "Content-Type"); auto != nil && tab.headerOverridden(auto) {
		t.Errorf("the auto multipart row is marked as overridden")
	}
	multipart("Send with a user row", p5SentContentType(t, tab))
	multipart("runner with a user row", p5RunnerContentType(t, tab))
	if cmd := BuildCurlCommand(tab, nil); strings.Contains(cmd, "Content-Type") {
		t.Errorf("Copy as cURL prints the overridden Content-Type for a -F body:\n%s", cmd)
	}

	rig := newVStackRig()
	rig.tab.BodyType = model.BodyFormData
	rig.tab.UpdateSystemHeaders()
	rig.frames(2)
	generatedHeader(rig.tab, "Content-Type").DelBtn.Click()
	rig.frames(2)
	if generatedHeader(rig.tab, "Content-Type") == nil {
		t.Errorf("the multipart auto row can be deleted although the type is sent anyway")
	}
	rig.tab.BodyType = model.BodyRaw
	rig.tab.UpdateSystemHeaders()
	if generatedHeader(rig.tab, "Content-Type") == nil {
		t.Errorf("deleting the multipart row suppressed the auto Content-Type of the other body types")
	}
	rig.tab.BodyType = model.BodyNone
	rig.tab.UpdateSystemHeaders()
	if generatedHeader(rig.tab, "Content-Type") != nil {
		t.Errorf("a request without body shows a Content-Type row")
	}
	rig.tab.BodyType = model.BodyFormData
	rig.tab.UpdateSystemHeaders()
	rig.frames(2)
	auto := generatedHeader(rig.tab, "Content-Type")
	if auto != nil {
		rig.focusTag(&auto.Value)
		rig.typeText("x")
		rig.frames(2)
		if auto.IsGenerated || !rig.tab.headerOverridden(auto) {
			t.Errorf("an edited multipart row is not shown as an overridden user row (generated=%v)", auto.IsGenerated)
		}
		if fresh := generatedHeader(rig.tab, "Content-Type"); fresh == nil || fresh.Value.Text() != multipartAutoContentType {
			t.Errorf("after editing the multipart row the list no longer shows the type that is really sent")
		}
	}
}

func r3PNGHeader(w, h uint32) string {
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 0, 17)
	ihdr = append(ihdr, "IHDR"...)
	ihdr = binary.BigEndian.AppendUint32(ihdr, w)
	ihdr = binary.BigEndian.AppendUint32(ihdr, h)
	ihdr = append(ihdr, 8, 2, 0, 0, 0)
	_ = binary.Write(&buf, binary.BigEndian, uint32(13))
	buf.Write(ihdr)
	_ = binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(ihdr))
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestR3ImagePreviewRefusesImagesOver32Megapixels(t *testing.T) {
	if res := decodePreviewImage([]byte(r3PNGHeader(6000, 6000))); !strings.Contains(res.err, "too large") {
		t.Errorf("a 36 MP image is not refused before decoding (it needs about 144 MB, twice that when flattened): err = %q", res.err)
	}
	if res := decodePreviewImage([]byte(r3PNGHeader(5000, 5000))); strings.Contains(res.err, "too large") || res.err == "" {
		t.Errorf("a 25 MP image must pass the size check and fail only on its missing pixel data: err = %q", res.err)
	}
}

func TestR3SearchPanelDoesNotCoverThePreviewCloseButton(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	rig.tab.RespEditor.SetText("{\n  \"image\": \"" + testPNGBase64(t, 20, 12, false) + "\"\n}")
	rig.tab.HeadersExpanded = false
	rig.frames(3)
	rig.tab.SearchBtn.Click()
	rig.frames(3)
	if !rig.tab.RespSearch.Open {
		t.Fatalf("setup: search panel not open")
	}
	rig.tab.ImgPreview.Start([]byte(testPNGBase64(t, 20, 12, false)), rig.tab.RespEditor.TextGen(), nil)
	deadline := time.Now().Add(5 * time.Second)
	for rig.tab.ImgPreview.loading && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
	rig.frames(2)
	if !rig.tab.ImgPreview.Open || rig.tab.ImgPreview.loading {
		t.Fatalf("setup: preview not shown")
	}
	area := image.Rect(rig.size.X-80, rig.size.Y/2-60, rig.size.X, rig.size.Y)
	box, ok := rig.hoverBox(&rig.tab.ImgPreview.CloseBtn, area, 2, 2)
	if !ok {
		t.Fatalf("with the search panel open the preview's close button cannot be reached at all")
	}
	if box.Dx() < 22 || box.Dy() < 22 {
		t.Errorf("with the search panel open only %dx%d px of the preview's 26x26 close button can be reached", box.Dx(), box.Dy())
	}
	rig.clickXY((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
	rig.frames(2)
	if rig.tab.ImgPreview.Open {
		t.Errorf("a click on the close button did not close the preview")
	}
	if !rig.tab.RespSearch.Open {
		t.Errorf("closing the preview also closed the search panel")
	}
	if _, ok := rig.hoverBox(&rig.tab.RespSearch.CloseBtn, area, 3, 3); !ok {
		t.Errorf("the search panel is not back after the preview was closed")
	}
}
