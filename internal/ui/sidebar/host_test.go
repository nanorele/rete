package sidebar

import (
	"bytes"
	"encoding/json"
	"image"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/widget"
)

func TestAddRequestOpensItAfterNaming(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	root := rig.addCollection("Col")
	var opened []*collections.CollectionNode
	rig.host.OpenRequestInTab = func(n *collections.CollectionNode) { opened = append(opened, n) }
	rig.frames(2)
	rig.click(&root.MenuBtn)
	rig.click(&root.AddReqBtn)
	rig.frames(3)
	if len(root.Children) != 1 {
		t.Fatalf("setup: %d children", len(root.Children))
	}
	node := root.Children[0]
	if !node.IsRenaming {
		t.Fatal("setup: new request not in rename mode")
	}
	node.NameEditor.SetText("Created")
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	rig.frames(3)
	if node.IsRenaming || node.Name != "Created" {
		t.Fatalf("setup: rename not committed (renaming=%v name=%q)", node.IsRenaming, node.Name)
	}
	if len(opened) != 1 || opened[0] != node {
		t.Fatalf("a freshly added request must open in a tab once it is named, opened=%d", len(opened))
	}
}

func TestDeletingAFolderKeepsTabsWithUnsavedChanges(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	root := rig.addCollection("Col")
	clean := rig.addRequest(root, "clean", "GET")
	dirty := rig.addRequest(root, "dirty", "GET")
	cleanTab := workspace.NewRequestTab("clean")
	cleanTab.LinkedNode = clean
	cleanTab.SaveToCollection()
	dirtyTab := workspace.NewRequestTab("dirty")
	dirtyTab.LinkedNode = dirty
	dirtyTab.SaveToCollection()
	dirtyTab.URLInput.SetText("https://typed-and-unsaved.test")
	tabs := []*workspace.RequestTab{cleanTab, dirtyTab}
	rig.host.Tabs = &tabs
	rig.host.CloseTab = func(i int) { tabs = append(tabs[:i], tabs[i+1:]...) }
	rig.host.DeleteCollection = func(string) {}
	rig.frames(2)
	rig.click(&root.MenuBtn)
	rig.click(&root.DelBtn)
	rig.frames(2)
	found := false
	for _, tb := range tabs {
		if tb == dirtyTab {
			found = true
		}
	}
	if !found {
		t.Fatal("deleting the collection silently closed a tab with unsaved changes")
	}
	if len(tabs) != 1 {
		t.Fatalf("the unchanged linked tab must be closed, %d tabs left", len(tabs))
	}
	if dirtyTab.LinkedNode != nil {
		t.Fatal("the surviving tab must be detached from the deleted request")
	}
	if got := dirtyTab.URLInput.Text(); got != "https://typed-and-unsaved.test" {
		t.Fatalf("unsaved content lost: %q", got)
	}
}

func TestInlineEnvRenameReachesTheOpenEditor(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	env := rig.addEnv("e1", "Old")
	env.InitEditor()
	*rig.host.EnvsExpanded = true
	*rig.host.EditingEnv = env
	rig.frames(2)
	env.InlineNameEd.SingleLine = true
	env.InlineNameEd.Submit = true
	env.InlineNameEd.SetText("  Renamed  ")
	env.IsRenaming = true
	rig.frames(3)
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	rig.frames(3)
	if env.IsRenaming {
		t.Fatal("setup: rename not committed")
	}
	if env.Data.Name != "Renamed" {
		t.Fatalf("inline rename must trim the name, got %q", env.Data.Name)
	}
	env.Commit(nil)
	if env.Data.Name != "Renamed" {
		t.Fatalf("closing the environment editor reverted the inline rename to %q", env.Data.Name)
	}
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
		rig.addRequest(g, "g"+strconv.Itoa(i), "GET")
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
		rig.addRequest(a, "a"+strconv.Itoa(i), "GET")
	}
	f = rig.addFolder(a, "F")
	for i := 0; i < 30; i++ {
		rig.addRequest(f, "f"+strconv.Itoa(i), "GET")
	}
	b = rig.addCollection("B")
	for i := 0; i < 40; i++ {
		rig.addRequest(b, "b"+strconv.Itoa(i), "GET")
	}
	band = watchBand(t)
	rig.frames(2)
	return rig, band, a, b, f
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
				rig.addRequest(root, "r"+strconv.Itoa(i), "GET")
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
			envs = append(envs, rig.addEnv("e"+strconv.Itoa(i), "Env "+strconv.Itoa(i)))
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
			rows = append(rows, rig.addScript("s"+strconv.Itoa(i), "Script "+strconv.Itoa(i)))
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
		rig.addRequest(root, "r"+strconv.Itoa(i), "GET")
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
		rig.addEnv("e"+strconv.Itoa(i), "Env "+strconv.Itoa(i))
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

func TestRowMenuIsAboveNextSectionScrollbar(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.EnvsExpanded = true
	*rig.host.ScriptsExpanded = true
	scr := rig.addScript("s1", "One")
	for i := 0; i < 20; i++ {
		rig.addEnv("e"+strconv.Itoa(i), "Env "+strconv.Itoa(i))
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

func TestPinnedRowsAndRenameFieldCursors(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 400))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("Col")
	var reqs []*collections.CollectionNode
	for i := 0; i < 60; i++ {
		reqs = append(reqs, rig.addRequest(root, "r"+strconv.Itoa(i), "GET"))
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

func TestScriptsListAsksForFollowUpFrameAfterScroll(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.ScriptsExpanded = true
	for i := 0; i < 30; i++ {
		rig.addScript("s"+strconv.Itoa(i), "Script "+strconv.Itoa(i))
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
		lastA = rig.addRequest(a, "a"+strconv.Itoa(i), "GET")
	}
	b := rig.addCollection("B")
	var bs []*collections.CollectionNode
	for i := 0; i < 40; i++ {
		bs = append(bs, rig.addRequest(b, "b"+strconv.Itoa(i), "GET"))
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
		rig.addRequest(root, "r"+strconv.Itoa(i), "GET")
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

type askProbe struct {
	titles  []string
	details []string
	do      []func()
}

func (p *askProbe) install(rig *sideRig) {
	rig.host.Confirm = func(title, detail string, do func()) {
		p.titles = append(p.titles, title)
		p.details = append(p.details, detail)
		p.do = append(p.do, do)
	}
}

func TestDeletingACollectionWithRequestsAsksFirst(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	root := rig.addCollection("Col")
	rig.addRequest(root, "one", "GET")
	rig.addRequest(root, "two", "GET")
	rig.host.DeleteCollection = func(string) {}
	var ask askProbe
	ask.install(rig)
	rig.frames(2)
	rig.click(&root.MenuBtn)
	rig.click(&root.DelBtn)
	rig.frames(2)
	if len(ask.do) != 1 {
		t.Fatalf("deleting a collection with 2 requests asked %d times, want 1", len(ask.do))
	}
	if len(*rig.host.Collections) != 1 {
		t.Fatal("the collection was deleted before the answer")
	}
	if !strings.Contains(ask.titles[0], "collection") || !strings.Contains(ask.titles[0], root.Name) {
		t.Fatalf("title %q must name the collection", ask.titles[0])
	}
	if !strings.Contains(ask.details[0], "2 requests") {
		t.Fatalf("detail %q must say how much is lost", ask.details[0])
	}
	ask.do[0]()
	rig.frames(2)
	if len(*rig.host.Collections) != 0 {
		t.Fatal("confirming did not delete the collection")
	}
	ask.do[0]()
	rig.frames(2)
}

func TestDeletingAScriptAsksUnlessItIsEmpty(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	a := rig.addScript("s1", "Alpha")
	b := rig.addScript("s2", "Beta")
	var deleted []string
	rig.host.DeleteScript = func(id string) { deleted = append(deleted, id) }
	rig.host.ScriptIsEmpty = func(id string) bool { return id == "s2" }
	*rig.host.ScriptsExpanded = true
	var ask askProbe
	ask.install(rig)
	rig.frames(2)
	a.MenuOpen = true
	rig.frames(1)
	rig.click(&a.DelBtn)
	rig.frames(2)
	if len(ask.do) != 1 || len(deleted) != 0 {
		t.Fatalf("a script with steps must be confirmed (asked=%d deleted=%v)", len(ask.do), deleted)
	}
	if !strings.Contains(ask.titles[0], "Alpha") {
		t.Fatalf("title %q must name the script", ask.titles[0])
	}
	ask.do[0]()
	if len(deleted) != 1 || deleted[0] != "s1" {
		t.Fatalf("confirming deleted %v, want s1", deleted)
	}
	b.MenuOpen = true
	rig.frames(1)
	rig.click(&b.DelBtn)
	rig.frames(2)
	if len(ask.do) != 1 || len(deleted) != 2 {
		t.Fatalf("an empty script must go at once (asked=%d deleted=%v)", len(ask.do), deleted)
	}
}

type captureFile struct {
	bytes.Buffer
	name string
	done chan struct{}
}

func (c *captureFile) Close() error {
	close(c.done)
	return nil
}

type fileCapture struct {
	mu    sync.Mutex
	files []*captureFile
}

func (fc *fileCapture) create(name string) (io.WriteCloser, error) {
	f := &captureFile{name: name, done: make(chan struct{})}
	fc.mu.Lock()
	fc.files = append(fc.files, f)
	fc.mu.Unlock()
	return f, nil
}

func (fc *fileCapture) wait(t *testing.T, n int) []*captureFile {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		fc.mu.Lock()
		files := append([]*captureFile(nil), fc.files...)
		fc.mu.Unlock()
		if len(files) >= n {
			for _, f := range files {
				select {
				case <-f.done:
				case <-time.After(3 * time.Second):
					t.Fatalf("export file %q never closed", f.name)
				}
			}
			return files
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d export files, got %d", n, len(files))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestExportVersionButtonsWriteCollectionFiles(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	root := rig.addCollection("Shop API")
	rig.addRequest(root, "List", "GET")
	fc := &fileCapture{}
	rig.host.CreateFile = fc.create
	rig.frames(2)

	root.MenuOpen = true
	rig.click(&root.ExportVerBtn[1])
	if root.MenuOpen {
		t.Error("export must close the node menu")
	}
	root.MenuOpen = true
	rig.click(&root.ExportVerBtn[0])

	files := fc.wait(t, 2)
	for i, want := range []string{"v2.1.0", "v2.0.0"} {
		f := files[i]
		if f.name != "Shop API.postman_collection.json" {
			t.Errorf("file %d name = %q", i, f.name)
		}
		var tree map[string]any
		if err := json.Unmarshal(f.Bytes(), &tree); err != nil {
			t.Fatalf("file %d: %v", i, err)
		}
		info := tree["info"].(map[string]any)
		if schema, _ := info["schema"].(string); !strings.Contains(schema, want) {
			t.Errorf("file %d schema = %q, want %s", i, schema, want)
		}
		if info["name"] != "Shop API" {
			t.Errorf("file %d name = %v", i, info["name"])
		}
		items := tree["item"].([]any)
		if len(items) != 1 {
			t.Errorf("file %d items = %v", i, items)
		}
	}
}

func TestEnvExportWritesPostmanEnvironment(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.EnvsExpanded = true
	env := rig.addEnv("e1", "Dev")
	env.Data.Vars = append(env.Data.Vars, model.EnvVar{Key: "base_url", Value: "https://dev.test"})
	fc := &fileCapture{}
	rig.host.CreateFile = fc.create
	rig.frames(2)

	env.MenuOpen = true
	rig.click(&env.ExportBtn)
	if env.MenuOpen {
		t.Error("export must close the environment menu")
	}
	files := fc.wait(t, 1)
	if files[0].name != "Dev.postman_environment.json" {
		t.Errorf("name = %q", files[0].name)
	}
	var out map[string]any
	if err := json.Unmarshal(files[0].Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["name"] != "Dev" || out["_postman_variable_scope"] != "environment" {
		t.Errorf("env export = %v", out)
	}
	values := out["values"].([]any)
	if len(values) != 1 {
		t.Fatalf("values = %v", values)
	}
	v := values[0].(map[string]any)
	if v["key"] != "base_url" || v["value"] != "https://dev.test" || v["enabled"] != true || v["type"] != "default" {
		t.Errorf("value = %v", v)
	}
}

func TestSeparatorRowsDeleteAndStayInert(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.EnvsExpanded = true
	rig.addCollection("a")
	var deleted []string
	rig.host.DeleteCollection = func(id string) { deleted = append(deleted, id) }
	rig.click(rig.host.ColsAddSepBtn)
	sep := (*rig.host.Collections)[1]
	rig.frames(2)

	sepNode := sep.Data.Root
	if id, data := collections.Snapshot(sep.Data); id != "" || data != nil {
		t.Error("separator must not snapshot to disk")
	}
	sepNode.MenuOpen = true
	rig.click(&sepNode.DelBtn)
	if len(*rig.host.Collections) != 1 {
		t.Fatalf("separator not removed: %d", len(*rig.host.Collections))
	}
	if len(deleted) != 1 || deleted[0] != sep.Data.ID {
		t.Errorf("DeleteCollection calls = %v", deleted)
	}

	rig.click(rig.host.EnvsAddSepBtn)
	envSep := (*rig.host.Environments)[0]
	rig.frames(2)
	*rig.host.ActiveEnvID = ""
	envSep.MenuOpen = true
	rig.click(&envSep.DelBtn)
	rig.frame()
	if len(*rig.host.Environments) != 0 {
		t.Fatalf("environment separator not removed: %d", len(*rig.host.Environments))
	}
	if *rig.host.ActiveEnvID != "" {
		t.Error("deleting a separator must not touch the active environment")
	}
}

func TestExportSubmenuOpensOnHover(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	root := rig.addCollection("c1")
	rig.addRequest(root, "r", "GET")
	win := image.Pt(1000, 700)
	rig.host.WindowSize = &win
	rig.frames(2)
	rig.click(&root.MenuBtn)
	rig.frames(2)
	if !root.MenuOpen {
		t.Fatal("menu button did not open the root menu")
	}
	move := func(x, y int) {
		rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
		rig.frames(2)
	}
	pathStr := func() string {
		parts := make([]string, 0, 2)
		for _, i := range root.SubMenu.OpenPath() {
			parts = append(parts, strconv.Itoa(i))
		}
		return strings.Join(parts, ".")
	}
	exportY := -1
	for y := 0; y < 400 && exportY < 0; y += 2 {
		move(200, y)
		if pathStr() == "4" {
			exportY = y
		}
	}
	if exportY < 0 {
		t.Fatal("hovering the menu never opened the Export submenu")
	}
	move(200, exportY-40)
	if pathStr() != "" {
		t.Errorf("hovering another row must close the submenu, path=%q", pathStr())
	}
	move(200, exportY)
	if pathStr() != "4" {
		t.Fatalf("re-hover did not reopen, path=%q", pathStr())
	}
	postmanX := -1
	for x := 230; x < 600 && postmanX < 0; x += 4 {
		move(x, exportY)
		if pathStr() == "4.0" {
			postmanX = x
		}
	}
	if postmanX < 0 {
		t.Fatalf("moving right onto the Postman row never opened the versions, path=%q", pathStr())
	}
	if postmanX < 250 {
		t.Errorf("submenu must open to the right of the sidebar, got x=%d", postmanX)
	}
}

func TestPinnedHeaderMenuItemsFire(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 300))
	rig.host.ColList.Axis = layout.Vertical
	root := rig.addCollection("a")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, "r"+strconv.Itoa(i), "GET")
	}
	rig.frames(2)
	rig.host.ColList.Position.First = 30
	rig.host.ColList.Position.Offset = 0
	rig.frames(2)
	if rig.host.ColList.Position.First < 20 {
		t.Fatalf("list did not scroll: First=%d", rig.host.ColList.Position.First)
	}

	root.MenuOpen = true
	rig.frame()
	rig.click(&root.EditBtn)
	if !root.IsRenaming {
		t.Fatal("Rename from the menu of a header whose row is scrolled out must start renaming")
	}
	if root.MenuOpen {
		t.Error("menu must close after an item fired")
	}

	root.IsRenaming = false
	*rig.host.RenamingNode = nil
	before := len(*rig.host.Collections)
	root.MenuOpen = true
	rig.frame()
	rig.click(&root.SepBtn)
	if got := len(*rig.host.Collections); got != before+1 {
		t.Fatalf("Add Separator from a scrolled-out header: collections %d -> %d", before, got)
	}
}

func TestAddEnvironmentCommitsEnvBeingEdited(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.EnvsExpanded = true
	envA := rig.addEnv("e1", "Dev")
	rig.frames(2)

	commits := 0
	rig.host.CommitEditingEnv = func() { commits++ }
	*rig.host.EditingEnv = envA
	rig.click(rig.host.AddEnvBtn)
	if commits != 1 {
		t.Fatalf("adding an environment while another is being edited must commit it first, commits=%d", commits)
	}
	if *rig.host.EditingEnv == envA {
		t.Error("the new environment must become the edited one")
	}
}

func TestPinnedHeaderRenameScrollsRowIntoView(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 300))
	rig.host.ColList.Axis = layout.Vertical
	root := rig.addCollection("a")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, "r"+strconv.Itoa(i), "GET")
	}
	rig.frames(2)
	rig.host.ColList.Position.First = 30
	rig.frames(2)

	root.MenuOpen = true
	rig.frame()
	rig.click(&root.EditBtn)
	rig.frames(2)
	if !root.IsRenaming {
		t.Fatal("rename did not start")
	}
	if got := rig.host.ColList.Position.First; got != 0 {
		t.Fatalf("the renamed row must be scrolled into view, First=%d", got)
	}
}

func TestFastDoubleClickDeliversBothClicks(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 800))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("a")
	rig.addRequest(root, "r", "GET")
	rig.frames(2)

	pos := f32.Pt(120, 40)
	rig.moveTo(pos.X, pos.Y)
	press := pointer.Event{Kind: pointer.Press, Position: pos, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary}
	release := pointer.Event{Kind: pointer.Release, Position: pos, Source: pointer.Mouse}
	rig.r.Queue(press)
	rig.frame()
	rig.r.Queue(release, press)
	rig.frame()
	rig.r.Queue(release)
	rig.frames(2)
	if !root.Expanded {
		t.Fatal("two clicks on a folder must toggle it twice; the second click was lost")
	}
}

func TestEnvDoubleClickRenameKeepsActiveEnv(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 800))
	*rig.host.EnvsExpanded = true
	a := rig.addEnv("e1", "Dev")
	rig.addEnv("e2", "Prod")
	*rig.host.ActiveEnvID = "e2"
	rig.frames(3)

	y := float32(rig.envRowY(0))
	rig.tapAt(80, y)
	rig.tapAt(80, y)
	rig.frame()
	if !a.IsRenaming {
		t.Fatal("double click must start renaming")
	}
	if got := *rig.host.ActiveEnvID; got != "e2" {
		t.Fatalf("double click to rename must not change the active environment, got %q", got)
	}
}
