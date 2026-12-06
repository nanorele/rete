package workspace

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"rete/internal/ui/settings"
	"rete/internal/ui/widgets"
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

func testPNGBase64(t *testing.T, w, h int, transparent bool) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if transparent && (x+y)%3 == 0 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 37), G: uint8(y * 91), B: uint8(x*y + 13), A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func (rig *respRig) frameLang(now time.Time, lang syntax.Lang) {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         now,
		Source:      rig.r.Source(),
	}
	ResponseViewerStyle{
		Viewer:   rig.v,
		Shaper:   rig.shaper,
		TextSize: unit.Sp(13),
		Wrap:     rig.wrap,
		Padding:  unit.Dp(4),
		Lang:     lang,
	}.Layout(gtx)
	rig.r.Frame(rig.ops)
}

func (rig *respRig) doubleClickSelections(lang syntax.Lang, line int) map[string]bool {
	base := time.Unix(1700000000, 0)
	for i := 0; i < 3; i++ {
		rig.frameLang(base, lang)
	}
	got := map[string]bool{}
	y := 4 + line*rig.v.lastLineHeight + rig.v.lastLineHeight/2
	at := time.Duration(0)
	for x := 6; x < rig.size.X-6; x += 3 {
		at += 5 * time.Second
		rig.v.selStart, rig.v.selEnd = 0, 0
		rig.v.lastClickTime = time.Time{}
		rig.v.multiClickN = 0
		pos := f32.Pt(float32(x), float32(y))
		for _, d := range []time.Duration{0, 80 * time.Millisecond} {
			rig.r.Queue(
				pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Time: at + d},
				pointer.Event{Kind: pointer.Release, Position: pos, Source: pointer.Mouse, Time: at + d},
			)
			rig.frameLang(base.Add(at+d), lang)
		}
		s, e := rig.v.SelectionRange()
		got[string(rig.v.text[s:e])] = true
	}
	return got
}

func TestDoubleClickSelectsWholeJSONStringValue(t *testing.T) {
	resp := "{\n  \"type\": \"qrCode\",\n  \"message\": \"hello big/wide world\"\n}"
	rig := newRespRig(resp, false)
	rig.size = image.Pt(700, 300)
	got := rig.doubleClickSelections(syntax.LangJSON, 2)
	if !got["hello big/wide world"] {
		t.Errorf("double-click inside a JSON string value must select everything between the quotes; got %q", keysOf(got))
	}
	if !got["message"] {
		t.Errorf("double-click on the key must select the key; got %q", keysOf(got))
	}
	for _, part := range []string{"hello", "big", "wide", "world", "/"} {
		if got[part] {
			t.Errorf("double-click selected only %q of the string value", part)
		}
	}
}

func TestDoubleClickKeepsWordsOutsideJSON(t *testing.T) {
	rig := newRespRig("say \"hello big world\" now", false)
	rig.size = image.Pt(700, 300)
	got := rig.doubleClickSelections(syntax.LangPlain, 0)
	if !got["big"] || !got["hello"] {
		t.Errorf("plain text must keep word selection inside quotes; got %q", keysOf(got))
	}
	if got["hello big world"] {
		t.Errorf("plain text must not select the whole quoted phrase")
	}
}

func TestDoubleClickSelectsBase64OutsideJSON(t *testing.T) {
	b64 := testPNGBase64(t, 12, 9, false)
	if !strings.ContainsAny(b64, "+/") {
		t.Fatalf("test payload needs a separator character: %s", b64)
	}
	rig := newRespRig("<img src=\""+b64[:72]+"\">", false)
	rig.size = image.Pt(900, 300)
	got := rig.doubleClickSelections(syntax.LangPlain, 0)
	if !got[b64[:72]] {
		t.Errorf("double-click inside a base64 value must select it whole; got %q", keysOf(got))
	}
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestIsBase64Blob(t *testing.T) {
	b64 := testPNGBase64(t, 16, 16, false)
	cases := []struct {
		in   string
		want bool
	}{
		{b64, true},
		{strings.TrimRight(b64, "="), true},
		{strings.ReplaceAll(b64, "/", `\/`), true},
		{"data:image/png;base64," + b64, true},
		{"data:image/png;base64,AAAA", true},
		{"application/json", false},
		{strings.Repeat("/api/v1/users", 8), false},
		{strings.Repeat("hello world ", 8), false},
		{b64[:40], false},
		{b64 + "!", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isBase64Blob([]byte(c.in)); got != c.want {
			t.Errorf("isBase64Blob(%.40q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestStringValueBoundsAt(t *testing.T) {
	line := `  "k\"ey": "va\"lue", "": 12, "tail"`
	v := NewResponseViewer()
	v.SetText("{\n" + line + "\n}")
	base := 2
	at := func(sub string, delta int) int { return base + strings.Index(line, sub) + delta }
	cases := []struct {
		off  int
		want string
		ok   bool
	}{
		{at(`k\"ey`, 2), `k\"ey`, true},
		{at(`va\"lue`, 0), `va\"lue`, true},
		{at(`va\"lue`, 6), `va\"lue`, true},
		{at(`: "va`, 0), "", false},
		{at(`"va`, 0), "", false},
		{at(`", "": 12`, 0), "", false},
		{at(`12`, 1), "", false},
		{at(`tail`, 2), "tail", true},
		{0, "", false},
	}
	for _, c := range cases {
		s, e, ok := v.stringValueBoundsAt(c.off)
		if ok != c.ok || (ok && string(v.text[s:e]) != c.want) {
			t.Errorf("stringValueBoundsAt(%d) = %q,%v; want %q,%v", c.off, v.text[s:e], ok, c.want, c.ok)
		}
	}
}

func TestDecodePreviewImage(t *testing.T) {
	b64 := testPNGBase64(t, 20, 12, false)
	for name, in := range map[string]string{
		"plain":    b64,
		"quoted":   `"` + b64 + `"`,
		"data-uri": "data:image/png;base64," + b64,
		"escaped":  strings.ReplaceAll(b64, "/", `\/`),
		"unpadded": strings.TrimRight(b64, "="),
		"urlsafe":  strings.NewReplacer("+", "-", "/", "_").Replace(b64),
	} {
		if f := imagePayloadFormat([]byte(in)); f != "PNG" {
			t.Errorf("%s: imagePayloadFormat = %q, want PNG", name, f)
		}
		res := decodePreviewImage([]byte(in))
		if res.err != "" || res.img == nil {
			t.Errorf("%s: decode failed: %q", name, res.err)
			continue
		}
		if res.natural != image.Pt(20, 12) || res.format != "PNG" {
			t.Errorf("%s: got %v %s, want 20x12 PNG", name, res.natural, res.format)
		}
	}

	res := decodePreviewImage([]byte(testPNGBase64(t, 20, 12, true)))
	if res.err != "" {
		t.Fatalf("transparent png: %s", res.err)
	}
	if o, ok := res.img.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		t.Errorf("a transparent image must be flattened onto an opaque backdrop")
	}

	if f := imagePayloadFormat([]byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("plain text "), 20)))); f != "" {
		t.Errorf("text payload sniffed as %q", f)
	}
	if res := decodePreviewImage([]byte("not base64 at all !!!")); res.err == "" {
		t.Errorf("garbage must report an error")
	}
	if res := decodePreviewImage([]byte(base64.StdEncoding.EncodeToString([]byte("hello hello hello hello")))); res.err == "" {
		t.Errorf("non-image payload must report an error")
	}
}

func TestImagePreviewFitStaysInsideZone(t *testing.T) {
	p := imagePreview{natural: image.Pt(276, 276)}
	if got := p.fit(image.Pt(800, 600), 1); got != image.Pt(276, 276) {
		t.Errorf("an image that fits keeps its natural size, got %v", got)
	}
	if got := p.fit(image.Pt(800, 600), 1.5); got != image.Pt(414, 414) {
		t.Errorf("natural size follows the display scale, got %v", got)
	}
	if got := p.fit(image.Pt(800, 100), 1); got != image.Pt(100, 100) {
		t.Errorf("a tall image shrinks to the zone height, got %v", got)
	}
	p.natural = image.Pt(4000, 1000)
	if got := p.fit(image.Pt(400, 300), 2); got != image.Pt(400, 100) {
		t.Errorf("a wide image shrinks to the zone width keeping its ratio, got %v", got)
	}
	if got := p.fit(image.Pt(0, 300), 1); got != (image.Point{}) {
		t.Errorf("no room means nothing is drawn, got %v", got)
	}
}

type respBodyRig struct {
	r    input.Router
	ops  *op.Ops
	th   *material.Theme
	win  *app.Window
	tab  *RequestTab
	size image.Point
	now  time.Duration
}

func newRespBodyRig(t *testing.T, body string) *respBodyRig {
	t.Helper()
	prevWin := widgets.GlobalWindowSize
	widgets.GlobalWindowSize = image.Point{}
	t.Cleanup(func() { widgets.GlobalWindowSize = prevWin })
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	rig := &respBodyRig{
		ops:  new(op.Ops),
		th:   th,
		win:  new(app.Window),
		tab:  NewRequestTab("ctx"),
		size: image.Pt(900, 400),
	}
	rig.tab.PreviewEnabled = true
	rig.tab.WrapEnabled = false
	rig.tab.respContentType = "application/json"
	rig.tab.RespEditor.SetText(body)
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	return rig
}

func (rig *respBodyRig) frame() {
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
	rig.tab.layoutResponseBody(gtx, rig.th, rig.win, false)
	rig.r.Frame(rig.ops)
}

func (rig *respBodyRig) press(btn pointer.Buttons, x, y int) {
	rig.now += 80 * time.Millisecond
	pos := f32.Pt(float32(x), float32(y))
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: pos, Buttons: btn, Source: pointer.Mouse, Time: rig.now},
		pointer.Event{Kind: pointer.Release, Position: pos, Source: pointer.Mouse, Time: rig.now},
	)
	rig.frame()
	rig.frame()
}

func (rig *respBodyRig) linePos(line, x int) (int, int) {
	v := rig.tab.RespEditor
	pad := int(settings.RespBodyPad)
	return x, pad + line*v.lastLineHeight + v.lastLineHeight/2
}

func (rig *respBodyRig) waitDecoded(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for rig.tab.ImgPreview.loading {
		if time.Now().After(deadline) {
			t.Fatal("image preview never finished decoding")
		}
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
}

func TestResponseContextMenuPreviewFlow(t *testing.T) {
	b64 := testPNGBase64(t, 20, 12, false)
	body := "{\n  \"type\": \"qrCode\",\n  \"message\": \"" + b64 + "\"\n}"
	rig := newRespBodyRig(t, body)
	tab := rig.tab
	v := tab.RespEditor

	x, y := rig.linePos(2, 300)
	rig.press(pointer.ButtonPrimary, x, y)
	rig.press(pointer.ButtonPrimary, x, y)
	if got := v.SelectedText(); got != b64 {
		t.Fatalf("double-click inside the value must select it whole, got %q", got)
	}
	if tab.RespCtxOpen {
		t.Fatal("left clicks must not open the context menu")
	}

	rig.press(pointer.ButtonSecondary, x, y)
	if !tab.RespCtxOpen {
		t.Fatal("right-click on the selected value must open the context menu")
	}
	if got := v.SelectedText(); got != b64 {
		t.Fatalf("right-click must keep the selection, got %q", got)
	}
	if previewItem(t, tab).Disabled {
		t.Fatal("an image payload must enable Preview")
	}

	tab.RespCtxPreviewBtn.Click()
	rig.frame()
	if tab.RespCtxOpen {
		t.Error("choosing an item must close the menu")
	}
	if !tab.ImgPreview.Open {
		t.Fatal("Preview must open the image overlay")
	}
	rig.waitDecoded(t)
	p := &tab.ImgPreview
	if p.errText != "" || p.natural != image.Pt(20, 12) || !strings.HasPrefix(p.info, "PNG · 20 × 12") {
		t.Fatalf("preview state: err=%q natural=%v info=%q", p.errText, p.natural, p.info)
	}
	if got := v.SelectedText(); got != b64 {
		t.Errorf("the selection must survive opening the preview, got %q", got)
	}

	rig.press(pointer.ButtonPrimary, rig.size.X/2, rig.size.Y/2-10)
	if !p.Open {
		t.Fatal("a click on the image must not close the preview")
	}
	rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	rig.frame()
	if p.Open {
		t.Error("Escape must close the preview, also after a click on the image")
	}
	if got := v.SelectedText(); got != b64 {
		t.Errorf("closing the preview must keep the selection, got %q", got)
	}

	rig.press(pointer.ButtonSecondary, x, y)
	tab.RespCtxPreviewBtn.Click()
	rig.frame()
	rig.waitDecoded(t)
	if !p.Open {
		t.Fatal("preview must reopen")
	}
	rig.press(pointer.ButtonPrimary, 5, rig.size.Y-5)
	if p.Open {
		t.Error("a click on the backdrop must close the preview")
	}
	if got := v.SelectedText(); got != b64 {
		t.Errorf("the backdrop click must not reach the text below, selection = %q", got)
	}

	rig.press(pointer.ButtonSecondary, x, y)
	tab.RespCtxPreviewBtn.Click()
	rig.frame()
	rig.waitDecoded(t)
	rig.press(pointer.ButtonPrimary, rig.size.X-21, 19)
	if p.Open {
		t.Error("the close button must close the preview")
	}
	if got := v.SelectedText(); got != b64 {
		t.Errorf("the close button must keep the selection, got %q", got)
	}

	rig.press(pointer.ButtonSecondary, x, y)
	tab.RespCtxPreviewBtn.Click()
	rig.frame()
	rig.waitDecoded(t)
	tab.RespEditor.SetText("{}")
	rig.frame()
	if p.Open {
		t.Error("a new response body must drop the preview")
	}
}

func TestResponseContextMenuWithoutImage(t *testing.T) {
	rig := newRespBodyRig(t, "{\n  \"type\": \"qrCode\",\n  \"count\": 12\n}")
	tab := rig.tab
	v := tab.RespEditor

	x, y := rig.linePos(1, 150)
	rig.press(pointer.ButtonSecondary, x, y)
	if !tab.RespCtxOpen {
		t.Fatal("right-click must open the context menu")
	}
	if !previewItem(t, tab).Disabled {
		t.Error("Preview must be disabled when there is nothing to preview")
	}
	tab.RespCtxPreviewBtn.Click()
	rig.frame()
	if tab.ImgPreview.Open {
		t.Error("a disabled Preview must not open the overlay")
	}
	rig.press(pointer.ButtonSecondary, x, y)
	if !tab.RespCtxOpen {
		t.Fatal("right-click must reopen the context menu")
	}
	if s, e := v.SelectionRange(); s != e {
		t.Errorf("right-click on an ordinary value must not select anything, got %q", v.text[s:e])
	}

	tab.RespCtxSelAllBtn.Click()
	rig.frame()
	if tab.RespCtxOpen {
		t.Error("choosing an item must close the menu")
	}
	if got := v.SelectedText(); got != v.Text() {
		t.Errorf("Select all selected %q", got)
	}
}

func TestRightClickSelectsUnselectedImageValue(t *testing.T) {
	b64 := testPNGBase64(t, 20, 12, false)
	rig := newRespBodyRig(t, "{\n  \"message\": \""+b64+"\"\n}")
	x, y := rig.linePos(1, 300)
	rig.press(pointer.ButtonSecondary, x, y)
	if got := rig.tab.RespEditor.SelectedText(); got != b64 {
		t.Fatalf("right-click inside an unselected base64 value must select it, got %q", got)
	}
	if !rig.tab.RespCtxOpen || previewItem(t, rig.tab).Disabled {
		t.Error("the menu must open with Preview enabled")
	}
}

func previewItem(t *testing.T, tab *RequestTab) widgets.MenuItem {
	t.Helper()
	for _, it := range tab.respContextItems() {
		if it.Label == "Preview" {
			if it.Icon != widgets.IconGallery || it.Click != &tab.RespCtxPreviewBtn {
				t.Errorf("Preview must carry the gallery icon and its own click target")
			}
			return it
		}
	}
	t.Fatal("the menu must always list Preview")
	return widgets.MenuItem{}
}
