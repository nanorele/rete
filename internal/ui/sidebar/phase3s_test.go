package sidebar

import (
	"fmt"
	"image"
	"image/color"
	"testing"

	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/widget"
)

func (rig *sideRig) addFolder(parent *collections.CollectionNode, name string) *collections.CollectionNode {
	n := mkNode(name, true)
	n.Expanded = true
	n.Parent = parent
	n.Collection = parent.Collection
	parent.Children = append(parent.Children, n)
	recalcDepth(parent.Collection.Root, 0)
	rig.rebuildVisible()
	return n
}

func (rig *sideRig) visibleIdx(n *collections.CollectionNode) int {
	for i, v := range *rig.host.VisibleCols {
		if v == n {
			return i
		}
	}
	return -1
}

func (rig *sideRig) dragTo(x0, y0, x1, y1 float32) {
	rig.moveTo(x0, y0)
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x0, y0), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x1, y1), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x1, y1), Source: pointer.Mouse})
	rig.frames(2)
}

type bandProbe struct {
	names  []string
	ys     []int
	bottom int
	solid  int
}

func (b *bandProbe) y(name string) (int, bool) {
	for i, n := range b.names {
		if n == name {
			return b.ys[i], true
		}
	}
	return 0, false
}

func watchBand(t *testing.T) *bandProbe {
	t.Helper()
	b := &bandProbe{}
	DebugBandGeom = func(n []string, y []int, bottom int) {
		b.names = append(b.names[:0], n...)
		b.ys = append(b.ys[:0], y...)
		b.bottom = bottom
	}
	DebugBandSolid = func(s int) { b.solid = s }
	t.Cleanup(func() {
		DebugBandGeom = nil
		DebugBandSolid = nil
	})
	return b
}

type overlayProbe map[string]image.Rectangle

func watchOverlays(t *testing.T) overlayProbe {
	t.Helper()
	p := overlayProbe{}
	DebugOverlay = func(kind string, r image.Rectangle) { p[kind] = r }
	t.Cleanup(func() { DebugOverlay = nil })
	return p
}

func stickyGapRig(t *testing.T) (rig *sideRig, band *bandProbe, req2 *collections.CollectionNode, gapY float32) {
	t.Helper()
	rig = newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	a := rig.addCollection("A")
	rig.addRequest(a, "req1", "GET")
	req2 = rig.addRequest(a, "req2", "GET")
	f := rig.addFolder(a, "F")
	g := rig.addFolder(f, "G")
	for i := 0; i < 40; i++ {
		rig.addRequest(g, fmt.Sprintf("g%d", i), "GET")
	}
	band = watchBand(t)
	rig.frames(2)
	rig.host.ColList.Position.First = 1
	rig.host.ColList.Position.Offset = 8
	rig.frames(3)
	if p := rig.host.ColList.Position; p.First != 1 || p.Offset != 8 {
		t.Fatalf("setup: list position %+v, want First=1 Offset=8", p)
	}
	fy, ok := band.y("F")
	if !ok {
		t.Fatalf("setup: F is not an incoming band line: %v %v", band.names, band.ys)
	}
	if ay, ok := band.y("A"); !ok || ay != 0 {
		t.Fatalf("setup: A is not pinned at the top: %v %v", band.names, band.ys)
	}
	if fy-band.solid < 4 {
		t.Fatalf("setup: no gap between pinned A (bottom %d) and incoming F (top %d)", band.solid, fy)
	}
	if *rig.host.StickyBandH <= fy {
		t.Fatalf("setup: band rect %d does not extend over the gap ending at %d", *rig.host.StickyBandH, fy)
	}
	gapY = float32(colsBodyTopPx) + float32(band.solid+fy)/2
	return rig, band, req2, gapY
}

func TestRowsInsideStickyBandGapStayInteractive(t *testing.T) {
	t.Run("hover", func(t *testing.T) {
		rig, _, req2, gapY := stickyGapRig(t)
		rig.moveTo(120, gapY)
		if !req2.RowHovered {
			t.Fatal("the list row visible between the pinned header and the incoming header is not hovered")
		}
	})
	t.Run("click", func(t *testing.T) {
		rig, _, req2, gapY := stickyGapRig(t)
		var opened []*collections.CollectionNode
		rig.host.OpenRequestInTab = func(n *collections.CollectionNode) { opened = append(opened, n) }
		rig.pressAt(120, gapY)
		if len(opened) != 1 || opened[0] != req2 {
			t.Fatalf("click on the visible row inside the band rectangle opened %d requests, want req2", len(opened))
		}
	})
	t.Run("right click", func(t *testing.T) {
		rig, _, req2, gapY := stickyGapRig(t)
		rig.rightClick(120, gapY)
		if !req2.MenuOpen || !req2.CtxMenu.AtPointer {
			t.Fatalf("right click on the visible row inside the band rectangle: open=%v atPointer=%v", req2.MenuOpen, req2.CtxMenu.AtPointer)
		}
	})
	t.Run("drag", func(t *testing.T) {
		rig, _, req2, gapY := stickyGapRig(t)
		rig.moveTo(120, gapY)
		rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(120, gapY), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
		rig.frame()
		if *rig.host.DraggedNode != req2 {
			t.Fatalf("press on the visible row inside the band rectangle did not latch it for dragging (got %v)", *rig.host.DraggedNode)
		}
	})
	t.Run("band rows still block and scroll", func(t *testing.T) {
		rig, band, _, _ := stickyGapRig(t)
		var opened int
		rig.host.OpenRequestInTab = func(*collections.CollectionNode) { opened++ }
		y := float32(colsBodyTopPx) + float32(band.solid)/2
		before := rig.host.ColList.Position
		rig.moveTo(120, y)
		rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(120, y), Source: pointer.Mouse, Scroll: f32.Pt(0, 30)})
		rig.frames(2)
		if rig.host.ColList.Position == before {
			t.Fatal("wheel over a pinned band row no longer scrolls the list")
		}
		if opened != 0 {
			t.Fatal("a pinned band row leaked a click to the row beneath")
		}
	})
}

func pinnedRenameRig(t *testing.T) (rig *sideRig, band *bandProbe, a, b, f *collections.CollectionNode) {
	t.Helper()
	rig = newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	a = rig.addCollection("A")
	for i := 0; i < 10; i++ {
		rig.addRequest(a, fmt.Sprintf("a%d", i), "GET")
	}
	f = rig.addFolder(a, "F")
	for i := 0; i < 30; i++ {
		rig.addRequest(f, fmt.Sprintf("f%d", i), "GET")
	}
	b = rig.addCollection("B")
	for i := 0; i < 40; i++ {
		rig.addRequest(b, fmt.Sprintf("b%d", i), "GET")
	}
	band = watchBand(t)
	rig.frames(2)
	return rig, band, a, b, f
}

func (rig *sideRig) renameFieldReachable(t *testing.T, band *bandProbe, n *collections.CollectionNode) {
	t.Helper()
	idx := rig.visibleIdx(n)
	y, ok := (*rig.host.ColRowYs)[idx]
	if !ok {
		t.Fatalf("the renamed row %q is not laid out (First=%d)", n.Name, rig.host.ColList.Position.First)
	}
	if y < 0 {
		t.Fatalf("the renamed row %q starts above the list (y=%d)", n.Name, y)
	}
	h := n.RowHeightPx
	for i, name := range band.names {
		if *rig.host.StickyBandH == 0 {
			break
		}
		by := band.ys[i]
		if by < y+h && by+h > y {
			t.Fatalf("band row %q at y=%d covers the row being renamed (%q at y=%d h=%d); band=%v %v", name, by, n.Name, y, h, band.names, band.ys)
		}
	}
	x := nodeNameX(n) + 6
	rig.moveTo(x, float32(colsBodyTopPx+y+h/2))
	if n.StickyClick.Hovered() {
		t.Fatalf("a pinned copy of %q sits on top of the rename field", n.Name)
	}
	if c := rig.r.Cursor(); c != pointer.CursorText {
		t.Fatalf("pointer over the rename field of %q shows cursor %v, want the text cursor", n.Name, c)
	}
}

func TestRenameFromPinnedHeaderKeepsEditFieldVisible(t *testing.T) {
	t.Run("second collection", func(t *testing.T) {
		rig, band, _, b, _ := pinnedRenameRig(t)
		rig.host.ColList.Position.First = rig.visibleIdx(b) + 12
		rig.frames(2)
		if _, ok := band.y("B"); !ok {
			t.Fatalf("setup: B is not pinned: %v", band.names)
		}
		b.MenuOpen = true
		rig.frame()
		rig.click(&b.EditBtn)
		rig.frames(3)
		if !b.IsRenaming {
			t.Fatal("rename did not start")
		}
		rig.renameFieldReachable(t, band, b)
	})
	t.Run("nested folder", func(t *testing.T) {
		rig, band, _, _, f := pinnedRenameRig(t)
		rig.host.ColList.Position.First = rig.visibleIdx(f) + 12
		rig.frames(2)
		if _, ok := band.y("F"); !ok {
			t.Fatalf("setup: F is not pinned: %v", band.names)
		}
		f.MenuOpen = true
		rig.frame()
		rig.click(&f.EditBtn)
		rig.frames(3)
		if !f.IsRenaming {
			t.Fatal("rename did not start")
		}
		rig.renameFieldReachable(t, band, f)
		if ay, ok := band.y("A"); !ok || ay != 0 {
			t.Fatalf("the parent collection must stay pinned above the renamed folder: %v %v", band.names, band.ys)
		}
	})
	t.Run("row only partly under the band", func(t *testing.T) {
		rig, band, _, _, f := pinnedRenameRig(t)
		rig.host.ColList.Position.First = rig.visibleIdx(f)
		rig.host.ColList.Position.Offset = 0
		rig.frames(2)
		f.MenuOpen = true
		rig.frame()
		rig.click(&f.EditBtn)
		rig.frames(3)
		rig.renameFieldReachable(t, band, f)
	})
}

func TestNewNodeFromMenuIsScrolledIntoView(t *testing.T) {
	for _, tc := range []struct {
		name string
		btn  func(n *collections.CollectionNode) *widget.Clickable
	}{
		{"add request", func(n *collections.CollectionNode) *widget.Clickable { return &n.AddReqBtn }},
		{"add folder", func(n *collections.CollectionNode) *widget.Clickable { return &n.AddFldBtn }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSideRig(t, image.Pt(260, 400))
			*rig.host.EnvsExpanded = false
			root := rig.addCollection("Col")
			for i := 0; i < 60; i++ {
				rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
			}
			rig.frames(2)
			root.MenuOpen = true
			rig.frame()
			rig.click(tc.btn(root))
			rig.frames(4)
			if len(root.Children) != 61 {
				t.Fatalf("setup: %d children", len(root.Children))
			}
			node := root.Children[60]
			if !node.IsRenaming {
				t.Fatal("setup: the new node is not in rename mode")
			}
			idx := rig.visibleIdx(node)
			y, ok := (*rig.host.ColRowYs)[idx]
			if !ok {
				t.Fatalf("the new row is not laid out: First=%d Count=%d idx=%d", rig.host.ColList.Position.First, rig.host.ColList.Position.Count, idx)
			}
			bodyH := *rig.host.ScriptsDividerY - colsBodyTopPx
			if y < *rig.host.StickyBandH || y+node.RowHeightPx > bodyH {
				t.Fatalf("the new row is at y=%d (h=%d) outside the visible list [%d,%d)", y, node.RowHeightPx, *rig.host.StickyBandH, bodyH)
			}
			if !rig.r.Source().Focused(&node.NameEditor) {
				t.Fatal("the rename field of the new row did not get the focus")
			}
		})
	}
}

func TestReorderInsertLineFollowsScroll(t *testing.T) {
	t.Run("environments", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 700))
		*rig.host.EnvsExpanded = true
		var envs []*environments.EnvironmentUI
		for i := 0; i < 14; i++ {
			envs = append(envs, rig.addEnv(fmt.Sprintf("e%d", i), fmt.Sprintf("Env %d", i)))
		}
		rig.frames(3)
		h := *rig.host.EnvRowH
		*rig.host.SidebarEnvHeight = 6 * h
		rig.frames(2)
		rig.host.EnvList.Position.First = 5
		rig.host.EnvList.Position.Offset = 0
		rig.frames(2)
		ov := watchOverlays(t)
		*rig.host.DraggedEnv = envs[6]
		*rig.host.DragEnvActive = true
		*rig.host.DragEnvOriginY = 0
		*rig.host.DragEnvCurrentY = float32(2 * h)
		rig.frame()
		if got := dragEnvDropTargetIdx(rig.host); got != 8 {
			t.Fatalf("setup: drop target %d, want 8", got)
		}
		line, ok := ov["env-line"]
		if !ok {
			t.Fatal("no insert line drawn")
		}
		want := (9 - 5) * h
		if mid := (line.Min.Y + line.Max.Y) / 2; mid != want {
			t.Fatalf("insert line at y=%d, want %d (below row 8 with the list scrolled by 5 rows)", mid, want)
		}
	})
	t.Run("scripts", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 700))
		*rig.host.ScriptsExpanded = true
		var rows []*ScriptRow
		for i := 0; i < 14; i++ {
			rows = append(rows, rig.addScript(fmt.Sprintf("s%d", i), fmt.Sprintf("Script %d", i)))
		}
		rig.frames(3)
		h := *rig.host.ScriptRowH
		*rig.host.ScriptsHeight = 6 * h
		rig.frames(2)
		rig.host.ScriptList.Position.First = 5
		rig.host.ScriptList.Position.Offset = 0
		rig.frames(2)
		ov := watchOverlays(t)
		*rig.host.DraggedScript = rows[6]
		*rig.host.DragScriptActive = true
		*rig.host.DragScriptOriginY = 0
		*rig.host.DragScriptCurrentY = float32(2 * h)
		rig.frame()
		if got := dragScriptDropTargetIdx(rig.host); got != 8 {
			t.Fatalf("setup: drop target %d, want 8", got)
		}
		line, ok := ov["script-line"]
		if !ok {
			t.Fatal("no insert line drawn")
		}
		want := (9 - 5) * h
		if mid := (line.Min.Y + line.Max.Y) / 2; mid != want {
			t.Fatalf("insert line at y=%d, want %d (below row 8 with the list scrolled by 5 rows)", mid, want)
		}
	})
}

func TestDragOverlaysStayBelowStickyBand(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("Col")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
	}
	rig.frames(2)
	rig.host.ColList.Position.First = 30
	rig.host.ColList.Position.Offset = 0
	rig.frames(2)
	bandH := *rig.host.StickyBandH
	if bandH <= 0 {
		t.Fatal("setup: no sticky band")
	}
	h := *rig.host.ColRowH
	src := (*rig.host.VisibleCols)[34]
	ov := watchOverlays(t)
	*rig.host.DraggedNode = src
	*rig.host.DragNodeActive = true
	*rig.host.DragNodeOriginY = 0
	*rig.host.DragNodeCurrentY = -float32(4*h - 4)
	rig.frames(2)
	ghost, ok := ov["node-ghost"]
	if !ok {
		t.Fatal("no ghost drawn")
	}
	if ghost.Min.Y < bandH {
		t.Fatalf("drag ghost at y=%d is painted over the sticky band (height %d)", ghost.Min.Y, bandH)
	}
	if line, ok := ov["node-line"]; ok && line.Min.Y < bandH {
		t.Fatalf("insert line at y=%d is painted over the sticky band (height %d)", line.Min.Y, bandH)
	}
	if drop, ok := ov["node-drop"]; ok && drop.Min.Y < bandH {
		t.Fatalf("drop highlight at y=%d is painted over the sticky band (height %d)", drop.Min.Y, bandH)
	}
}

func TestShortSectionScrollbarThumbStaysInside(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.EnvsExpanded = true
	for i := 0; i < 6; i++ {
		rig.addEnv(fmt.Sprintf("e%d", i), fmt.Sprintf("Env %d", i))
	}
	rig.frames(3)
	*rig.host.SidebarEnvHeight = *rig.host.EnvRowH
	rig.frames(3)
	bodyTop := float32(*rig.host.EnvDividerY + envsBodyTopPx)
	rig.moveTo(260-5, bodyTop-8)
	if rig.host.EnvList.Scrollbar.IndicatorHovered() {
		t.Fatal("the scrollbar thumb of a one-row section reaches 8px above its list, over the section header")
	}
	if !rig.host.EnvsMenuBtn.Hovered() {
		t.Fatal("setup: the probe point is not over the header menu button")
	}
	inside := false
	for dy := 0; dy < *rig.host.EnvRowH && !inside; dy++ {
		rig.moveTo(260-5, bodyTop+float32(dy))
		inside = rig.host.EnvList.Scrollbar.IndicatorHovered()
	}
	if !inside {
		t.Fatal("the thumb is not inside the short list either")
	}
}

func TestHeaderMenuIsAboveListScrollbar(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("Col")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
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

func TestRowMenuIsAboveNextSectionScrollbar(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.EnvsExpanded = true
	*rig.host.ScriptsExpanded = true
	scr := rig.addScript("s1", "One")
	for i := 0; i < 20; i++ {
		rig.addEnv(fmt.Sprintf("e%d", i), fmt.Sprintf("Env %d", i))
	}
	rig.frames(3)
	*rig.host.SidebarEnvHeight = 8 * *rig.host.EnvRowH
	rig.frames(2)
	scr.MenuOpen = true
	scr.CtxMenu.AtPointer = false
	scr.MenuClickY = float32(rig.scriptRowY(0))
	rig.frames(2)
	x := float32(260 - 4)
	y := float32(*rig.host.EnvDividerY + envsBodyTopPx + 20)
	rig.moveTo(x, y)
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y+30), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	dragging := rig.host.EnvList.Scrollbar.Dragging()
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y+30), Source: pointer.Mouse})
	rig.frames(2)
	if dragging {
		t.Fatal("a press on the script row menu started a drag of the Environments scrollbar beneath it")
	}
}

func TestScrollbarUseDoesNotCloseEnvEditor(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("Col")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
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
		rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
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

func TestSectionGripLeavesNeighboursClickable(t *testing.T) {
	t.Run("collapsed scripts header above the environments grip", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 700))
		*rig.host.EnvsExpanded = true
		*rig.host.ScriptsExpanded = false
		root := rig.addCollection("Col")
		rig.addRequest(root, "r", "GET")
		rig.addScript("s1", "One")
		for i := 0; i < 3; i++ {
			rig.addEnv(fmt.Sprintf("e%d", i), fmt.Sprintf("Env %d", i))
		}
		rig.frames(3)
		y := float32(*rig.host.EnvDividerY - 4)
		rig.pressAt(260-39, y)
		if rig.newCalls != 1 {
			t.Fatalf("a click 4px above the divider, on the Scripts header \"+\" button, created %d scripts: the resize grip covers the button", rig.newCalls)
		}
		rig.moveTo(100, y)
		if !rig.host.ScriptsHeaderClick.Hovered() {
			t.Fatal("the lower part of the Scripts header is covered by the resize grip")
		}
	})
	t.Run("last script row above the environments grip", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 700))
		*rig.host.EnvsExpanded = true
		*rig.host.ScriptsExpanded = true
		*rig.host.SidebarSection = "flows"
		root := rig.addCollection("Col")
		rig.addRequest(root, "r", "GET")
		rig.addScript("s1", "One")
		rig.addScript("s2", "Two")
		for i := 0; i < 3; i++ {
			rig.addEnv(fmt.Sprintf("e%d", i), fmt.Sprintf("Env %d", i))
		}
		rig.frames(3)
		rig.pressAt(100, float32(*rig.host.EnvDividerY-4))
		if len(rig.opened) != 1 || rig.opened[0] != "s2" {
			t.Fatalf("a click 4px above the divider, on the last script row, opened %v", rig.opened)
		}
	})
	t.Run("grip still resizes on the line", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 700))
		*rig.host.EnvsExpanded = true
		root := rig.addCollection("Col")
		for i := 0; i < 10; i++ {
			rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
		}
		for i := 0; i < 6; i++ {
			rig.addEnv(fmt.Sprintf("e%d", i), fmt.Sprintf("Env %d", i))
		}
		rig.frames(3)
		for _, dy := range []float32{-1, 0, 1} {
			before := *rig.host.SidebarEnvHeight
			y := float32(*rig.host.EnvDividerY) + dy
			rig.moveTo(120, y)
			if c := rig.r.Cursor(); c != pointer.CursorRowResize {
				t.Fatalf("cursor %v at %v px from the divider line, want the row-resize cursor", c, dy)
			}
			rig.dragTo(120, y, 120, y+40)
			if got := *rig.host.SidebarEnvHeight; got >= before {
				t.Fatalf("dragging the grip from %v px off the line down by 40 did not shrink the section: %d -> %d", dy, before, got)
			}
		}
	})
}

func TestHeaderHoverFillMatchesClickArea(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.EnvsExpanded = true
	*rig.host.ScriptsExpanded = true
	rig.addEnv("e1", "Dev")
	rig.addScript("s1", "One")
	rig.frames(3)
	clickW := 260 - gutterPx - 2*26
	for _, tc := range []struct {
		name string
		y    float32
	}{
		{"collections", 14},
		{"scripts", float32(*rig.host.ScriptsDividerY + 14)},
		{"environments", float32(*rig.host.EnvDividerY + 14)},
	} {
		ov := watchOverlays(t)
		rig.moveTo(gutterPx+60, tc.y)
		r, ok := ov["header-hover"]
		if !ok {
			t.Fatalf("%s: hovering the header label painted no hover fill", tc.name)
		}
		if r.Dx() != clickW {
			t.Errorf("%s: header hover fill is %dpx wide, its click area is %dpx", tc.name, r.Dx(), clickW)
		}
		rig.moveTo(gutterPx+60, 690)
	}
}

func TestFolderNameDoubleClickZoneStartsAtLabel(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	root := rig.addCollection("Col")
	fld := rig.addFolder(root, "Folder")
	rig.frames(2)
	labelX := float32(gutterPx + fld.Depth*12 + 18)
	pressReleaseNode(rig, fld, labelX+1)
	pressReleaseNode(rig, fld, labelX+1)
	if !fld.IsRenaming {
		t.Fatalf("double click on the first pixel of a folder label did not start renaming (zone starts at %d, label at %v)", gutterPx+fld.NameLeftPx, labelX)
	}
}

func TestRowHeightStableWhenRenameStarts(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 800))
	*rig.host.EnvsExpanded = true
	*rig.host.ScriptsExpanded = true
	root := rig.addCollection("Col")
	fld := rig.addFolder(root, "Folder")
	req := rig.addRequest(root, "request", "GET")
	scr := rig.addScript("s1", "One")
	env := rig.addEnv("e1", "Dev")
	rig.frames(3)

	fldH, reqH := fld.RowHeightPx, req.RowHeightPx
	scrH, envH := *rig.host.ScriptRowH, *rig.host.EnvRowH

	req.MenuOpen = true
	rig.frame()
	rig.click(&req.EditBtn)
	rig.frames(3)
	if !req.IsRenaming {
		t.Fatal("setup: request rename did not start")
	}
	if got := req.RowHeightPx; got != reqH {
		t.Errorf("request row height %d -> %d when rename starts", reqH, got)
	}

	fld.MenuOpen = true
	rig.frame()
	rig.click(&fld.EditBtn)
	rig.frames(3)
	if !fld.IsRenaming {
		t.Fatal("setup: folder rename did not start")
	}
	if got := fld.RowHeightPx; got != fldH {
		t.Errorf("folder row height %d -> %d when rename starts", fldH, got)
	}

	scr.startRename()
	rig.frames(3)
	if got := *rig.host.ScriptRowH; got != scrH {
		t.Errorf("script row height %d -> %d when rename starts", scrH, got)
	}

	env.IsRenaming = true
	env.InlineNameEd.SingleLine = true
	env.InlineNameEd.Submit = true
	env.InlineNameEd.SetText(env.Data.Name)
	rig.frames(3)
	if got := *rig.host.EnvRowH; got != envH {
		t.Errorf("environment row height %d -> %d when rename starts", envH, got)
	}
}

func TestRowClickNeedsReleaseInsideRow(t *testing.T) {
	t.Run("environment", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 700))
		*rig.host.EnvsExpanded = true
		rig.addEnv("e1", "Dev")
		rig.frames(3)
		y := float32(rig.envRowY(0))
		rig.dragTo(100, y, 10, y+1)
		if got := *rig.host.ActiveEnvID; got != "" {
			t.Fatalf("press on the row, release far to the left outside it: the environment was activated (%q)", got)
		}
		rig.dragTo(100, y, 110, y+1)
		if got := *rig.host.ActiveEnvID; got != "e1" {
			t.Fatalf("a click with a small sideways movement inside the row must still activate, got %q", got)
		}
	})
	t.Run("script", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 700))
		*rig.host.ScriptsExpanded = true
		*rig.host.SidebarSection = "flows"
		rig.addScript("s1", "One")
		rig.frames(3)
		y := float32(rig.scriptRowY(0))
		rig.dragTo(100, y, 10, y+1)
		if len(rig.opened) != 0 {
			t.Fatalf("press on the row, release far to the left outside it: the script was opened %v", rig.opened)
		}
		rig.dragTo(100, y, 110, y+1)
		if len(rig.opened) != 1 {
			t.Fatalf("a click with a small sideways movement inside the row must still open the script, got %v", rig.opened)
		}
	})
}

func TestActiveRowShowsHover(t *testing.T) {
	active, _ := rowFill(true, false, false)
	hovered, ok := rowFill(true, true, false)
	if !ok {
		t.Fatal("an active hovered row has no fill")
	}
	if hovered == active {
		t.Fatalf("an active row looks the same hovered and not hovered (%v)", active)
	}
	plain, _ := rowFill(false, true, false)
	if hovered == plain {
		t.Fatalf("a hovered active row must stay distinguishable from a hovered inactive row (%v)", plain)
	}
}

func TestClickableRowsShowHandCursor(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 800))
	*rig.host.EnvsExpanded = true
	*rig.host.ScriptsExpanded = true
	root := rig.addCollection("Col")
	fld := rig.addFolder(root, "Folder")
	req := rig.addRequest(root, "request", "GET")
	rig.addScript("s1", "One")
	rig.addEnv("e1", "Dev")
	rig.frames(3)
	for _, tc := range []struct {
		name string
		y    float32
	}{
		{"collection row", nodeY(rig, root)},
		{"folder row", nodeY(rig, fld)},
		{"request row", nodeY(rig, req)},
		{"script row", float32(rig.scriptRowY(0))},
		{"environment row", float32(rig.envRowY(0))},
	} {
		rig.moveTo(100, tc.y)
		if c := rig.r.Cursor(); c != pointer.CursorPointer {
			t.Errorf("%s: cursor %v, want the hand like pinned rows and headers", tc.name, c)
		}
	}
	rig.moveTo(260-19, nodeY(rig, req))
	if c := rig.r.Cursor(); !req.MenuBtn.Hovered() || c != pointer.CursorPointer {
		t.Errorf("row \"...\" button: hovered=%v cursor %v, want the hand", req.MenuBtn.Hovered(), c)
	}
	rig.moveTo(260-19, float32(rig.envRowY(0)))
	if c := rig.r.Cursor(); c != pointer.CursorPointer {
		t.Errorf("environment row \"...\" button: cursor %v, want the hand", c)
	}

	addCollectionSeparator(rig.host, nil)
	rig.rebuildVisible()
	rig.frames(3)
	vis := *rig.host.VisibleCols
	sep := vis[len(vis)-1]
	if !sep.IsSeparator {
		t.Fatal("setup: the last visible node is not the separator")
	}
	rig.moveTo(100, nodeY(rig, sep))
	if c := rig.r.Cursor(); c != pointer.CursorDefault {
		t.Errorf("separator row: cursor %v, a separator is not clickable and must keep the arrow", c)
	}
}

func TestPinnedRowsAndRenameFieldCursors(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("Col")
	var reqs []*collections.CollectionNode
	for i := 0; i < 60; i++ {
		reqs = append(reqs, rig.addRequest(root, fmt.Sprintf("r%d", i), "GET"))
	}
	rig.frames(2)
	rig.host.ColList.Position.First = 30
	rig.frames(2)
	if *rig.host.StickyBandH <= 0 {
		t.Fatal("setup: no sticky band")
	}
	rig.moveTo(100, colsBodyTopPx+8)
	if c := rig.r.Cursor(); !root.StickyHovered || c != pointer.CursorPointer {
		t.Errorf("pinned row: hovered=%v cursor %v, want the hand", root.StickyHovered, c)
	}
	rig.moveTo(260-19, colsBodyTopPx+8)
	if c := rig.r.Cursor(); !root.StickyMenuBtn.Hovered() || c != pointer.CursorPointer {
		t.Errorf("pinned row \"...\" button: hovered=%v cursor %v, want the hand", root.StickyMenuBtn.Hovered(), c)
	}
	rig.moveTo(260-4, colsBodyTopPx+150)
	if c := rig.r.Cursor(); c != pointer.CursorPointer {
		t.Errorf("scrollbar strip: cursor %v, want the hand", c)
	}

	target := reqs[33]
	target.MenuOpen = true
	rig.frame()
	rig.click(&target.EditBtn)
	rig.frames(3)
	if !target.IsRenaming {
		t.Fatal("setup: rename did not start")
	}
	rig.moveTo(nodeNameX(target)+6, nodeY(rig, target)+4)
	if c := rig.r.Cursor(); c != pointer.CursorText {
		t.Errorf("rename field: cursor %v, want the text cursor", c)
	}
}

func TestDragGhostFillIsOpaque(t *testing.T) {
	old := theme.BgDragGhost
	defer func() { theme.BgDragGhost = old }()
	for _, c := range []color.NRGBA{old, {R: 40, G: 60, B: 80, A: 96}} {
		theme.BgDragGhost = c
		if got := ghostFill(); got.A != 255 {
			t.Errorf("ghost fill for palette colour %v is %v: the rows beneath show through", c, got)
		}
	}
	theme.BgDragGhost = color.NRGBA{R: 40, G: 60, B: 80, A: 255}
	if got := ghostFill(); got != theme.BgDragGhost {
		t.Errorf("an opaque palette colour must be kept as is, got %v", got)
	}
}

func TestContextMenuPlacementIsUniform(t *testing.T) {
	t.Run("environment menu opens at the pointer and may leave the column", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 700))
		*rig.host.WindowSize = image.Pt(900, 700)
		*rig.host.EnvsExpanded = true
		env := rig.addEnv("e1", "Dev")
		rig.frames(3)
		x, y := float32(180), float32(rig.envRowY(0))
		rig.rightClick(x, y)
		if !env.MenuOpen {
			t.Fatal("setup: context menu did not open")
		}
		probeX := x + widgets.MenuMinWidthDp - 10
		hit := false
		for dy := float32(4); dy < 60 && !hit; dy += 4 {
			rig.moveTo(probeX, y+dy)
			hit = env.EditBtn.Hovered() || env.RenameBtn.Hovered() || env.DupBtn.Hovered()
		}
		if !hit {
			t.Fatalf("the menu does not extend from the pointer (x=%v) to x=%v: it was shifted left to fit the sidebar column", x, probeX)
		}
	})
	t.Run("script menu opens at the pointer and may leave the column", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 700))
		*rig.host.WindowSize = image.Pt(900, 700)
		*rig.host.ScriptsExpanded = true
		scr := rig.addScript("s1", "One")
		rig.frames(3)
		x, y := float32(180), float32(rig.scriptRowY(0))
		rig.rightClick(x, y)
		if !scr.MenuOpen {
			t.Fatal("setup: context menu did not open")
		}
		probeX := x + widgets.MenuMinWidthDp - 10
		hit := false
		for dy := float32(4); dy < 60 && !hit; dy += 4 {
			rig.moveTo(probeX, y+dy)
			hit = scr.RenameBtn.Hovered() || scr.DupBtn.Hovered()
		}
		if !hit {
			t.Fatalf("the menu does not extend from the pointer (x=%v) to x=%v: it was shifted left to fit the sidebar column", x, probeX)
		}
	})
	t.Run("collection button menu flips above its row near the bottom", func(t *testing.T) {
		rig := newSideRig(t, image.Pt(260, 400))
		*rig.host.EnvsExpanded = false
		root := rig.addCollection("Col")
		var last *collections.CollectionNode
		for i := 0; i < 12; i++ {
			last = rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
		}
		rig.frames(3)
		if listScrollable(rig.host.ColList) {
			t.Fatal("setup: the list must fit without scrolling")
		}
		y := nodeY(rig, last) - rowProbeInsetY + float32(last.RowHeightPx)/2
		if bottom := float32(*rig.host.ScriptsDividerY); bottom-y > 60 {
			t.Fatalf("setup: the last row (y=%v) is not near the list bottom (%v)", y, bottom)
		}
		rig.click(&last.MenuBtn)
		rig.frames(2)
		if !last.MenuOpen {
			t.Fatal("setup: menu did not open")
		}
		rig.moveTo(260-19, y)
		if !last.MenuBtn.Hovered() {
			t.Fatal("the menu opened from the \"...\" button slid up over its own row and button instead of flipping above the row")
		}
	})
}

func TestScriptsListAsksForFollowUpFrameAfterScroll(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.ScriptsExpanded = true
	for i := 0; i < 30; i++ {
		rig.addScript(fmt.Sprintf("s%d", i), fmt.Sprintf("Script %d", i))
	}
	rig.frames(3)
	*rig.host.ScriptsHeight = 4 * *rig.host.ScriptRowH
	rig.frames(3)
	requests := 0
	old := requestFrame
	requestFrame = func(*Host) { requests++ }
	defer func() { requestFrame = old }()

	rig.frames(2)
	if requests != 0 {
		t.Fatalf("idle frames asked for %d follow-up frames", requests)
	}
	x, y := float32(100), float32(rig.scriptRowY(1))
	rig.moveTo(x, y)
	requests = 0
	before := rig.host.ScriptList.Position
	rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(x, y), Source: pointer.Mouse, Scroll: f32.Pt(0, 60)})
	rig.frame()
	if rig.host.ScriptList.Position == before {
		t.Fatal("setup: the wheel did not scroll the scripts list")
	}
	if requests == 0 {
		t.Fatal("the scripts list scrolled under a resting pointer and no follow-up frame was requested: hover stays on the row that scrolled away")
	}
	requests = 0
	rig.frames(3)
	if requests > 1 {
		t.Fatalf("follow-up frames keep being requested after the scroll settled (%d)", requests)
	}
}

func TestHoverRowCorrectWhilePinnedHeaderIsPushedOut(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	a := rig.addCollection("A")
	var lastA *collections.CollectionNode
	for i := 0; i < 6; i++ {
		lastA = rig.addRequest(a, fmt.Sprintf("a%d", i), "GET")
	}
	b := rig.addCollection("B")
	var bs []*collections.CollectionNode
	for i := 0; i < 40; i++ {
		bs = append(bs, rig.addRequest(b, fmt.Sprintf("b%d", i), "GET"))
	}
	band := watchBand(t)
	rig.frames(2)
	rig.host.ColList.Position.First = rig.visibleIdx(lastA)
	rig.host.ColList.Position.Offset = 14
	rig.frames(3)
	ay, ok := band.y("A")
	if !ok || ay >= 0 {
		t.Fatalf("setup: A must be a pinned line being pushed above the top, got %v %v", band.names, band.ys)
	}
	target := bs[3]
	y, ok := (*rig.host.ColRowYs)[rig.visibleIdx(target)]
	if !ok {
		t.Fatal("setup: target row not laid out")
	}
	rig.moveTo(100, float32(colsBodyTopPx+y+target.RowHeightPx/2))
	for _, n := range *rig.host.VisibleCols {
		if n.RowHovered != (n == target) {
			t.Fatalf("pointer over %q: row %q hovered=%v", target.Name, n.Name, n.RowHovered)
		}
	}
	rig.moveTo(100, float32(colsBodyTopPx+2))
	if !a.StickyHovered {
		t.Fatal("the pinned header being pushed out is not hovered under the pointer")
	}
	for _, n := range *rig.host.VisibleCols {
		if n.RowHovered {
			t.Fatalf("row %q hovered beneath the pinned header", n.Name)
		}
	}
}

func TestNewCollectionIsScrolledIntoView(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("Col")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
	}
	rig.frames(2)
	rig.click(rig.host.AddColBtn)
	rig.frames(4)
	cols := *rig.host.Collections
	created := cols[len(cols)-1].Data.Root
	if !created.IsRenaming {
		t.Fatal("setup: the new collection is not in rename mode")
	}
	idx := rig.visibleIdx(created)
	y, ok := (*rig.host.ColRowYs)[idx]
	if !ok {
		t.Fatalf("the new collection row is not laid out: First=%d Count=%d idx=%d", rig.host.ColList.Position.First, rig.host.ColList.Position.Count, idx)
	}
	bodyH := *rig.host.ScriptsDividerY - colsBodyTopPx
	if y < 0 || y+created.RowHeightPx > bodyH {
		t.Fatalf("the new collection row is at y=%d (h=%d), outside the visible list of height %d", y, created.RowHeightPx, bodyH)
	}
	if !rig.r.Source().Focused(&created.NameEditor) {
		t.Fatal("the rename field of the new collection did not get the focus")
	}
}
