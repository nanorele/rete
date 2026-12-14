package sidebar

import (
	"strconv"
	"testing"

	"rete/internal/ui/collections"
)

func offscreenSourceDragHost(t *testing.T, cursorDY float32) (*Host, []*collections.CollectionNode) {
	t.Helper()
	host, cleanup := newTestHost()
	t.Cleanup(cleanup)

	root := mkNode("root", true)
	root.Expanded = true
	for i := 0; i < 9; i++ {
		root.Children = append(root.Children, mkNode("r"+strconv.Itoa(i), false))
	}
	col := &collections.ParsedCollection{ID: "col", Name: "root", Root: root}
	collections.AssignParents(root, nil, col)
	recalcDepth(root, 0)
	*host.Collections = []*collections.CollectionUI{{Data: col}}
	visible := append([]*collections.CollectionNode{root}, root.Children...)
	*host.VisibleCols = visible

	*host.ColRowH = 24
	(*host.ColRowYs)[3] = 100
	(*host.ColRowYs)[4] = 130
	(*host.ColRowYs)[5] = 150
	*host.ColAfterLastY = 174

	*host.DraggedNode = visible[1]
	*host.DragNodeActive = true
	*host.DragNodeOriginX = 12
	*host.DragNodeCurrentX = 12
	*host.DragNodeOriginY = 0
	*host.DragNodeCurrentY = cursorDY
	return host, visible
}

func TestDragNodeDropDeterministicOffscreen(t *testing.T) {
	host, visible := offscreenSourceDragHost(t, 60)
	first, ok := dragNodeDrop(host, unitMetric())
	if !ok {
		t.Fatal("expected a drop target")
	}
	for i := 0; i < 200; i++ {
		got, ok := dragNodeDrop(host, unitMetric())
		if !ok || got != first {
			t.Fatalf("call %d: the drop slot of an off-screen source changed between identical calls: line %d insert %d, then line %d insert %d", i, first.lineIdx, first.insertIdx, got.lineIdx, got.insertIdx)
		}
	}
	if first.parent != visible[0] || first.lineIdx != 3 || first.insertIdx != 2 {
		t.Errorf("an off-screen source must be placed from the nearest laid-out row: got parent=%q line %d insert %d, want root line 3 insert 2", parentName(first.parent), first.lineIdx, first.insertIdx)
	}
}

func TestDragNodeDropUsesOffscreenRowHeights(t *testing.T) {
	host, visible := offscreenSourceDragHost(t, 66)
	visible[1].RowHeightPx = 40
	visible[2].RowHeightPx = 24
	drop, ok := dragNodeDrop(host, unitMetric())
	if !ok {
		t.Fatal("expected a drop target")
	}
	if drop.lineIdx != 3 {
		t.Errorf("rows above the viewport must be measured by their own heights (40+24 px above y=100 puts the cursor at 102): got line %d, want 3", drop.lineIdx)
	}
}

func TestCommitNodeDropMatchesDrawnLine(t *testing.T) {
	for trial := 0; trial < 30; trial++ {
		host, visible := offscreenSourceDragHost(t, 60)
		src := visible[1]
		shown, ok := dragNodeDrop(host, unitMetric())
		if !ok || shown.lineIdx < 0 || shown.lineIdx >= len(visible) {
			t.Fatalf("trial %d: setup: no insert line, got %+v ok=%v", trial, shown, ok)
		}
		below := visible[shown.lineIdx]
		commitNodeDrop(host, src, unitMetric())
		at := siblingIndex(src)
		siblings := src.Parent.Children
		if at < 0 || at+1 >= len(siblings) || siblings[at+1] != below {
			next := "<end>"
			if at >= 0 && at+1 < len(siblings) {
				next = siblings[at+1].Name
			}
			t.Fatalf("trial %d: the insert line was shown above %q but the node was dropped above %q", trial, below.Name, next)
		}
	}
}
