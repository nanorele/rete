package widgets

import (
	"image"
	"testing"
	"time"

	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func queueKey(r *input.Router, name key.Name, mods key.Modifiers) {
	press := key.Event{Name: name, Modifiers: mods, State: key.Press}
	if name != key.NameTab {
		r.Queue(press, key.Event{Name: name, Modifiers: mods, State: key.Release})
		return
	}
	r.WakeupTime()
	r.Queue(input.SystemEvent{Event: press})
	if _, handled := r.WakeupTime(); !handled {
		dir := key.FocusForward
		if mods == key.ModShift {
			dir = key.FocusBackward
		}
		r.MoveFocus(dir)
	}
}

func TestTabTypesATabInAMultiLineEditor(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	var r input.Router
	var ed widget.Editor
	ed.SetText("a")
	now := time.Unix(1700000000, 0)
	frame := func(focus bool) {
		ops := new(op.Ops)
		now = now.Add(16 * time.Millisecond)
		gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(200, 80)), Source: r.Source(), Now: now}
		if focus {
			gtx.Execute(key.FocusCmd{Tag: &ed})
		}
		HandleEditorTab(gtx, &ed)
		material.Editor(th, &ed, "").Layout(gtx)
		r.Frame(ops)
	}
	frame(true)
	frame(false)
	ed.SetCaret(1, 1)
	queueKey(&r, key.NameTab, 0)
	frame(false)
	frame(false)
	if got := ed.Text(); got != "a\t" {
		t.Fatalf("Tab in a multi-line editor gave %q, want a tab character", got)
	}
	if !r.Source().Focused(&ed) {
		t.Fatal("Tab moved the focus out of the multi-line editor")
	}
	r.Queue(key.Event{Name: key.NameTab, Modifiers: key.ModShift, State: key.Press})
	frame(false)
	frame(false)
	if got := ed.Text(); got != "a\t" {
		t.Fatalf("Shift+Tab changed the text to %q", got)
	}
}
