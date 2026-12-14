package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"rete/internal/ui/environments"
	"rete/internal/ui/flow"
	"rete/internal/ui/sidebar"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
)

func TestDropHostReflectsUIState(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	ui := rig.ui
	ui.SidebarSection = "har"
	ui.Settings.HideSidebar = true

	h := ui.dropHost()
	if h.Blocked {
		t.Error("dropHost reported blocked with no overlay open")
	}
	if h.SidebarSection != "har" {
		t.Errorf("SidebarSection = %q, want har", h.SidebarSection)
	}
	if !h.SidebarHidden {
		t.Error("SidebarHidden = false, want true")
	}

	ui.SettingsOpen = true
	if !ui.dropHost().Blocked {
		t.Error("dropHost not blocked while settings are open")
	}
	ui.SettingsOpen = false
	ui.EditingEnv = &environments.EnvironmentUI{}
	if !ui.dropHost().Blocked {
		t.Error("dropHost not blocked while editing an environment")
	}
}

func TestOnOSFilesDragged_TracksActiveState(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	ui := rig.ui
	ui.initDropzones()

	rig.frame(func(gtx layout.Context) { ui.rebuildDropZones(gtx) })

	ui.onOSFilesDragged(f32.Pt(600, 400), true)
	rig.frame(func(gtx layout.Context) { ui.layoutDropOverlay(gtx) })

	ui.onOSFilesDragged(f32.Pt(0, 0), false)
	rig.frame(func(gtx layout.Context) { ui.layoutDropOverlay(gtx) })
}

func TestOnOSFilesDragged_BlockedWhileSettingsOpen(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	ui := rig.ui
	ui.initDropzones()
	ui.SettingsOpen = true

	ui.onOSFilesDragged(f32.Pt(600, 400), true)
	rig.frame(func(gtx layout.Context) { ui.layoutDropOverlay(gtx) })
}

func dropGtx(sz image.Point) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
	}
}

func dropFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func libraryTestUI(t *testing.T) *AppUI {
	t.Helper()
	ui := harTestUI(t)
	ui.SidebarSection = "requests"
	ui.SidebarWidth = 260
	ui.Drop.TopY = 30
	ui.sidebarZones = []sidebar.DropZoneRect{
		{ID: "collections", Rect: image.Rect(36, 0, 260, 320)},
		{ID: "scripts", Rect: image.Rect(36, 320, 260, 430)},
		{ID: "variables", Rect: image.Rect(36, 430, 260, 570)},
	}
	ui.rebuildDropZones(dropGtx(image.Pt(1000, 700)))
	return ui
}

func TestDropPipeline_CollectionsZone(t *testing.T) {
	ui := libraryTestUI(t)

	p := dropFile(t, "c.json", `{"info":{"name":"Dropped Coll"},"item":[{"name":"R"}]}`)
	ui.onOSFilesDropped([]string{p}, f32.Pt(100, 100))
	ui.drainDroppedFiles()

	select {
	case col := <-ui.ColLoadedChan:
		if col == nil || col.Data == nil || col.Data.Name != "Dropped Coll" {
			t.Fatalf("collection zone imported wrong data: %+v", col)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dropping on the collections zone must import a collection")
	}
}

func TestDropPipeline_VariablesZone(t *testing.T) {
	ui := libraryTestUI(t)

	p := dropFile(t, "e.json", `{"name":"Dropped Env","values":[{"key":"k","value":"v"}]}`)
	ui.onOSFilesDropped([]string{p}, f32.Pt(100, 500))
	ui.drainDroppedFiles()

	select {
	case env := <-ui.EnvLoadedChan:
		if env == nil || env.Data == nil || env.Data.Name != "Dropped Env" {
			t.Fatalf("variables zone imported wrong data: %+v", env)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dropping on the variables zone must import an environment")
	}
}

func TestDropPipeline_ScriptsZone(t *testing.T) {
	ui := libraryTestUI(t)

	before := len(flow.ListScenarios())
	p := dropFile(t, "s.json", `{"name":"Dropped Script","nodes":[{"id":"n1","kind":1,"x":80,"y":200}]}`)
	ui.onOSFilesDropped([]string{p}, f32.Pt(100, 400))
	ui.drainDroppedFiles()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(flow.ListScenarios()) > before {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("dropping on the scripts zone must import a scenario")
}

func TestDropPipeline_HARZoneLoadsArchive(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.Drop.TopY = 30
	ui.rebuildDropZones(dropGtx(image.Pt(1000, 700)))

	p := dropFile(t, "drop.har", harDropDoc)
	ui.onOSFilesDropped([]string{p}, f32.Pt(500, 400))
	ui.drainDroppedFiles()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ui.HARView.DrainLoads() && ui.HARView.Doc != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("dropping on the HAR zone must load the archive")
}

func TestDropPipeline_OutsideZonesFallsBackToHAR(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()

	p := dropFile(t, "drop.har", harDropDoc)
	ui.onOSFilesDropped([]string{p}, f32.Pt(9999, 9999))
	ui.drainDroppedFiles()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ui.HARView.DrainLoads() && ui.HARView.Doc != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("HAR section drop must still load even with no zone hit")
}

func TestRouteDroppedFiles_HAR(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()

	dir := t.TempDir()
	p := filepath.Join(dir, "drop.har")
	if err := os.WriteFile(p, []byte(harRunDoc), 0o644); err != nil {
		t.Fatal(err)
	}

	ui.onOSFilesDropped([]string{p}, f32.Point{})
	ui.drainDroppedFiles()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ui.HARView.DrainLoads() && ui.HARView.Doc != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ui.HARView.Doc == nil {
		t.Fatal("dropping a .har in the HAR section must load it")
	}
	if len(ui.HARView.Doc.Entries) != 2 {
		t.Errorf("loaded entries = %d, want 2", len(ui.HARView.Doc.Entries))
	}
}
