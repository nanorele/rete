package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/ui/settings"
	"rete/internal/ui/widgets"
	"rete/pkg/imgdecode"
	"rete/pkg/syntax"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

type reqCtxRig struct {
	r    input.Router
	ops  *op.Ops
	th   *material.Theme
	win  *app.Window
	tab  *RequestTab
	size image.Point
	now  time.Duration
}

func newReqCtxRig(t *testing.T, body string) *reqCtxRig {
	t.Helper()
	prevWin := widgets.GlobalWindowSize
	widgets.GlobalWindowSize = image.Point{}
	t.Cleanup(func() { widgets.GlobalWindowSize = prevWin })
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	rig := &reqCtxRig{ops: new(op.Ops), th: th, win: new(app.Window), tab: NewRequestTab("req-ctx"), size: image.Pt(900, 400)}
	rig.tab.ReqWrapEnabled = false
	rig.tab.ReqEditor.SetText(body)
	for range 3 {
		rig.frame()
	}
	return rig
}

func (rig *reqCtxRig) frame() {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         time.Unix(1700000000, 0).Add(rig.now),
		Source:      rig.r.Source(),
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: rig, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
			gtx.Execute(key.FocusCmd{})
		}
	}
	event.Op(gtx.Ops, rig)
	tab := rig.tab
	tab.ReqCtx.updatePreview(gtx, &tab.ReqEditor)
	layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			dims := RequestEditorStyle{
				Viewer:   &tab.ReqEditor,
				Shaper:   rig.th.Shaper,
				Font:     widgets.MonoFont,
				TextSize: unit.Sp(13),
				Padding:  settings.RespBodyPad,
				Lang:     syntax.LangJSON,
			}.Layout(gtx)
			tab.ReqCtx.layout(gtx, rig.th, &tab.ReqEditor, rig.win)
			return dims
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return tab.ReqCtx.layoutPreview(gtx, rig.th, &tab.ReqEditor)
		}),
	)
	rig.r.Frame(rig.ops)
}

func (rig *reqCtxRig) press(btn pointer.Buttons, x, y int) {
	rig.now += 80 * time.Millisecond
	pos := f32.Pt(float32(x), float32(y))
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: pos, Buttons: btn, Source: pointer.Mouse, Time: rig.now},
		pointer.Event{Kind: pointer.Release, Position: pos, Source: pointer.Mouse, Time: rig.now},
	)
	rig.frame()
	rig.frame()
}

func (rig *reqCtxRig) linePos(line, x int) (int, int) {
	v := &rig.tab.ReqEditor
	pad := int(settings.RespBodyPad)
	return x, pad + line*v.lastLineHeight + v.lastLineHeight/2
}

func waitPreview(t *testing.T, p *imagePreview, frame func()) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for p.loading {
		if time.Now().After(deadline) {
			t.Fatal("preview never finished loading")
		}
		time.Sleep(5 * time.Millisecond)
		frame()
	}
	frame()
}

func menuPreview(t *testing.T, m *textCtxMenu) widgets.MenuItem {
	t.Helper()
	for _, it := range m.items() {
		if it.Label == "Preview" {
			if it.Click != &m.PreviewBtn {
				t.Error("Preview must carry its own click target")
			}
			return it
		}
	}
	t.Fatal("the menu must always list Preview")
	return widgets.MenuItem{}
}

func strippedThumbBase64(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x * 6), G: uint8(y * 6), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 20}); err != nil {
		t.Fatal(err)
	}
	stripped, ok := imgdecode.Strip(buf.Bytes())
	if !ok {
		t.Fatal("strip synthetic jpeg")
	}
	return base64.StdEncoding.EncodeToString(stripped)
}

func testJWT() string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + enc([]byte(`{"sub":"placeholder-user","n":1}`)) + ".c2lnbmF0dXJl"
}

func base64Text() string {
	return base64.StdEncoding.EncodeToString([]byte(`{"note":"placeholder text for a preview","items":[1,2,3],"Flag":true}`))
}

func useTestClient(t *testing.T, c *http.Client) {
	t.Helper()
	restore := settings.UpdateRequest(func(rc *settings.RequestConfig) { rc.Client = c })
	t.Cleanup(restore)
}

func TestRequestEditorContextMenuPreview(t *testing.T) {
	b64 := testPNGBase64(t, 20, 12, false)
	rig := newReqCtxRig(t, "{\n  \"image\": \""+b64+"\"\n}")
	tab := rig.tab
	v := &tab.ReqEditor

	x, y := rig.linePos(1, 300)
	rig.press(pointer.ButtonSecondary, x, y)
	if !tab.ReqCtx.Open {
		t.Fatal("right-click in the request body must open the shared context menu")
	}
	if tab.RespCtx.Open {
		t.Fatal("the response menu must stay closed")
	}
	if got := v.SelectedText(); got != b64 {
		t.Fatalf("right-click inside a base64 value must select it, got %q", got)
	}
	if menuPreview(t, &tab.ReqCtx).Disabled {
		t.Fatal("an image payload must enable Preview")
	}
	tab.ReqCtx.PreviewBtn.Click()
	rig.frame()
	if tab.ReqCtx.Open || !tab.ReqCtx.Preview.Open {
		t.Fatal("Preview must close the menu and open the overlay")
	}
	waitPreview(t, &tab.ReqCtx.Preview, rig.frame)
	p := &tab.ReqCtx.Preview
	if p.errText != "" || p.natural != image.Pt(20, 12) || !strings.HasPrefix(p.info, "PNG | 20 × 12") {
		t.Fatalf("preview state: err=%q natural=%v info=%q", p.errText, p.natural, p.info)
	}
	rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	rig.frame()
	if p.Open {
		t.Error("Escape must close the request preview")
	}
	if got := v.SelectedText(); got != b64 {
		t.Errorf("closing the preview must keep the selection, got %q", got)
	}

	rig.press(pointer.ButtonSecondary, x, y)
	tab.ReqCtx.PreviewBtn.Click()
	rig.frame()
	waitPreview(t, p, rig.frame)
	v.Insert(0, " ")
	rig.frame()
	if p.Open {
		t.Error("editing the request body must drop the preview of the old text")
	}

	rig.press(pointer.ButtonSecondary, x, y)
	if !tab.ReqCtx.Open {
		t.Fatal("setup: menu not reopened")
	}
	v.Insert(0, " ")
	rig.frame()
	if tab.ReqCtx.Open {
		t.Error("an edit must close a menu that points at stale offsets")
	}

	tab.ReqCtx.Open = true
	tab.ReqCtx.gen = v.TextGen()
	tab.ReqCtx.SelAllBtn.Click()
	rig.frame()
	if got := v.SelectedText(); got != v.Text() {
		t.Error("Select all must select the whole request body")
	}
}

func TestRequestEditorContextMenuCopy(t *testing.T) {
	rig := newReqCtxRig(t, "{\n  \"count\": 12\n}")
	tab := rig.tab
	x, y := rig.linePos(1, 120)
	rig.press(pointer.ButtonSecondary, x, y)
	if !tab.ReqCtx.Open {
		t.Fatal("right-click must open the menu")
	}
	items := tab.ReqCtx.items()
	if !items[0].Disabled || !menuPreview(t, &tab.ReqCtx).Disabled {
		t.Error("Copy and Preview must be disabled without a selection or previewable value")
	}
	tab.ReqEditor.SetSelection(0, 1)
	rig.press(pointer.ButtonSecondary, 10, rig.size.Y/2-130)
	if tab.ReqCtx.items()[0].Disabled {
		t.Error("Copy must be enabled with a selection under the pointer")
	}
	tab.ReqCtx.CopyBtn.Click()
	rig.frame()
	if tab.ReqCtx.Open {
		t.Error("Copy must close the menu")
	}
}

func TestClassifyPreview(t *testing.T) {
	png := testPNGBase64(t, 4, 3, false)
	cases := []struct {
		name string
		in   string
		want previewKind
	}{
		{"png", png, previewImage},
		{"quoted png", `"` + png + `"`, previewImage},
		{"data uri", "data:image/png;base64," + png, previewImage},
		{"stripped thumb", strippedThumbBase64(t, 40, 26), previewImage},
		{"https link", "https://example.invalid/media/photo.jpg", previewLink},
		{"http link", "http://example.invalid:8080/a?b=c", previewLink},
		{"escaped link", `https:\/\/example.invalid\/x.png`, previewLink},
		{"jwt", testJWT(), previewJWT},
		{"base64 text", base64Text(), previewText},
		{"text data uri", "data:application/json;base64," + base64.StdEncoding.EncodeToString([]byte(`{"k":"v"}`)), previewText},
		{"random base64", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x00, 0x9f, 0xfe, 0x10}, 40)), previewNone},
		{"plain word", "placeholder", previewNone},
		{"ftp", "ftp://example.invalid/file", previewNone},
		{"empty", "", previewNone},
		{"two dots no jwt", "abc.def.ghi", previewNone},
	}
	for _, c := range cases {
		if got := classifyPreview([]byte(c.in)).kind; got != c.want {
			t.Errorf("%s: kind = %v, want %v", c.name, got, c.want)
		}
	}
	a := classifyPreview([]byte("https://example.invalid/a"))
	b := classifyPreview([]byte("https://example.invalid/b"))
	if a.key == 0 || a.key == b.key || a.link != "https://example.invalid/a" {
		t.Errorf("links must carry distinct keys and the normalised link: %+v %+v", a, b)
	}
	if bad := strippedThumbBase64(t, 8, 8); true {
		raw, _ := base64.StdEncoding.DecodeString(bad)
		raw = append(raw[:3], bytes.Repeat([]byte{0xff}, 80)...)
		if k := classifyPreview([]byte(base64.StdEncoding.EncodeToString(raw))).kind; k == previewImage {
			t.Error("a corrupt stripped thumbnail must not enable Preview")
		}
	}
}

func TestDecodeStrippedThumbnail(t *testing.T) {
	res := decodePreviewImage([]byte(strippedThumbBase64(t, 40, 26)))
	if res.err != "" || res.natural != image.Pt(40, 26) || res.format != "JPEG" || !res.smooth {
		t.Fatalf("stripped thumbnail decode: %+v", res)
	}
}

func TestDecodeJWT(t *testing.T) {
	out, ok := decodeJWT([]byte(testJWT()))
	if !ok || !strings.Contains(out, `"header"`) || !strings.Contains(out, `"placeholder-user"`) || !strings.Contains(out, `"signature": "c2lnbmF0dXJl"`) {
		t.Fatalf("decodeJWT = %v %q", ok, out)
	}
	enc := base64.RawURLEncoding.EncodeToString
	bad := []string{
		"a.b",
		enc([]byte(`{"typ":"JWT"}`)) + "." + enc([]byte(`{"a":1}`)) + ".sig",
		enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte("not json")) + ".sig",
		enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(`{"a":1}`)) + ".s!g",
		"++++++++++.++++++++++.sig",
	}
	for _, in := range bad {
		if _, ok := decodeJWT([]byte(in)); ok {
			t.Errorf("decodeJWT accepted %q", in)
		}
	}
}

func TestLinkBoundsInPlainText(t *testing.T) {
	v := NewResponseViewer()
	body := "see https://example.invalid/a.png, then (http://example.invalid/b_(c)) and x"
	v.SetText(body)
	cases := []struct {
		at   string
		want string
	}{
		{"a.png", "https://example.invalid/a.png"},
		{"example.invalid/b", "http://example.invalid/b_(c)"},
	}
	for _, c := range cases {
		off := strings.Index(body, c.at)
		s, e, ok := v.previewBoundsAt(off)
		if !ok || body[s:e] != c.want {
			t.Errorf("bounds at %q = %q ok=%v, want %q", c.at, body[s:e], ok, c.want)
		}
	}
	if _, _, ok := v.previewBoundsAt(strings.Index(body, "then")); ok {
		t.Error("a plain word must not select anything")
	}
	if _, _, ok := v.previewBoundsAt(len(body) + 5); ok {
		t.Error("out of range offsets must be rejected")
	}
	if got := string(trimLinkTail([]byte("x.invalid/a)."))); got != "x.invalid/a" {
		t.Errorf("trimLinkTail = %q", got)
	}
}

func TestPreviewFailureRegistry(t *testing.T) {
	markPreviewFailed(0, "ignored")
	if _, ok := previewFailedReason(0); ok {
		t.Fatal("key 0 must never be recorded")
	}
	base := uint64(1 << 40)
	for i := range previewFailureCap + 10 {
		markPreviewFailed(base+uint64(i), "x")
	}
	if _, ok := previewFailedReason(base); ok {
		t.Error("the oldest failure must be evicted past the cap")
	}
	if r, ok := previewFailedReason(base + previewFailureCap + 9); !ok || r != "x" {
		t.Error("recent failures must be kept")
	}
	clearPreviewFailure(base + previewFailureCap + 9)
	clearPreviewFailure(base + previewFailureCap + 9)
	if _, ok := previewFailedReason(base + previewFailureCap + 9); ok {
		t.Error("clear must forget a failure")
	}
}

func TestLinkPreviewOnlyFetchesOnClick(t *testing.T) {
	png := testPNGBase64(t, 20, 12, false)
	pngData, _ := base64.StdEncoding.DecodeString(png)
	var hits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/photo.png", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData)
	})
	mux.HandleFunc("/archive.zip", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(append([]byte("PK\x03\x04"), make([]byte, 4096)...))
	})
	mux.HandleFunc("/data.json", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"placeholder","list":[1,2]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	useTestClient(t, srv.Client())

	body := "{\n  \"url\": \"" + srv.URL + "/photo.png\",\n  \"file\": \"" + srv.URL + "/archive.zip\",\n  \"doc\": \"" + srv.URL + "/data.json\"\n}"
	rig := newRespBodyRig(t, body)
	tab := rig.tab
	p := &tab.RespCtx.Preview

	x, y := rig.linePos(1, 200)
	rig.press(pointer.ButtonSecondary, x, y)
	if got := tab.RespEditor.SelectedText(); got != srv.URL+"/photo.png" {
		t.Fatalf("right-click inside a link value must select the link, got %q", got)
	}
	if !tab.RespCtx.Open || menuPreview(t, &tab.RespCtx).Disabled {
		t.Fatal("a link must enable Preview")
	}
	time.Sleep(50 * time.Millisecond)
	if hits.Load() != 0 {
		t.Fatal("no network request may happen before Preview is chosen")
	}
	tab.RespCtx.PreviewBtn.Click()
	rig.frame()
	waitPreview(t, p, rig.frame)
	if hits.Load() != 1 || p.errText != "" || p.natural != image.Pt(20, 12) {
		t.Fatalf("link image preview: hits=%d err=%q natural=%v", hits.Load(), p.errText, p.natural)
	}
	if !strings.Contains(p.info, "127.0.0.1") {
		t.Errorf("caption should name the host, got %q", p.info)
	}
	p.Close()
	rig.frame()

	x, y = rig.linePos(2, 200)
	rig.press(pointer.ButtonSecondary, x, y)
	if menuPreview(t, &tab.RespCtx).Icon != widgets.IconGallery {
		t.Fatal("an untried link must show the regular Preview icon")
	}
	tab.RespCtx.PreviewBtn.Click()
	rig.frame()
	waitPreview(t, p, rig.frame)
	if !strings.Contains(p.errText, "Download cancelled") || p.natural != (image.Point{}) || p.textView != nil {
		t.Fatalf("binary download must be cancelled with a message, err=%q", p.errText)
	}
	p.Close()
	rig.frame()
	rig.press(pointer.ButtonSecondary, x, y)
	it := menuPreview(t, &tab.RespCtx)
	if it.Icon != widgets.IconPreviewBad || it.Disabled {
		t.Error("after a failed preview the menu must mark Preview with the failure icon and still allow a retry")
	}
	rig.press(pointer.ButtonPrimary, 5, 5)

	x, y = rig.linePos(3, 200)
	rig.press(pointer.ButtonSecondary, x, y)
	tab.RespCtx.PreviewBtn.Click()
	rig.frame()
	waitPreview(t, p, rig.frame)
	if p.textView == nil || p.errText != "" || !strings.HasPrefix(p.info, "JSON") {
		t.Fatalf("JSON link must open as a text preview: err=%q info=%q", p.errText, p.info)
	}
	if !strings.Contains(p.textView.Text(), "\"placeholder\"") || !strings.Contains(p.textView.Text(), "\n") {
		t.Errorf("JSON text must be pretty-printed, got %q", p.textView.Text())
	}
	rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	rig.frame()
	if p.Open {
		t.Error("Escape must close the text preview")
	}
}

func TestLinkPreviewCancelledOnClose(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	useTestClient(t, srv.Client())

	var p imagePreview
	p.StartSource([]byte(srv.URL+"/slow"), classifyPreview([]byte(srv.URL+"/slow")), 1, nil)
	if !p.loading || p.cancel == nil || p.loadText != "Downloading…" {
		t.Fatal("a link preview must start in the downloading state")
	}
	p.Close()
	if p.Open || p.cancel != nil {
		t.Fatal("closing must cancel the download")
	}
	time.Sleep(20 * time.Millisecond)
	p.poll()
	if p.errText != "" {
		t.Error("a cancelled download must not report into a closed preview")
	}
}

func TestTextPreviewSources(t *testing.T) {
	var p imagePreview
	p.Start([]byte(testJWT()), 3, nil)
	deadline := time.Now().Add(5 * time.Second)
	for p.loading && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
		p.poll()
	}
	if p.textView == nil || p.textLang != syntax.LangJSON || !strings.HasPrefix(p.info, "JWT") {
		t.Fatalf("JWT preview: view=%v lang=%v info=%q err=%q", p.textView != nil, p.textLang, p.info, p.errText)
	}

	res := decodePreviewText([]byte(base64Text()))
	if res.err != "" || res.format != "JSON" || !strings.Contains(res.text, "placeholder text") {
		t.Fatalf("base64 text: %+v", res)
	}
	if res := decodePreviewText([]byte("!!!")); res.err == "" {
		t.Error("garbage must report an error")
	}
	if res := decodePreviewText([]byte(base64.StdEncoding.EncodeToString([]byte{0, 1, 2, 3, 4}))); res.err == "" {
		t.Error("binary payload must report an error")
	}
	for ct, want := range map[string]string{
		"text/html":        "HTML",
		"application/xml":  "XML",
		"application/yaml": "YAML",
		"text/plain":       "TEXT",
	} {
		sample := "a: <b>"
		if want == "TEXT" {
			sample = "plain placeholder words"
		}
		if got := textPreviewResult([]byte(sample), ct).format; got != want {
			t.Errorf("%s: format = %q, want %q", ct, got, want)
		}
	}
	if res := textPreviewResult([]byte("   \n"), "text/plain"); res.err == "" {
		t.Error("blank text must report nothing to preview")
	}
}

func TestPreviewFitUpscalesTinyImages(t *testing.T) {
	p := imagePreview{natural: image.Pt(40, 26)}
	got := p.fit(image.Pt(2000, 2000), 1)
	if got.X <= 40 || got.X > 160 {
		t.Errorf("a tiny thumbnail should be enlarged up to the cap, got %v", got)
	}
	big := imagePreview{natural: image.Pt(400, 300)}
	if got := big.fit(image.Pt(2000, 2000), 1); got != image.Pt(400, 300) {
		t.Errorf("regular images keep their natural size, got %v", got)
	}
	if joinInfo("a", "", "b") != "a | b" {
		t.Error("joinInfo must skip empty parts")
	}
	if previewErrorText(errPlaceholder("boom")) != "Download failed: boom" {
		t.Error("generic errors keep their text")
	}
}

type errPlaceholder string

func (e errPlaceholder) Error() string { return string(e) }

func TestRequestPaneContextMenuWiring(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	b64 := testPNGBase64(t, 20, 12, false)
	rig.tab.ReqEditor.SetText("{\n  \"image\": \"" + b64 + "\"\n}")
	rig.tab.HeadersExpanded = false
	rig.frames(3)
	found := false
	for y := 40; y < rig.size.Y/2 && !found; y += 4 {
		widgets.GlobalPointerPos = f32.Pt(300, float32(y))
		rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(300, float32(y)), Buttons: pointer.ButtonSecondary, Source: pointer.Mouse})
		rig.frame()
		rig.r.Queue(pointerRelease(300, y))
		rig.frames(2)
		if rig.tab.ReqCtx.Open {
			found = true
		}
	}
	if !found {
		t.Fatal("right-click in the request body pane never opened the request context menu")
	}
	if !rig.tab.ContextMenuOpen() {
		t.Error("ContextMenuOpen must report the request menu")
	}
	rig.tab.CloseContextMenus()
	if rig.tab.ContextMenuOpen() {
		t.Error("CloseContextMenus must close both menus")
	}
	rig.tab.ReqCtx.Open = true
	rig.tab.ReqCtx.Preview.Open = true
	rig.tab.ReqBodyCollapsed = true
	rig.frames(2)
	if rig.tab.ReqCtx.Open || rig.tab.ReqCtx.Preview.Open {
		t.Error("collapsing the request body must close its menu and preview")
	}
}

func TestLinkPreviewDecodesJSONEscapes(t *testing.T) {
	src := classifyPreview([]byte(`"https:\/\/example.invalid\/i?w=1\u0026h=2"`))
	if src.kind != previewLink || src.link != "https://example.invalid/i?w=1&h=2" {
		t.Errorf("escaped link = %+v", src)
	}
	if src := classifyPreview([]byte(`https://example.invalid/a?x=1&y=2`)); src.link != "https://example.invalid/a?x=1&y=2" {
		t.Errorf("plain link = %+v", src)
	}
	if linkText([]byte(`https://example.invalid/\q`)) != `https://example.invalid/\q` {
		t.Error("an invalid escape leaves the text alone")
	}
	huge := append([]byte("https://example.invalid/"), bytes.Repeat([]byte(")"), 1<<20)...)
	if classifyPreview(huge).kind == previewLink || len(trimLinkTail(huge)) != len(huge) {
		t.Error("oversized selections are not links")
	}
}

func TestLinkPreviewDecodesADeclaredCharset(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=windows-1251")
		_, _ = w.Write([]byte{0xcf, 0xf0, 0xe8, 0xe2, 0xe5, 0xf2})
	}))
	defer srv.Close()
	res, ok := fetchLinkPreview(context.Background(), srv.URL, 1<<20, nil)
	if !ok || res.err != "" || res.text != "\u041f\u0440\u0438\u0432\u0435\u0442" {
		t.Errorf("windows-1251 text preview: ok=%v err=%q text=%q", ok, res.err, res.text)
	}
}
