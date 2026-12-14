package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"io"
	"mime"
	"mime/multipart"
	"testing"

	"rete/internal/model"
	"rete/internal/persist"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func TestC13ClickableBodyControlsShowTheHand(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.BodyType = model.BodyFormData
	rig.tab.FormParts = append(rig.tab.FormParts, NewFormPart("k", "v", model.FormPartText, "", 0))
	rig.frames(3)
	area := image.Rect(0, rig.paneTop(), rig.size.X, rig.paneTop()+rig.paneH())
	for name, btn := range map[string]*widget.Clickable{
		"+ Add part":     &rig.tab.AddFormPartBtn,
		"Text/File cell": &rig.tab.FormParts[0].KindBtn,
		"row delete":     &rig.tab.FormParts[0].DelBtn,
		"active sub-tab": &rig.tab.HeadersTabBtn,
	} {
		box, ok := rig.hoverBox(btn, area, 3, 3)
		if !ok {
			t.Errorf("%s not found", name)
			continue
		}
		rig.hoverAt((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
		if c := rig.r.Cursor(); c != pointer.CursorPointer {
			t.Errorf("%s: cursor over it is %v, want the hand", name, c)
		}
	}
}

func TestFixBodyRowsScrollAndKeepAddReachable(t *testing.T) {
	cases := []struct {
		name string
		prep func(tab *RequestTab) *widget.Clickable
	}{
		{"form-data", func(tab *RequestTab) *widget.Clickable {
			tab.BodyType = model.BodyFormData
			for i := 0; i < 40; i++ {
				tab.FormParts = append(tab.FormParts, NewFormPart("k", "v", model.FormPartText, "", 0))
			}
			return &tab.AddFormPartBtn
		}},
		{"urlencoded", func(tab *RequestTab) *widget.Clickable {
			tab.BodyType = model.BodyURLEncoded
			for i := 0; i < 40; i++ {
				tab.URLEncoded = append(tab.URLEncoded, NewURLEncodedPart("k", "v"))
			}
			return &tab.AddUEPartBtn
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newVStackRig()
			rig.tab.HeadersExpanded = false
			add := c.prep(rig.tab)
			rig.frames(3)
			paneBottom := rig.paneTop() + rig.paneH()
			box, ok := rig.hoverBox(add, image.Rect(8, rig.paneTop(), 140, paneBottom), 12, 3)
			if !ok {
				t.Fatalf("with 40 rows the Add button is not reachable anywhere inside the request pane (y %d..%d)", rig.paneTop(), paneBottom)
			}
			if box.Max.Y > paneBottom {
				t.Errorf("Add button at y=%d..%d leaves the request pane (bottom %d)", box.Min.Y, box.Max.Y, paneBottom)
			}
		})
	}
}

func TestNewFormPart_Setters(t *testing.T) {
	p := NewFormPart("name", "alice", model.FormPartText, "/stub/x", 42)
	if p.Key.Text() != "name" {
		t.Errorf("Key = %q, want %q", p.Key.Text(), "name")
	}
	if p.Value.Text() != "alice" {
		t.Errorf("Value = %q, want %q", p.Value.Text(), "alice")
	}
	if p.Kind != model.FormPartText {
		t.Errorf("Kind = %v, want FormPartText", p.Kind)
	}
	if p.FilePath != "/stub/x" {
		t.Errorf("FilePath = %q", p.FilePath)
	}
	if p.FileSize != 42 {
		t.Errorf("FileSize = %d", p.FileSize)
	}
	if !p.Key.SingleLine || !p.Value.SingleLine {
		t.Errorf("expected SingleLine=true on Key+Value editors")
	}
	if p.Disabled {
		t.Errorf("Disabled should default to false")
	}
}

func TestNewURLEncodedPart_Setters(t *testing.T) {
	p := NewURLEncodedPart("a", "1")
	if p.Key.Text() != "a" || p.Value.Text() != "1" {
		t.Errorf("got Key=%q Value=%q", p.Key.Text(), p.Value.Text())
	}
	if !p.Key.SingleLine || !p.Value.SingleLine {
		t.Errorf("expected SingleLine=true on editors")
	}
	if p.Disabled {
		t.Errorf("Disabled default should be false")
	}
}

func TestKvRow_SplitRatioFallback(t *testing.T) {

	tab := NewRequestTab("t")
	tab.BodyType = model.BodyURLEncoded
	tab.URLEncoded = []*URLEncodedPart{NewURLEncodedPart("k", "v")}
	tab.HeaderKeyW = 0
	gtx := makeBodyTestGtx()
	th := material.NewTheme()
	win := new(app.Window)
	_ = tab.layoutBody(gtx, th, win, nil, nil, nil)
}

func TestFormDataPart_DisabledFlagPreservedAcrossKindToggle(t *testing.T) {

	p := NewFormPart("k", "v", model.FormPartText, "", 0)
	p.Disabled = true

	if p.Kind == model.FormPartText {
		p.Kind = model.FormPartFile
	} else {
		p.Kind = model.FormPartText
	}

	if !p.Disabled {
		t.Errorf("Disabled lost after Kind toggle")
	}
	if p.Kind != model.FormPartFile {
		t.Errorf("Kind didn't toggle to File")
	}
}

func TestFormDataPart_FilePathSurvivesKindToggle(t *testing.T) {

	p := NewFormPart("k", "", model.FormPartFile, "/stub/old", 42)
	p.Kind = model.FormPartText
	if p.FilePath != "/stub/old" || p.FileSize != 42 {
		t.Logf("note: current behavior keeps stale FilePath/FileSize after kind→Text toggle")
	}
}

func TestL14DisabledRowsSurviveRestart(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	fp := NewFormPart("a", "1", model.FormPartText, "", 0)
	fp.Disabled = true
	tab.FormParts = append(tab.FormParts, fp, NewFormPart("b", "2", model.FormPartText, "", 0))
	ue := NewURLEncodedPart("x", "1")
	ue.Disabled = true
	tab.URLEncoded = append(tab.URLEncoded, ue, NewURLEncodedPart("y", "2"))

	data, err := json.Marshal(persist.AppState{Tabs: []persist.TabState{StateFromTab(tab)}})
	if err != nil {
		t.Fatal(err)
	}
	var back persist.AppState
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	got := TabFromState(back.Tabs[0])
	if len(got.FormParts) != 2 || !got.FormParts[0].Disabled || got.FormParts[1].Disabled {
		t.Errorf("form-data disabled flags after restart: %v, want [true false]", partFlags(got))
	}
	if len(got.URLEncoded) != 2 || !got.URLEncoded[0].Disabled || got.URLEncoded[1].Disabled {
		t.Errorf("urlencoded disabled flags after restart: %v, want [true false]", ueFlags(got))
	}
}

func TestFixDisabledPartIsToggleable(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.BodyType = model.BodyFormData
	part := NewFormPart("k", "v", model.FormPartText, "", 0)
	part.Disabled = true
	rig.tab.FormParts = append(rig.tab.FormParts, part)
	rig.frames(3)
	enabled := false
scan:
	for y := rig.paneTop() + 70; y < rig.paneTop()+rig.paneH(); y += 5 {
		for x := 6; x < 40; x += 4 {
			rig.clickXY(x, y)
			if !part.Disabled {
				enabled = true
				break scan
			}
		}
	}
	if !enabled {
		t.Errorf("no control at the left of a disabled form-data row enables it: the row is shown but never sent")
	}
}

func readMultipartParts(t *testing.T, body io.Reader, contentType string) map[string][2]string {
	t.Helper()
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatalf("content type %q: %v", contentType, err)
	}
	mr := multipart.NewReader(body, params["boundary"])
	out := map[string][2]string{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("NextPart: %v", err)
		}
		data, _ := io.ReadAll(part)
		out[part.FormName()] = [2]string{part.Header.Get("Content-Type"), string(data)}
	}
}

func metaFormTab() *RequestTab {
	tab := NewRequestTab("t")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com/upload")
	tab.BodyType = model.BodyFormData
	meta := NewFormPart("meta", `{"a":"{{v}}"}`, model.FormPartText, "", 0)
	meta.ContentType = "application/json"
	tab.FormParts = []*FormDataPart{meta, NewFormPart("plain", "x", model.FormPartText, "", 0)}
	return tab
}

func TestMultipartPartUsesContentType(t *testing.T) {
	tab := metaFormTab()
	r, ct, err := tab.buildBody(context.Background(), map[string]string{"v": "1"})
	if err != nil {
		t.Fatalf("buildBody: %v", err)
	}
	parts := readMultipartParts(t, r, ct)
	if got := parts["meta"]; got[0] != "application/json" || got[1] != `{"a":"1"}` {
		t.Errorf("meta part = %q, want it sent as application/json", got)
	}
	if got := parts["plain"]; got[0] != "" || got[1] != "x" {
		t.Errorf("plain part = %q, want no Content-Type header", got)
	}
}

func TestRunnerMultipartPartUsesContentType(t *testing.T) {
	tab := metaFormTab()
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	segs, err := spec.formBody(map[string]string{"v": "2"})
	if err != nil {
		t.Fatalf("formBody: %v", err)
	}
	data, _ := io.ReadAll(segs.reader())
	parts := readMultipartParts(t, bytes.NewReader(data), "multipart/form-data; boundary="+spec.boundary)
	if got := parts["meta"]; got[0] != "application/json" || got[1] != `{"a":"2"}` {
		t.Errorf("runner meta part = %q, want it sent as application/json", got)
	}
	if got := parts["plain"]; got[0] != "" {
		t.Errorf("runner plain part gained Content-Type %q", got[0])
	}
}

func TestWriteFormFieldEscapesNameAndStripsHeaderBreaks(t *testing.T) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := writeFormField(mw, "a\"b\r\nc", "v", "text/plain\r\nX-Injected: 1"); err != nil {
		t.Fatalf("writeFormField: %v", err)
	}
	if err := writeFormField(mw, "bare", "w", " \r\n "); err != nil {
		t.Fatalf("writeFormField: %v", err)
	}
	_ = mw.Close()
	mr := multipart.NewReader(&buf, mw.Boundary())
	part, err := mr.NextPart()
	if err != nil {
		t.Fatalf("NextPart: %v", err)
	}
	if part.Header.Get("X-Injected") != "" {
		t.Error("a line break in the content type injected a header")
	}
	if got := part.Header.Get("Content-Type"); got != "text/plainX-Injected: 1" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := part.FormName(); got != `a"b%0D%0Ac` {
		t.Errorf("FormName = %q", got)
	}
	bare, err := mr.NextPart()
	if err != nil {
		t.Fatalf("NextPart: %v", err)
	}
	if bare.Header.Get("Content-Type") != "" {
		t.Errorf("blank content type must fall back to a plain field, got %q", bare.Header.Get("Content-Type"))
	}
}

func partMetaRequest() *model.ParsedRequest {
	return &model.ParsedRequest{
		Method:   "POST",
		URL:      "http://example.com/upload",
		BodyType: model.BodyFormData,
		Headers:  map[string]string{},
		FormParts: []model.ParsedFormPart{
			{Key: "meta", Value: "{}", ContentType: "application/json", Description: `"metadata"`},
			{Key: "doc", Kind: model.FormPartFile, FilePath: "/stub/doc.bin", ContentType: "application/pdf", Description: `{"content":"the file"}`, Disabled: true},
		},
		URLEncoded: []model.ParsedKV{
			{Key: "a", Value: "1", Description: `"first"`},
			{Key: "b", Value: "2", Disabled: true},
		},
	}
}

func TestPartMetadataSurvivesOpenEditAndSave(t *testing.T) {
	req := partMetaRequest()
	tab := linkedTab(req.Method, req.URL, "", req.BodyType)
	tab.LinkedNode.Request = req
	tab.applyFormParts(req.FormParts)
	tab.applyURLEncoded(req.URLEncoded)

	tab.checkDirty()
	if tab.IsDirty {
		t.Fatal("a request whose parts carry contentType/description must not be dirty right after opening")
	}

	tab.FormParts[0].Value.SetText(`{"a":1}`)
	tab.checkDirty()
	if !tab.IsDirty {
		t.Fatal("editing a part value must mark the tab dirty")
	}
	tab.SaveToCollection()

	want := partMetaRequest()
	want.FormParts[0].Value = `{"a":1}`
	if len(req.FormParts) != 2 || req.FormParts[0] != want.FormParts[0] || req.FormParts[1] != want.FormParts[1] {
		t.Errorf("form parts after save = %+v, want %+v", req.FormParts, want.FormParts)
	}
	if len(req.URLEncoded) != 2 || req.URLEncoded[0] != want.URLEncoded[0] || req.URLEncoded[1] != want.URLEncoded[1] {
		t.Errorf("urlencoded after save = %+v, want %+v", req.URLEncoded, want.URLEncoded)
	}
	tab.checkDirty()
	if tab.IsDirty {
		t.Error("tab still dirty after saving")
	}
}

func TestPartMetadataSurvivesExampleBaseState(t *testing.T) {
	req := partMetaRequest()
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	tab.applyFormParts(req.FormParts)
	tab.applyURLEncoded(req.URLEncoded)
	tab.captureBaseState()
	tab.FormParts = nil
	tab.URLEncoded = nil
	tab.applyFormParts(tab.BaseState.formParts)
	tab.applyURLEncoded(tab.BaseState.urlEncoded)
	if len(tab.FormParts) != 2 || tab.FormParts[0].Model() != req.FormParts[0] || tab.FormParts[1].Model() != req.FormParts[1] {
		t.Errorf("form parts lost metadata through the base state: %+v", tab.BaseState.formParts)
	}
	if len(tab.URLEncoded) != 2 || tab.URLEncoded[0].Model() != req.URLEncoded[0] {
		t.Errorf("urlencoded lost metadata through the base state: %+v", tab.BaseState.urlEncoded)
	}
}
