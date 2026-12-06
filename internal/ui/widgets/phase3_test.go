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

type editorRig struct {
	r   input.Router
	th  *material.Theme
	ed  *widget.Editor
	now time.Time
}

func newEditorRig(ed *widget.Editor) *editorRig {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	rig := &editorRig{th: th, ed: ed, now: time.Unix(1700000000, 0)}
	rig.frame(true)
	rig.frame(false)
	return rig
}

func (rig *editorRig) frame(focus bool) {
	ops := new(op.Ops)
	rig.now = rig.now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(200, 30)),
		Source:      rig.r.Source(),
		Now:         rig.now,
	}
	if focus {
		gtx.Execute(key.FocusCmd{Tag: rig.ed})
	}
	HandleEditorShortcuts(gtx, rig.ed)
	material.Editor(rig.th, rig.ed, "").Layout(gtx)
	rig.r.Frame(ops)
}

func (rig *editorRig) press(name key.Name, mods key.Modifiers) {
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	rig.frame(false)
	rig.frame(false)
}

func TestEnterDoesNotTypeASpaceInSingleLineFields(t *testing.T) {
	ed := &widget.Editor{SingleLine: true}
	ed.SetText("ab")
	rig := newEditorRig(ed)
	rig.press(key.NameReturn, 0)
	if got := ed.Text(); got != "ab" {
		t.Errorf("Enter changed a single-line field to %q", got)
	}
	rig.press(key.NameReturn, key.ModShift)
	if got := ed.Text(); got != "ab" {
		t.Errorf("Shift+Enter changed a single-line field to %q", got)
	}
}

func TestShiftEnterDoesNotTypeASpaceInSubmitFields(t *testing.T) {
	ed := &widget.Editor{SingleLine: true, Submit: true}
	ed.SetText("ab")
	rig := newEditorRig(ed)
	rig.press(key.NameReturn, key.ModShift)
	if got := ed.Text(); got != "ab" {
		t.Errorf("Shift+Enter changed a single-line field to %q", got)
	}
}

func TestWordDeleteLeavesReadOnlyFieldsAlone(t *testing.T) {
	ed := &widget.Editor{SingleLine: true, ReadOnly: true}
	ed.SetText("127.0.0.1:8888")
	rig := newEditorRig(ed)
	ed.SetCaret(ed.Len(), ed.Len())
	rig.press(key.NameDeleteBackward, key.ModShortcut)
	if got := ed.Text(); got != "127.0.0.1:8888" {
		t.Errorf("Ctrl+Backspace edited a read-only field: %q", got)
	}
}

func TestHScrollbarGrabAreaIsTheThumb(t *testing.T) {
	ed := &widget.Editor{SingleLine: true}
	defer ResetEditorHScroll(ed)
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(120, 26)),
		Now:         time.Unix(1700000000, 0),
	}
	state := GetHScroll(ed)
	DrawHScrollbar(gtx, ed, 1000, 0, image.Pt(120, 26), 100, 4, 1)
	if state.barHitOK {
		t.Fatal("an invisible (faded out) scrollbar must not take clicks from the text field")
	}
	state.fade.Update(gtx, true, hScrollFadeDur)
	DrawHScrollbar(gtx, ed, 1000, 0, image.Pt(120, 26), 100, 4, 1)
	if !state.barHitOK {
		t.Fatal("setup: a visible scrollbar must be grabbable")
	}
	if w := state.barHitRect.Dx(); w > 20 {
		t.Fatalf("the grab area is %dpx wide for a 14px thumb: it covers the whole field width and swallows clicks", w)
	}
}
