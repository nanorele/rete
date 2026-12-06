package flow

import (
	"image"
	"image/color"
	"strconv"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/collections"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
)

func (rig *canvasRig) frameAt(m unit.Metric) {
	if rig.th == nil {
		rig.frame()
	}
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      m,
		Constraints: layout.Exact(rig.sz),
		Source:      rig.r.Source(),
		Now:         time.Now(),
	}
	rig.ed.Layout(gtx, rig.th, rig.host)
	rig.r.Frame(gtx.Ops)
}

func (rig *canvasRig) hover(pt f32.Point) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	rig.frame()
	rig.frame()
}

func rectCenter(r image.Rectangle) f32.Point {
	return f32.Pt(float32(r.Min.X+r.Dx()/2), float32(r.Min.Y+r.Dy()/2))
}

func nodeMid(ed *Editor, n *Node) f32.Point {
	sp, w, h := ed.nodeScreenRect(n)
	return f32.Pt(sp.X+w/2, sp.Y+h/2)
}

func manyEnvs(n int) func() []EnvOption {
	return func() []EnvOption {
		out := []EnvOption{{ID: "", Name: "Active environment"}}
		for i := 0; i < n; i++ {
			out = append(out, EnvOption{ID: "e" + strconv.Itoa(i), Name: "Env " + strconv.Itoa(i)})
		}
		return out
	}
}

func saveBlocks(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if err := SaveBlock(scenarioDTO{ID: "blk-" + strconv.Itoa(i), Name: "Block " + strconv.Itoa(i), Nodes: []nodeDTO{{Kind: int(KindDelay)}}}); err != nil {
			t.Fatal(err)
		}
	}
}

func drawnEdgePoint(ed *Editor, e *Edge, t float32) f32.Point {
	from := ed.Scenario.NodeByID(e.From)
	to := ed.Scenario.NodeByID(e.To)
	w0, w1, o0, o1 := ed.edgeGeom(e, from, to)
	p0 := ed.toScreen(w0)
	p1 := ed.toScreen(w1)
	c0, c1 := ed.edgeControlsDir(p0, p1, o0, o1)
	base, _ := ed.arrowTip(p1, o1)
	return bezierAt(p0, c0, c1, base, t)
}

func TestF4ArrowHitFollowsPaintedShape(t *testing.T) {
	ed := newBlankEditor()
	ed.zoom = 2.85
	a := addNodeTo(ed, KindDelay, 0, 100)
	b := addNodeTo(ed, KindDelay, 200, 100)
	e := connect(ed, a, b)
	tip := ed.toScreen(ed.inPort(b))
	ah := 14 * ed.zoom
	wing := tip.Add(f32.Pt(-ah*0.9, ah*0.45))
	if got := ed.edgeAt(wing); got != e {
		t.Errorf("285%%: a point on the painted arrow head (%v, tip %v) must hit the arrow", wing, tip)
	}
	if got := ed.edgeAt(tip.Add(f32.Pt(-ah*0.5, ah))); got != nil {
		t.Errorf("285%%: a point well outside the arrow head must not hit the arrow")
	}

	for _, zoom := range []float32{0.32, 0.6, 1, 2, 2.85} {
		ed = newBlankEditor()
		ed.zoom = zoom
		a = addNodeTo(ed, KindDelay, 0, 100)
		b = addNodeTo(ed, KindDelay, 1500, 900)
		e = connect(ed, a, b)
		half := 1.5 * zoom
		for at := float32(0.04); at < 0.97; at += 0.031 {
			p := drawnEdgePoint(ed, e, at)
			q := drawnEdgePoint(ed, e, at+0.002)
			d := dist(p, q)
			if d == 0 {
				continue
			}
			nrm := f32.Pt(-(q.Y-p.Y)/d, (q.X-p.X)/d)
			for _, side := range []float32{-1, 1} {
				pt := p.Add(f32.Pt(nrm.X*half*side, nrm.Y*half*side))
				if got := ed.edgeAt(pt); got != e {
					t.Errorf("zoom %.2f, t=%.2f: the edge of the painted stroke must hit the arrow", zoom, at)
				}
			}
		}
		mid := drawnEdgePoint(ed, e, 0.5)
		q := drawnEdgePoint(ed, e, 0.502)
		d := dist(mid, q)
		nrm := f32.Pt(-(q.Y-mid.Y)/d, (q.X-mid.X)/d)
		tol := ed.edgeTol(false)
		stroke := 2 * zoom
		if tol < stroke/2+3.9 {
			t.Errorf("zoom %.2f: tolerance %.1f is thinner than the stroke (%.1f) plus 4dp", zoom, tol, stroke)
		}
		if tol > 8.5 {
			t.Errorf("zoom %.2f: tolerance %.1f must not exceed 8.4dp", zoom, tol)
		}
		far := mid.Add(f32.Pt(nrm.X*(tol+1.5), nrm.Y*(tol+1.5)))
		if got := ed.edgeAt(far); got != nil {
			t.Errorf("zoom %.2f: a point %.1fpx from the line must not select the arrow", zoom, tol+1.5)
		}
	}

	ed = newBlankEditor()
	ed.zoom = 0.32
	a = addNodeTo(ed, KindDelay, 0, 100)
	b = addNodeTo(ed, KindDelay, 1200, 100)
	e = connect(ed, a, b)
	mid := edgePoint(ed, e, 0.5)
	if got := ed.edgeAt(mid.Add(f32.Pt(0, 7.5))); got != nil {
		t.Errorf("32%%: a point 7.5px away from a 1px line must not select the arrow")
	}
	if got := ed.edgeAt(mid.Add(f32.Pt(0, 4))); got != e {
		t.Errorf("32%%: a point 4px away from the line must still select the arrow")
	}
}

func TestF4ConditionPillClickableOverWholeRect(t *testing.T) {
	for _, zoom := range []float32{0.32, 1, 2.6} {
		rig := newCanvasRig(t)
		ed := rig.ed
		ed.zoom = zoom
		a := addNodeTo(ed, KindDelay, 10/zoom, 60/zoom)
		b := addNodeTo(ed, KindDelay, 10/zoom, 420/zoom)
		e := connect(ed, a, b)
		e.FromSide, e.ToSide = SideBottom, SideTop
		e.Cond = CondStatus
		e.ValueEd.SetText("200")
		rig.frame()
		rig.frame()
		if e.pill.Empty() {
			t.Fatalf("zoom %.2f: setup: the condition label was not drawn", zoom)
		}
		if !e.pillTxt.In(e.pill) {
			t.Errorf("zoom %.2f: label text %v crosses its pill %v", zoom, e.pillTxt, e.pill)
		}
		for _, c := range []image.Point{
			e.pill.Min.Add(image.Pt(1, 1)),
			image.Pt(e.pill.Max.X-2, e.pill.Min.Y+1),
			image.Pt(e.pill.Min.X+1, e.pill.Max.Y-2),
			e.pill.Max.Sub(image.Pt(2, 2)),
		} {
			pt := f32.Pt(float32(c.X), float32(c.Y))
			if got, at := ed.edgeHit(pt); got != e || at != 0.5 {
				t.Errorf("zoom %.2f: pill corner %v of %v must hit the arrow as its middle", zoom, c, e.pill)
			}
		}
		corner := e.pill.Max.Sub(image.Pt(2, 2))
		ed.onPress(press(f32.Pt(float32(corner.X), float32(corner.Y))))
		if ed.selEdgeID != e.ID || ed.grabPending != nil {
			t.Errorf("zoom %.2f: a press on the pill must select the arrow without arming a detach", zoom)
		}
		ed.onRelease(f32.Pt(float32(corner.X), float32(corner.Y)))
	}
}

func TestF4ArrowAndPortCursors(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindDelay, 20, 120)
	b := addNodeTo(ed, KindDelay, 340, 360)
	e := connect(ed, a, b)
	rig.frame()
	rig.hover(edgePoint(ed, e, 0.5))
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("the middle of an arrow is clickable and must show the hand, got %v", got)
	}
	if !ed.endHandle.Empty() {
		t.Errorf("no end handle while the pointer is over the middle of an arrow, got %v", ed.endHandle)
	}
	rig.hover(drawnEdgePoint(ed, e, 0.88))
	if got := rig.r.Cursor(); got != pointer.CursorGrab {
		t.Errorf("the end zone of an arrow detaches on drag and must show the grab cursor, got %v", got)
	}
	tip := ed.toScreen(ed.inPort(b))
	if c := rectCenter(ed.endHandle); ed.endHandle.Empty() || dist(c, tip) > 1.5 {
		t.Errorf("the hovered end zone must draw a handle on the arrow tip %v, got %v", tip, ed.endHandle)
	}
	rig.hover(drawnEdgePoint(ed, e, 0.12))
	src := ed.toScreen(ed.portPos(a, SideRight))
	if c := rectCenter(ed.endHandle); ed.endHandle.Empty() || dist(c, src) > 1.5 {
		t.Errorf("the hovered start zone must draw a handle on the arrow start %v, got %v", src, ed.endHandle)
	}
	if got := rig.r.Cursor(); got != pointer.CursorGrab {
		t.Errorf("the start zone of an arrow must show the grab cursor, got %v", got)
	}
	rig.hover(f32.Pt(300, 40))
	if !ed.endHandle.Empty() {
		t.Error("the handle must go away with the pointer")
	}
	if got := rig.r.Cursor(); got != pointer.CursorDefault {
		t.Errorf("empty canvas must show the default cursor, got %v", got)
	}

	rig.hover(ed.toScreen(ed.portPos(b, SideRight)))
	if got := rig.r.Cursor(); got != pointer.CursorCrosshair {
		t.Errorf("a free port that starts a connection must show the crosshair, got %v", got)
	}
	rig.hover(ed.toScreen(ed.inPort(b)))
	if got := rig.r.Cursor(); got != pointer.CursorGrab {
		t.Errorf("an occupied port re-plugs its arrow and must show the grab cursor, got %v", got)
	}
	rig.hover(ed.toScreen(ed.portPos(a, SideBottom)))
	if got := rig.r.Cursor(); got == pointer.CursorCrosshair || got == pointer.CursorGrab {
		t.Errorf("a free port of a node that already has its outgoing arrow starts nothing, got %v", got)
	}

	cond := addNodeTo(ed, KindCondition, 20, 400)
	rig.frame()
	rig.hover(ed.toScreen(ed.outPort(cond)))
	if got := rig.r.Cursor(); got != pointer.CursorCrosshair {
		t.Errorf("the + slot of a condition must show the crosshair, got %v", got)
	}

	pt := drawnEdgePoint(ed, e, 0.88)
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: pt, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
	)
	rig.frame()
	if ed.grabPending != e || ed.endHandle.Empty() {
		t.Error("a press on the end zone must keep the handle while the detach is armed")
	}
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: pt, Source: pointer.Mouse})
	rig.frame()
	if len(ed.Scenario.Edges) != 1 {
		t.Error("a click on the end zone must keep the arrow")
	}
}

func TestF4WheelOverCoveredBodyZooms(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindRequest, 150, 100)
	long := ""
	for i := 0; i < 40; i++ {
		long += "line " + strconv.Itoa(i) + "\n"
	}
	a.BodyEd.SetText(long)
	rig.frame()
	rig.frame()
	box, _ := ed.bodyBoxRect(a)
	pt := rectCenter(box)
	scroll := func() {
		rig.hover(pt)
		rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, 120)})
		rig.frame()
		rig.frame()
	}
	scroll()
	if ed.zoom != 1 {
		t.Fatalf("the wheel over a visible scrollable body must scroll the text, not zoom (zoom %.2f)", ed.zoom)
	}
	if a.canvasEd.GetScrollY() == 0 {
		t.Fatal("setup: the visible body did not scroll")
	}
	cover := addNodeTo(ed, KindDelay, pt.X-80, pt.Y-28)
	rig.frame()
	sp, nw, nh := ed.nodeScreenRect(cover)
	if pt.X < sp.X+20 || pt.X > sp.X+nw-20 || pt.Y < sp.Y+16 || pt.Y > sp.Y+nh-16 {
		t.Fatalf("setup: %v must lie well inside the covering node", pt)
	}
	before := a.bodyTopFrac
	scroll()
	if ed.zoom == 1 {
		t.Error("the wheel over a node that covers a scrollable body must zoom the canvas")
	}
	if a.bodyTopFrac != before {
		t.Errorf("a covered body must not scroll, top fraction %.4f -> %.4f", before, a.bodyTopFrac)
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	b := addNodeTo(ed, KindRequest, 0, -46)
	b.BodyEd.SetText(long)
	rig.frame()
	rig.frame()
	pt = rectCenter(ed.fitBadge)
	if !ed.inBodyText(b, image.Pt(int(pt.X), int(pt.Y))) {
		t.Fatalf("setup: the badge centre %v must lie over the body text", pt)
	}
	rig.hover(pt)
	rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, 120)})
	rig.frame()
	rig.frame()
	if ed.zoom == 1 {
		t.Error("the wheel over the fit-view badge must zoom even when a scrollable body lies under the badge")
	}
}

func TestF4EnvMenuRowsClickableBesideThumb(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.host.EnvOptions = manyEnvs(40)
	n := addNodeTo(ed, KindRequest, 100, 60)
	n.EnvID = "e0"
	rig.frame()
	rig.frame()
	open := func() image.Rectangle {
		ed.envMenuNodeID = n.ID
		rig.frame()
		rig.frame()
		if ed.envMenuRect.Empty() {
			t.Fatal("setup: the env menu is not open")
		}
		return ed.envMenuRect
	}
	m := open()
	if m.Max.Y > ed.canvasSize.Y || m.Min.Y < 0 {
		t.Fatalf("setup: the menu %v must fit the canvas", m)
	}
	if !ed.envMenuList.Position.BeforeEnd {
		t.Fatal("setup: the menu must scroll")
	}
	rig.click(f32.Pt(float32(m.Max.X-3), float32(m.Max.Y-18)))
	rig.frame()
	if n.EnvID == "e0" {
		t.Errorf("a click 3px from the right edge of a menu row, away from the scrollbar thumb, must pick that row")
	}
	if ed.envMenuNodeID != "" {
		t.Error("picking a row must close the menu")
	}

	n.EnvID = "e0"
	m = open()
	thumb := f32.Pt(float32(m.Max.X-5), float32(m.Min.Y+20))
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: thumb, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: thumb, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
	)
	rig.frame()
	for i := 1; i <= 4; i++ {
		rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: thumb.Add(f32.Pt(0, float32(30*i))), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
		rig.frame()
	}
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: thumb.Add(f32.Pt(0, 120)), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	if ed.envMenuList.Position.First == 0 {
		t.Error("dragging the scrollbar thumb must scroll the menu")
	}
	if n.EnvID != "e0" || ed.envMenuNodeID == "" {
		t.Error("a thumb drag must not pick a row or close the menu")
	}
}

func TestF4PanelEnvMenuMinWidth(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.host.EnvOptions = manyEnvs(3)
	n := addNodeTo(ed, KindRequest, 100, 100)
	ed.selectOnly(n.ID)
	ed.mode = modeProps
	for _, w := range []int{56, 120, 300} {
		ed.panelW = w
		ed.envDropOpen = false
		rig.frame()
		ed.envDropOpen = true
		rig.frame()
		rig.frame()
		m := ed.envDropMenu
		if m.Empty() {
			t.Fatalf("panel %ddp: setup: the dropdown menu is not open", w)
		}
		if m.Dx() < 168 {
			t.Errorf("panel %ddp: the env menu is %dpx wide, want at least 168", w, m.Dx())
		}
		if m.Dx() > rig.sz.X-18 {
			t.Errorf("panel %ddp: the env menu (%dpx) must stay inside the window", w, m.Dx())
		}
		if w < 168 && m.Min.X >= 0 {
			t.Errorf("panel %ddp: a menu wider than its dropdown must grow to the left (into the window), got x %d..%d", w, m.Min.X, m.Max.X)
		}
		if w == 300 && m.Min.X != 0 {
			t.Errorf("panel %ddp: a menu that fits its dropdown stays left-aligned, got x=%d", w, m.Min.X)
		}
	}
}

func TestF4BlockDeleteAsksConfirm(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	if err := SaveBlock(scenarioDTO{ID: "blk-a", Name: "Login flow", Nodes: []nodeDTO{{Kind: int(KindDelay)}}}); err != nil {
		t.Fatal(err)
	}
	var title, detail string
	var do func()
	ed.ConfirmDelete = func(tt, dd string, fn func()) { title, detail, do = tt, dd, fn }
	rig.frame()
	ed.customMenuOpen = true
	rig.frame()
	rig.frame()
	if !ed.customMenuOpen || len(ed.customRows) != 1 {
		t.Fatal("setup: the block menu must be open")
	}
	ed.blockRow("blk-a").del.Click()
	rig.frame()
	rig.frame()
	if do == nil {
		t.Fatal("the X of a block row must ask for confirmation through ConfirmDelete")
	}
	if title != `Delete block "Login flow"?` || detail != "This cannot be undone." {
		t.Errorf("confirm text = %q / %q", title, detail)
	}
	if len(ListBlocks()) != 1 {
		t.Fatal("the block must survive until the dialog is confirmed")
	}
	if ed.customMenuOpen {
		t.Error("the block menu must close when the confirmation opens")
	}
	do()
	if len(ListBlocks()) != 0 {
		t.Error("confirming must delete the block")
	}

	ed.ConfirmDelete = nil
	if err := SaveBlock(scenarioDTO{ID: "blk-b", Name: "B", Nodes: []nodeDTO{{Kind: int(KindDelay)}}}); err != nil {
		t.Fatal(err)
	}
	rig.frame()
	ed.blockRow("blk-b").del.Click()
	rig.frame()
	if len(ListBlocks()) != 0 {
		t.Error("without a ConfirmDelete hook the X deletes at once")
	}
}

func TestF4BlockMenuFitsCanvasAndScrolls(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	saveBlocks(t, 40)
	rig.frame()
	ed.customMenuOpen = true
	rig.frame()
	rig.frame()
	if ed.customPopup.Empty() {
		t.Fatal("setup: the menu is not open")
	}
	if ed.customPopup.Min.Y < 0 || ed.customPopup.Max.Y > ed.customRect.Min.Y {
		t.Errorf("the block menu must fit between the canvas top and its button (y < %d), got %v", ed.customRect.Min.Y, ed.customPopup)
	}
	if len(ed.customRows) != 40 || ed.customRows[0].Empty() || !ed.customRows[39].Empty() {
		t.Fatalf("rows are tracked per block and only visible ones have a rect, first %v last %v", ed.customRows[0], ed.customRows[39])
	}
	pt := rectCenter(ed.customPopup)
	if p := ed.probeAt(pt); p.kind != probeChrome {
		t.Errorf("the open block menu covers the canvas under it, probe kind %v", p.kind)
	}
	rig.hover(pt)
	for i := 0; i < 30; i++ {
		rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, 200)})
		rig.frame()
	}
	rig.frame()
	if ed.customRows[39].Empty() {
		t.Fatalf("the wheel must scroll the block menu to its last row (first visible %d)", ed.customList.Position.First)
	}
	if ed.zoom != 1 {
		t.Error("scrolling the menu must not zoom the canvas")
	}
	before := len(ed.Scenario.Nodes)
	rig.timedClick(rectCenter(ed.customRows[39]))
	if len(ed.Scenario.Nodes) != before+1 {
		t.Errorf("a click on the last row after scrolling must insert that block, nodes %d -> %d", before, len(ed.Scenario.Nodes))
	}
}

func TestF4ConditionSlotsNeverOverlap(t *testing.T) {
	for _, zoom := range []float32{0.32, 0.5, 1, 2.85} {
		for arrows := 0; arrows <= 9; arrows++ {
			ed := newBlankEditor()
			ed.zoom = zoom
			cond := addNodeTo(ed, KindCondition, 100, 100)
			var edges []*Edge
			for i := 0; i < arrows; i++ {
				edges = append(edges, connect(ed, cond, addNodeTo(ed, KindDelay, 900, float32(100*i))))
			}
			drawn := ed.condDotR(cond)
			if drawn < 1 {
				t.Errorf("zoom %.2f, %d arrows: drawn dot radius %.2f", zoom, arrows, drawn)
			}
			total := ed.outSlots(cond)
			sp, _, nh := ed.nodeScreenRect(cond)
			for s := 0; s < total; s++ {
				p := ed.toScreen(ed.outPortAt(cond, s))
				if p.Y-drawn < sp.Y-0.01 || p.Y+drawn > sp.Y+nh+0.01 {
					t.Errorf("zoom %.2f, %d arrows: slot %d at y=%.1f leaves the node side %.1f..%.1f", zoom, arrows, s, p.Y, sp.Y, sp.Y+nh)
				}
				if s+1 < total {
					if d := dist(p, ed.toScreen(ed.outPortAt(cond, s+1))); d < 2*drawn {
						t.Errorf("zoom %.2f, %d arrows: slots %d and %d are %.1fpx apart, their dots (radius %.1f) overlap", zoom, arrows, s, s+1, d, drawn)
					}
				}
			}
			if hit := ed.condSlotHit(cond); hit < drawn {
				t.Errorf("zoom %.2f, %d arrows: slot hit radius %.1f is smaller than the drawn dot %.1f", zoom, arrows, hit, drawn)
			}
			for i, e := range edges {
				ed.onPress(press(ed.toScreen(ed.outPortAt(cond, i))))
				if ed.grabPending != e {
					t.Errorf("zoom %.2f, %d arrows: a press on slot %d must arm its own arrow", zoom, arrows, i)
				}
				ed.onRelease(ed.toScreen(ed.outPortAt(cond, i)))
			}
			ed.onPress(press(ed.toScreen(ed.outPort(cond))))
			if ed.connectFromID != cond.ID {
				t.Errorf("zoom %.2f, %d arrows: a press on the + slot must start a connection", zoom, arrows)
			}
			ed.onCancel()
		}
	}

	ed := newBlankEditor()
	cond := addNodeTo(ed, KindCondition, 100, 100)
	connect(ed, cond, addNodeTo(ed, KindDelay, 500, 0))
	connect(ed, cond, addNodeTo(ed, KindDelay, 500, 200))
	if _, h := ed.nodeWH(cond); h != ed.nodeH {
		t.Errorf("a condition with two arrows keeps the default height, got %.0f", h)
	}
	if p := ed.outPortAt(cond, 1); p.Y != cond.Y+ed.nodeH*2/4 {
		t.Errorf("slots of a small condition stay where saved scenarios had them, slot 1 y=%.1f", p.Y)
	}
	for i := 0; i < 4; i++ {
		connect(ed, cond, addNodeTo(ed, KindDelay, 900, float32(100*i)))
	}
	_, h := ed.nodeWH(cond)
	if h <= ed.nodeH {
		t.Fatalf("a condition with six arrows must grow, height %.0f", h)
	}
	if p := ed.portPos(cond, SideBottom); p.Y != cond.Y+h {
		t.Errorf("the bottom port follows the grown node, y=%.0f want %.0f", p.Y, cond.Y+h)
	}
	sp, nw, nh := ed.nodeScreenRect(cond)
	ed.onPress(press(f32.Pt(sp.X+nw/3, sp.Y+nh)))
	if ed.resizeNodeID != cond.ID {
		t.Fatal("setup: the bottom border must start a resize")
	}
	ed.onDrag(f32.Pt(sp.X+nw/3, sp.Y+10))
	ed.onRelease(f32.Pt(sp.X+nw/3, sp.Y+10))
	if _, got := ed.nodeWH(cond); got < h {
		t.Errorf("a resize must not shrink a condition below what its slots need, height %.0f < %.0f", got, h)
	}
}

func TestF4ConnectDragHighlightsDropPort(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindDelay, 60, 100)
	b := addNodeTo(ed, KindDelay, 400, 300)
	c := addNodeTo(ed, KindCondition, 400, 500)
	start := ed.toScreen(ed.portPos(a, SideRight))
	ed.onPress(press(start))
	if ed.connectFromID != a.ID {
		t.Fatal("setup: the press must start a connection")
	}
	sp, nw, _ := ed.nodeScreenRect(b)
	over := f32.Pt(sp.X+nw/2+10, sp.Y+6)
	ed.onDrag(over)
	ed.refreshHoverNode()
	if ed.dropNodeID != b.ID || ed.dropSide != SideTop {
		t.Fatalf("dragging over the top of a node must mark its top port as the drop target, got %q/%q", ed.dropNodeID, ed.dropSide)
	}
	if !ed.showPorts(b) {
		t.Error("the ports of the drop target must be shown")
	}
	ed.onDrag(f32.Pt(sp.X+4, sp.Y+30))
	ed.refreshHoverNode()
	if ed.dropNodeID != b.ID || ed.dropSide != SideLeft {
		t.Errorf("the marked port must follow the pointer, got %q/%q", ed.dropNodeID, ed.dropSide)
	}
	ed.onDrag(f32.Pt(300, 20))
	ed.refreshHoverNode()
	if ed.dropNodeID != "" {
		t.Errorf("no target over empty canvas, got %q", ed.dropNodeID)
	}
	ed.onDrag(over)
	ed.onRelease(over)
	ed.refreshHoverNode()
	if len(ed.Scenario.Edges) != 1 || ed.Scenario.Edges[0].ToSide != SideTop {
		t.Fatalf("the release must attach to the marked port, edges %d", len(ed.Scenario.Edges))
	}
	if ed.dropNodeID != "" {
		t.Error("the mark must go away with the drag")
	}

	e := ed.Scenario.Edges[0]
	grab := drawnEdgePoint(ed, e, 0.1)
	ed.onPress(press(grab))
	onCond := nodeMid(ed, c)
	ed.onDrag(onCond)
	ed.refreshHoverNode()
	if ed.reconnectEdge != e || ed.connectToID != b.ID {
		t.Fatal("setup: dragging the start zone must detach the arrow's start")
	}
	if ed.dropNodeID != c.ID || ed.dropSide != SideRight {
		t.Errorf("re-plugging an arrow start onto a condition marks its + slot, got %q/%q", ed.dropNodeID, ed.dropSide)
	}
	ed.onRelease(onCond)
	if len(ed.Scenario.Edges) != 1 || ed.Scenario.Edges[0].From != c.ID {
		t.Fatalf("the release must re-plug the arrow start onto the condition")
	}

	ed.onPress(press(ed.toScreen(ed.outPort(c))))
	ed.onDrag(nodeMid(ed, b))
	ed.refreshHoverNode()
	if ed.connectFromID != c.ID {
		t.Fatal("setup: the + slot must start a connection")
	}
	if ed.dropNodeID != "" {
		t.Errorf("a drop that would be rejected (the arrow already exists) must not be marked, got %q", ed.dropNodeID)
	}
	ed.onCancel()
}

func TestF4TextFitsPillsAtDisplayScales(t *testing.T) {
	metrics := []unit.Metric{
		{PxPerDp: 1, PxPerSp: 1},
		{PxPerDp: 1.5, PxPerSp: 1.5},
		{PxPerDp: 2, PxPerSp: 2},
		{PxPerDp: 1, PxPerSp: 2},
		{PxPerDp: 1.5, PxPerSp: 2.4},
		{PxPerDp: 2, PxPerSp: 1.5},
	}
	for _, m := range metrics {
		for _, zoom := range []float32{0.32, 1, 2.2} {
			rig := newCanvasRig(t)
			ed := rig.ed
			rig.host.EnvOptions = manyEnvs(2)
			ed.zoom = zoom
			n := addNodeTo(ed, KindRequest, 20/zoom, 120/zoom)
			n.EnvID = "e0"
			o := addNodeTo(ed, KindDelay, 20/zoom, 460/zoom)
			e := connect(ed, n, o)
			e.FromSide, e.ToSide = SideBottom, SideTop
			e.Cond = CondStatus
			e.ValueEd.SetText("200")
			rig.frameAt(m)
			rig.frameAt(m)
			c0, c1 := ed.envChipRect(n)
			pill := image.Rect(int(c0.X), int(c0.Y), int(c0.X)+n.chipW, int(c1.Y))
			if n.chipTxt.Empty() || !n.chipTxt.In(pill) {
				t.Errorf("metric %+v zoom %.2f: env chip text %v crosses its pill %v", m, zoom, n.chipTxt, pill)
			}
			if !ed.chipHit(n, f32.Pt(c0.X+1, c0.Y+1)) || !ed.chipHit(n, f32.Pt(c0.X+float32(n.chipW)-1, c1.Y-1)) {
				t.Errorf("metric %+v zoom %.2f: the chip must be clickable over its whole painted pill %v", m, zoom, pill)
			}
			sp, _, _ := ed.nodeScreenRect(n)
			if gap := sp.Y - c1.Y; gap < 3.9*m.PxPerDp*zoom || gap > 4.1*m.PxPerDp*zoom {
				t.Errorf("metric %+v zoom %.2f: the chip floats %.1fpx above its node, want 4dp at this zoom", m, zoom, gap)
			}
			if e.pill.Empty() || !e.pillTxt.In(e.pill) {
				t.Errorf("metric %+v zoom %.2f: condition label text %v crosses its pill %v", m, zoom, e.pillTxt, e.pill)
			}
			field, inner, ok := ed.bodyFieldRect(n)
			if !ok {
				t.Fatalf("metric %+v zoom %.2f: no body field", m, zoom)
			}
			want := int(4 * m.PxPerDp * zoom)
			if want < 1 {
				want = 1
			}
			if got := inner.Min.X - field.Min.X; got != want {
				t.Errorf("metric %+v zoom %.2f: body text inset %dpx, want %d (4dp)", m, zoom, got, want)
			}
		}
	}
}

func TestF4CanvasTextScaleIsCapped(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frameAt(unit.Metric{PxPerDp: 1, PxPerSp: 1})
	if got := ed.csp(10); got != 10 {
		t.Errorf("at the default text size canvas text is unchanged, 10sp -> %v", got)
	}
	rig.frameAt(unit.Metric{PxPerDp: 1, PxPerSp: 0.8})
	if got := ed.csp(10); got != 10 {
		t.Errorf("a smaller UI text size still shrinks canvas text, 10sp -> %v", got)
	}
	m := unit.Metric{PxPerDp: 2, PxPerSp: 4}
	rig.frameAt(m)
	if px := float32(ed.csp(10)) * m.PxPerSp; px < 22.9 || px > 23.1 {
		t.Errorf("canvas text must stop growing at %.2fx of the dp scale: 10sp renders at %.1fpx, want 23", canvasSpMax, px)
	}
}

func TestF4ShapeRadii(t *testing.T) {
	if got := pillRadius(4, image.Rect(0, 0, 40, 5)); got != 2 {
		t.Errorf("a 5px tall pill must clamp its 4px radius to 2, got %d", got)
	}
	if got := pillRadius(4, image.Rect(0, 0, 40, 18)); got != 4 {
		t.Errorf("a tall pill keeps its radius, got %d", got)
	}
	if got := pillRadius(4, image.Rect(0, 0, 3, 18)); got != 1 {
		t.Errorf("a narrow pill clamps to half its width, got %d", got)
	}
	sh := loopHeaderShape(image.Rect(10, 10, 200, 66), 6)
	if sh.NW != 6 || sh.NE != 6 || sh.SW != 0 || sh.SE != 0 {
		t.Errorf("the loop header is rounded on top only, got %+v", sh)
	}
}

func TestF4HoverRespectsCover(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindRequest, 200, 200)
	a.URLEd.SetText("http://{{missing}}/x")
	rig.frame()
	rig.frame()
	if a.warnRect.Empty() {
		t.Fatal("setup: no warning icon")
	}
	wp := rectCenter(a.warnRect)
	rig.hover(wp)
	if ed.warnTipNode != a.ID {
		t.Fatal("setup: the visible warning icon must open its tooltip")
	}
	cover := addNodeTo(ed, KindNote, wp.X-100, wp.Y-30)
	rig.frame()
	rig.hover(wp)
	if ed.warnTipNode != "" {
		t.Errorf("the warning tooltip must not open for an icon hidden under node %q", cover.DisplayName())
	}
	if ed.hoverNodeID == a.ID {
		t.Error("ports must not appear for a node whose hovered part is hidden under a note")
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	rig.frame()
	under := addNodeTo(ed, KindDelay, 0, 0)
	rig.frame()
	rig.hover(f32.Pt(120, 44))
	if ed.hoverNodeID != under.ID {
		t.Fatal("setup: the uncovered part of the node must show its ports")
	}
	rig.hover(rectCenter(ed.fitBadge))
	if ed.hoverNodeID == under.ID {
		t.Error("ports must not appear for a node under the fit-view badge")
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	rig.frame()
	btn := ed.paletteRects[0]
	low := addNodeTo(ed, KindDelay, float32(btn.Max.X)-ed.nodeW, float32(btn.Min.Y)-20)
	rig.frame()
	rig.frame()
	pb := f32.Pt(float32(btn.Max.X-2), float32(btn.Min.Y+btn.Dy()/2))
	if _, re := ed.resizeEdgeHit(low, pb); !re {
		t.Fatalf("setup: %v must be on the node's right border", pb)
	}
	rig.hover(pb)
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("a palette button over a node border must show its own hand, got %v", got)
	}
	if ed.hoverNodeID != "" || ed.hover.kind != probeChrome {
		t.Errorf("nothing of a node under a palette button reacts to hover, hover node %q kind %v", ed.hoverNodeID, ed.hover.kind)
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	rig.frame()
	lowN := addNodeTo(ed, KindDelay, 200, 200)
	top := addNodeTo(ed, KindDelay, 200+ed.nodeW-60, 180)
	rig.frame()
	rig.frame()
	sp, nw, _ := ed.nodeScreenRect(lowN)
	pt := f32.Pt(sp.X+nw-1, sp.Y+8)
	tsp, tw, th := ed.nodeScreenRect(top)
	if pt.X < tsp.X+20 || pt.X > tsp.X+tw-20 || pt.Y < tsp.Y+16 || pt.Y > tsp.Y+th-16 {
		t.Fatalf("setup: %v must be inside the upper node", pt)
	}
	rig.hover(pt)
	if got := rig.r.Cursor(); got != pointer.CursorDefault {
		t.Errorf("the resize cursor of a node's border must not show through the node drawn above it, got %v", got)
	}
	ed.Scenario.Nodes = []*Node{ed.Scenario.Nodes[0], top, lowN}
	rig.frame()
	rig.hover(f32.Pt(30, 300))
	rig.hover(pt)
	if got := rig.r.Cursor(); got != pointer.CursorEastWestResize {
		t.Errorf("the same border on top of the other node must show the resize cursor, got %v", got)
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	rig.host.EnvOptions = manyEnvs(12)
	req := addNodeTo(ed, KindRequest, 100, 60)
	req.EnvID = "e0"
	hidden := addNodeTo(ed, KindDelay, 110, 200)
	rig.frame()
	rig.frame()
	ed.envMenuNodeID = req.ID
	rig.frame()
	rig.frame()
	hp := nodeMid(ed, hidden)
	if !image.Pt(int(hp.X), int(hp.Y)).In(ed.envMenuRect) {
		t.Fatalf("setup: %v must be under the env menu %v", hp, ed.envMenuRect)
	}
	if got := ed.hoverNodeAt(hp); got != "" {
		t.Errorf("ports must not appear for a node under the open env menu, got %q", got)
	}
	if p := ed.probeAt(hp); p.kind != probeChrome {
		t.Errorf("the env menu covers the canvas under it, probe kind %v", p.kind)
	}
}

func TestF4CanvasBinaryPathEnterBlurs(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	n.BodyType = "binary"
	rig.frame()
	box, _ := ed.bodyBoxRect(n)
	rig.click(rectCenter(box))
	e := n.CanvasBodyEditor()
	if !e.SingleLine {
		t.Fatal("setup: the binary path field must be single-line")
	}
	if !rig.r.Source().Focused(e) {
		t.Fatal("setup: a click in the body box must focus the field")
	}
	e.SetText("C:/tmp/file.bin")
	e.SetCaret(e.Len(), e.Len())
	rig.frame()
	rig.key(key.NameReturn)
	if rig.r.Source().Focused(e) {
		t.Error("Enter in the single-line canvas field must leave the field")
	}
	if got := n.BinPathEd.Text(); got != "C:/tmp/file.bin" {
		t.Errorf("Enter must not change the path, got %q", got)
	}
	if !rig.r.Source().Focused(ed) {
		t.Error("after Enter the canvas takes the keyboard back")
	}
}

func TestF4ChromeRowsFollowTextSize(t *testing.T) {
	for _, m := range []unit.Metric{{PxPerDp: 1, PxPerSp: 1}, {PxPerDp: 2, PxPerSp: 2}, {PxPerDp: 1, PxPerSp: 2}} {
		rig := newCanvasRig(t)
		ed := rig.ed
		saveBlocks(t, 2)
		rig.frameAt(m)
		ed.customMenuOpen = true
		rig.frameAt(m)
		rig.frameAt(m)
		gtx := rig.gtxFor(image.Pt(400, 200))
		gtx.Metric = m
		fits := func(what string, boxH int, size unit.Sp, txt string) {
			_, d := ed.recordText(gtx, rig.th, size, txt, color.NRGBA{A: 255})
			top := (boxH-gtx.Sp(size))/2 - 1
			if top < 0 || top+d.Y > boxH {
				t.Errorf("metric %+v: %s text (%dpx tall, drawn at y=%d) crosses its %dpx box", m, what, d.Y, top, boxH)
			}
		}
		fits("palette button", ed.paletteRects[0].Dy(), unit.Sp(10), "HTTP Request")
		if ed.customRows[0].Empty() {
			t.Fatalf("metric %+v: setup: the block menu is not open", m)
		}
		fits("block row", ed.customRows[0].Dy(), unit.Sp(12), "Block 0")
		if m.PxPerSp == m.PxPerDp {
			if got, want := ed.paletteRects[0].Dy(), int(26*m.PxPerDp); got != want {
				t.Errorf("metric %+v: palette buttons keep their %dpx height at the default text size, got %d", m, want, got)
			}
			if got, want := ed.customRows[0].Dy(), int(28*m.PxPerDp); got != want {
				t.Errorf("metric %+v: block rows keep their %dpx height at the default text size, got %d", m, want, got)
			}
		}
	}
}

func TestF4DrawPathsAtZoomExtremes(t *testing.T) {
	for _, zoom := range []float32{minZoom, 1, maxZoom} {
		for _, m := range []unit.Metric{{PxPerDp: 1, PxPerSp: 1}, {PxPerDp: 1.75, PxPerSp: 2.6}} {
			rig := newCanvasRig(t)
			ed := rig.ed
			rig.host.EnvOptions = manyEnvs(2)
			ed.zoom = zoom
			cond := addNodeTo(ed, KindCondition, 10/zoom, 30/zoom)
			for i := 0; i < 7; i++ {
				e := connect(ed, cond, addNodeTo(ed, KindDelay, 400/zoom, float32(60*i)/zoom))
				e.Cond = CondStatus
			}
			req := addNodeTo(ed, KindRequest, 250/zoom, 250/zoom)
			req.EnvID = "e0"
			req.URLEd.SetText("http://{{missing}}")
			loop := addNodeTo(ed, KindLoop, 10/zoom, 200/zoom)
			rig.frameAt(m)
			rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: nodeMid(ed, cond), Source: pointer.Mouse})
			rig.frameAt(m)
			rig.frameAt(m)
			if ed.hoverNodeID != cond.ID {
				t.Fatalf("zoom %.2f metric %+v: setup: the condition must be hovered, got %q", zoom, m, ed.hoverNodeID)
			}
			start := ed.toScreen(ed.outPort(cond))
			target := ed.toScreen(f32.Pt(loop.X, loop.Y)).Add(f32.Pt(60, ed.nodeH*ed.worldPx()/2))
			if p := ed.probeAt(start); p.kind != probePortStart || p.node != cond {
				if zoom < maxZoom {
					t.Fatalf("zoom %.2f metric %+v: setup: the + slot must be reachable", zoom, m)
				}
				continue
			}
			rig.r.Queue(
				pointer.Event{Kind: pointer.Move, Position: start, Source: pointer.Mouse},
				pointer.Event{Kind: pointer.Press, Position: start, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
			)
			rig.frameAt(m)
			rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: target, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
			rig.frameAt(m)
			rig.frameAt(m)
			if ed.connectFromID != cond.ID {
				t.Fatalf("zoom %.2f metric %+v: setup: the + slot must start a connection", zoom, m)
			}
			if ed.dropNodeID != loop.ID || ed.dropSide == "" {
				t.Errorf("zoom %.2f metric %+v: the frame must mark the drop port while the connection is dragged, got %q/%q", zoom, m, ed.dropNodeID, ed.dropSide)
			}
			rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: target, Source: pointer.Mouse})
			rig.frameAt(m)
			rig.frameAt(m)
			if ed.dropNodeID != "" || len(ed.outEdges(cond)) != 8 {
				t.Errorf("zoom %.2f metric %+v: the release must attach the arrow and clear the mark, out edges %d", zoom, m, len(ed.outEdges(cond)))
			}
		}
	}
}

func metricOf(k float32) unit.Metric {
	return unit.Metric{PxPerDp: k, PxPerSp: k}
}

func (rig *canvasRig) dragAt(m unit.Metric, btn pointer.Buttons, from, to f32.Point) {
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: from, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: from, Source: pointer.Mouse, Buttons: btn},
	)
	rig.frameAt(m)
	mid := from.Add(to.Sub(from).Mul(0.5))
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: mid, Source: pointer.Mouse, Buttons: btn})
	rig.frameAt(m)
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: to, Source: pointer.Mouse, Buttons: btn})
	rig.frameAt(m)
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: to, Source: pointer.Mouse})
	rig.frameAt(m)
	rig.frameAt(m)
}

func near(a, b, eps float32) bool {
	d := a - b
	return d < eps && d > -eps
}

func TestF4LayoutKeepsDpGapsAcrossDisplayScales(t *testing.T) {
	for _, k := range []float32{1, 1.5, 2} {
		for _, zoom := range []float32{1, 0.5} {
			rig := newCanvasRig(t)
			ed := rig.ed
			ed.zoom = zoom
			a := addNodeTo(ed, KindDelay, 40, 100)
			b := addNodeTo(ed, KindDelay, 40+176+24, 100)
			c := addNodeTo(ed, KindRequest, 40, 100+56+30)
			m := metricOf(k)
			rig.frameAt(m)
			rig.frameAt(m)
			asp, aw, ah := ed.nodeScreenRect(a)
			bsp, _, _ := ed.nodeScreenRect(b)
			csp, _, _ := ed.nodeScreenRect(c)
			if !near(aw/k, 176*zoom, 0.01) || !near(ah/k, 56*zoom, 0.01) {
				t.Errorf("PxPerDp %.1f zoom %.1f: a node is %.1fx%.1fdp on screen, want %.0fx%.0f", k, zoom, aw/k, ah/k, 176*zoom, 56*zoom)
			}
			if gap := (bsp.X - (asp.X + aw)) / k; !near(gap, 24*zoom, 0.01) {
				t.Errorf("PxPerDp %.1f zoom %.1f: two nodes laid out 24dp apart are %.1fdp apart on screen (a %.0f..%.0f, b from %.0f)", k, zoom, gap, asp.X, asp.X+aw, bsp.X)
			}
			if gap := (csp.Y - (asp.Y + ah)) / k; !near(gap, 30*zoom, 0.01) {
				t.Errorf("PxPerDp %.1f zoom %.1f: the node 30dp below is %.1fdp below on screen", k, zoom, gap)
			}
			if !near(asp.X/k, 40*zoom, 0.01) || !near(asp.Y/k, 100*zoom, 0.01) {
				t.Errorf("PxPerDp %.1f zoom %.1f: node at (40,100) is drawn at (%.1f,%.1f)dp", k, zoom, asp.X/k, asp.Y/k)
			}
			if a.X != 40 || b.X != 240 || c.Y != 186 || a.W != 0 || a.H != 0 {
				t.Errorf("PxPerDp %.1f: rendering must not touch stored coordinates", k)
			}
			ed.onPress(press(f32.Pt(bsp.X+aw/2, bsp.Y+ah/2)))
			if ed.dragNodeID != b.ID {
				t.Errorf("PxPerDp %.1f zoom %.1f: a press on the painted node must grab that node, got %q", k, zoom, ed.dragNodeID)
			}
			ed.onRelease(f32.Pt(bsp.X+aw/2, bsp.Y+ah/2))
			box, _ := ed.bodyBoxRect(c)
			if want := csp.Y + 56*zoom*k; !near(float32(box.Min.Y), want, 1) {
				t.Errorf("PxPerDp %.1f zoom %.1f: the body box starts at y=%d, want %.0f (under the 56dp header)", k, zoom, box.Min.Y, want)
			}
		}
	}
}

func TestF4PointerDeltasAreStoredInDp(t *testing.T) {
	m := metricOf(2)
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindDelay, 60, 60)
	rig.frameAt(m)
	rig.frameAt(m)
	rig.dragAt(m, pointer.ButtonPrimary, nodeMid(ed, n), nodeMid(ed, n).Add(f32.Pt(80, 40)))
	if n.X != 100 || n.Y != 80 {
		t.Errorf("dragging a node by (80,40) screen px at PxPerDp=2 must move its stored position by (40,20), got (%.1f,%.1f) from (60,60)", n.X, n.Y)
	}

	sp, w, h := ed.nodeScreenRect(n)
	rig.dragAt(m, pointer.ButtonPrimary, f32.Pt(sp.X+w, sp.Y+h/4), f32.Pt(sp.X+w+60, sp.Y+h/4))
	if n.W != 176+30 {
		t.Errorf("dragging the right border by 60 screen px at PxPerDp=2 must widen the node by 30, stored width %.1f", n.W)
	}

	before := ed.pan
	at := ed.toScreen(f32.Pt(n.X, n.Y))
	rig.dragAt(m, pointer.ButtonSecondary, f32.Pt(500, 300), f32.Pt(440, 340))
	if got := ed.pan.Sub(before); got != f32.Pt(-30, 20) {
		t.Errorf("panning by (-60,40) screen px at PxPerDp=2 must change the stored pan by (-30,20), got %v", got)
	}
	if got := ed.toScreen(f32.Pt(n.X, n.Y)).Sub(at); got != f32.Pt(-60, 40) {
		t.Errorf("panning must move the picture by the pointer's own distance, got %v", got)
	}

	under := f32.Pt(300, 200)
	world := ed.toWorld(under)
	ed.zoomByNotches(under, 2)
	if ed.zoom == 1 {
		t.Fatal("setup: the zoom did not change")
	}
	if got := ed.toScreen(world); !near(got.X, under.X, 0.01) || !near(got.Y, under.Y, 0.01) {
		t.Errorf("zooming at PxPerDp=2 must keep the point under the pointer in place, %v -> %v", under, got)
	}
	ed.resetZoom()
	centre := f32.Pt(float32(ed.canvasSize.X)/2, float32(ed.canvasSize.Y)/2)
	world = ed.toWorld(centre)
	ed.zoomByNotches(centre, -3)
	ed.resetZoom()
	if got := ed.toScreen(world); !near(got.X, centre.X, 0.01) || !near(got.Y, centre.Y, 0.01) {
		t.Errorf("zoom reset at PxPerDp=2 must keep the canvas centre in place, %v -> %v", centre, got)
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	a := addNodeTo(ed, KindDelay, 50, 50)
	b := addNodeTo(ed, KindDelay, 50, 200)
	rig.frameAt(m)
	rig.frameAt(m)
	asp, aw, ah := ed.nodeScreenRect(a)
	rig.dragAt(m, pointer.ButtonPrimary, f32.Pt(asp.X+aw+30, asp.Y-20), f32.Pt(asp.X+aw/2, asp.Y+ah/2))
	if !ed.selected[a.ID] || ed.selected[b.ID] {
		t.Errorf("a marquee drawn over the painted node at PxPerDp=2 must select it and nothing else, selected %v", ed.selected)
	}
	ed.copySelection()
	ed.paste()
	last := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]
	if last.X != a.X+28 || last.Y != a.Y+28 {
		t.Errorf("a pasted node is offset by 28 stored units at any display scale, got (%.1f,%.1f) from (%.1f,%.1f)", last.X, last.Y, a.X, a.Y)
	}
}

func TestF4NewNodesLandInDpAtAnyDisplayScale(t *testing.T) {
	for _, k := range []float32{1, 2} {
		m := metricOf(k)
		rig := newCanvasRig(t)
		ed := rig.ed
		ed.pan = f32.Pt(30, 20)
		rig.frameAt(m)
		rig.frameAt(m)
		before := len(ed.Scenario.Nodes)
		ed.addNode(KindDelay)
		n := ed.Scenario.Nodes[before]
		if n.W != 0 || n.H != 0 {
			t.Errorf("PxPerDp %.0f: a new node keeps the default size, stored %vx%v", k, n.W, n.H)
		}
		occupied := func(o *Node) bool {
			for _, x := range ed.Scenario.Nodes {
				if x == o {
					continue
				}
				xw, xh := ed.nodeWH(x)
				ow, oh := ed.nodeWH(o)
				if o.X < x.X+xw && x.X < o.X+ow && o.Y < x.Y+xh && x.Y < o.Y+oh {
					return true
				}
			}
			return false
		}
		if occupied(n) {
			t.Errorf("PxPerDp %.0f: the new node overlaps another one", k)
		}
		sp, w, h := ed.nodeScreenRect(n)
		if sp.X < 0 || sp.Y < 0 || sp.X+w > float32(ed.canvasSize.X) || sp.Y+h > float32(ed.canvasSize.Y) {
			t.Errorf("PxPerDp %.0f: the new node must appear inside the canvas, painted at %v size %vx%v", k, sp, w, h)
		}

		win := f32.Pt(float32(ed.canvasOrig.X)+400, float32(ed.canvasOrig.Y)+260)
		if !ed.dropKindAtWindow(KindSetVar, win) {
			t.Fatalf("PxPerDp %.0f: setup: the drop must land on the canvas", k)
		}
		d := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]
		if c := nodeMid(ed, d); !near(c.X, 400, 0.01) || !near(c.Y, 260, 0.01) {
			t.Errorf("PxPerDp %.0f: a palette drop must centre the node under the pointer (400,260), painted centre %v", k, c)
		}
		if want := f32.Pt(400/k-30-88, 260/k-20-28); !near(d.X, want.X, 0.01) || !near(d.Y, want.Y, 0.01) {
			t.Errorf("PxPerDp %.0f: the dropped node is stored at (%.1f,%.1f), want %v", k, d.X, d.Y, want)
		}

		src := &collections.CollectionNode{Name: "Login", Request: &model.ParsedRequest{Method: "POST", URL: "http://x"}}
		if !ed.DropCollectionNode(src, win.Add(f32.Pt(0, 150))) {
			t.Fatalf("PxPerDp %.0f: setup: the sidebar drop must land on the canvas", k)
		}
		r := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]
		if want := f32.Pt(400/k-30-88, 410/k-20-28); !near(r.X, want.X, 0.01) || !near(r.Y, want.Y, 0.01) {
			t.Errorf("PxPerDp %.0f: a request dropped from the sidebar is stored at (%.1f,%.1f), want %v", k, r.X, r.Y, want)
		}

		folder := &collections.CollectionNode{Name: "F", IsFolder: true}
		for i := 0; i < 2; i++ {
			folder.Children = append(folder.Children, &collections.CollectionNode{Name: "R", Request: &model.ParsedRequest{Method: "GET", URL: "http://x"}})
		}
		count := len(ed.Scenario.Nodes)
		ed.DropCollectionNode(folder, win)
		f0, f1 := ed.Scenario.Nodes[count], ed.Scenario.Nodes[count+1]
		_, fh := ed.nodeWH(f0)
		if gap := f1.Y - (f0.Y + fh); !near(gap, 36, 0.01) {
			t.Errorf("PxPerDp %.0f: requests dropped as a folder are stacked 36 stored units apart, got %.1f", k, gap)
		}
	}
}

func TestF4SaveAtOneScaleLoadAtAnother(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindRequest, 0, 0)
	b := addNodeTo(ed, KindDelay, 500, 40)
	c := addNodeTo(ed, KindCondition, 200, 420)
	hi := metricOf(2)
	rig.frameAt(hi)
	ed.pendingFit = true
	rig.frameAt(hi)
	rig.frameAt(hi)
	rig.dragAt(hi, pointer.ButtonPrimary, nodeMid(ed, b), nodeMid(ed, b).Add(f32.Pt(-30, 24)))
	type xy struct{ x, y, w, h float32 }
	stored := map[string]xy{}
	for _, n := range ed.Scenario.Nodes {
		stored[n.ID] = xy{n.X, n.Y, n.W, n.H}
	}
	ed.SaveScenario()
	id := ed.Scenario.ID
	view := ed.currentView()
	shown := map[string]f32.Point{}
	inside := func(e *Editor, n *Node) bool {
		sp, w, h := e.nodeScreenRect(n)
		return sp.X >= 0 && sp.Y >= 0 && sp.X+w <= float32(e.canvasSize.X) && sp.Y+h <= float32(e.canvasSize.Y)
	}
	for _, n := range []*Node{a, b, c} {
		if !inside(ed, n) {
			t.Fatalf("setup: fit-view at PxPerDp=2 must frame node %q", n.DisplayName())
		}
		sp, _, _ := ed.nodeScreenRect(n)
		shown[n.ID] = sp.Div(2)
	}

	rig2 := &canvasRig{sz: rig.sz, th: rig.th}
	rig2.ed = NewEditor()
	rig2.host = &Host{Win: testWindow(), WinSize: rig2.sz}
	ed2 := rig2.ed
	if ed2.Scenario.ID != id {
		t.Fatalf("setup: the new editor must reopen the saved scenario")
	}
	lo := metricOf(1)
	rig2.frameAt(lo)
	rig2.frameAt(lo)
	for _, n := range ed2.Scenario.Nodes {
		if got := (xy{n.X, n.Y, n.W, n.H}); got != stored[n.ID] {
			t.Errorf("node %q: saved at PxPerDp=2 as %v, loaded at PxPerDp=1 as %v", n.DisplayName(), stored[n.ID], got)
		}
	}
	if got := ed2.currentView(); got != view {
		t.Errorf("the saved view must load unchanged, %+v -> %+v", view, got)
	}
	for _, n := range ed2.Scenario.Nodes {
		p, ok := shown[n.ID]
		if !ok {
			continue
		}
		sp, _, _ := ed2.nodeScreenRect(n)
		if !near(sp.X, p.X, 0.01) || !near(sp.Y, p.Y, 0.01) {
			t.Errorf("node %q: the saved view put it at %v dp, after loading at PxPerDp=1 it is at %v", n.DisplayName(), p, sp)
		}
	}

	ed2.fitView()
	z1 := ed2.zoom
	for _, n := range ed2.Scenario.Nodes {
		if !inside(ed2, n) {
			t.Errorf("fit-view at PxPerDp=1 must frame node %q", n.DisplayName())
		}
	}
	ed.fitView()
	w1, w2 := float32(ed2.canvasSize.X), float32(ed.canvasSize.X)
	if !near(ed.zoom*2/w2, z1/w1, 1e-5) {
		t.Errorf("fit-view fills the canvas the same way at both scales: zoom %.4f over %.0fpx at PxPerDp=1, %.4f over %.0fpx at PxPerDp=2", z1, w1, ed.zoom, w2)
	}
	na, nc := ed2.Scenario.NodeByID(a.ID), ed2.Scenario.NodeByID(c.ID)
	s1 := ed2.toScreen(f32.Pt(nc.X, nc.Y)).Sub(ed2.toScreen(f32.Pt(na.X, na.Y))).Div(w1)
	s2 := ed.toScreen(f32.Pt(c.X, c.Y)).Sub(ed.toScreen(f32.Pt(a.X, a.Y))).Div(w2)
	if !near(s1.X, s2.X, 1e-4) || !near(s1.Y, s2.Y, 1e-4) {
		t.Errorf("fit-view must paint the same picture at both scales, node offset as a share of the canvas width %v vs %v", s1, s2)
	}
}

func TestF4GrabbingCursorWhileDragging(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindDelay, 100, 100)
	rig.frame()
	rig.frame()
	drag := func(btn pointer.Buttons, from f32.Point) pointer.Cursor {
		rig.r.Queue(
			pointer.Event{Kind: pointer.Move, Position: from, Source: pointer.Mouse},
			pointer.Event{Kind: pointer.Press, Position: from, Source: pointer.Mouse, Buttons: btn},
		)
		rig.frame()
		for i := 1; i <= 3; i++ {
			rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: from.Add(f32.Pt(float32(12*i), float32(8*i))), Source: pointer.Mouse, Buttons: btn})
			rig.frame()
		}
		cur := rig.r.Cursor()
		rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: from.Add(f32.Pt(36, 24)), Source: pointer.Mouse})
		rig.frame()
		rig.frame()
		return cur
	}
	if got := drag(pointer.ButtonSecondary, f32.Pt(400, 300)); got != pointer.CursorGrabbing {
		t.Errorf("panning with the right button must show the closed hand, got %v", got)
	}
	if ed.panning {
		t.Fatal("setup: the pan must end with the release")
	}
	rig.hover(f32.Pt(420, 320))
	if got := rig.r.Cursor(); got != pointer.CursorDefault {
		t.Errorf("after the pan the cursor returns to the arrow, got %v", got)
	}
	if got := drag(pointer.ButtonPrimary, nodeMid(ed, n)); got != pointer.CursorGrabbing {
		t.Errorf("dragging a node must show the closed hand, got %v", got)
	}
	if n.X == 100 {
		t.Fatal("setup: the node did not move")
	}
	sp, w, h := ed.nodeScreenRect(n)
	if got := drag(pointer.ButtonPrimary, f32.Pt(sp.X+w, sp.Y+h/4)); got != pointer.CursorEastWestResize {
		t.Errorf("dragging a node border keeps the resize cursor, got %v", got)
	}
	other := addNodeTo(ed, KindDelay, 100, 300)
	e := connect(ed, n, other)
	e.FromSide, e.ToSide = SideBottom, SideTop
	rig.frame()
	if got := drag(pointer.ButtonPrimary, drawnEdgePoint(ed, e, 0.9)); got != pointer.CursorGrabbing {
		t.Errorf("re-plugging an arrow end must show the closed hand, got %v", got)
	}
}
