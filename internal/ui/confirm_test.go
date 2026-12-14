package ui

import (
	"image"
	"testing"

	"rete/internal/ui/tabbar"
	"rete/internal/ui/workspace"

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

func TestReview5FlowCanvasKeepsKeyboardFocusAfterAConfirmation(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	u.Tabs = append(u.Tabs, workspace.NewRequestTab("req"))
	u.SidebarSection = "flows"
	u.Flow = u.newFlowEditor()
	u.Flow.CreateNew()
	draw := func() layout.Context {
		return rig.frame(func(gtx layout.Context) { u.layoutApp(gtx) })
	}
	draw()
	gtx := draw()
	gtx.Execute(key.FocusCmd{Tag: u.Flow})
	draw()
	if !draw().Focused(u.Flow) {
		t.Skip("setup: the canvas does not take keyboard focus in this rig")
	}

	u.Flow.ConfirmDelete("Delete block \"B\"?", "This cannot be undone.", func() {})
	draw()
	draw()
	press(rig, key.NameReturn, 0)
	draw()
	if u.confirm.Open {
		t.Fatal("setup: Enter must answer the confirmation")
	}
	draw()
	if !draw().Focused(u.Flow) {
		t.Fatal("after the confirmation closes the canvas has no keyboard focus: Delete, Ctrl+C, Ctrl+V and Ctrl+D do nothing until the canvas is clicked again")
	}
}
