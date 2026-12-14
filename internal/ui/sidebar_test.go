package ui

import (
	"image"
	"reflect"
	"testing"
	"time"

	"rete/internal/ui/collections"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
)

func TestSidebarWidthDragSmooth(t *testing.T) {
	rig := newAppSliderRig(t)
	for i := 0; i < 4; i++ {
		rig.frame()
	}
	y := 400
	x := rig.findSidebarHandle(t, y)
	t.Logf("handle at x=%d width=%d", x, rig.ui.SidebarWidth)

	rig.pressAt(x, float32(y))
	pos := float32(x)
	var widths []int
	for i := 0; i < 40; i++ {
		pos += 1
		rig.movePt(pos, float32(y))
		widths = append(widths, rig.ui.SidebarWidth)
	}
	steady := len(widths)
	for i := 0; i < 160; i++ {
		pos -= 1
		rig.movePt(pos, float32(y))
		widths = append(widths, rig.ui.SidebarWidth)
	}
	past := len(widths)
	tremor := []float32{1.2, -1.2, 0.8, -1.1, 1.3, -1.2}
	for i := 0; i < 18; i++ {
		pos += tremor[i%len(tremor)]
		rig.movePt(pos, float32(y))
		widths = append(widths, rig.ui.SidebarWidth)
	}
	rig.release(int(pos), float32(y))
	t.Logf("widths=%v", widths)

	for i := 1; i < steady; i++ {
		if widths[i] < widths[i-1] {
			t.Fatalf("width rolled back while growing on step %d: %d -> %d", i, widths[i-1], widths[i])
		}
	}
	for i := steady + 1; i < past; i++ {
		if widths[i] > widths[i-1] {
			t.Fatalf("width rolled back while shrinking on step %d: %d -> %d", i, widths[i-1], widths[i])
		}
	}
	min := widths[past-1]
	for i := past; i < len(widths); i++ {
		if widths[i] != min {
			t.Fatalf("tremor past the min moved sidebar on step %d: %d -> %d", i, min, widths[i])
		}
	}
}

func TestSidebarEnvSectionDragSmooth(t *testing.T) {
	rig := newAppSliderRig(t)
	rig.ui.ColsExpanded = true
	rig.ui.EnvsExpanded = true
	rig.ui.ScriptsExpanded = true
	for i := 0; i < 4; i++ {
		rig.frame()
	}

	x := 150
	divY := -1
	base := rig.ui.envDivY
	if base <= 0 {
		t.Fatalf("env divider offset not recorded")
	}
	for off := 10; off < 60; off++ {
		y := base + off
		if y >= rig.sz.Y {
			break
		}
		rig.pressAt(x, float32(y))
		grabbed := rig.ui.SidebarEnvDrag.Pressed()
		rig.release(x, float32(y))
		rig.ui.ColsExpanded = true
		rig.ui.EnvsExpanded = true
		rig.ui.ScriptsExpanded = true
		rig.frame()
		if grabbed {
			divY = y
			break
		}
	}
	if divY < 0 {
		t.Fatalf("env divider not found near offset %d", base)
	}
	t.Logf("env divider at y=%d envH=%d", divY, rig.ui.SidebarEnvHeight)

	rig.pressAt(x, float32(divY))
	if !rig.ui.SidebarEnvDrag.Pressed() {
		t.Fatalf("env drag did not grab at y=%d", divY)
	}
	pos := float32(divY)
	var heights []int
	for i := 0; i < 50; i++ {
		pos -= 1
		rig.movePt(float32(x), pos)
		heights = append(heights, rig.ui.SidebarEnvHeight)
	}
	grow := len(heights)
	for i := 0; i < 50; i++ {
		pos += 1
		rig.movePt(float32(x), pos)
		heights = append(heights, rig.ui.SidebarEnvHeight)
	}
	rig.release(x, pos)
	t.Logf("heights=%v", heights)

	for i := 1; i < grow; i++ {
		if heights[i] < heights[i-1] {
			t.Fatalf("env height rolled back while growing on step %d: %d -> %d", i, heights[i-1], heights[i])
		}
		if heights[i]-heights[i-1] > 2 {
			t.Fatalf("env height jumped on step %d: %d -> %d", i, heights[i-1], heights[i])
		}
	}
	for i := grow + 1; i < len(heights); i++ {
		if heights[i] > heights[i-1] {
			t.Fatalf("env height rolled back while shrinking on step %d: %d -> %d", i, heights[i-1], heights[i])
		}
	}
}

type dropGapRig struct {
	ui  *AppUI
	r   input.Router
	sz  image.Point
	now time.Time
}

func newDropGapRig(t *testing.T) (*dropGapRig, *collections.CollectionNode) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true

	folder := func(name string) *collections.CollectionNode {
		return &collections.CollectionNode{Name: name, IsFolder: true, Expanded: true}
	}
	root := folder("API")
	f1, f2, f3 := folder("folder 1"), folder("folder 2"), folder("folder 3")
	c1, c2 := folder("child 1"), folder("child 2")
	f1.Children = []*collections.CollectionNode{c1}
	f2.Children = []*collections.CollectionNode{c2}
	root.Children = []*collections.CollectionNode{f1, f2, f3}
	col := &collections.ParsedCollection{ID: "c1", Name: "API", Root: root}
	collections.AssignParents(root, nil, col)
	var depth func(n *collections.CollectionNode, d int)
	depth = func(n *collections.CollectionNode, d int) {
		n.Depth = d
		for _, c := range n.Children {
			depth(c, d+1)
		}
	}
	depth(root, 0)
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	return &dropGapRig{ui: ui, sz: image.Pt(1100, 800), now: time.Unix(1700000000, 0)}, root
}

func (rig *dropGapRig) frame() {
	rig.now = rig.now.Add(16 * time.Millisecond)
	ops := new(op.Ops)
	gtx := layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.sz),
		Now:         rig.now,
		Source:      rig.r.Source(),
	}
	rig.ui.layoutApp(gtx)
	rig.r.Frame(ops)
}

func (rig *dropGapRig) send(ev pointer.Event) {
	ev.Source = pointer.Mouse
	rig.r.Queue(ev)
	rig.frame()
}

func (rig *dropGapRig) rowCenters(t *testing.T, x float32) map[string]float32 {
	t.Helper()
	tops := map[string]float32{}
	bottoms := map[string]float32{}
	for y := float32(20); y < 500; y += 2 {
		rig.send(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y)})
		for _, n := range rig.ui.VisibleCols {
			if n.RowHovered {
				if _, seen := tops[n.Name]; !seen {
					tops[n.Name] = y
				}
				bottoms[n.Name] = y
			}
		}
	}
	centers := map[string]float32{}
	for name, top := range tops {
		centers[name] = (top + bottoms[name]) / 2
	}
	return centers
}

func TestSidebarRealDragBetweenExpandedFolders(t *testing.T) {
	rig, root := newDropGapRig(t)
	for i := 0; i < 4; i++ {
		rig.frame()
	}

	const x = 120
	centers := rig.rowCenters(t, x)
	for _, name := range []string{"API", "folder 1", "child 1", "folder 2", "child 2", "folder 3"} {
		if _, ok := centers[name]; !ok {
			t.Fatalf("row %q not found by hover scan; got %v", name, centers)
		}
	}

	src := centers["folder 3"]
	dst := (centers["child 1"] + centers["folder 2"]) / 2
	rig.send(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, src), Buttons: pointer.ButtonPrimary})
	for y := src; y > dst; y -= 4 {
		rig.send(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary})
	}
	rig.send(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, dst), Buttons: pointer.ButtonPrimary})
	rig.send(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, dst)})
	rig.frame()

	names := make([]string, 0, len(root.Children))
	for _, c := range root.Children {
		names = append(names, c.Name)
	}
	if len(names) != 3 || names[0] != "folder 1" || names[1] != "folder 3" || names[2] != "folder 2" {
		t.Fatalf("root children = %v, want [folder 1, folder 3, folder 2]", names)
	}
	f3 := root.Children[1]
	if f3.Depth != 1 || f3.Parent != root {
		t.Fatalf("folder 3 nested wrongly: depth=%d parent=%q", f3.Depth, f3.Parent.Name)
	}
	if len(root.Children[0].Children) != 1 || len(root.Children[2].Children) != 1 {
		t.Fatalf("sibling folders must be untouched: f1=%d f2=%d children",
			len(root.Children[0].Children), len(root.Children[2].Children))
	}
}

func TestSidebarHost_PointerStateIsStableAcrossFrames(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	a := reflect.ValueOf(rig.ui.sidebarHost()).Elem()
	b := reflect.ValueOf(rig.ui.sidebarHost()).Elem()
	for i := 0; i < a.NumField(); i++ {
		f := a.Type().Field(i)
		if f.Type.Kind() != reflect.Pointer {
			continue
		}
		if a.Field(i).IsNil() {
			t.Errorf("sidebarHost().%s is nil: per-frame hosts must alias AppUI state, a lazily allocated widget loses its events every frame", f.Name)
			continue
		}
		if a.Field(i).Pointer() != b.Field(i).Pointer() {
			t.Errorf("sidebarHost().%s differs between two calls", f.Name)
		}
	}
}
