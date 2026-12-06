package sidebar

import (
	"fmt"
	"image"
	"testing"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
)

func TestPinnedHeaderMenuItemsFire(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 300))
	rig.host.ColList.Axis = layout.Vertical
	root := rig.addCollection("a")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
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
		rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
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

func TestWheelOverSidebarScrollbarScrollsList(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 800))
	*rig.host.EnvsExpanded = false
	root := rig.addCollection("a")
	for i := 0; i < 60; i++ {
		rig.addRequest(root, fmt.Sprintf("r%d", i), "GET")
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
