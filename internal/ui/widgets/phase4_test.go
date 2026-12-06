package widgets

import (
	"image"
	"testing"
	"time"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type focusRig struct {
	r     input.Router
	th    *material.Theme
	ed    widget.Editor
	a, b  widget.Clickable
	now   time.Time
	rings []image.Point
	raw   bool
}

func (rig *focusRig) frame(focusEd bool) {
	ops := new(op.Ops)
	rig.now = rig.now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(300, 30)),
		Source:      rig.r.Source(),
		Now:         rig.now,
	}
	if focusEd {
		gtx.Execute(key.FocusCmd{Tag: &rig.ed})
	}
	rig.rings = rig.rings[:0]
	box := func(sz image.Point) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: sz} }
	}
	layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(100, 30))
			if !rig.raw {
				HandleEditorShortcuts(gtx, &rig.ed)
			}
			return material.Editor(rig.th, &rig.ed, "").Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return rig.a.Layout(gtx, box(image.Pt(60, 24))) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return rig.b.Layout(gtx, box(image.Pt(40, 20))) }),
	)
	rig.r.Frame(ops)
}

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

func (rig *focusRig) press(name key.Name, mods key.Modifiers) {
	queueKey(&rig.r, name, mods)
	rig.frame(false)
	rig.frame(false)
}

func newFocusRig(t *testing.T) *focusRig {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	rig := &focusRig{th: th, now: time.Unix(1700000000, 0)}
	rig.ed.SingleLine = true
	prev := widget.FocusRing
	widget.FocusRing = func(gtx layout.Context, sz image.Point) {
		rig.rings = append(rig.rings, sz)
		if prev != nil {
			prev(gtx, sz)
		}
	}
	t.Cleanup(func() { widget.FocusRing = prev })
	rig.frame(true)
	rig.frame(false)
	return rig
}

func TestTabFocusOnAButtonIsVisible(t *testing.T) {
	rig := newFocusRig(t)
	if len(rig.rings) != 0 {
		t.Fatalf("a ring is drawn while the text field has the focus: %v", rig.rings)
	}
	rig.press(key.NameTab, 0)
	if len(rig.rings) != 1 || rig.rings[0] != image.Pt(60, 24) {
		t.Fatalf("Tab from the field: rings = %v, want one ring around the 60x24 button", rig.rings)
	}
	rig.press(key.NameTab, 0)
	if len(rig.rings) != 1 || rig.rings[0] != image.Pt(40, 20) {
		t.Fatalf("second Tab: rings = %v, want one ring around the 40x20 button", rig.rings)
	}
	rig.press(key.NameSpace, 0)
	if !rig.b.Clicked(layout.Context{Ops: new(op.Ops), Source: rig.r.Source()}) && len(rig.rings) != 1 {
		t.Fatalf("Space on the focused button lost the ring: %v", rig.rings)
	}
	rig.r.Source().Execute(key.FocusCmd{})
	rig.frame(false)
	rig.frame(false)
	if len(rig.rings) != 0 {
		t.Fatalf("the ring stays after the focus is cleared: %v", rig.rings)
	}
}

func TestFocusRingIsInstalled(t *testing.T) {
	if widget.FocusRing == nil {
		t.Fatal("no focus ring painter is installed for clickables")
	}
}

func TestEnterNeverTypesASpaceInARawSingleLineEditor(t *testing.T) {
	rig := newFocusRig(t)
	rig.raw = true
	rig.ed.SetText("ab")
	rig.frame(true)
	rig.press(key.NameReturn, 0)
	rig.press(key.NameReturn, key.ModShift)
	rig.press(key.NameEnter, key.ModShift)
	if got := rig.ed.Text(); got != "ab" {
		t.Fatalf("Enter in a single-line editor that does not call the app shortcut helper changed the text to %q", got)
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

func TestCursorOfAGrabbedAreaFollowsItDuringADrag(t *testing.T) {
	var r input.Router
	tag := new(int)
	dragging := false
	frame := func() {
		ops := new(op.Ops)
		gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(200, 200)), Source: r.Source()}
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Drag | pointer.Release})
			if !ok {
				break
			}
			if pe, ok := ev.(pointer.Event); ok {
				switch pe.Kind {
				case pointer.Press:
					dragging = true
				case pointer.Release:
					dragging = false
				}
			}
		}
		area := clip.Rect{Max: image.Pt(200, 100)}.Push(ops)
		event.Op(ops, tag)
		if dragging {
			pointer.CursorGrabbing.Add(ops)
		} else {
			pointer.CursorGrab.Add(ops)
		}
		area.Pop()
		r.Frame(ops)
	}
	frame()
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(50, 50)})
	frame()
	if got := r.Cursor(); got != pointer.CursorGrab {
		t.Fatalf("hover cursor = %v, want grab", got)
	}
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(50, 50)})
	frame()
	frame()
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(60, 55)})
	frame()
	if got := r.Cursor(); got != pointer.CursorGrabbing {
		t.Fatalf("cursor while dragging inside the grabbed area = %v, want grabbing", got)
	}
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(60, 150)})
	frame()
	if got := r.Cursor(); got != pointer.CursorGrabbing {
		t.Fatalf("cursor after slipping off the grabbed area = %v, want it kept", got)
	}
}
