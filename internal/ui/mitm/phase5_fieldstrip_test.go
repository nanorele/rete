package mitm

import (
	"image"
	"strings"
	"testing"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/io/pointer"
)

const p5NarrowSidebar = 214

func TestP5M1_EmptyFieldWithALongHintIsATextCursorEverywhere(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen = true
	frame := func() { rig.hostedSidebarFrameW(p5NarrowSidebar) }
	for i := 0; i < 3; i++ {
		frame()
	}
	hint := mustLabel(t, rig.labels(), "example.com  or  *.example.com")
	lh := labelLineHeight(rig, 12)
	box := image.Rect(hint.bounds.Min.X-4, hint.bounds.Min.Y-4, p5NarrowSidebar-20, hint.bounds.Min.Y+lh+4)
	if w := textWidth(rig.host.Theme, 12, "example.com  or  *.example.com", false); w <= box.Dx() {
		t.Fatalf("precondition: the placeholder (%dpx) must be wider than the field (%dpx)", w, box.Dx())
	}
	rig.cursorAt(frame, box.Min.X+40, box.Min.Y+8)
	for i := 0; i < 12; i++ {
		frame()
	}
	bad := 0
	for y := box.Min.Y + 1; y < box.Max.Y-1; y++ {
		for x := box.Min.X + 2; x < box.Max.X-2; x += 6 {
			if got := rig.cursorAt(frame, x, y); got != pointer.CursorText {
				if bad == 0 {
					t.Errorf("empty field with a long placeholder: cursor is %v at (%d,%d) of box %v, want the text I-beam", got, x-box.Min.X, y-box.Min.Y, box.Size())
				}
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d probed points of the empty field do not show the text cursor", bad)
	}
	x, y := float32(box.Min.X+60), float32(box.Max.Y-3)
	for _, ev := range []pointer.Event{pointerPress(x, y), pointerRelease(x, y)} {
		rig.r.Queue(ev)
		frame()
	}
	frame()
	if !rig.gtx().Focused(&rig.s.TargetInput) {
		t.Error("a click in the bottom strip of the empty field did not focus it")
	}
}

func TestP5M1_LongTextFieldKeepsTheTextCursorAndTakesClicksAtItsBottom(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen = true
	rig.s.TargetInput.SetText(strings.Repeat("sub.", 60) + "example.com")
	rig.s.TargetInput.SetCaret(0, 0)
	for i := 0; i < 3; i++ {
		rig.hostedSidebarFrame()
	}
	addBtn := mustLabel(t, rig.labels(), "Add domain")
	lh := labelLineHeight(rig, 12)
	box := image.Rect(20, addBtn.bounds.Min.Y-7-6-lh-8, p4SidebarW-20, addBtn.bounds.Min.Y-7-6)
	rig.cursorAt(rig.hostedSidebarFrame, box.Min.X+40, box.Min.Y+8)
	for i := 0; i < 12; i++ {
		rig.hostedSidebarFrame()
	}
	bad := 0
	for y := box.Min.Y + 5; y < box.Min.Y+4+lh-2; y++ {
		for x := box.Min.X + 6; x < box.Max.X-6; x += 10 {
			if got := rig.cursorAt(rig.hostedSidebarFrame, x, y); got != pointer.CursorText {
				if bad == 0 {
					t.Errorf("long text: cursor is %v over the text line at (%d,%d) of box %v, want the text I-beam", got, x-box.Min.X, y-box.Min.Y, box.Size())
				}
				bad++
			}
		}
	}
	click := func(x, y float32) {
		rig.sbEvent(pointerPress(x, y))
		rig.sbEvent(pointerRelease(x, y))
		rig.sidebarFrames(2)
	}
	hover := func(x, y float32) {
		rig.sbMove(x, y)
		rig.sidebarFrames(12)
	}
	strip := float32(box.Max.Y - 3)

	hover(float32(box.Min.X+12), strip)
	click(float32(box.Min.X+12), strip)
	if !rig.gtx().Focused(&rig.s.TargetInput) {
		t.Error("a click on the scroll thumb at the bottom of the field did not focus the field: the press was eaten")
	}
	click(float32(box.Min.X+120), strip)
	if _, caret := rig.s.TargetInput.CaretPos(); caret < 8 {
		t.Errorf("a click in the bottom strip of the field left the caret at %d instead of placing it under the pointer", caret)
	}

	rig.s.TargetInput.SetCaret(0, 0)
	rig.sidebarFrames(2)
	hover(float32(box.Min.X+12), strip)
	rig.sbEvent(pointerPress(float32(box.Min.X+12), strip))
	for dx := 20; dx <= 100; dx += 20 {
		rig.sbDrag(float32(box.Min.X+12+dx), strip)
	}
	rig.sbEvent(pointerRelease(float32(box.Min.X+112), strip))
	rig.sidebarFrames(2)
	if widgets.GetEditorScrollX(&rig.s.TargetInput) == 0 {
		t.Error("dragging the scroll thumb no longer scrolls the field")
	}
}
