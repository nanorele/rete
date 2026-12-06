package ui

import (
	"image"
	"testing"

	"rete/internal/ui/flow"
	"rete/internal/ui/tabbar"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
)

func TestDeleteConfirmAnswersEscapeEnterAndButtons(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	ran := 0
	draw := func() {
		rig.frame(func(gtx layout.Context) { u.layoutConfirm(gtx) })
	}
	ask := func() {
		u.askDelete("Delete collection \"A\"?", "2 requests inside it will be deleted.", func() { ran++ })
		if !u.confirm.Open || !u.modalOpen() {
			t.Fatal("setup: the confirmation did not open")
		}
		draw()
		draw()
	}

	ask()
	press(rig, key.NameEscape, 0)
	draw()
	if u.confirm.Open || ran != 0 {
		t.Fatalf("Escape must cancel without running the action (open=%v ran=%d)", u.confirm.Open, ran)
	}

	ask()
	press(rig, key.NameReturn, 0)
	draw()
	if u.confirm.Open || ran != 1 {
		t.Fatalf("Enter must run the action once (open=%v ran=%d)", u.confirm.Open, ran)
	}

	ask()
	u.confirm.CancelBtn.Click()
	draw()
	if u.confirm.Open || ran != 1 {
		t.Fatalf("Cancel must close without running the action (open=%v ran=%d)", u.confirm.Open, ran)
	}

	ask()
	u.confirm.OKBtn.Click()
	draw()
	if u.confirm.Open || ran != 2 {
		t.Fatalf("Delete must run the action (open=%v ran=%d)", u.confirm.Open, ran)
	}
}

func TestModalKeepsTabFocusFromWalkingUnderIt(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	u.askDelete("Delete?", "", func() {})
	draw := func() {
		rig.frame(func(gtx layout.Context) { u.layoutConfirm(gtx) })
	}
	draw()
	draw()
	rig.r.WakeupTime()
	rig.r.Queue(input.SystemEvent{Event: key.Event{Name: key.NameTab, State: key.Press}})
	if _, handled := rig.r.WakeupTime(); !handled {
		t.Fatal("Tab is not consumed while a modal is open: the focus would walk through the controls under the dialog")
	}
}

func TestShortcutsAreInertUnderTheDeleteConfirm(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	tab := linkedTab(t, u, "dirty")
	u.ActiveIdx = 0
	u.askDelete("Delete?", "", func() {})
	draw := func() {
		rig.frame(func(gtx layout.Context) { u.handleContentKeys(gtx) })
	}
	draw()
	press(rig, "W", key.ModShortcut)
	draw()
	press(rig, "S", key.ModShortcut)
	draw()
	if len(u.Tabs) != 1 || u.closeConfirm.Open {
		t.Fatal("Ctrl+W reached the tab under the delete confirmation")
	}
	if got := tab.LinkedNode.Request.URL; got != "https://old.test" {
		t.Fatalf("Ctrl+S saved the tab under the delete confirmation (URL %q)", got)
	}
	u.SidebarSection = "flows"
	u.Flow = flow.NewEditor()
	u.contentLeft = 250
	if u.flowUndoFilters() != nil || u.pressFocusTarget(f32.Pt(400, 300)) != nil {
		t.Fatal("flow shortcuts stay armed under the delete confirmation")
	}
}

func TestScriptWithOnlyAStartNodeCountsAsEmpty(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.Flow = flow.NewEditor()
	u.Flow.CreateNew()
	id := u.Flow.Scenario.ID
	if !u.scriptIsEmpty(id) {
		t.Fatal("a fresh script (start node only) must not need a delete confirmation")
	}
	u.Flow.Scenario.Nodes = append(u.Flow.Scenario.Nodes, flow.NewNode(flow.KindRequest, 300, 200))
	if u.scriptIsEmpty(id) {
		t.Fatal("a script with a request node must be confirmed before deletion")
	}
	u.confirm = actionConfirm{}
	u.SidebarSection = "flows"
	u.contentLeft = 250
	if u.flowUndoFilters() == nil || u.pressFocusTarget(f32.Pt(400, 300)) == nil {
		t.Fatal("setup: flow shortcuts must be armed without a modal")
	}
	if !u.scriptIsEmpty("no-such-script") {
		t.Fatal("a script with no file has nothing to lose")
	}
}

func TestFlowEditorAsksThroughTheAppDialog(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	ed := u.newFlowEditor()
	if ed.ConfirmDelete == nil {
		t.Fatal("the flow editor has no delete confirmation hook: custom blocks are deleted at once")
	}
	ran := false
	ed.ConfirmDelete("Delete block \"B\"?", "This cannot be undone.", func() { ran = true })
	if !u.confirm.Open || ran {
		t.Fatalf("the hook must open the app dialog and wait (open=%v ran=%v)", u.confirm.Open, ran)
	}
	u.resolveConfirm(true)
	if !ran {
		t.Fatal("confirming did not run the delete")
	}
}
