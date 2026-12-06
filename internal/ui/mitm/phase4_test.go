package mitm

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
)

const p4SidebarW = 300

func (rig *uiRig) sbEvent(ev event.Event) {
	rig.r.Queue(ev)
	rig.sidebarFrame()
}

func (rig *uiRig) sbMove(x, y float32) {
	rig.sbEvent(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
}

func (rig *uiRig) sbDrag(x, y float32) {
	rig.sbEvent(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
}

func (rig *uiRig) sbClick(x, y float32) {
	rig.sbEvent(pointerPress(x, y))
	rig.sbEvent(pointerRelease(x, y))
	rig.sidebarFrames(2)
}

func (rig *uiRig) sbWheel(x, y, dy float32) {
	rig.sbEvent(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(x, y), Scroll: f32.Pt(0, dy), Source: pointer.Mouse})
	rig.sidebarFrames(2)
}

func (rig *uiRig) sbAtTop() bool {
	p := rig.s.SidebarList.Position
	return p.First == 0 && p.Offset == 0
}

func tallAccordion(t *testing.T) *uiRig {
	t.Helper()
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	s := rig.s
	s.SecTargetsOpen, s.SecTLSOpen, s.SecIRulesOpen, s.SecMROpen, s.SecScopeOpen = true, true, true, true, true
	for _, p := range []string{"alpha", "beta", "gamma", "delta", "omega"} {
		s.Proxy.ScopeR.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: p})
	}
	rig.sidebarFrames(3)
	if !s.SidebarList.Position.BeforeEnd {
		t.Fatal("precondition: the accordion must overflow an 800px sidebar")
	}
	return rig
}

func shortAccordion(t *testing.T) *uiRig {
	t.Helper()
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	s := rig.s
	s.SecTargetsOpen, s.SecTLSOpen, s.SecIRulesOpen, s.SecMROpen, s.SecScopeOpen = false, false, false, false, false
	rig.sidebarFrames(3)
	return rig
}

func TestP4B13_DraggingTheScrollThumbScrollsTheAccordion(t *testing.T) {
	rig := tallAccordion(t)
	x := float32(p4SidebarW - 5)
	rig.sbMove(x, 12)
	rig.sidebarFrames(2)
	rig.sbEvent(pointerPress(x, 12))
	for y := float32(32); y <= 212; y += 20 {
		rig.sbDrag(x, y)
	}
	rig.sidebarFrames(2)
	if rig.sbAtTop() {
		t.Fatal("pressing at the right edge of an overflowing accordion and dragging 200px down scrolls nothing: there is no scroll thumb")
	}
	for y := float32(232); y <= 1000; y += 40 {
		rig.sbDrag(x, y)
	}
	rig.sidebarFrames(2)
	if rig.s.SidebarList.Position.BeforeEnd {
		t.Errorf("dragging the thumb to the bottom did not reach the end of the accordion: %+v", rig.s.SidebarList.Position)
	}
	for y := float32(960); y >= -200; y -= 40 {
		rig.sbDrag(x, y)
	}
	rig.sbEvent(pointerRelease(x, -200))
	rig.sidebarFrames(2)
	if !rig.sbAtTop() {
		t.Errorf("dragging the thumb back up did not return to the top: %+v", rig.s.SidebarList.Position)
	}
	s := rig.s
	if !s.SecTargetsOpen || !s.SecTLSOpen || !s.SecIRulesOpen || !s.SecMROpen || !s.SecScopeOpen {
		t.Error("dragging the thumb collapsed a section underneath it")
	}
}

func TestP4B13_ThumbDoesNotCoverTheControls(t *testing.T) {
	rig := tallAccordion(t)
	hdr := mustLabel(t, rig.labels(), "TLS / CA")
	y := float32(hdr.bounds.Min.Y + 6)
	rig.sbMove(p4SidebarW-4, y)
	rig.sbClick(p4SidebarW-4, y)
	if !rig.s.SecTLSOpen {
		t.Fatal("a click in the scrollbar strip at the right edge collapsed the section under it: the strip lies over the header")
	}
	if !rig.sbAtTop() {
		t.Errorf("a plain click in the scrollbar strip scrolled the accordion: %+v", rig.s.SidebarList.Position)
	}
	rig.sbClick(p4SidebarW-24, y)
	if rig.s.SecTLSOpen {
		t.Error("the header chevron next to the scrollbar strip no longer toggles its section")
	}
}

func TestP4B13_NoStripWhenTheAccordionFits(t *testing.T) {
	rig := shortAccordion(t)
	hdr := mustLabel(t, rig.labels(), "Scope")
	y := float32(hdr.bounds.Min.Y + 6)
	rig.sbMove(p4SidebarW-3, y)
	rig.sbClick(p4SidebarW-3, y)
	if !rig.s.SecScopeOpen {
		t.Error("with nothing to scroll the right edge of a header is dead: the scrollbar strip is reserved although the content fits")
	}
}

func TestP4B13_WheelWorksOverTheStripAndTheThumb(t *testing.T) {
	rig := tallAccordion(t)
	rig.sbMove(p4SidebarW-4, 700)
	rig.sbWheel(p4SidebarW-4, 700, 90)
	if rig.sbAtTop() {
		t.Fatal("the wheel over the scrollbar strip does not scroll the accordion")
	}
	rig.sbWheel(p4SidebarW-4, 700, -4000)
	if !rig.sbAtTop() {
		t.Fatalf("wheel up did not return to the top: %+v", rig.s.SidebarList.Position)
	}
	rig.sbMove(p4SidebarW-4, 12)
	rig.sbWheel(p4SidebarW-4, 12, 90)
	if rig.sbAtTop() {
		t.Error("the wheel over the scroll thumb does not scroll the accordion")
	}
}

func TestP4B13_ThumbGeometryAndFade(t *testing.T) {
	rig := shortAccordion(t)
	if rig.s.sbRowW != p4SidebarW || !rig.s.sbThumb.Empty() {
		t.Errorf("content fits: rows are %dpx wide (want %d) and the thumb is %v (want none)", rig.s.sbRowW, p4SidebarW, rig.s.sbThumb)
	}

	rig = tallAccordion(t)
	s := rig.s
	if s.sbRowW != p4SidebarW-10 {
		t.Errorf("overflowing accordion: rows are %dpx wide, want %d (10px strip reserved)", s.sbRowW, p4SidebarW-10)
	}
	th := s.sbThumb
	if th.Empty() || th.Min.X != p4SidebarW-10 || th.Max.X != p4SidebarW || th.Min.Y != 2 {
		t.Fatalf("thumb rect %v, want a strip in x %d..%d starting at y=2", th, p4SidebarW-10, p4SidebarW)
	}
	if want := (800 - 4) * 800 / s.sbTotal; th.Dy() < want-1 || th.Dy() > want+1 || s.sbTotal <= 800 {
		t.Errorf("thumb is %dpx long for %dpx of content in an 800px view, want %d", th.Dy(), s.sbTotal, want)
	}
	if v := s.sbFade.Value(); v != 0 {
		t.Errorf("thumb opacity %v with the pointer outside the sidebar, want 0", v)
	}
	rig.r.WakeupTime()
	rig.sidebarFrame()
	if _, ok := rig.r.WakeupTime(); ok {
		t.Error("an idle accordion schedules frames")
	}

	rig.sbMove(150, 300)
	n := 0
	for ; n < 30 && s.sbFade.Value() < 1; n++ {
		rig.r.WakeupTime()
		rig.sidebarFrame()
		if _, ok := rig.r.WakeupTime(); !ok && s.sbFade.Value() < 1 {
			t.Fatalf("fade-in stalls at %v: no frame scheduled", s.sbFade.Value())
		}
	}
	if s.sbFade.Value() != 1 || n < 3 {
		t.Errorf("hovering the sidebar: thumb opacity %v after %d frames, want a fade to 1 over about 100ms", s.sbFade.Value(), n)
	}
	rig.r.WakeupTime()
	rig.sidebarFrame()
	if _, ok := rig.r.WakeupTime(); ok {
		t.Error("a fully shown thumb keeps scheduling frames")
	}

	rig.sbWheel(150, 300, 120)
	if got := s.sbThumb.Min.Y; got <= 2 {
		t.Errorf("the thumb did not move after a wheel scroll: y=%d", got)
	}
	rig.sbWheel(150, 300, 100000)
	if s.SidebarList.Position.BeforeEnd {
		t.Fatal("precondition: wheel did not reach the end")
	}
	rig.sidebarFrames(2)
	if got := s.sbThumb.Max.Y; got != 800-2 {
		t.Errorf("at the end of the list the thumb ends at y=%d, want %d", got, 800-2)
	}

	rig.sbMove(700, 300)
	for i := 0; i < 30 && s.sbFade.Value() > 0; i++ {
		rig.sidebarFrame()
	}
	if v := s.sbFade.Value(); v != 0 {
		t.Errorf("thumb opacity %v after the pointer left the sidebar, want 0", v)
	}

	s.SecTLSOpen, s.SecIRulesOpen, s.SecMROpen, s.SecScopeOpen, s.SecTargetsOpen = false, false, false, false, false
	rig.sidebarFrames(3)
	if s.sbRowW != p4SidebarW || !s.sbThumb.Empty() {
		t.Errorf("after collapsing everything rows are %dpx wide and the thumb is %v: the strip stays reserved", s.sbRowW, s.sbThumb)
	}
	if !rig.sbAtTop() {
		t.Errorf("collapsed accordion is not at the top: %+v", s.SidebarList.Position)
	}
}

func (rig *uiRig) statusFrame() layout.Dimensions {
	gtx := rig.gtx()
	gtx.Constraints.Min = image.Point{}
	d := rig.s.statusBar(gtx)
	rig.r.Frame(gtx.Ops)
	return d
}

func TestP4B18_StatusBannerLeavesSmoothly(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	rig.s.StatusBanner = "Copied to clipboard"
	full := rig.statusFrame().Size.Y
	if full <= 0 {
		t.Fatal("precondition: the banner must be drawn")
	}
	rig.now = rig.now.Add(statusTTL)
	var hs []int
	start := rig.now
	for i := 0; i < 40; i++ {
		rig.r.WakeupTime()
		h := rig.statusFrame().Size.Y
		hs = append(hs, h)
		if h == 0 {
			break
		}
		at, ok := rig.r.WakeupTime()
		if !ok || at.After(rig.now.Add(20*time.Millisecond)) {
			t.Fatalf("frame %d of the leave animation (height %d) schedules no next frame: the banner would freeze half gone", i, h)
		}
	}
	if rig.s.StatusBanner != "" {
		t.Errorf("the expired message is still set: %q", rig.s.StatusBanner)
	}
	if len(hs) < 4 {
		t.Fatalf("the banner went from %dpx to nothing in %d frame(s) %v: the body below jumps by its height", full, len(hs), hs)
	}
	if hs[len(hs)-1] != 0 {
		t.Fatalf("the banner never finished leaving: heights %v", hs)
	}
	prev := full
	for i, h := range hs {
		if h > prev {
			t.Errorf("height grows during the leave animation at frame %d: %v", i, hs)
		}
		if step := prev - h; step > full/2 {
			t.Errorf("height jumps by %dpx at frame %d of the leave animation: %v", step, i, hs)
		}
		prev = h
	}
	if d := rig.now.Sub(start); d < 100*time.Millisecond || d > 300*time.Millisecond {
		t.Errorf("the leave animation took %v, want about 150ms", d)
	}
	rig.r.WakeupTime()
	rig.statusFrame()
	if at, ok := rig.r.WakeupTime(); ok {
		t.Errorf("with the banner gone a frame is still scheduled (%v ahead): idle redraw loop", at.Sub(rig.now))
	}
}

func TestP4B18_CloseButtonAndNewMessageDuringLeave(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	rig.s.StatusBanner = "Start failed: address already in use"
	full := rig.statusFrame().Size.Y
	rig.now = rig.now.Add(time.Minute)
	if h := rig.statusFrame().Size.Y; h != full {
		t.Fatalf("an error banner must stay until closed, height %d -> %d", full, h)
	}
	rig.r.WakeupTime()
	rig.statusFrame()
	if _, ok := rig.r.WakeupTime(); ok {
		t.Error("a resting error banner schedules frames")
	}
	rig.s.StatusClose.Click()
	h1 := rig.statusFrame().Size.Y
	h2 := rig.statusFrame().Size.Y
	if rig.s.StatusBanner != "" {
		t.Fatal("the close button did not clear the message")
	}
	if h1 <= 0 || h2 <= 0 || h2 >= full {
		t.Errorf("closing the banner must collapse it over a few frames, heights %d, %d (full %d)", h1, h2, full)
	}
	rig.s.StatusBanner = "Proxy stopped"
	if h := rig.statusFrame().Size.Y; h != full {
		t.Errorf("a new message during the leave animation is drawn %dpx tall, want the full %dpx", h, full)
	}
	if _, ok := findLabel(rig.labels(), "Proxy stopped"); !ok {
		t.Error("the new message is not drawn")
	}
}

func (rig *uiRig) hoverRange(x float32, y0, y1 int, hovered func() bool) (top, bottom int) {
	top, bottom = -1, -1
	for y := y0; y < y1; y++ {
		rig.move(x, float32(y))
		rig.frame()
		if hovered() {
			if top < 0 {
				top = y
			}
			bottom = y + 1
		}
	}
	return top, bottom
}

func labelLineHeight(rig *uiRig, size int) int {
	gtx := rig.gtx()
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	return textCell(rig.host.Theme, "Ag", 0, color.NRGBA{}, false)(gtx).Size.Y * size / 11
}

func TestP4B11_RowMenuButtonIsAFullHeightTarget(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	row := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	want := flowByPath(t, rig.s, "/checkout").ID
	x := float32(rig.s.LeftDrawn - listGutter(rig.gtx(), rig.host.Theme, &rig.s.List) - widgets.TableHInset - 8)
	y0, y1 := row.bounds.Min.Y-20, row.bounds.Min.Y+40
	rowTop, rowBottom := rig.hoverRange(60, y0, y1, func() bool { w := rig.s.rowLive[want]; return w != nil && w.Click.Hovered() })
	btnTop, btnBottom := rig.hoverRange(x, y0, y1, func() bool { w := rig.s.rowLive[want]; return w != nil && w.More.Hovered() })
	if rowTop < 0 || btnTop < 0 {
		t.Fatalf("row %d..%d, menu button %d..%d: not found", rowTop, rowBottom, btnTop, btnBottom)
	}
	if btnTop != rowTop || btnBottom != rowBottom {
		t.Errorf("the row is %d..%d (%dpx) but its menu button reacts only in %d..%d (%dpx)", rowTop, rowBottom, rowBottom-rowTop, btnTop, btnBottom, btnBottom-btnTop)
	}
	mid := float32(rowTop+rowBottom) / 2
	left, right := 100, 100
	for dx := -16; dx <= 16; dx++ {
		rig.move(x+float32(dx), mid)
		rig.frame()
		if w := rig.s.rowLive[want]; w != nil && w.More.Hovered() {
			if left == 100 {
				left = dx
			}
			right = dx + 1
		}
	}
	if w := right - left; w < 18 || w > 22 {
		t.Errorf("the row menu button is %dpx wide (%d..%d around its glyph), want 18-22", w, left, right)
	}
	if left+right < -1 || left+right > 1 {
		t.Errorf("the row menu button is not centred on its glyph: %d..%d", left, right)
	}
	for _, y := range []float32{float32(rowTop + 1), float32(rowBottom - 2)} {
		rig.s.CtxOpen = false
		rig.s.CtxFlowID = 0
		rig.frames(1)
		rig.move(x, y)
		rig.frames(2)
		if got := rig.r.Cursor(); got != pointer.CursorPointer {
			t.Errorf("y=%v: cursor %v over the row menu button, want the hand", y, got)
		}
		rig.click(x, y)
		if !rig.s.CtxOpen || rig.s.CtxFlowID != want {
			t.Errorf("y=%v: a click at the edge of the row over its menu button did not open the row menu (open=%v flow=%d want %d)", y, rig.s.CtxOpen, rig.s.CtxFlowID, want)
		}
	}
	rig.s.CtxOpen = false
	rig.frames(2)
	after := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	if after.bounds.Min.X != row.bounds.Min.X || after.bounds.Max.X != row.bounds.Max.X {
		t.Errorf("the row text moved sideways: %v -> %v", row.bounds, after.bounds)
	}
	tm := mustLabel(t, rig.labels(), "3.00s")
	if gap := int(x) - 8 - tm.bounds.Max.X; gap != 6 {
		t.Errorf("the gap between the last column and the menu glyph is %dpx, want 6", gap)
	}
}

func TestP4N7_RowTextIsCentredInItsClickArea(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	lineH := labelLineHeight(rig, 11)
	check := func(name string, label semLabel, top, bottom int) {
		t.Helper()
		if top < 0 {
			t.Fatalf("%s: row not found under the pointer", name)
		}
		above := label.bounds.Min.Y - top
		below := bottom - (label.bounds.Min.Y + lineH)
		if d := above - below; d < -1 || d > 1 {
			t.Errorf("%s: the row reacts in %d..%d (%dpx) but its text has %dpx above and %dpx below: the hover and selection fill covers only the top of the row", name, top, bottom, bottom-top, above, below)
		}
	}
	row := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	id := flowByPath(t, rig.s, "/checkout").ID
	top, bottom := rig.hoverRange(60, row.bounds.Min.Y-20, row.bounds.Min.Y+40, func() bool { w := rig.s.rowLive[id]; return w != nil && w.Click.Hovered() })
	check("History", row, top, bottom)

	rig.s.View = ViewWebSockets
	rig.frames(2)
	msg := mustLabel(t, rig.labels(), `{"frame":1}`)
	mid := rig.s.Proxy.WS.Snapshot()[1].ID
	top, bottom = rig.hoverRange(60, msg.bounds.Min.Y-20, msg.bounds.Min.Y+40, func() bool { w := rig.s.wsRowLive[mid]; return w != nil && w.Click.Hovered() })
	check("WebSockets", msg, top, bottom)
}

func queueTab(r *input.Router) {
	press := key.Event{Name: key.NameTab, State: key.Press}
	r.WakeupTime()
	r.Queue(input.SystemEvent{Event: press})
	if _, handled := r.WakeupTime(); !handled {
		r.MoveFocus(key.FocusForward)
	}
}

func TestP4H22_TabTypesATabInTheHeldMessageEditor(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.s.Proxy.Manual.SetOn(true)
	t.Cleanup(func() { rig.s.Proxy.Manual.SetOn(false) })
	go rig.s.Proxy.Manual.Hold(&Held{Kind: HeldRequest, Method: "POST", URL: "https://x/a", Raw: []byte("POST /a HTTP/1.1\r\nHost: x\r\n\r\nbody")})
	waitQueue(t, rig.s.Proxy.Manual, 1)
	rig.s.View = ViewIntercept
	rig.frames(3)
	if rig.s.HeldEditorFor == 0 {
		t.Fatal("precondition: the held message is not in the editor")
	}
	rig.focus(&rig.s.HeldEditor)
	if !rig.gtx().Focused(&rig.s.HeldEditor) {
		t.Fatal("precondition: the editor did not take the focus")
	}
	n := rig.s.HeldEditor.Len()
	rig.s.HeldEditor.SetCaret(n, n)
	queueTab(&rig.r)
	rig.frames(2)
	if got := rig.s.HeldEditor.Text(); !strings.HasSuffix(got, "body\t") {
		t.Errorf("Tab in the held-message editor typed nothing: %q", got)
	}
	if !rig.gtx().Focused(&rig.s.HeldEditor) {
		t.Error("Tab moved the focus out of the held-message editor")
	}
}

func TestP4N4_MenusDoNotSurviveAViewSwitch(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	rig.s.CtxOpen = true
	rig.s.CtxFlowID = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)
	mustLabel(t, rig.labels(), "Copy as curl")
	rig.s.SegWS.Click()
	rig.frames(2)
	if rig.s.View != ViewWebSockets {
		t.Fatal("precondition: view did not switch")
	}
	if _, ok := findLabel(rig.labels(), "Copy as curl"); ok || rig.s.CtxOpen {
		t.Error("the History row menu is still open over the WebSockets view")
	}

	rig.s.WSCtxOpen = true
	rig.s.WSCtxID = rig.s.Proxy.WS.Snapshot()[0].ID
	rig.frames(2)
	mustLabel(t, rig.labels(), "Copy message")
	rig.s.SegHistory.Click()
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), "Copy message"); ok || rig.s.WSCtxOpen {
		t.Error("the WebSocket row menu is still open over the History view")
	}

	rig.s.CtxOpen = true
	rig.s.ClearConfirmOpen = true
	rig.frames(1)
	rig.s.SetSectionVisible(false)
	rig.s.SetSectionVisible(true)
	rig.frames(2)
	if rig.s.CtxOpen {
		t.Error("the row menu is still open after the Proxy section was left and re-entered")
	}
	if rig.s.ClearConfirmOpen {
		t.Error("the \"Clear N flows?\" confirmation is still open after the Proxy section was left and re-entered")
	}
}

func TestP4N5_HistoryHeaderSortsFromItsWholeHeight(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	hdr := mustLabel(t, rig.labels(), "Method")
	first := mustLabel(t, rig.labels(), "GET")
	id := flowByPath(t, rig.s, "/v1/users?page=2&sort=name").ID
	rowTop, _ := rig.hoverRange(60, hdr.bounds.Min.Y, first.bounds.Min.Y+10, func() bool { w := rig.s.rowLive[id]; return w != nil && w.Click.Hovered() })
	if rowTop < 0 {
		t.Fatal("first row not found")
	}
	x := float32(hdr.bounds.Min.X + 10)
	top, bottom := rig.hoverRange(x, hdr.bounds.Min.Y-20, rowTop+4, func() bool { return rig.s.SortClicks[1].Hovered() })
	if top < 0 {
		t.Fatal("the Method column title is not hoverable")
	}
	if bottom != rowTop-1 {
		t.Errorf("the sortable column title reacts in %d..%d but the header ends at %d: its lower part is dead", top, bottom, rowTop-1)
	}
	lineH := labelLineHeight(rig, 10)
	above := hdr.bounds.Min.Y - top
	below := bottom - (hdr.bounds.Min.Y + lineH)
	if d := above - below; d < -2 || d > 2 {
		t.Errorf("the column title has %dpx of its click area above and %dpx below: the click area is shifted off the header strip", above, below)
	}
	rig.click(x, float32(top+1))
	if rig.s.SortColumn != "Method" {
		t.Errorf("a click at the top edge of the \"Method\" title did not sort (sorted by %q)", rig.s.SortColumn)
	}
	rig.move(x, float32(bottom-1))
	rig.frame()
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("cursor %v at the bottom edge of a sortable column title, want the hand", got)
	}
	rig.click(x, float32(bottom-1))
	if rig.s.SortAsc {
		t.Error("a click at the bottom edge of the sorted column title did not flip the order")
	}
}

func TestP4N6_FilterClearButtonIsAFullHeightTarget(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	hint := mustLabel(t, rig.labels(), "filter flows…")
	right := hint.bounds.Max.X + 6
	rig.s.Filter.SetText("api")
	rig.frames(2)
	x, y := float32(right-3), float32(hint.bounds.Min.Y-3)
	rig.move(x, y)
	rig.frames(1)
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("cursor %v in the corner of the filter box next to its clear button, want the hand", got)
	}
	rig.click(x, y)
	if got := rig.s.Filter.Text(); got != "" {
		t.Errorf("a click 3px from the right edge of the filter box did not clear it (%q): the clear button is a 14dp target", got)
	}
}
