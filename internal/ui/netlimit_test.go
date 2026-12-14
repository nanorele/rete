package ui

import (
	"image"
	"testing"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
)

func TestCloseNetlimit_BeforeInitIsSafe(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui

	if ui.Net.Started() {
		t.Fatal("precondition: netlimit must not be started")
	}
	ui.closeNetlimit()
}

func TestCloseNetlimit_AfterInit(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	ui.initNetlimit()

	if !ui.Net.Started() {
		t.Fatal("initNetlimit did not start the manager")
	}
	ui.closeNetlimit()
	ui.closeNetlimit()
}

func TestNetlimitSectionWiring(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Constraints: layout.Exact(image.Pt(1024, 768)),
	}

	ui.SidebarSection = "netlimit"
	ui.layoutApp(gtx)

	ui.layoutNetlimitBody(gtx)
	ui.layoutNetlimitSection(gtx)
	ui.wireNetTitlebar()

	if !ui.Net.Started() {
		t.Fatal("netlimit manager not started")
	}
}
