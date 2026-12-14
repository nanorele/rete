package settings

import (
	"image"
	"strings"
	"testing"

	"rete/internal/model"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func TestAuditDefaultHeadersMultiLine(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Category = 2
	rig.frames(2)
	rig.e.DefaultHdrEdit.SetText("Accept: application/json\nX-Trace: 1")
	rig.frames(2)
	if got := rig.e.DefaultHdrEdit.Text(); got != "Accept: application/json\nX-Trace: 1" {
		t.Fatalf("the default headers field must keep one header per line, got %q", got)
	}
	end := rig.e.DefaultHdrEdit.Len()
	rig.e.DefaultHdrEdit.SetCaret(end, end)
	rig.e.DefaultHdrEdit.Insert("\nX-More: 2")
	if got := len(textToHeaders(rig.e.DefaultHdrEdit.Text())); got != 3 {
		t.Errorf("typing a new line must add a header, parsed %d header(s) from %q", got, rig.e.DefaultHdrEdit.Text())
	}
}

func p4HeadersField(th *material.Theme, ed *widget.Editor) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max = image.Pt(480, 240)
		gtx.Constraints.Min = image.Pt(0, 96)
		return multiLineField(gtx, th, ed, "Accept: application/json", unit.Sp(13))
	}
}

func TestP4DefaultHeadersBoxFocusesAndShowsTextCursor(t *testing.T) {
	th := p4Theme()
	var ed widget.Editor
	w := p4HeadersField(th, &ed)
	g := newP4Rig(image.Pt(480, 240))
	sz := g.frames(2, w).Size
	if sz.X != 480 || sz.Y < 96 {
		t.Fatalf("setup: an empty field is 480px wide and at least 96px tall, got %v", sz)
	}
	idle := g.shot(t, sz).RGBAAt(0, 48)

	g.move(2, 48, w)
	if got := g.r.Cursor(); got != pointer.CursorText {
		t.Errorf("the field's padding ring must show the text cursor, got %v", got)
	}
	g.press(2, 48, w)
	g.release(2, 48, w)
	if !g.r.Source().Focused(&ed) {
		t.Fatal("a click on the field's padding ring must focus the editor")
	}
	focused := g.shot(t, sz).RGBAAt(0, 48)
	if focused == idle {
		t.Errorf("a focused multi-line field must turn its border to the accent colour, border stayed %v", idle)
	}
}

func TestP4DefaultHeadersScrollIndicator(t *testing.T) {
	th := p4Theme()
	var ed widget.Editor
	w := p4HeadersField(th, &ed)
	g := newP4Rig(image.Pt(480, 240))
	g.frames(2, w)
	ed.SetText(strings.Repeat("X-Header: value\n", 60))
	ed.SetCaret(0, 0)
	d := g.frames(3, w)
	if d.Size.Y != 240 {
		t.Fatalf("setup: 60 lines must hit the 240px cap, got %d", d.Size.Y)
	}
	if ed.GetScrollBounds().Max.Y <= 0 {
		t.Fatal("setup: the text must overflow the field")
	}
	x := float32(480 - 6 - 5)
	g.press(x, 20, w)
	g.dragTo(x, 80, w)
	g.dragTo(x, 150, w)
	g.release(x, 150, w)
	if got := ed.GetScrollY(); got <= 0 {
		t.Errorf("dragging the scroll indicator of an overflowing field must scroll it, scroll offset %d", got)
	}
}

func TestP4DefaultHeadersTabDoesNotTypeATab(t *testing.T) {
	th := p4Theme()
	var ed widget.Editor
	w := p4HeadersField(th, &ed)
	g := newP4Rig(image.Pt(480, 240))
	g.frames(2, w)
	ed.SetText("Accept: a")
	g.r.Source().Execute(key.FocusCmd{Tag: &ed})
	g.frames(2, w)
	g.r.Queue(key.Event{Name: key.NameTab, State: key.Press}, key.Event{Name: key.NameTab, State: key.Release})
	g.frames(2, w)
	if got := ed.Text(); got != "Accept: a" {
		t.Errorf("Tab in the default headers field must move focus, not type: %q", got)
	}
}

func TestSanitize_SyntaxHighlightMaxMB(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", SyntaxHighlightMaxMB: 0})
	if out.SyntaxHighlightMaxMB != 100 {
		t.Errorf("zero SyntaxHighlightMaxMB → 100, got %d", out.SyntaxHighlightMaxMB)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", SyntaxHighlightMaxMB: 9999})
	if out.SyntaxHighlightMaxMB != 500 {
		t.Errorf("huge SyntaxHighlightMaxMB → 500, got %d", out.SyntaxHighlightMaxMB)
	}
}

func TestPersistentJar_ResetOnDisable(t *testing.T) {
	resetHTTPClient(t)
	c1 := buildHTTPClient(model.AppSettings{CookieJarEnabled: true})
	if c1.Jar == nil {
		t.Fatal("first client should have jar")
	}
	c2 := buildHTTPClient(model.AppSettings{CookieJarEnabled: false})
	if c2.Jar != nil {
		t.Error("after disable, new client should have nil jar")
	}
	c3 := buildHTTPClient(model.AppSettings{CookieJarEnabled: true})
	if c3.Jar == nil {
		t.Fatal("re-enabled client should have jar")
	}
	if c3.Jar == c1.Jar {
		t.Error("re-enabling after disable must produce a fresh jar (cookies cleared)")
	}
}
