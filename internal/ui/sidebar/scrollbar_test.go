package sidebar

import (
	"image"
	"strconv"
	"testing"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
)

func TestHeaderMenuIsAboveListScrollbar(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("Col")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, "r"+strconv.Itoa(i), "GET")
	}
	rig.frames(2)
	*rig.host.ColsMenuOpen = true
	rig.frames(2)
	x, y := float32(260-4), float32(colsBodyTopPx+40)
	rig.moveTo(x, y)
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y+30), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	dragging := rig.host.ColList.Scrollbar.Dragging()
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y+30), Source: pointer.Mouse})
	rig.frames(2)
	if dragging {
		t.Fatal("a press on the open header menu started a scrollbar drag: the scrollbar strip is above the menu")
	}
	if p := rig.host.ColList.Position; p.First != 0 || p.Offset != 0 {
		t.Fatalf("a press on the open header menu scrolled the list to %+v", p)
	}
}

func TestScrollbarUseDoesNotCloseEnvEditor(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("Col")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, "r"+strconv.Itoa(i), "GET")
	}
	env := rig.addEnv("e1", "Dev")
	rig.frames(2)
	x, y := float32(260-4), float32(colsBodyTopPx+200)
	rig.moveTo(x, y)
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(100, y+30), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	if !rig.host.ColList.Scrollbar.Dragging() {
		t.Fatal("setup: the scrollbar drag did not start")
	}
	*rig.host.PendingEnvClose = env
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(100, y+30), Source: pointer.Mouse})
	rig.frame()
	if *rig.host.PendingEnvClose != nil {
		t.Fatal("releasing a scrollbar drag must not close the environment editor")
	}
}

func TestScrollbarStripShowsItsTrackWhenHovered(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("Col")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, "r"+strconv.Itoa(i), "GET")
	}
	rig.frames(2)
	sb := &rig.host.ColList.Scrollbar
	if c := scrollTrackColor(sb, 1); c.A != 0 {
		t.Fatalf("the track must stay invisible while the pointer is elsewhere, got %v", c)
	}
	rig.moveTo(260-4, float32(colsBodyTopPx+250))
	if sb.IndicatorHovered() {
		t.Fatal("setup: the probe point is on the thumb")
	}
	if !sb.TrackHovered() {
		t.Fatal("setup: the probe point is not in the scrollbar strip")
	}
	if c := scrollTrackColor(sb, 1); c.A == 0 {
		t.Fatal("the strip takes the click (jumps the list) but nothing is drawn there")
	}
	if c := scrollTrackColor(sb, 0); c.A != 0 {
		t.Fatalf("a faded-out scrollbar must not draw a track, got %v", c)
	}
}

func TestWheelOverSidebarScrollbarScrollsList(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 800))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("a")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, "r"+strconv.Itoa(i), "GET")
	}
	rig.frames(2)

	x, y := float32(260-3), float32(100)
	rig.moveTo(x, y)
	for i := 0; i < 6; i++ {
		rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(x, y), Scroll: f32.Pt(0, 60)})
		rig.frame()
	}
	rig.frame()
	if p := rig.host.ColList.Position; p.First == 0 && p.Offset == 0 {
		t.Fatalf("wheel over the scrollbar strip must scroll the list, position %+v", p)
	}
}
