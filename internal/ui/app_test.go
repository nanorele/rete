package ui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/browser/engine"
	"rete/internal/browser/profile"
	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/assets/fonts"
	"rete/internal/ui/collections"
	"rete/internal/ui/colorpicker"
	"rete/internal/ui/environments"
	explorerui "rete/internal/ui/explorer"
	"rete/internal/ui/flow"
	harui "rete/internal/ui/har"
	"rete/internal/ui/mitm"
	"rete/internal/ui/modal"
	"rete/internal/ui/settings"
	"rete/internal/ui/sidebar"
	"rete/internal/ui/tabbar"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/internal/ui/workspace"
	"rete/pkg/forward"
	"rete/pkg/har"
	"rete/pkg/ws"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/gpu/headless"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/system"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
	"golang.org/x/image/math/fixed"
)

func TestAppUILayouts(t *testing.T) {
	setupTestConfigDir(t)
	win := new(app.Window)
	ui := NewAppUI()
	ui.Window = win

	ui.Tabs = nil
	tab := workspace.NewRequestTab("Test")
	ui.Tabs = append(ui.Tabs, tab)
	ui.ActiveIdx = 0

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1024, 768)),
		Now:         time.Now(),
	}

	ui.layoutApp(gtx)
	ui.layoutContent(gtx)

	ui.TabBar.TabCtxMenuIdx = 0
	ui.closeTab(0)
	ui.layoutContent(gtx)

	ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("T1"), workspace.NewRequestTab("T2"))
	ui.ActiveIdx = 0

	keep := 0
	for i := len(ui.Tabs) - 1; i >= 0; i-- {
		if i != keep {
			ui.closeTab(i)
		}
	}
	ui.layoutContent(gtx)

	ui.closeAllSidebarMenus()
}

func TestAppUIHelpers(t *testing.T) {
	setupTestConfigDir(t)
	win := new(app.Window)
	ui := NewAppUI()
	ui.Window = win

	env := &model.ParsedEnvironment{ID: "e1", Name: "E1", Vars: []model.EnvVar{{Key: "k", Value: "v"}}}
	ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: env})
	ui.ActiveEnvID = "e1"
	ui.activeEnvDirty = true

	ui.refreshActiveEnv()
	if ui.activeEnvVars["k"] != "v" {
		t.Errorf("expected active env var k=v")
	}

	ui.Tabs = nil
	req := &model.ParsedRequest{
		Name: "Req",
		URL:  "http://example.com",
	}
	col := &collections.ParsedCollection{
		Root: &collections.CollectionNode{
			Request: req,
		},
	}
	col.Root.Collection = col

	ui.openRequestInTab(col.Root)
	if len(ui.Tabs) != 1 {
		t.Errorf("expected 1 tab to be opened, got %d", len(ui.Tabs))
	}

	ui.openRequestInTab(col.Root)
	if len(ui.Tabs) != 1 {
		t.Errorf("expected still 1 tab, got %d", len(ui.Tabs))
	}
}

func TestImportDroppedData(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)

	colJSON := `{"info": {"name": "Dropped Col"}, "item": [{"name":"req"}]}`
	ui.importDroppedData([]byte(colJSON))
	select {
	case c := <-ui.ColLoadedChan:
		if c.Data.Name != "Dropped Col" {
			t.Errorf("expected Dropped Col, got %s", c.Data.Name)
		}
	case <-time.After(2 * time.Second):
		t.Errorf("collection not imported: timeout")
	}

	envJSON := `{"name": "Dropped Env", "values": [{"key":"k","value":"v"}]}`
	ui.importDroppedData([]byte(envJSON))
	select {
	case e := <-ui.EnvLoadedChan:
		if e.Data.Name != "Dropped Env" {
			t.Errorf("expected Dropped Env, got %s", e.Data.Name)
		}
	case c := <-ui.ColLoadedChan:
		t.Errorf("misparsed as collection: %s", c.Data.Name)
	case <-time.After(2 * time.Second):
		t.Errorf("environment not imported: timeout")
	}
}

func TestRevealLinkedNode(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	col := &collections.ParsedCollection{
		ID: "col1",
		Root: &collections.CollectionNode{
			IsFolder: true,
			Children: []*collections.CollectionNode{
				{Name: "Target", Request: &model.ParsedRequest{}},
			},
		},
	}
	col.Root.Collection = col
	col.Root.Children[0].Parent = col.Root
	col.Root.Children[0].Collection = col

	tab := workspace.NewRequestTab("test")
	tab.LinkedNode = col.Root.Children[0]
	wrap := tab
	ui.Tabs = append(ui.Tabs, wrap)

	ui.revealLinkedNode(wrap)
	if !col.Root.Expanded {
		t.Errorf("expected parent folder to be expanded")
	}
}

func TestRelinkTabs(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	tab := workspace.NewRequestTab("test")
	tab.PendingColID = "col1"
	tab.PendingNodePath = []int{0}
	ui.Tabs = append(ui.Tabs, tab)

	tab.LinkedNode = &collections.CollectionNode{}
	ui.relinkTabs()
	if tab.PendingColID != "col1" {
		t.Errorf("expected PendingColID to be preserved")
	}
	tab.LinkedNode = nil

	ui.relinkTabs()
	if tab.LinkedNode != nil {
		t.Errorf("expected nil link")
	}

	col := &collections.ParsedCollection{
		ID: "col1",
		Root: &collections.CollectionNode{
			IsFolder: true,
			Children: []*collections.CollectionNode{
				{Name: "Target", Request: &model.ParsedRequest{}},
			},
		},
	}
	col.Root.Collection = col
	col.Root.Children[0].Parent = col.Root
	col.Root.Children[0].Collection = col
	ui.Collections = append(ui.Collections, &collections.CollectionUI{Data: col})

	ui.relinkTabs()
	if tab.LinkedNode == nil {
		t.Errorf("tab not relinked, PendingColID was %s", tab.PendingColID)
	} else if tab.LinkedNode.Name != "Target" {
		t.Errorf("relinked to wrong node: %s", tab.LinkedNode.Name)
	}

	tab2 := workspace.NewRequestTab("test2")
	tab2.PendingColID = "col1"
	tab2.PendingNodePath = []int{99}
	ui.Tabs = append(ui.Tabs, tab2)
	ui.relinkTabs()
	if tab2.LinkedNode != nil {
		t.Errorf("expected no link for invalid path")
	}

	ui.Collections = append(ui.Collections, &collections.CollectionUI{Data: &collections.ParsedCollection{ID: "col-nil-root"}})
	tab3 := workspace.NewRequestTab("test3")
	tab3.PendingColID = "col-nil-root"
	tab3.PendingNodePath = []int{0}
	ui.Tabs = append(ui.Tabs, tab3)
	ui.relinkTabs()
	if tab3.LinkedNode != nil {
		t.Errorf("expected no link for nil root collection")
	}
}

func TestScheduleCollectionFlush(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	col := &collections.ParsedCollection{ID: "c1"}
	ui.markCollectionDirty(col)
	if _, ok := ui.dirtyCollections["c1"]; !ok {
		t.Errorf("collection not marked dirty")
	}
}

func TestBuildStateSnapshot(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	tab := workspace.NewRequestTab("test")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com")
	tab.AddHeader("H1", "V1")
	tab.SplitRatio = 0.4
	tab.SaveToFilePath = "some/path"
	tab.LinkedNode = &collections.CollectionNode{
		Name:       "node1",
		Collection: &collections.ParsedCollection{ID: "col1"},
	}

	root := &collections.CollectionNode{Name: "root", IsFolder: true, Children: []*collections.CollectionNode{tab.LinkedNode}}
	tab.LinkedNode.Parent = root
	tab.LinkedNode.Collection.Root = root

	ui.Tabs = append(ui.Tabs, tab)
	ui.ActiveIdx = 1
	ui.ActiveEnvID = "env1"

	snap := ui.buildStateSnapshot()
	if snap.ActiveEnvID != "env1" {
		t.Errorf("expected active env env1")
	}
	if len(snap.Tabs) < 2 {
		t.Errorf("expected at least 2 tabs")
	}

	lastTab := snap.Tabs[len(snap.Tabs)-1]
	if lastTab.Method != "POST" || lastTab.URL != "http://example.com" {
		t.Errorf("tab state not captured correctly")
	}
	if lastTab.CollectionID != "col1" {
		t.Errorf("linked collection not captured")
	}

	tab2 := workspace.NewRequestTab("unlinked")
	tab2.LinkedNode = &collections.CollectionNode{
		Collection: &collections.ParsedCollection{ID: "col2"},
	}

	ui.Tabs = append(ui.Tabs, tab2)
	snap2 := ui.buildStateSnapshot()
	lastTab2 := snap2.Tabs[len(snap2.Tabs)-1]
	if lastTab2.CollectionID != "col2" {
		t.Errorf("expected collection ID col2")
	}
	if len(lastTab2.NodePath) != 0 {
		t.Errorf("expected empty node path for orphaned node")
	}
}

func TestAppUIStateLoad(t *testing.T) {
	setupTestConfigDir(t)

	state := persist.AppState{
		ActiveIdx: 0,
		Tabs: []persist.TabState{
			{Title: "Saved Tab", Method: "GET", URL: "http://saved.example"},
		},
	}
	data, _ := json.Marshal(state)
	_ = os.MkdirAll(filepath.Dir(persist.StateFilePath()), 0755)
	_ = os.WriteFile(persist.StateFilePath(), data, 0644)

	ui := NewAppUI()
	if len(ui.Tabs) != 1 || ui.Tabs[0].Title != "Saved Tab" {
		t.Errorf("expected 1 tab loaded from state, got %d (title=%s)", len(ui.Tabs), ui.Tabs[0].Title)
	}
}

func TestAppUI_ExtraPaths(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)

	ui.Tabs = nil
	gtx := layout.Context{Ops: new(op.Ops)}
	ui.layoutContent(gtx)
	if len(ui.Tabs) != 1 {
		t.Errorf("expected 1 tab auto-created")
	}

	ui.saveStateSync()

	ui.markCollectionDirty(nil)
}

func TestAppUIStateLoad_Corrupted(t *testing.T) {
	_ = setupTestConfigDir(t)
	_ = os.MkdirAll(filepath.Dir(persist.StateFilePath()), 0755)
	_ = os.WriteFile(persist.StateFilePath(), []byte("invalid json"), 0644)

	ui := NewAppUI()

	if len(ui.Tabs) != 1 {
		t.Errorf("expected fallback to default tab")
	}
}

func TestAppUIStateLoad_LegacyMonoFontRewrites(t *testing.T) {
	_ = setupTestConfigDir(t)
	_ = os.MkdirAll(filepath.Dir(persist.StateFilePath()), 0755)
	legacy := `{"tabs":[],"active_idx":0,"settings":{"theme":"dark","mono_font":"Ubuntu Mono","ui_text_size":14}}`
	_ = os.WriteFile(persist.StateFilePath(), []byte(legacy), 0644)

	ui := NewAppUI()
	if !ui.saveNeeded {
		t.Fatalf("expected saveNeeded=true after loading legacy state.json with mono_font")
	}

	ui.saveStateSync()
	rewritten, err := os.ReadFile(persist.StateFilePath())
	if err != nil {
		t.Fatalf("read after flush: %v", err)
	}
	if strings.Contains(string(rewritten), "mono_font") {
		t.Errorf("state.json still contains 'mono_font' after rewrite:\n%s", rewritten)
	}
}

func TestAppUIStateLoad_NilWrap(t *testing.T) {
	_ = setupTestConfigDir(t)
	state := persist.AppState{
		Tabs: []persist.TabState{
			{Title: "Nil Wrap", ReqWrapEnabled: nil},
		},
	}
	data, _ := json.Marshal(state)
	_ = os.MkdirAll(filepath.Dir(persist.StateFilePath()), 0755)
	_ = os.WriteFile(persist.StateFilePath(), data, 0644)

	ui := NewAppUI()
	if !ui.Tabs[0].ReqWrapEnabled {
		t.Errorf("expected default true for nil ReqWrapEnabled")
	}
}

func filtersContainKey(ui *AppUI, name key.Name) bool {
	for _, f := range ui.contentKeyFilters() {
		if kf, ok := f.(key.Filter); ok && kf.Name == name && kf.Required == key.ModShortcut {
			return true
		}
	}
	return false
}

func undoFiltersContainKey(ui *AppUI, name key.Name) bool {
	for _, f := range ui.flowUndoFilters() {
		if kf, ok := f.(key.Filter); ok && kf.Name == name && kf.Required == key.ModShortcut {
			return true
		}
	}
	return false
}

func TestContentKeyFiltersUndoOnlyInFlows(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)

	for _, section := range []string{"collections", "flows"} {
		ui.SidebarSection = section
		if filtersContainKey(ui, "Z") || filtersContainKey(ui, "Y") {
			t.Errorf("%s: Ctrl+Z/Y must never be drained before the content (it would steal undo from focused editors)", section)
		}
		for _, n := range []key.Name{"S", "W", "F", key.NameReturn} {
			if !filtersContainKey(ui, n) {
				t.Errorf("%s: Ctrl+%s must remain a window-level filter", section, string(n))
			}
		}
	}

	ui.SidebarSection = "collections"
	if undoFiltersContainKey(ui, "Z") || undoFiltersContainKey(ui, "Y") {
		t.Error("the scenario undo fallback must exist only in the flows section")
	}
	ui.SidebarSection = "flows"
	if !undoFiltersContainKey(ui, "Z") || !undoFiltersContainKey(ui, "Y") {
		t.Error("the flows section must keep a Ctrl+Z/Y fallback for the scenario")
	}
}

type flowKeysRig struct {
	t  *testing.T
	ui *AppUI
	r  input.Router
}

func newFlowKeysRig(t *testing.T) *flowKeysRig {
	t.Helper()
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.SidebarSection = "flows"
	rig := &flowKeysRig{t: t, ui: ui}
	rig.frame(nil)
	rig.frame(nil)
	return rig
}

func (rig *flowKeysRig) frame(before func(gtx layout.Context)) {
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1200, 800)),
		Now:         time.Now(),
		Source:      rig.r.Source(),
	}
	if before != nil {
		before(gtx)
	}
	rig.ui.layoutApp(gtx)
	rig.r.Frame(gtx.Ops)
}

func (rig *flowKeysRig) focus(tag any) {
	rig.frame(func(gtx layout.Context) { gtx.Execute(key.FocusCmd{Tag: tag}) })
	rig.frame(nil)
	if !rig.r.Source().Focused(tag) {
		rig.t.Fatal("setup: target did not take focus")
	}
}

func (rig *flowKeysRig) pressAt(name key.Name, mods key.Modifiers) {
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press}, key.Event{Name: name, Modifiers: mods, State: key.Release})
	rig.frame(nil)
	rig.frame(nil)
}

func TestFlowBodyEditorOwnsUndoInsideTheApp(t *testing.T) {
	rig := newFlowKeysRig(t)
	ed := rig.ui.Flow
	n := flow.NewNode(flow.KindRequest, 120, 120)
	ed.Scenario.Nodes = append(ed.Scenario.Nodes, n)
	rig.frame(nil)
	rig.frame(nil)
	nodes := len(ed.Scenario.Nodes)

	body := n.CanvasBodyEditor()
	rig.focus(body)
	rig.r.Queue(key.EditEvent{Text: "hello"})
	rig.frame(nil)
	rig.frame(nil)
	if got := body.Text(); got != "hello" {
		t.Fatalf("setup: typing must reach the body, got %q", got)
	}

	rig.pressAt("Z", key.ModShortcut)
	if got := body.Text(); got != "" {
		t.Errorf("Ctrl+Z with the node body focused must undo the text, got %q", got)
	}
	if len(ed.Scenario.Nodes) != nodes {
		t.Errorf("Ctrl+Z with the node body focused must not undo the scenario, nodes = %d", len(ed.Scenario.Nodes))
	}
	rig.pressAt("Y", key.ModShortcut)
	if got := body.Text(); got != "hello" {
		t.Errorf("Ctrl+Y with the node body focused must redo the text, got %q", got)
	}

	rig.frame(func(gtx layout.Context) { gtx.Execute(key.FocusCmd{Tag: nil}) })
	rig.frame(nil)
	ed.Scenario.Nodes = append(ed.Scenario.Nodes, flow.NewNode(flow.KindDelay, 500, 120))
	rig.frame(nil)
	if rig.r.Source().Focused(body) {
		t.Fatal("setup: body must be blurred")
	}
	ed.PushHistory()
	ed.Scenario.Nodes = append(ed.Scenario.Nodes, flow.NewNode(flow.KindDelay, 700, 120))
	before := len(ed.Scenario.Nodes)
	rig.pressAt("Z", key.ModShortcut)
	if len(ed.Scenario.Nodes) != before-1 {
		t.Errorf("Ctrl+Z with nothing focused must fall back to the scenario undo, nodes = %d", len(ed.Scenario.Nodes))
	}
	if got := body.Text(); got != "hello" {
		t.Errorf("the scenario undo must not touch the body text, got %q", got)
	}
}

func setupTestConfigDir(t *testing.T) string {
	tempDir := t.TempDir()

	configPath := filepath.Join(tempDir, "rete-test")
	persist.SetConfigOverride(configPath)

	t.Cleanup(func() {
		persist.SetConfigOverride("")
	})

	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", tempDir)
	case "darwin":
		t.Setenv("HOME", tempDir)
	default:
		t.Setenv("XDG_CONFIG_HOME", tempDir)
	}

	return tempDir
}

func TestMonoFontShapesAsterisksUniformly(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	sh := ui.Theme.Shaper
	for _, txt := range []string{"***", "*****", "->", "!="} {
		sh.LayoutString(text.Parameters{
			Font:     widgets.MonoFont,
			PxPerEm:  fixed.I(14),
			MaxWidth: 1 << 20,
			Locale:   system.Locale{Language: "EN", Direction: system.LTR},
		}, txt)
		var glyphs []text.Glyph
		for {
			g, ok := sh.NextGlyph()
			if !ok {
				break
			}
			glyphs = append(glyphs, g)
		}
		if len(glyphs) != len([]rune(txt)) {
			t.Errorf("%q: %d glyphs for %d runes, glyphs must not merge into ligatures", txt, len(glyphs), len([]rune(txt)))
		}
		if txt[0] != '*' {
			continue
		}
		for _, g := range glyphs {
			if g.ID != glyphs[0].ID || g.Offset != glyphs[0].Offset {
				t.Errorf("%q: every asterisk must use the same glyph: %v", txt, glyphs)
				break
			}
		}
	}
}

func TestEnvEditor(t *testing.T) {
	setupTestConfigDir(t)
	win := new(app.Window)
	ui := NewAppUI()
	ui.Window = win

	env := &model.ParsedEnvironment{
		ID:   "env1",
		Name: "Test Env",
		Vars: []model.EnvVar{{Key: "k1", Value: "v1"}},
	}
	ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: env})
	ui.EditingEnv = ui.Environments[0]
	ui.EditingEnv.InitEditor()

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
		Now:         time.Now(),
	}

	ui.layoutEnvEditor(gtx)

	ui.EditingEnv.AddBtn.Click()
	ui.layoutEnvEditor(gtx)
	if len(ui.EditingEnv.Rows) != 2 {
		t.Errorf("expected 2 rows after add, got %d", len(ui.EditingEnv.Rows))
	}

	ui.EditingEnv.NameEditor.SetText("Updated Env")
	ui.EditingEnv.Rows[0].KeyEditor.SetText("newKey")
	ui.EditingEnv.SaveBtn.Click()
	ui.layoutEnvEditor(gtx)

	if ui.EditingEnv == nil {
		t.Errorf("expected editing mode to remain open after save")
	}
	if env.Name != "Updated Env" {
		t.Errorf("expected name to be updated, got %s", env.Name)
	}
	if env.Vars[0].Key != "newKey" {
		t.Errorf("expected var key to be updated")
	}

	ui.EditingEnv.Rows[0].DelBtn.Click()
	ui.layoutEnvEditor(gtx)
	if len(ui.EditingEnv.Rows) != 1 {
		t.Errorf("expected 1 row after delete, got %d", len(ui.EditingEnv.Rows))
	}

	ui.EditingEnv.BackBtn.Click()
	ui.layoutEnvEditor(gtx)
	if ui.EditingEnv != nil {
		t.Errorf("expected editing mode to be closed after back")
	}
}

func TestEnvEditor_Discard(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	env := &model.ParsedEnvironment{ID: "e1", Name: "E1"}
	ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: env})
	ui.EditingEnv = ui.Environments[0]
	ui.EditingEnv.InitEditor()

	gtx := layout.Context{Ops: new(op.Ops)}
	ui.EditingEnv.BackBtn.Click()
	ui.layoutEnvEditor(gtx)

	if ui.EditingEnv != nil {
		t.Errorf("expected editing mode closed")
	}
}

func TestApplySharedLayout(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Tabs = nil

	newTab := workspace.NewRequestTab("x")
	original := newTab.SplitRatio
	ui.applySharedLayout(newTab)
	if newTab.SplitRatio != original {
		t.Errorf("no tabs: nothing to share (was %v, now %v)", original, newTab.SplitRatio)
	}

	src := workspace.NewRequestTab("src")
	src.SplitRatio = 0.42
	src.VStackRatio = 0.31
	src.LayoutMode = 1
	src.HeaderKeyW = 0.7
	ui.Tabs = []*workspace.RequestTab{src}
	ui.ActiveIdx = 0

	dst := workspace.NewRequestTab("dst")
	ui.applySharedLayout(dst)
	if dst.SplitRatio != 0.42 || dst.VStackRatio != 0.31 || dst.LayoutMode != 1 || dst.HeaderKeyW != 0.7 {
		t.Errorf("layout not inherited: %+v", dst)
	}

	ui.applySharedLayout(src)
	if src.SplitRatio != 0.42 {
		t.Errorf("self-inherit should be no-op")
	}

	ui.ActiveIdx = 99
	dst2 := workspace.NewRequestTab("dst2")
	ui.applySharedLayout(dst2)
	if dst2.SplitRatio != 0.42 || dst2.VStackRatio != 0.31 {
		t.Errorf("shared layout must apply even without a valid active tab: %+v", dst2)
	}
}

func TestSharedLayoutPropagatesToExistingTabs(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()

	a := workspace.NewRequestTab("a")
	b := workspace.NewRequestTab("b")
	c := workspace.NewRequestTab("c")
	ui.Tabs = []*workspace.RequestTab{a, b, c}
	ui.ActiveIdx = 1
	ui.syncLayoutPrefs()

	b.SplitRatio = 0.37
	b.VStackRatio = 0.62
	b.LayoutMode = 2
	b.HeaderKeyW = 0.44
	b.ReqBodyCollapsed = true
	ui.syncLayoutPrefs()

	for _, tab := range []*workspace.RequestTab{a, c} {
		if tab.SplitRatio != 0.37 || tab.VStackRatio != 0.62 || tab.LayoutMode != 2 || tab.HeaderKeyW != 0.44 || !tab.ReqBodyCollapsed {
			t.Errorf("tab %q did not receive the resize: %+v", tab.Title, tab)
		}
	}

	ui.ActiveIdx = 0
	a.LayoutMode = 1
	ui.syncLayoutPrefs()
	if b.LayoutMode != 1 || c.LayoutMode != 1 {
		t.Errorf("resize from another active tab must propagate too: b=%d c=%d", b.LayoutMode, c.LayoutMode)
	}
}

func TestUpdateVisibleCols_DeepNesting(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	leaf := &collections.CollectionNode{Name: "leaf", Request: &model.ParsedRequest{}}
	folder := &collections.CollectionNode{Name: "f", IsFolder: true, Expanded: true, Depth: 1, Children: []*collections.CollectionNode{leaf}}
	leaf.Parent = folder
	root := &collections.CollectionNode{Name: "root", IsFolder: true, Expanded: true, Depth: 0, Children: []*collections.CollectionNode{folder}}
	folder.Parent = root
	col := &collections.ParsedCollection{ID: "c1", Root: root}
	root.Collection = col
	folder.Collection = col
	leaf.Collection = col
	ui.Collections = append(ui.Collections, &collections.CollectionUI{Data: col})
	ui.updateVisibleCols()
	if len(ui.VisibleCols) != 3 {
		t.Errorf("expected 3 visible nodes when all expanded, got %d", len(ui.VisibleCols))
	}

	folder.Expanded = false
	ui.updateVisibleCols()
	if len(ui.VisibleCols) != 2 {
		t.Errorf("expected 2 visible nodes (root,folder), got %d", len(ui.VisibleCols))
	}

	root.Expanded = false
	ui.updateVisibleCols()
	if len(ui.VisibleCols) < 1 {
		t.Errorf("expected at least root visible, got %d", len(ui.VisibleCols))
	}
}

func TestMITMLayoutSection_BasicSmoke(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1024, 600)),
		Now:         time.Now(),
	}

	ui.layoutMITMSection(gtx)

	ui.MITM.HelpOpen = true
	ui.layoutMITMSection(gtx)
}

func TestPushChannelsAndImportInvalid(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)

	ui.importDroppedData([]byte("not even json"))
	select {
	case <-ui.ColLoadedChan:
		t.Errorf("garbage should not push collection")
	case <-ui.EnvLoadedChan:
		t.Errorf("garbage should not push environment")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestHARTable_HasResizableColumns(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	if ui.HARView.Table == nil {
		t.Fatal("HAR view must build a shared table model in ensure()")
	}
	if got := len(ui.HARView.Table.Columns()); got != 7 {
		t.Errorf("HAR table columns = %d, want 7", got)
	}
}

func TestHeadersSliderReopenFromCollapsedSmooth(t *testing.T) {
	rig := newAppSliderRig(t)
	tab := rig.ui.Tabs[0]
	tab.Headers = nil
	tab.HeadersAbsHeight = 16
	for i := 0; i < 4; i++ {
		rig.frame()
	}

	tab.VStackRatio = 0.01
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	minRatio := tab.VStackRatio
	tab.VStackRatio = minRatio + 0.05
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	x := 700
	sliderY := rig.findHeadersSlider(t, x)
	tab.HeadersAbsHeight = 16
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	rig.pressAt(x, float32(sliderY))
	pos := float32(sliderY)
	for i := 0; i < 40; i++ {
		pos -= 1
		rig.move(x, pos)
	}
	if tab.HeadersExpanded {
		t.Fatalf("headers did not collapse after dragging up")
	}

	var stores []int
	var expanded []bool
	for i := 0; i < 60; i++ {
		pos += 1
		rig.move(x, pos)
		h := -1
		if tab.HeadersExpanded {
			h = tab.HeadersAbsHeight
		}
		stores = append(stores, h)
		expanded = append(expanded, tab.HeadersExpanded)
	}
	rig.release(x, pos)
	t.Logf("stores=%v", stores)

	opened := false
	prev := -1
	for i, h := range stores {
		if h >= 0 {
			opened = true
			if prev >= 0 {
				step := h - prev
				if step < 0 {
					t.Fatalf("stored height rolled back on step %d: %d -> %d", i, prev, h)
				}
				if step > 2 {
					t.Fatalf("stored height jumped on step %d: %d -> %d", i, prev, h)
				}
			}
			prev = h
		} else if opened {
			t.Fatalf("headers re-collapsed on step %d while dragging down", i)
		}
	}
	if !opened {
		t.Fatalf("headers never reopened after 60px of downward drag")
	}
}

func respHTMLLike() string {
	var b strings.Builder
	for i := 0; i < 60; i++ {
		if i%12 == 5 {
			for j := 0; j < 70; j++ {
				io.WriteString(&b, "<meta name=\"tag"+strconv.Itoa(j)+"\" content=\"value value\" />")
			}
		} else {
			io.WriteString(&b, "<div class=\"row item-"+strconv.Itoa(i)+"\"> <span>content word here</span></div>")
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (rig *appSliderRig) findSideSplit(t *testing.T, y, from, to int) int {
	tab := rig.ui.Tabs[0]
	for x := from; x < to; x++ {
		before := tab.SplitRatio
		rig.pressAt(x, float32(y))
		rig.movePt(float32(x+8), float32(y))
		changed := tab.SplitRatio != before
		rig.release(x+8, float32(y))
		if changed {
			tab.SplitRatio = before
			for i := 0; i < 3; i++ {
				rig.frame()
			}
			return x
		}
	}
	t.Fatalf("side split divider not found in x [%d,%d) at y=%d", from, to, y)
	return 0
}

func newSideRespRig(t *testing.T) *appSliderRig {
	rig := newAppSliderRig(t)
	tab := rig.ui.Tabs[0]
	tab.LayoutMode = workspace.LayoutModeHoriz
	tab.WrapEnabled = true
	tab.PreviewEnabled = true
	tab.RespEditor.SetText(respHTMLLike())
	for i := 0; i < 5; i++ {
		rig.frame()
	}
	return rig
}

func (rig *appSliderRig) dragSideSplit(t *testing.T, steps int) {
	tab := rig.ui.Tabs[0]
	y := 400
	x0 := rig.findSideSplit(t, y, 300, 900)
	r0 := tab.SplitRatio
	rig.pressAt(x0, float32(y))
	pos := float32(x0)
	for i := 0; i < steps; i++ {
		pos -= 2
		rig.movePt(pos, float32(y))
	}
	for i := 0; i < steps; i++ {
		pos += 2
		rig.movePt(pos, float32(y))
	}
	rig.release(int(pos), float32(y))
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	t.Logf("split drag: x=%d ratio %.4f -> %.4f", x0, r0, tab.SplitRatio)
}

func TestSideSplitDragKeepsResponseBottom(t *testing.T) {
	rig := newSideRespRig(t)
	tab := rig.ui.Tabs[0]

	for i := 0; i < 5; i++ {
		tab.RespEditor.SetScrollY(1 << 30)
		rig.frame()
	}
	if g := tab.RespEditor.BottomGap(); g != 0 {
		t.Fatalf("setup: not at bottom, gap=%d", g)
	}

	y := 400
	x0 := rig.findSideSplit(t, y, 300, 900)
	rig.pressAt(x0, float32(y))
	pos := float32(x0)
	for i := 0; i < 100; i++ {
		if i < 50 {
			pos -= 2
		} else {
			pos += 2
		}
		rig.movePt(pos, float32(y))
		if g := tab.RespEditor.BottomGap(); g != 0 {
			t.Fatalf("step %d: response left the bottom mid-drag, gap=%dpx", i, g)
		}
	}
	rig.release(int(pos), float32(y))
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	if g := tab.RespEditor.BottomGap(); g != 0 {
		t.Errorf("after side-split drag at bottom the response drifted: gap=%dpx (scrollY=%d)",
			g, tab.RespEditor.GetScrollY())
	}
}

func TestSideSplitSlowDragKeepsBottomStable(t *testing.T) {
	rig := newSideRespRig(t)
	tab := rig.ui.Tabs[0]

	for i := 0; i < 5; i++ {
		tab.RespEditor.SetScrollY(1 << 30)
		rig.frame()
	}
	if g := tab.RespEditor.BottomGap(); g != 0 {
		t.Fatalf("setup: not at bottom, gap=%d", g)
	}

	y := 400
	x0 := rig.findSideSplit(t, y, 300, 900)
	rig.pressAt(x0, float32(y))
	pos := float32(x0)
	prevY := tab.RespEditor.GetScrollY()
	for i := 0; i < 60; i++ {
		if i < 30 {
			pos -= 1
		} else {
			pos += 1
		}
		rig.movePt(pos, float32(y))
		stepY := tab.RespEditor.GetScrollY()
		for k := 0; k < 3; k++ {
			rig.frame()
			if g := tab.RespEditor.BottomGap(); g != 0 {
				t.Fatalf("slow step %d idle %d: gap=%dpx (scrollY %d -> %d)",
					i, k, g, prevY, tab.RespEditor.GetScrollY())
			}
			if yNow := tab.RespEditor.GetScrollY(); yNow != stepY {
				t.Fatalf("slow step %d idle %d: scrollY oscillated %d -> %d with no geometry change",
					i, k, stepY, yNow)
			}
		}
		prevY = tab.RespEditor.GetScrollY()
	}
	rig.release(int(pos), float32(y))
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if g := tab.RespEditor.BottomGap(); g != 0 {
		t.Errorf("after slow drag at bottom: gap=%dpx", g)
	}
}

func TestSideSplitSlowDragKeepsMidStable(t *testing.T) {
	rig := newSideRespRig(t)
	tab := rig.ui.Tabs[0]

	tab.RespEditor.SetScrollY(tab.RespEditor.GetScrollBounds().Max.Y / 2)
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	off0 := tab.RespEditor.TopContentOffset()
	if off0 == 0 {
		t.Fatalf("setup: expected mid-document")
	}

	y := 400
	x0 := rig.findSideSplit(t, y, 300, 900)
	rig.pressAt(x0, float32(y))
	pos := float32(x0)
	for i := 0; i < 60; i++ {
		if i < 30 {
			pos -= 1
		} else {
			pos += 1
		}
		rig.movePt(pos, float32(y))
		for k := 0; k < 3; k++ {
			rig.frame()
			off := tab.RespEditor.TopContentOffset()
			if d := off - off0; d < -220 || d > 220 {
				t.Fatalf("slow step %d idle %d: top content moved %d bytes (%d -> %d)", i, k, d, off0, off)
			}
		}
	}
	rig.release(int(pos), float32(y))
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	off1 := tab.RespEditor.TopContentOffset()
	if d := off1 - off0; d < -220 || d > 220 {
		t.Errorf("slow round-trip moved response content: top offset %d -> %d", off0, off1)
	}
}

func TestSideSplitDragKeepsResponseMidPosition(t *testing.T) {
	rig := newSideRespRig(t)
	tab := rig.ui.Tabs[0]

	tab.RespEditor.SetScrollY(tab.RespEditor.GetScrollBounds().Max.Y / 2)
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	off0 := tab.RespEditor.TopContentOffset()
	if off0 == 0 {
		t.Fatalf("setup: expected mid-document")
	}

	rig.dragSideSplit(t, 50)

	off1 := tab.RespEditor.TopContentOffset()
	if d := off1 - off0; d < -200 || d > 200 {
		t.Errorf("round-trip side-split drag moved response content: top offset %d -> %d (delta %d bytes)",
			off0, off1, d)
	}
}

func TestScriptClickWithoutDragKeepsOrder(t *testing.T) {
	rig := newScriptDragRig(t, "One", "Two")
	before := rig.rowIDs()
	x := float32(100)
	y := rig.rowY(1)
	rig.frame(pressAt(x, y))
	rig.frame(dragTo(x, y+2))
	rig.frame(release(x, y+2))
	rig.frames(2)
	if got := rig.rowIDs(); "["+strings.Join(got, " ")+"]" != "["+strings.Join(before, " ")+"]" {
		t.Errorf("a click with sub-slop jitter must not reorder: %v, want %v", got, before)
	}
}

func TestSplitDragAppliesToAllTabs(t *testing.T) {
	rig := newAppSliderRig(t)
	active := rig.ui.Tabs[0]

	other := workspace.NewRequestTab("T2")
	other.Method = "GET"
	other.URLInput.SetText("http://other.example.com")
	other.AddHeader("X-Other", "1")
	rig.ui.Tabs = append(rig.ui.Tabs, other)

	for i := 0; i < 4; i++ {
		rig.frame()
	}

	x := 700
	sliderY := rig.findHeadersSlider(t, x)
	divY := rig.findMainSplit(t, x, sliderY+30, 700)

	before := other.VStackRatio
	rig.pressAt(x, float32(divY))
	rig.move(x, float32(divY-40))
	rig.release(x, float32(divY-40))

	if active.VStackRatio == before {
		t.Fatalf("split drag did not move the active tab ratio (%v)", active.VStackRatio)
	}
	if other.VStackRatio != active.VStackRatio {
		t.Errorf("split ratio not shared: active=%v other=%v", active.VStackRatio, other.VStackRatio)
	}

	beforeH := other.HeadersAbsHeight
	rig.pressAt(x, float32(sliderY))
	rig.move(x, float32(sliderY+40))
	rig.release(x, float32(sliderY+40))

	if active.HeadersAbsHeight == beforeH {
		t.Fatalf("headers drag did not resize the active tab (%d)", active.HeadersAbsHeight)
	}
	if other.HeadersAbsHeight != active.HeadersAbsHeight {
		t.Errorf("headers height not shared: active=%d other=%d", active.HeadersAbsHeight, other.HeadersAbsHeight)
	}

	active.LayoutMode = workspace.LayoutModeHoriz
	rig.frame()
	if other.LayoutMode != workspace.LayoutModeHoriz {
		t.Errorf("layout mode not shared: other=%d", other.LayoutMode)
	}
}

func (rig *appSliderRig) findSidebarHandle(t *testing.T, y int) int {
	for x := 100; x < 700; x++ {
		before := rig.ui.SidebarWidth
		rig.pressAt(x, float32(y))
		rig.move(x+8, float32(y))
		changed := rig.ui.SidebarWidth != before
		rig.release(x+8, float32(y))
		if changed {
			rig.ui.SidebarWidth = before
			for i := 0; i < 3; i++ {
				rig.frame()
			}
			return x
		}
	}
	t.Fatalf("sidebar width handle not found")
	return 0
}

func TestSidebarLayout(t *testing.T) {
	setupTestConfigDir(t)
	win := new(app.Window)
	ui := NewAppUI()
	ui.Window = win

	col := &collections.ParsedCollection{
		ID:   "c1",
		Name: "C1",
		Root: &collections.CollectionNode{
			Name:     "R1",
			IsFolder: true,
			Expanded: true,
			Children: []*collections.CollectionNode{
				{
					Name: "Child",
					Request: &model.ParsedRequest{
						Method: "GET",
					},
				},
			},
		},
	}
	col.Root.Collection = col
	col.Root.Children[0].Parent = col.Root
	col.Root.Children[0].Collection = col

	ui.Collections = append(ui.Collections, &collections.CollectionUI{Data: col})
	ui.updateVisibleCols()

	env := &model.ParsedEnvironment{
		ID:   "e1",
		Name: "E1",
	}
	ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: env})

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(300, 768)),
		Now:         time.Now(),
	}

	ui.layoutSidebar(gtx)

	ui.ColsExpanded = false
	ui.layoutSidebar(gtx)
	ui.ColsExpanded = true

	node := ui.VisibleCols[1]
	node.MenuOpen = true
	ui.layoutSidebar(gtx)
	node.MenuOpen = false

	ui.ActiveEnvID = "e1"
	ui.layoutSidebar(gtx)
	ui.ActiveEnvID = ""
	ui.layoutSidebar(gtx)

	ui.EditingEnv = ui.Environments[0]
	ui.layoutSidebar(gtx)
}

func TestSidebar_FolderCreation(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	col := &collections.ParsedCollection{
		ID: "c1",
		Root: &collections.CollectionNode{
			Name:     "Root",
			IsFolder: true,
		},
	}
	col.Root.Collection = col
	ui.Collections = append(ui.Collections, &collections.CollectionUI{Data: col})
	ui.updateVisibleCols()

	newNode := collections.CloneNode(col.Root, nil)
	if newNode.Name != "Root Copy" {
		t.Errorf("expected Root Copy, got %s", newNode.Name)
	}
}

type appSliderRig struct {
	ui    *AppUI
	r     input.Router
	sz    image.Point
	now   time.Time
	scale float32
}

func newAppSliderRig(t *testing.T) *appSliderRig {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.SidebarSection = "requests"
	ui.Tabs = []*workspace.RequestTab{workspace.NewRequestTab("T")}
	ui.ActiveIdx = 0
	tab := ui.Tabs[0]
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com")
	tab.ReqEditor.SetText("{\n  \"a\": 1\n}")
	tab.AddHeader("Authorization", "secret")
	tab.LayoutMode = workspace.LayoutModeVert
	tab.HeadersExpanded = true
	tab.HeadersAbsHeight = 100
	return &appSliderRig{ui: ui, sz: image.Pt(1100, 800), now: time.Unix(1700000000, 0)}
}

func (rig *appSliderRig) frame() {
	rig.now = rig.now.Add(16 * time.Millisecond)
	scale := rig.scale
	if scale <= 0 {
		scale = 1
	}
	ops := new(op.Ops)
	gtx := layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Constraints: layout.Exact(rig.sz),
		Now:         rig.now,
		Source:      rig.r.Source(),
	}
	rig.ui.layoutApp(gtx)
	rig.r.Frame(ops)
}

func (rig *appSliderRig) pressAt(x int, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(x), y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
}

func (rig *appSliderRig) move(x int, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
}

func (rig *appSliderRig) movePt(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
}

func (rig *appSliderRig) release(x int, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(float32(x), y), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
}

func (rig *appSliderRig) findHeadersSlider(t *testing.T, x int) int {
	tab := rig.ui.Tabs[0]
	for y := 80; y < 700; y++ {
		before := tab.HeadersAbsHeight
		rig.pressAt(x, float32(y))
		rig.move(x, float32(y+8))
		changed := tab.HeadersAbsHeight != before
		rig.release(x, float32(y+8))
		if changed {
			tab.HeadersAbsHeight = 100
			for i := 0; i < 3; i++ {
				rig.frame()
			}
			return y
		}
		if tab.HeadersAbsHeight != before {
			tab.HeadersAbsHeight = 100
			for i := 0; i < 3; i++ {
				rig.frame()
			}
		}
	}
	t.Fatalf("headers slider not found")
	return 0
}

func TestHeadersSliderFullAppNoJitter(t *testing.T) {
	rig := newAppSliderRig(t)
	tab := rig.ui.Tabs[0]
	for i := 0; i < 4; i++ {
		rig.frame()
	}

	tab.VStackRatio = 0.01
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	minRatio := tab.VStackRatio
	tab.VStackRatio = minRatio + 0.008
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	x := 700
	sliderY := rig.findHeadersSlider(t, x)
	t.Logf("slider found at y=%d, ratio=%.4f stored=%d", sliderY, tab.VStackRatio, tab.HeadersAbsHeight)

	rig.pressAt(x, float32(sliderY))
	var ratios []float32
	var stores []int
	pos := float32(sliderY)
	for i := 1; i <= 25; i++ {
		pos += 1
		rig.move(x, pos)
		ratios = append(ratios, tab.VStackRatio)
		stores = append(stores, tab.HeadersAbsHeight)
	}
	for i := 1; i <= 25; i++ {
		pos -= 1
		rig.move(x, pos)
		ratios = append(ratios, tab.VStackRatio)
		stores = append(stores, tab.HeadersAbsHeight)
	}
	rig.release(x, pos)
	t.Logf("stores=%v", stores)
	t.Logf("ratios(x1e4)=%v", func() []int {
		out := make([]int, len(ratios))
		for i, r := range ratios {
			out[i] = int(r * 10000)
		}
		return out
	}())

	for i := 1; i < 25; i++ {
		if stores[i] < stores[i-1] {
			t.Fatalf("stored jitter on down step %d: %d -> %d", i, stores[i-1], stores[i])
		}
		if ratios[i] < ratios[i-1]-0.0001 {
			t.Fatalf("ratio jitter on down step %d: %.5f -> %.5f", i, ratios[i-1], ratios[i])
		}
	}
	for i := 26; i < 50; i++ {
		if stores[i] > stores[i-1] {
			t.Fatalf("stored jitter on up step %d: %d -> %d", i, stores[i-1], stores[i])
		}
		if ratios[i] > ratios[i-1]+0.0001 {
			t.Fatalf("ratio jitter on up step %d: %.5f -> %.5f", i, ratios[i-1], ratios[i])
		}
	}
}

func (rig *appSliderRig) findMainSplit(t *testing.T, x, from, to int) int {
	tab := rig.ui.Tabs[0]
	for y := from; y < to; y++ {
		before := tab.VStackRatio
		beforeH := tab.HeadersAbsHeight
		beforeExp := tab.HeadersExpanded
		beforeCol := tab.ReqBodyCollapsed
		rig.pressAt(x, float32(y))
		rig.move(x, float32(y+8))
		ratioChanged := tab.VStackRatio != before
		otherChanged := tab.HeadersAbsHeight != beforeH || tab.HeadersExpanded != beforeExp
		rig.release(x, float32(y+8))
		if ratioChanged || otherChanged || tab.ReqBodyCollapsed != beforeCol {
			tab.VStackRatio = before
			tab.HeadersAbsHeight = beforeH
			tab.HeadersExpanded = beforeExp
			tab.ReqBodyCollapsed = beforeCol
			for i := 0; i < 3; i++ {
				rig.frame()
			}
			if ratioChanged && !otherChanged {
				return y
			}
		}
	}
	t.Fatalf("main split divider not found in [%d,%d)", from, to)
	return 0
}

func TestMainSplitNoJitterNearCollapse(t *testing.T) {
	rig := newAppSliderRig(t)
	tab := rig.ui.Tabs[0]
	for i := 0; i < 4; i++ {
		rig.frame()
	}

	tab.VStackRatio = 0.01
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	minRatio := tab.VStackRatio
	tab.VStackRatio = minRatio + 0.008
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	x := 700
	sliderY := rig.findHeadersSlider(t, x)
	divY := rig.findMainSplit(t, x, sliderY+30, 700)
	t.Logf("slider=%d divider=%d ratio=%.4f", sliderY, divY, tab.VStackRatio)

	rig.pressAt(x, float32(divY))
	var ratios []int
	var collapsed []bool
	pos := float32(divY)
	for i := 1; i <= 20; i++ {
		pos -= 1
		rig.move(x, pos)
		ratios = append(ratios, int(tab.VStackRatio*10000))
		collapsed = append(collapsed, tab.ReqBodyCollapsed)
	}
	for i := 1; i <= 20; i++ {
		pos += 1
		rig.move(x, pos)
		ratios = append(ratios, int(tab.VStackRatio*10000))
		collapsed = append(collapsed, tab.ReqBodyCollapsed)
	}
	tremor := []float32{0.4, -0.3, 0.45, -0.4, 0.35, -0.45}
	for i := 0; i < 24; i++ {
		pos += tremor[i%len(tremor)]
		rig.move(x, pos)
		ratios = append(ratios, int(tab.VStackRatio*10000))
		collapsed = append(collapsed, tab.ReqBodyCollapsed)
	}
	rig.release(x, pos)
	t.Logf("ratios(x1e4)=%v", ratios)
	t.Logf("collapsed=%v", collapsed)

	for i := 1; i < 20; i++ {
		if ratios[i] > ratios[i-1] {
			t.Fatalf("ratio jitter on up step %d: %d -> %d", i, ratios[i-1], ratios[i])
		}
	}
	for i := 21; i < 40; i++ {
		if ratios[i] < ratios[i-1] {
			t.Fatalf("ratio jitter on down step %d: %d -> %d", i, ratios[i-1], ratios[i])
		}
	}
	base := ratios[40]
	flips := 0
	for i := 41; i < len(ratios); i++ {
		if ratios[i] != ratios[i-1] {
			flips++
		}
		if diff := ratios[i] - base; diff < -25 || diff > 25 {
			t.Fatalf("tremor moved the split too far on step %d: %d vs base %d", i, ratios[i], base)
		}
	}
	if flips > 4 {
		t.Fatalf("split oscillated %d times under pointer tremor", flips)
	}
	for i := 41; i < len(collapsed); i++ {
		if collapsed[i] != collapsed[i-1] {
			t.Fatalf("collapse state flapped under tremor at step %d", i)
		}
	}
}

func TestMainSplitSlowShrinkUserState(t *testing.T) {
	rig := newAppSliderRig(t)
	rig.sz.X, rig.sz.Y = 1920, 1040
	tab := rig.ui.Tabs[0]
	tab.Method = "GET"
	tab.URLInput.SetText("http://example.com/api")
	tab.ReqEditor.SetText("")
	tab.Headers = nil
	tab.HeadersExpanded = true
	tab.HeadersAbsHeight = 16
	for i := 0; i < 4; i++ {
		rig.frame()
	}

	tab.VStackRatio = 0.01
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	minRatio := tab.VStackRatio
	tab.VStackRatio = minRatio + 0.031
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	x := 900
	divY := rig.findMainSplit(t, x, 100, 900)
	t.Logf("divider=%d ratio=%.4f minRatio=%.4f", divY, tab.VStackRatio, minRatio)

	rig.pressAt(x, float32(divY))
	var ratios []int
	var drawn []int
	var collapsed []bool
	pos := float32(divY)
	steps := []float32{0.4, 0.7, 0.3, 1.1, 0.5, 0.9, 0.4, 1.6}
	for i := 0; i < 80; i++ {
		pos -= steps[i%len(steps)]
		rig.move(x, pos)
		ratios = append(ratios, int(tab.VStackRatio*10000))
		drawn = append(drawn, tab.PaneDrawnH)
		collapsed = append(collapsed, tab.ReqBodyCollapsed)
	}
	rig.release(x, pos)
	t.Logf("ratios(x1e4)=%v", ratios)
	t.Logf("drawn=%v", drawn)
	t.Logf("collapsed=%v", collapsed)

	for i := 1; i < len(ratios); i++ {
		if ratios[i] > ratios[i-1] {
			t.Errorf("ratio rolled back on step %d: %d -> %d", i, ratios[i-1], ratios[i])
		}
		if drawn[i] > drawn[i-1] {
			t.Errorf("drawn pane grew on step %d: %d -> %d", i, drawn[i-1], drawn[i])
		}
	}
	changes := 0
	for i := 1; i < len(collapsed); i++ {
		if collapsed[i] != collapsed[i-1] {
			changes++
		}
	}
	if changes > 1 {
		t.Errorf("collapse state flapped %d times", changes)
	}
}

func TestMainSplitSlowShrinkMatrix(t *testing.T) {
	for _, sc := range []float32{1, 1.25, 1.5} {
		for _, headers := range []bool{true, false} {
			t.Run("scale="+strconv.FormatFloat(float64(sc), 'f', 2, 32)+" headers="+strconv.FormatBool(headers), func(t *testing.T) {
				rig := newAppSliderRig(t)
				rig.scale = sc
				tab := rig.ui.Tabs[0]
				tab.HeadersExpanded = headers
				for i := 0; i < 4; i++ {
					rig.frame()
				}

				tab.VStackRatio = 0.01
				for i := 0; i < 3; i++ {
					rig.frame()
				}
				minRatio := tab.VStackRatio
				tab.VStackRatio = minRatio + 0.047
				for i := 0; i < 3; i++ {
					rig.frame()
				}

				x := 700
				divY := rig.findMainSplit(t, x, 100, 750)
				t.Logf("divider=%d ratio=%.4f minRatio=%.4f", divY, tab.VStackRatio, minRatio)

				rig.pressAt(x, float32(divY))
				var ratios []int
				var drawn []int
				var collapsed []bool
				pos := float32(divY)
				steps := []float32{0.4, 0.7, 0.3, 1.1, 0.5, 0.9, 0.4, 1.6}
				for i := 0; i < 90; i++ {
					pos -= steps[i%len(steps)]
					rig.move(x, pos)
					ratios = append(ratios, int(tab.VStackRatio*10000))
					drawn = append(drawn, tab.PaneDrawnH)
					collapsed = append(collapsed, tab.ReqBodyCollapsed)
				}
				steady := len(ratios)
				tremor := []float32{1.2, -1.2, 0.8, -1.1, 1.3, -1.2}
				for i := 0; i < 18; i++ {
					pos += tremor[i%len(tremor)]
					rig.move(x, pos)
					ratios = append(ratios, int(tab.VStackRatio*10000))
					drawn = append(drawn, tab.PaneDrawnH)
					collapsed = append(collapsed, tab.ReqBodyCollapsed)
				}
				rig.release(x, pos)
				t.Logf("ratios(x1e4)=%v", ratios)
				t.Logf("drawn=%v", drawn)
				t.Logf("collapsed=%v", collapsed)

				for i := 1; i < steady; i++ {
					if ratios[i] > ratios[i-1] {
						t.Errorf("ratio rolled back on step %d: %d -> %d", i, ratios[i-1], ratios[i])
					}
					if drawn[i] > drawn[i-1] {
						t.Errorf("drawn pane grew on step %d: %d -> %d", i, drawn[i-1], drawn[i])
					}
				}
				for i := steady; i < len(ratios); i++ {
					if ratios[i] != ratios[steady-1] {
						t.Errorf("tremor past the limit moved the split on step %d: %d -> %d", i, ratios[steady-1], ratios[i])
					}
					if drawn[i] != drawn[steady-1] {
						t.Errorf("tremor past the limit moved drawn pane on step %d: %d -> %d", i, drawn[steady-1], drawn[i])
					}
				}
				changes := 0
				for i := 1; i < len(collapsed); i++ {
					if collapsed[i] != collapsed[i-1] {
						changes++
					}
				}
				if changes > 1 {
					t.Errorf("collapse state flapped %d times", changes)
				}
				if !collapsed[len(collapsed)-1] {
					t.Errorf("request body did not collapse")
				}
			})
		}
	}
}

func TestMainSplitSlowShrinkToCollapse(t *testing.T) {
	rig := newAppSliderRig(t)
	tab := rig.ui.Tabs[0]
	for i := 0; i < 4; i++ {
		rig.frame()
	}

	tab.VStackRatio = 0.01
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	minRatio := tab.VStackRatio
	tab.VStackRatio = minRatio + 0.047
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	x := 700
	sliderY := rig.findHeadersSlider(t, x)
	divY := rig.findMainSplit(t, x, sliderY+30, 700)
	t.Logf("slider=%d divider=%d ratio=%.4f minRatio=%.4f", sliderY, divY, tab.VStackRatio, minRatio)

	rig.pressAt(x, float32(divY))
	var ratios []int
	var collapsed []bool
	pos := float32(divY)
	for i := 0; i < 120; i++ {
		pos -= 0.4
		rig.move(x, pos)
		ratios = append(ratios, int(tab.VStackRatio*10000))
		collapsed = append(collapsed, tab.ReqBodyCollapsed)
	}
	steady := len(ratios)
	tremor := []float32{1.2, -1.2, 0.8, -1.1, 1.3, -1.2}
	for i := 0; i < 18; i++ {
		pos += tremor[i%len(tremor)]
		rig.move(x, pos)
		ratios = append(ratios, int(tab.VStackRatio*10000))
		collapsed = append(collapsed, tab.ReqBodyCollapsed)
	}
	rig.release(x, pos)
	t.Logf("ratios(x1e4)=%v", ratios)
	t.Logf("collapsed=%v", collapsed)

	for i := 1; i < steady; i++ {
		if ratios[i] > ratios[i-1] {
			t.Fatalf("ratio rolled back on step %d: %d -> %d", i, ratios[i-1], ratios[i])
		}
	}
	for i := steady; i < len(ratios); i++ {
		if ratios[i] != ratios[steady-1] {
			t.Fatalf("tremor past the limit moved the split on step %d: %d -> %d", i, ratios[steady-1], ratios[i])
		}
	}
	changes := 0
	for i := 1; i < len(collapsed); i++ {
		if collapsed[i] != collapsed[i-1] {
			changes++
		}
	}
	if changes > 1 {
		t.Fatalf("collapse state flapped %d times during slow shrink", changes)
	}
	if !collapsed[len(collapsed)-1] {
		t.Fatalf("request body did not collapse after 48px slow shrink")
	}
}

func TestPaths(t *testing.T) {
	setupTestConfigDir(t)

	cfgPath := persist.ConfigDir()
	if !strings.HasSuffix(cfgPath, "rete-test") {
		t.Errorf("expected config path to end with rete-test, got %s", cfgPath)
	}

	stateFile := persist.StateFilePath()
	if !strings.HasSuffix(stateFile, "state.json") {
		t.Errorf("expected state file to end with state.json, got %s", stateFile)
	}

	colDir := persist.CollectionsDir()
	if !strings.HasSuffix(colDir, "collections") {
		t.Errorf("expected collections dir to end with collections, got %s", colDir)
	}

	envDir := persist.EnvironmentsDir()
	if !strings.HasSuffix(envDir, "environments") {
		t.Errorf("expected environments dir to end with environments, got %s", envDir)
	}
}

func TestLoadStateEmpty(t *testing.T) {
	setupTestConfigDir(t)

	state := persist.Load()
	if len(state.Tabs) != 0 {
		t.Errorf("expected empty state")
	}
}

func TestCollectionsRawAndLoad(t *testing.T) {
	setupTestConfigDir(t)

	cols := collections.LoadAll()
	if len(cols) != 0 {
		t.Errorf("expected 0 collections initially")
	}

	_, err := persist.SaveCollectionRaw([]byte("invalid json"))
	if err != nil {
		t.Errorf("unexpected error on save raw: %v", err)
	}

	cols = collections.LoadAll()
	if len(cols) != 0 {
		t.Errorf("expected 0 collections after invalid save")
	}

	validJSON := `{"info": {"name": "Raw Col"}, "item": []}`
	id, err := persist.SaveCollectionRaw([]byte(validJSON))
	if err != nil || id == "" {
		t.Errorf("failed to save raw")
	}

	cols = collections.LoadAll()
	if len(cols) != 1 {
		t.Errorf("expected 1 collection, got %d", len(cols))
	} else if cols[0].Name != "Raw Col" {
		t.Errorf("expected Raw Col, got %s", cols[0].Name)
	}
}

func TestEnvironmentRawAndLoad(t *testing.T) {
	setupTestConfigDir(t)

	envs := environments.LoadAll()
	if len(envs) != 0 {
		t.Errorf("expected 0 envs initially")
	}

	validJSON := `{"name": "Raw Env", "values": []}`
	id, err := persist.SaveEnvironmentRaw([]byte(validJSON))
	if err != nil || id == "" {
		t.Errorf("failed to save raw env")
	}

	envs = environments.LoadAll()
	if len(envs) != 1 {
		t.Errorf("expected 1 env, got %d", len(envs))
	} else if envs[0].Name != "Raw Env" {
		t.Errorf("expected Raw Env, got %s", envs[0].Name)
	}
}

func TestSaveEnvironmentAndCollection(t *testing.T) {
	setupTestConfigDir(t)

	env := &model.ParsedEnvironment{
		ID:   "env1",
		Name: "Test Env",
		Vars: []model.EnvVar{
			{Key: "k1", Value: "v1"},
		},
	}
	err := persist.SaveEnvironment(env)
	if err != nil {
		t.Errorf("failed to save environment: %v", err)
	}

	envs := environments.LoadAll()
	if len(envs) != 1 || envs[0].ID != "env1" || envs[0].Name != "Test Env" {
		t.Errorf("failed to load saved environment")
	}

	col := &collections.ParsedCollection{
		ID:   "col1",
		Name: "Test Col",
		Root: &collections.CollectionNode{
			Name:     "Test Col",
			IsFolder: true,
			Children: []*collections.CollectionNode{
				{
					Name: "Req1",
					Request: &model.ParsedRequest{
						Method: "GET",
						URL:    "http://example.com",
					},
				},
			},
		},
	}

	err = collections.SaveToFile(col)
	if err != nil {
		t.Errorf("failed to save collection: %v", err)
	}

	cols := collections.LoadAll()
	if len(cols) != 1 || cols[0].ID != "col1" || cols[0].Name != "Test Col" {
		t.Errorf("failed to load saved collection")
	}
	if len(cols[0].Root.Children) != 1 || cols[0].Root.Children[0].Name != "Req1" {
		t.Errorf("collection children not saved properly")
	}
}

func TestSnapshotCollection_EmptyNodes(t *testing.T) {
	col := &collections.ParsedCollection{
		ID:   "c1",
		Name: "C1",
		Root: &collections.CollectionNode{
			Name: "Root",
			Children: []*collections.CollectionNode{
				{Name: "Empty Folder", IsFolder: true},
				{Name: "Nil Req", Request: nil},
			},
		},
	}
	id, data := collections.Snapshot(col)
	if id != "c1" || len(data) == 0 {
		t.Errorf("snapshot returned empty data")
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("snapshot output is not valid JSON: %v", err)
	}
	items, _ := parsed["item"].([]any)
	if len(items) != 2 {
		t.Errorf("expected 2 items, got %d", len(items))
	}
}

func TestWriteCollectionFile_Error(t *testing.T) {
	setupTestConfigDir(t)

	err := persist.WriteCollectionFile("id", nil)
	if err != nil {
		t.Errorf("expected no error for nil ext")
	}
}

func TestStateErrors(t *testing.T) {
	tempDir := setupTestConfigDir(t)

	collections.LoadAll()
	environments.LoadAll()

	_ = os.MkdirAll(filepath.Join(tempDir, "rete"), 0755)
	_ = os.WriteFile(filepath.Join(tempDir, "rete", "state.json"), []byte("invalid"), 0644)
	persist.Load()

	_ = os.MkdirAll(filepath.Join(tempDir, "rete", "collections"), 0755)
	_ = os.WriteFile(filepath.Join(tempDir, "rete", "collections", "bad.json"), []byte("invalid"), 0644)
	collections.LoadAll()

	_ = os.MkdirAll(filepath.Join(tempDir, "rete", "collections", "subdir"), 0755)
	collections.LoadAll()
}

func TestGetConfigPath_Error(t *testing.T) {
	cwd, tmp := t.TempDir(), t.TempDir()
	t.Chdir(cwd)
	t.Setenv("AppData", "")
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	t.Setenv("TMPDIR", tmp)

	path := persist.ConfigDir()
	if !filepath.IsAbs(path) {
		t.Errorf("fallback config path %q must be absolute, not relative to the working directory", path)
	}
	if entries, _ := os.ReadDir(cwd); len(entries) != 0 {
		t.Errorf("config fallback wrote %q into the working directory", entries[0].Name())
	}
	if persist.ConfigDirErr() == nil {
		t.Error("ConfigDirErr must report the unavailable user config dir")
	}
}

func TestSnapshotCollection(t *testing.T) {
	col := &collections.ParsedCollection{
		ID:   "test-col-id",
		Name: "Test Col",
		Root: &collections.CollectionNode{
			Name:     "Test Col",
			IsFolder: true,
			Children: []*collections.CollectionNode{
				{
					Name:     "Folder 1",
					IsFolder: true,
					Children: []*collections.CollectionNode{
						{
							Name: "Request A",
							Request: &model.ParsedRequest{
								Method:   "POST",
								URL:      "http://api.example.com",
								Body:     "{\"foo\": \"bar\"}",
								BodyType: model.BodyRaw,
								Headers: map[string]string{
									"Content-Type": "application/json",
									"Auth":         "Bearer token",
								},
							},
						},
					},
				},
				{
					Name: "Request B",
					Request: &model.ParsedRequest{
						Method: "GET",
						URL:    "http://api.example.com/b",
					},
				},
			},
		},
	}

	id, data := collections.Snapshot(col)
	if id != "test-col-id" {
		t.Errorf("expected id test-col-id, got %s", id)
	}
	if len(data) == 0 {
		t.Fatalf("expected non-empty snapshot data")
	}
	var ext model.ExtCollection
	if err := json.Unmarshal(data, &ext); err != nil {
		t.Fatalf("snapshot output is not valid model.ExtCollection JSON: %v", err)
	}
	if ext.Info.Name != "Test Col" {
		t.Errorf("expected name Test Col, got %s", ext.Info.Name)
	}

	if len(ext.Item) != 2 {
		t.Fatalf("expected 2 root items, got %d", len(ext.Item))
	}

	folderItem := ext.Item[0]
	if folderItem.Name != "Folder 1" {
		t.Errorf("expected folder name Folder 1")
	}
	if len(folderItem.Item) != 1 {
		t.Fatalf("expected 1 child in folder, got %d", len(folderItem.Item))
	}
	if len(folderItem.Request) > 0 {
		t.Errorf("expected no request for folder")
	}

	reqAItem := folderItem.Item[0]
	if reqAItem.Name != "Request A" {
		t.Errorf("expected Request A")
	}
	if len(reqAItem.Request) == 0 {
		t.Fatalf("expected request bytes")
	}

	var reqA model.ExtRequest
	if err := json.Unmarshal(reqAItem.Request, &reqA); err != nil {
		t.Fatalf("failed to unmarshal request: %v", err)
	}
	if reqA.Method != "POST" {
		t.Errorf("expected POST, got %s", reqA.Method)
	}
	if reqA.URL != "http://api.example.com" {
		t.Errorf("expected url, got %v", reqA.URL)
	}
	if reqA.Body.Mode != "raw" || reqA.Body.Raw != "{\"foo\": \"bar\"}" {
		t.Errorf("unexpected body: %+v", reqA.Body)
	}

	reqBItem := ext.Item[1]
	if reqBItem.Name != "Request B" {
		t.Errorf("expected Request B")
	}
	if len(reqBItem.Request) == 0 {
		t.Fatalf("expected request bytes")
	}
}

func TestSnapshotCollection_Nil(t *testing.T) {
	id, ext := collections.Snapshot(nil)
	if id != "" || ext != nil {
		t.Errorf("expected empty results for nil")
	}

	id, ext = collections.Snapshot(&collections.ParsedCollection{})
	if id != "" || ext != nil {
		t.Errorf("expected empty results for missing root")
	}

	id, ext = collections.Snapshot(&collections.ParsedCollection{Root: &collections.CollectionNode{}})
	if id != "" || ext != nil {
		t.Errorf("expected empty results for missing id")
	}
}

func randStickyName(rng *rand.Rand) string {
	const al = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 6+rng.Intn(8))
	for i := range b {
		b[i] = al[rng.Intn(len(al))]
	}
	return string(b)
}

func stickyDepthOf(n *collections.CollectionNode) int {
	d := 0
	for p := n.Parent; p != nil; p = p.Parent {
		d++
	}
	return d
}

func buildRandomStickyTree(rng *rand.Rand, maxDepths []int) *collections.CollectionNode {
	root := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
	var grow func(parent *collections.CollectionNode, depth, maxDepth int)
	grow = func(parent *collections.CollectionNode, depth, maxDepth int) {
		for i, n := 0, 2+rng.Intn(5); i < n; i++ {
			parent.Children = append(parent.Children,
				&collections.CollectionNode{Name: randStickyName(rng), Request: &model.ParsedRequest{Method: "GET"}})
		}
		if depth >= maxDepth {
			return
		}
		for i, n := 0, 1+rng.Intn(2); i < n; i++ {
			f := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			parent.Children = append(parent.Children, f)
			grow(f, depth+1, maxDepth)
		}
	}
	for _, md := range maxDepths {
		f := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
		root.Children = append(root.Children, f)
		grow(f, 1, md)
	}
	return root
}

func buildShortTailStickyTree(rng *rand.Rand) *collections.CollectionNode {
	root := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
	for s := 0; s < 5; s++ {
		d1 := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
		root.Children = append(root.Children, d1)
		depth := 2 + rng.Intn(3)
		cur := d1
		for d := 0; d < depth; d++ {
			sub := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			cur.Children = append(cur.Children, sub)
			for i, n := 0, 1+rng.Intn(2); i < n; i++ {
				sub.Children = append(sub.Children,
					&collections.CollectionNode{Name: randStickyName(rng), Request: &model.ParsedRequest{Method: "GET"}})
			}
			cur = sub
		}
		for i := 0; i < 2+rng.Intn(3); i++ {
			d1.Children = append(d1.Children,
				&collections.CollectionNode{Name: randStickyName(rng), Request: &model.ParsedRequest{Method: "GET"}})
		}
	}
	return root
}

func stickyIsAncestorOrSelf(a, n *collections.CollectionNode) bool {
	for p := n; p != nil; p = p.Parent {
		if p == a {
			return true
		}
	}
	return false
}

func TestStickyBandPinsOnlyAncestors(t *testing.T) {
	for _, seed := range []int64{1, 2, 3, 7, 13, 42, 99, 2024} {
		t.Run("seed-"+strconv.FormatInt(seed, 10), func(t *testing.T) {
			setupTestConfigDir(t)
			ui := NewAppUI()
			ui.Window = new(app.Window)
			ui.Tabs = nil
			ui.SidebarSection = "requests"
			ui.ColsExpanded = true

			rng := rand.New(rand.NewSource(seed))
			root := buildShortTailStickyTree(rng)
			col := &collections.ParsedCollection{ID: "c1", Name: root.Name, Root: root}
			collections.AssignParents(root, nil, col)
			ui.Collections = []*collections.CollectionUI{{Data: col}}
			ui.updateVisibleCols()

			var band []string
			sidebar.DebugSticky = func(_ int, n []string) { band = append(band[:0], n...) }
			defer func() { sidebar.DebugSticky = nil }()
			var solidH int
			sidebar.DebugBandSolid = func(s int) { solidH = s }
			defer func() { sidebar.DebugBandSolid = nil }()
			var drawn int
			sidebar.DebugBandGeom = func(n []string, _ []int, _ int) { drawn = len(n) }
			defer func() { sidebar.DebugBandGeom = nil }()

			sz := image.Pt(900, 480)
			now := time.Unix(1700000000, 0)
			r := new(input.Router)
			frame := func() {
				ops := new(op.Ops)
				ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
				r.Frame(ops)
			}
			for i := 0; i < 3; i++ {
				frame()
			}
			ui.ColList.Position.First = 0
			ui.ColList.Position.Offset = 0
			frame()

			const rowH = 24
			nameToNode := map[string]*collections.CollectionNode{}
			for _, n := range ui.VisibleCols {
				nameToNode[n.Name] = n
			}

			for step := 0; step < 4000; step++ {
				before := ui.ColList.Position.First*100000 + ui.ColList.Position.Offset
				band = band[:0]
				solidH, drawn = 0, 0
				r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 130), Scroll: f32.Pt(0, 6)})
				now = now.Add(16 * time.Millisecond)
				frame()

				first := ui.ColList.Position.First
				if first < 0 || first >= len(ui.VisibleCols) {
					continue
				}
				top := ui.VisibleCols[first]
				for _, nm := range band {
					n := nameToNode[nm]
					if n == nil {
						continue
					}
					if !stickyIsAncestorOrSelf(n, top) {
						t.Fatalf("step %d: band pins %q which is NOT an ancestor of the top row %q (band=%v First=%d Off=%d) — the band jumped ahead and would cover the next sibling",
							step, nm, top.Name, band, first, ui.ColList.Position.Offset)
					}
				}
				if drawn > 0 && solidH > drawn*rowH+rowH {
					t.Fatalf("step %d: opaque band %dpx overshoots its %d drawn rows (band=%v First=%d)", step, solidH, drawn, band, first)
				}
				if ui.ColList.Position.First*100000+ui.ColList.Position.Offset == before {
					break
				}
			}
		})
	}
}

func TestStickyNoFlickerOnExit(t *testing.T) {
	for _, seed := range []int64{1, 7, 42, 100, 2024} {
		t.Run("seed-"+strconv.FormatInt(seed, 10), func(t *testing.T) {
			runStickyFlickerScroll(t, seed)
		})
	}
}

func runStickyFlickerScroll(t *testing.T, seed int64) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true

	ui.Settings.StickyMaxLines = 64

	rng := rand.New(rand.NewSource(seed))
	root := buildRandomStickyTree(rng, []int{1, 1, 2, 3, 1, 4, 2, 5})
	col := &collections.ParsedCollection{ID: "c1", Name: root.Name, Root: root}
	collections.AssignParents(root, nil, col)
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	var band []string
	sidebar.DebugSticky = func(_ int, n []string) { band = append(band[:0], n...) }
	defer func() { sidebar.DebugSticky = nil }()
	var solidH int
	sidebar.DebugBandSolid = func(s int) { solidH = s }
	defer func() { sidebar.DebugBandSolid = nil }()
	var drawn int
	sidebar.DebugBandGeom = func(names []string, _ []int, _ int) { drawn = len(names) }
	defer func() { sidebar.DebugBandGeom = nil }()

	sz := image.Pt(900, 520)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
		r.Frame(ops)
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0
	frame()

	const rowH = 24
	const gapTol = 12
	seen := map[string]map[int]bool{}
	gapWorst, gapDesc := 0, ""

	step := 0
	for ; step < 4000; step++ {
		before := ui.ColList.Position.First + ui.ColList.Position.Offset
		band = band[:0]
		solidH, drawn = 0, 0
		r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 130), Scroll: f32.Pt(0, 6)})
		now = now.Add(16 * time.Millisecond)
		frame()

		for _, nm := range band {
			if seen[nm] == nil {
				seen[nm] = map[int]bool{}
			}
			seen[nm][step] = true
		}
		if rows := drawn; rows > 0 {
			if over := solidH - (rows*rowH + gapTol); over > gapWorst {
				gapWorst = over
				gapDesc = "step " + strconv.Itoa(step) + " solidH=" + strconv.Itoa(solidH) + " rows=" + strconv.Itoa(rows) + " band=" + "[" + strings.Join(band, " ") + "]"
			}
		}
		if ui.ColList.Position.First+ui.ColList.Position.Offset == before {
			break
		}
	}

	const maxGap = 10
	var flick []string
	worstGap := 0
	for nm, set := range seen {
		lo, hi := 1<<30, -1
		for s := range set {
			if s < lo {
				lo = s
			}
			if s > hi {
				hi = s
			}
		}
		run := 0
		folderWorst := 0
		for s := lo; s <= hi; s++ {
			if set[s] {
				run = 0
			} else {
				run++
				if run > folderWorst {
					folderWorst = run
				}
			}
		}
		if folderWorst > worstGap {
			worstGap = folderWorst
		}
		if folderWorst > maxGap {
			flick = append(flick, strconv.Quote(nm)+" dropped out of the band for "+strconv.Itoa(folderWorst)+" consecutive frames within ["+strconv.Itoa(lo)+".."+strconv.Itoa(hi)+"]")
		}
	}
	t.Logf("seed %d: %d frames, worst single-folder flicker gap = %d frame(s)", seed, step, worstGap)
	if len(flick) > 0 {
		sort.Strings(flick)
		for _, f := range flick {
			t.Log(f)
		}
		t.Fatalf("sticky band flickered (gap > %d frame) for %d folder(s) — a sustained drop, not a 1-frame boundary blip (seed %d)", maxGap, len(flick), seed)
	}
	if gapWorst > 0 {
		t.Fatalf("sticky band opaque fill exceeded its pinned rows by %dpx (empty space): %s", gapWorst, gapDesc)
	}
}

func TestStickySeamlessTransition(t *testing.T) {
	for _, seed := range []int64{1, 2, 3, 7, 13, 42, 99, 2024} {
		t.Run("seed-"+strconv.FormatInt(seed, 10), func(t *testing.T) {
			setupTestConfigDir(t)
			ui := NewAppUI()
			ui.Window = new(app.Window)
			ui.Tabs = nil
			ui.SidebarSection = "requests"
			ui.ColsExpanded = true

			rng := rand.New(rand.NewSource(seed))
			mkReq := func() *collections.CollectionNode {
				return &collections.CollectionNode{Name: randStickyName(rng), Request: &model.ParsedRequest{Method: "GET"}}
			}
			root := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			for i := 0; i < 4; i++ {
				f := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
				f.Children = append(f.Children, mkReq())
				root.Children = append(root.Children, f)
			}
			d1 := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			d2 := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			d3 := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			for i := 0; i < 5; i++ {
				d3.Children = append(d3.Children, mkReq())
			}
			d2.Children = append(d2.Children, d3)
			for i := 0; i < 4; i++ {
				d2.Children = append(d2.Children, mkReq())
			}
			d1.Children = append(d1.Children, d2)
			for i := 0; i < 4; i++ {
				d1.Children = append(d1.Children, mkReq())
			}
			root.Children = append(root.Children, d1)
			last := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			for i := 0; i < 6; i++ {
				last.Children = append(last.Children, mkReq())
			}
			root.Children = append(root.Children, last)

			col := &collections.ParsedCollection{ID: "c1", Name: root.Name, Root: root}
			collections.AssignParents(root, nil, col)
			ui.Collections = []*collections.CollectionUI{{Data: col}}
			ui.updateVisibleCols()

			depthOf := func(n *collections.CollectionNode) int { return stickyDepthOf(n) }
			d1Idx, d2Idx, d3Idx := -1, -1, -1
			for i, n := range ui.VisibleCols {
				switch n {
				case d1:
					d1Idx = i
				case d2:
					d2Idx = i
				case d3:
					d3Idx = i
				}
			}

			var band []string
			sidebar.DebugSticky = func(_ int, n []string) { band = append(band[:0], n...) }
			defer func() { sidebar.DebugSticky = nil }()
			var names []string
			var ys []int
			var bottom int
			sidebar.DebugBandGeom = func(n []string, y []int, b int) {
				names = append(names[:0], n...)
				ys = append(ys[:0], y...)
				bottom = b
			}
			defer func() { sidebar.DebugBandGeom = nil }()

			sz := image.Pt(900, 480)
			now := time.Unix(1700000000, 0)
			r := new(input.Router)
			frame := func() {
				ops := new(op.Ops)
				ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
				r.Frame(ops)
			}
			for i := 0; i < 3; i++ {
				frame()
			}
			ui.ColList.Position.First = 0
			ui.ColList.Position.Offset = 0
			frame()

			const rowH = 24
			inName := func(s string) bool {
				for _, n := range names {
					if n == s {
						return true
					}
				}
				return false
			}
			gaps, worst := 0, ""
			d1Checked, d2Checked := false, false
			for step := 0; step < 4000; step++ {
				before := ui.ColList.Position.First*100000 + ui.ColList.Position.Offset
				band = band[:0]
				names, ys, bottom = names[:0], ys[:0], 0
				r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 130), Scroll: f32.Pt(0, 6)})
				now = now.Add(16 * time.Millisecond)
				frame()

				f := ui.ColList.Position.First
				if f < 0 || f >= len(ui.VisibleCols) {
					continue
				}
				top := ui.VisibleCols[f]
				visible := 0
				for _, y := range ys {
					if y+rowH > 2 && y < bottom {
						visible++
					}
				}
				if depthOf(top) >= 2 && visible < 2 {
					gaps++
					if worst == "" {
						worst = "step " + strconv.Itoa(step) + " First=" + strconv.Itoa(f) + "(" + strconv.Quote(top.Name) + ") depth=" + strconv.Itoa(depthOf(top)) + " Off=" + strconv.Itoa(ui.ColList.Position.Offset) + " visible=" + strconv.Itoa(visible) + " ys=" + intsText(ys)
					}
				}
				if !d1Checked && f == d1Idx && d2Idx >= 0 && d3Idx >= 0 && ui.ColList.Position.Offset > 0 {
					d1Checked = true
					if !inName(d2.Name) || !inName(d3.Name) {
						t.Fatalf("deep descent lags: top is on the parent %q but its nested subfolders %q/%q are not both in the band (names=%v) — they would dock a node (or two) later",
							d1.Name, d2.Name, d3.Name, names)
					}
				}
				if !d2Checked && f == d2Idx && d3Idx >= 0 && ui.ColList.Position.Offset > 0 {
					d2Checked = true
					if !inName(d3.Name) {
						t.Fatalf("descent late: top is on %q but its first-child subfolder %q is not in the band (names=%v)",
							d2.Name, d3.Name, names)
					}
				}
				if ui.ColList.Position.First*100000+ui.ColList.Position.Offset == before {
					break
				}
			}
			if gaps > 0 {
				t.Fatalf("band collapsed to root-only in %d frame(s) (the sibling-swap gap): %s", gaps, worst)
			}
			if !d1Checked || !d2Checked {
				t.Fatalf("test never exercised the descent (d1Checked=%v d2Checked=%v; idx d1=%d d2=%d d3=%d)", d1Checked, d2Checked, d1Idx, d2Idx, d3Idx)
			}
		})
	}
}

func TestStickyDeepChainSlidesInNotPops(t *testing.T) {
	for _, seed := range []int64{1, 2, 3, 7, 13, 42, 99, 2024} {
		t.Run("seed-"+strconv.FormatInt(seed, 10), func(t *testing.T) {
			setupTestConfigDir(t)
			ui := NewAppUI()
			ui.Window = new(app.Window)
			ui.Tabs = nil
			ui.SidebarSection = "requests"
			ui.ColsExpanded = true

			rng := rand.New(rand.NewSource(seed))
			mkReq := func() *collections.CollectionNode {
				return &collections.CollectionNode{Name: randStickyName(rng), Request: &model.ParsedRequest{Method: "GET"}}
			}
			folder := func() *collections.CollectionNode {
				return &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			}
			root := folder()
			w := folder()
			sib := folder()
			for i := 0; i < 4+rng.Intn(3); i++ {
				sib.Children = append(sib.Children, mkReq())
			}
			succ := folder()
			inner := folder()
			deep := folder()
			for i := 0; i < 3+rng.Intn(3); i++ {
				deep.Children = append(deep.Children, mkReq())
			}
			inner.Children = append(inner.Children, deep)
			for i := 0; i < 2+rng.Intn(2); i++ {
				inner.Children = append(inner.Children, mkReq())
			}
			succ.Children = append(succ.Children, inner)
			for i := 0; i < 2+rng.Intn(2); i++ {
				succ.Children = append(succ.Children, mkReq())
			}
			w.Children = append(w.Children, sib, succ)
			root.Children = append(root.Children, w)
			tail := folder()
			for i := 0; i < 6; i++ {
				tail.Children = append(tail.Children, mkReq())
			}
			root.Children = append(root.Children, tail)

			col := &collections.ParsedCollection{ID: "c1", Name: root.Name, Root: root}
			collections.AssignParents(root, nil, col)
			ui.Collections = []*collections.CollectionUI{{Data: col}}
			ui.updateVisibleCols()

			var names []string
			sidebar.DebugBandGeom = func(n []string, _ []int, _ int) {
				names = append(names[:0], n...)
			}
			defer func() { sidebar.DebugBandGeom = nil }()

			sz := image.Pt(900, 520)
			now := time.Unix(1700000000, 0)
			r := new(input.Router)
			frame := func() {
				ops := new(op.Ops)
				ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
				r.Frame(ops)
			}
			for i := 0; i < 3; i++ {
				frame()
			}
			ui.ColList.Position.First = 0
			ui.ColList.Position.Offset = 0
			frame()

			seen := map[string]bool{}
			prev := -1
			worstJump, jumpDesc := 0, ""
			for step := 0; step < 4000; step++ {
				before := ui.ColList.Position.First*100000 + ui.ColList.Position.Offset
				names = names[:0]
				r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 130), Scroll: f32.Pt(0, 6)})
				now = now.Add(16 * time.Millisecond)
				frame()
				cur := len(names)
				for _, nm := range names {
					seen[nm] = true
				}
				if prev >= 0 && cur-prev > worstJump {
					worstJump = cur - prev
					f := ui.ColList.Position.First
					nm := "?"
					if f < len(ui.VisibleCols) {
						nm = ui.VisibleCols[f].Name
					}
					jumpDesc = "step " + strconv.Itoa(step) + " First=" + strconv.Itoa(f) + "(" + strconv.Quote(nm) + ") rows " + strconv.Itoa(prev) + "->" + strconv.Itoa(cur) + " names=" + "[" + strings.Join(names, " ") + "]"
				}
				prev = cur
				if ui.ColList.Position.First*100000+ui.ColList.Position.Offset == before {
					break
				}
			}
			for _, n := range []*collections.CollectionNode{succ, inner, deep} {
				if !seen[n.Name] {
					t.Fatalf("deep-chain folder %q never appeared in the band", n.Name)
				}
			}
			if worstJump > 2 {
				t.Fatalf("sticky band grew by %d rows in a single frame (deep chain popped instead of staggering in): %s", worstJump, jumpDesc)
			}
		})
	}
}

func TestStickyNoEmptyBandGap(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true
	mkReq := func(n string) *collections.CollectionNode {
		return &collections.CollectionNode{Name: n, Request: &model.ParsedRequest{Method: "GET"}}
	}
	root := &collections.CollectionNode{Name: "root", IsFolder: true, Expanded: true}
	col := &collections.ParsedCollection{ID: "c1", Name: "root", Root: root}
	const perFolder = 8
	n1 := &collections.CollectionNode{Name: "N1", IsFolder: true, Expanded: true}
	for i := 0; i < perFolder; i++ {
		n1.Children = append(n1.Children, mkReq("n1-"+strconv.Itoa(i)))
	}
	n2 := &collections.CollectionNode{Name: "N2", IsFolder: true, Expanded: true}
	n2a := &collections.CollectionNode{Name: "N2a", IsFolder: true, Expanded: true}
	for i := 0; i < perFolder; i++ {
		n2a.Children = append(n2a.Children, mkReq("n2a-"+strconv.Itoa(i)))
	}
	n2.Children = append(n2.Children, n2a)
	n3 := &collections.CollectionNode{Name: "N3", IsFolder: true, Expanded: true}
	for i := 0; i < perFolder; i++ {
		n3.Children = append(n3.Children, mkReq("n3-"+strconv.Itoa(i)))
	}
	n4 := &collections.CollectionNode{Name: "N4", IsFolder: true, Expanded: true}
	for i := 0; i < perFolder; i++ {
		n4.Children = append(n4.Children, mkReq("n4-"+strconv.Itoa(i)))
	}
	root.Children = []*collections.CollectionNode{n1, n2, n3, n4}
	collections.AssignParents(root, nil, col)
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	var band []string
	sidebar.DebugSticky = func(_ int, n []string) { band = append(band[:0], n...) }
	defer func() { sidebar.DebugSticky = nil }()
	var solidH int
	sidebar.DebugBandSolid = func(s int) { solidH = s }
	defer func() { sidebar.DebugBandSolid = nil }()
	var drawn int
	sidebar.DebugBandGeom = func(names []string, _ []int, _ int) { drawn = len(names) }
	defer func() { sidebar.DebugBandGeom = nil }()

	sz := image.Pt(900, 520)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
		r.Frame(ops)
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0
	frame()

	const rowH = 24
	const tol = 12
	worst := 0
	worstDesc := ""
	for step := 0; step < 200; step++ {
		band = band[:0]
		solidH, drawn = 0, 0
		r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 130), Scroll: f32.Pt(0, 5)})
		now = now.Add(16 * time.Millisecond)
		frame()
		rows := drawn
		if rows == 0 {
			continue
		}
		allowed := rows*rowH + tol
		over := solidH - allowed
		if over > worst {
			worst = over
			f := ui.ColList.Position.First
			nm := "?"
			if f < len(ui.VisibleCols) {
				nm = ui.VisibleCols[f].Name
			}
			worstDesc = "step " + strconv.Itoa(step) + " First=" + strconv.Itoa(f) + "(" + strconv.Quote(nm) + ") Off=" + strconv.Itoa(ui.ColList.Position.Offset) + " solidH=" + strconv.Itoa(solidH) + " rows=" + strconv.Itoa(rows) + "(" + "[" + strings.Join(band, " ") + "]" + ") allowed=" + strconv.Itoa(allowed)
		}
	}
	if worst > 0 {
		t.Errorf("sticky band grew %dpx beyond its pinned rows (empty-space gap): %s", worst, worstDesc)
	}
}

func TestStickyMaxLinesSetting(t *testing.T) {
	for _, limit := range []int{1, 2, 3, 4} {
		setupTestConfigDir(t)
		ui := NewAppUI()
		ui.Window = new(app.Window)
		ui.Tabs = nil
		ui.SidebarSection = "requests"
		ui.ColsExpanded = true
		ui.Settings.StickyMaxLines = limit

		rng := rand.New(rand.NewSource(int64(limit) * 7))
		root := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
		cur := root
		for d := 0; d < 7; d++ {
			sub := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			cur.Children = append(cur.Children, sub)
			for i := 0; i < 5; i++ {
				sub.Children = append(sub.Children, &collections.CollectionNode{Name: randStickyName(rng)})
			}
			cur = sub
		}
		col := &collections.ParsedCollection{ID: "c1", Name: root.Name, Root: root}
		collections.AssignParents(root, nil, col)
		ui.Collections = []*collections.CollectionUI{{Data: col}}
		ui.updateVisibleCols()

		worst := 0
		sidebar.DebugSticky = func(_ int, names []string) {
			if len(names) > worst {
				worst = len(names)
			}
		}
		defer func() { sidebar.DebugSticky = nil }()

		sz := image.Pt(900, 600)
		now := time.Unix(1700000000, 0)
		r := new(input.Router)
		frame := func() {
			ops := new(op.Ops)
			ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
			r.Frame(ops)
		}
		for i := 0; i < 3; i++ {
			frame()
		}
		ui.ColList.Position.First = 0
		ui.ColList.Position.Offset = 0
		frame()
		for step := 0; step < 400; step++ {
			before := ui.ColList.Position.First*100000 + ui.ColList.Position.Offset
			r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 130), Scroll: f32.Pt(0, 6)})
			now = now.Add(16 * time.Millisecond)
			frame()
			if ui.ColList.Position.First*100000+ui.ColList.Position.Offset == before {
				break
			}
		}
		if worst > limit {
			t.Fatalf("StickyMaxLines=%d but the band pinned %d rows", limit, worst)
		}
		if worst == 0 {
			t.Fatalf("StickyMaxLines=%d: band never pinned any row (test did not exercise it)", limit)
		}
	}
}

func TestStickyScrollThroughBand(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true

	rng := rand.New(rand.NewSource(7))
	root := buildRandomStickyTree(rng, []int{2, 3, 4, 2, 3})
	col := &collections.ParsedCollection{ID: "c1", Name: root.Name, Root: root}
	collections.AssignParents(root, nil, col)
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()
	total := len(ui.VisibleCols)
	if total < 40 {
		t.Skipf("tree too small (%d nodes)", total)
	}

	var bandH int
	sidebar.DebugBand = func(_, b int) { bandH = b }
	defer func() { sidebar.DebugBand = nil }()

	sz := image.Pt(900, 600)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
		r.Frame(ops)
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0
	frame()

	maxFirst := 0
	sawBand := false
	for step := 0; step < 2000; step++ {
		before := ui.ColList.Position.First*100000 + ui.ColList.Position.Offset
		r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 130), Scroll: f32.Pt(0, 8)})
		now = now.Add(16 * time.Millisecond)
		frame()
		if bandH > 0 {
			sawBand = true
		}
		if ui.ColList.Position.First > maxFirst {
			maxFirst = ui.ColList.Position.First
		}
		if ui.ColList.Position.First*100000+ui.ColList.Position.Offset == before {
			break
		}
	}
	if !sawBand {
		t.Skip("band never rendered; cannot exercise scroll-through-band")
	}
	if maxFirst < total-25 {
		t.Fatalf("scrolling over the band stalled the list at First=%d of %d nodes (band swallowed scroll?)", maxFirst, total)
	}
}

func TestTabBar_Dragging(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("T1"), workspace.NewRequestTab("T2"))

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Constraints: layout.Exact(image.Pt(800, 100)),
	}

	ui.TabBar.TabDragging = true
	ui.TabBar.TabDragIdx = 0
	ui.TabBar.TabDragCurrentX = 100
	ui.TabBar.TabDragCurrentY = 50
	ui.layoutTabBar(gtx)
}

func TestTabBarWrapping(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)

	ui.Tabs = nil
	for i := 0; i < 20; i++ {
		ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("Tab"))
	}

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(400, 800)),
		Now:         time.Now(),
	}

	ui.layoutTabBar(gtx)
}

func TestTitleBarLayout(t *testing.T) {
	setupTestConfigDir(t)
	win := new(app.Window)
	ui := NewAppUI()
	ui.Window = win

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1024, 30)),
	}

	ui.layoutTitleBar(gtx)

	ui.TitleBar.BtnMinimize.Click()
	ui.layoutTitleBar(gtx)

	ui.TitleBar.BtnMaximize.Click()
	ui.layoutTitleBar(gtx)
	if !ui.TitleBar.Maximized {
		t.Errorf("expected maximized")
	}

	ui.TitleBar.BtnMaximize.Click()
	ui.layoutTitleBar(gtx)
	if ui.TitleBar.Maximized {
		t.Errorf("expected unmaximized")
	}

	ui.TitleBar.BtnClose.Click()
	ui.layoutTitleBar(gtx)

	ui.TitleBar.Maximized = false
	ui.SettingsOpen = false
	ui.TitleBar.SettingsBtn.Click()
	ui.layoutTitleBar(gtx)
	if !ui.SettingsOpen {
		t.Errorf("expected SettingsOpen=true after click")
	}
	if ui.SettingsState == nil {
		t.Errorf("expected SettingsState to be initialized after first open")
	}
	ui.TitleBar.SettingsBtn.Click()
	ui.layoutTitleBar(gtx)
	if ui.SettingsOpen {
		t.Errorf("expected SettingsOpen=false after second click")
	}
}

func TestTitleBarSettingsButtonHitArea(t *testing.T) {
	setupTestConfigDir(t)
	win := new(app.Window)
	ui := NewAppUI()
	ui.Window = win
	ui.SettingsOpen = false

	var router input.Router
	ops := new(op.Ops)
	gtx := layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1024, 30)),
		Source:      router.Source(),
	}

	ui.layoutTitleBar(gtx)
	router.Frame(ops)

	router.Queue(
		pointer.Event{Kind: pointer.Press, Position: f32.Pt(110, 15), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Release, Position: f32.Pt(110, 15), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
	)

	ops.Reset()
	gtx.Ops = ops
	ui.layoutTitleBar(gtx)

	if !ui.SettingsOpen {
		t.Errorf("expected SettingsOpen=true after pointer click in button area")
	}

	router.Frame(ops)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Position: f32.Pt(600, 15), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Release, Position: f32.Pt(600, 15), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
	)
	ops.Reset()
	gtx.Ops = ops
	prev := ui.SettingsOpen
	ui.layoutTitleBar(gtx)
	if ui.SettingsOpen != prev {
		t.Errorf("click in drag area should not toggle SettingsOpen")
	}
}

func TestCollectionCost(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	rig := newIdleRig(t)

	a := snap()
	seedCollection(rig.ui, 100, 100)
	b := snap()

	for i := 0; i < 20; i++ {
		rig.frame()
	}
	c := snap()
	churn, _ := rig.churn(60)

	n := float64(len(rig.ui.VisibleCols))
	os.Stdout.WriteString("\n=== collections, " + strconv.Itoa(len(rig.ui.VisibleCols)) + " visible nodes ===\n")
	t.Logf("model + tree      +%6.2fMB  (%.0f B/node)", mb(b.HeapAlloc-a.HeapAlloc), float64(b.HeapAlloc-a.HeapAlloc)/n)
	t.Logf("first 20 layouts  +%6.2fMB  (%.0f B/node)", mb(c.HeapAlloc-b.HeapAlloc), float64(c.HeapAlloc-b.HeapAlloc)/n)
	t.Logf("steady churn       %6.1f KB/frame", churn)
	runtime.KeepAlive(rig)
}

func TestEnvRowCost(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	rig := newIdleRig(t)
	seedEnvironments(rig.ui, 1, 2000)
	env := rig.ui.Environments[0]

	a := snap()
	env.InitEditor()
	b := snap()

	rig.ui.EditingEnv = env
	for i := 0; i < 20; i++ {
		rig.frame()
	}
	c := snap()
	churn, _ := rig.churn(60)

	os.Stdout.WriteString("\n=== env editor, 2000 vars ===\n")
	t.Logf("InitEditor (2000 rows) +%6.2fMB  (%.0f B/var)", mb(b.HeapAlloc-a.HeapAlloc), float64(b.HeapAlloc-a.HeapAlloc)/2000)
	t.Logf("first 20 layouts       +%6.2fMB  (%.0f B/var)", mb(c.HeapAlloc-b.HeapAlloc), float64(c.HeapAlloc-b.HeapAlloc)/2000)
	t.Logf("steady churn            %6.1f KB/frame", churn)
	runtime.KeepAlive(rig)
}

func TestLiveAppSections(t *testing.T) {
	kind := engine.Kind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if _, ok := engine.Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	cfg := isolateConfig(t)
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "state.json"), []byte(`{"sidebar_section":"explorer","window_width_dp":1180,"window_height_dp":760}`), 0o644); err != nil {
		t.Fatal(err)
	}
	prof := profile.New("Live", 0)
	prof.Engine = kind
	if err := profile.SaveState(profile.State{
		Profiles:   []profile.Profile{prof},
		Tabs:       []profile.TabState{{ProfileID: prof.ID, URL: "https://example.com/"}, {ProfileID: prof.ID, URL: "https://example.org/"}},
		SelectedID: prof.ID,
	}); err != nil {
		t.Fatal(err)
	}

	u := NewAppUI()
	finished := make(chan error, 1)
	go func() { finished <- u.Run() }()

	tool, dir := os.Getenv("RETE_SHOT_TOOL"), os.Getenv("RETE_SHOT_DIR")
	shot := func(name string) {
		if tool == "" || dir == "" {
			return
		}
		_ = exec.Command(tool, "shot", strconv.Itoa(os.Getpid()), filepath.Join(dir, string(kind)+"-app-"+name+".png")).Run()
	}
	var failure string
	on := func(f func()) {
		u.Window.Run(f)
		u.Window.Invalidate()
	}
	wait := func(what string, limit time.Duration, cond func() bool) bool {
		deadline := time.Now().Add(limit)
		for time.Now().Before(deadline) {
			ok := false
			on(func() { ok = cond() })
			if ok {
				return true
			}
			time.Sleep(60 * time.Millisecond)
		}
		failure = "timed out waiting for " + what
		return false
	}
	shown := func() bool { return u.Web.PageShown() }
	hidden := func() bool { return !u.Web.PageShown() }
	func() {
		if !wait("the page to appear in the Explorer", 60*time.Second, shown) {
			return
		}
		time.Sleep(1500 * time.Millisecond)
		shot("1-explorer")
		for round := 1; round <= 4; round++ {
			on(func() { u.SetSidebarSection("requests") })
			if !wait("the page to leave with its section", 5*time.Second, hidden) {
				return
			}
			time.Sleep(time.Duration(1600/round) * time.Millisecond)
			if round == 1 {
				shot("2-requests")
			}
			on(func() { u.SetSidebarSection(explorerui.ID) })
			if !wait("the page to come back with its section", 10*time.Second, shown) {
				return
			}
		}
		time.Sleep(1200 * time.Millisecond)
		shot("3-back")
	}()
	u.Window.Perform(system.ActionClose)
	select {
	case <-finished:
	case <-time.After(20 * time.Second):
		t.Fatalf("the application did not close")
	}
	if failure != "" {
		t.Fatal(failure)
	}
}

func seedExplorer(t *testing.T, netOpen bool) {
	t.Helper()
	work := profile.Profile{ID: "p-work", Name: "Work account", Color: profile.Colors[0], Engine: engine.Chrome}
	shop := profile.Profile{ID: "p-shop", Name: "Shop - DE proxy", Color: profile.Colors[1], Engine: engine.Firefox,
		Proxy: forward.Proxy{Enabled: true, Scheme: forward.SchemeSOCKS5, Host: "de.proxy.example", Port: 1080, User: "user", Pass: "secret"}}
	test := profile.Profile{ID: "p-test", Name: "Clean test", Color: profile.Colors[2], Engine: engine.Edge}
	if err := profile.SaveState(profile.State{
		Profiles: []profile.Profile{work, shop, test},
		Tabs: []profile.TabState{
			{ProfileID: work.ID, URL: "https://example.com/project", Title: "Project"},
			{ProfileID: shop.ID, URL: "https://shop.example/cart", Title: "Warenkorb"},
			{ProfileID: work.ID, URL: "https://mail.example.com/inbox", Title: "Inbox (3)"},
			{ProfileID: test.ID, URL: "about:blank"},
		},
		ActiveTab:  1,
		SelectedID: shop.ID,
		NetOpen:    netOpen,
		NetRatio:   0.5,
	}); err != nil {
		t.Fatal(err)
	}
	var lines []byte
	for _, e := range []har.Entry{
		{StartedDateTime: "2026-12-06T10:00:00Z", Time: 120, Request: har.Request{Method: "GET", URL: "https://shop.example/cart",
			Headers: []har.Header{{Name: "Accept", Value: "text/html"}, {Name: "Cookie", Value: "sid=abc"}}},
			Response: har.Response{Status: 200, StatusText: "OK", Headers: []har.Header{{Name: "Content-Type", Value: "text/html; charset=utf-8"}},
				Content: har.Content{Size: 48, MimeType: "text/html", Text: "<!doctype html><title>Warenkorb</title><h1>Cart</h1>"}}},
		{StartedDateTime: "2026-12-06T10:00:01Z", Time: 45, Request: har.Request{Method: "POST", URL: "https://shop.example/api/cart/items",
			PostData: har.PostData{MimeType: "application/json", Text: `{"sku":"A-17","qty":2}`}},
			Response: har.Response{Status: 201, StatusText: "Created", Content: har.Content{Size: 27, MimeType: "application/json", Text: `{"ok":true,"items":3}`}}},
		{StartedDateTime: "2026-12-06T10:00:02Z", Time: 12, Request: har.Request{Method: "GET", URL: "https://cdn.example/app.4f2a.js"},
			Response: har.Response{Status: 304, StatusText: "Not Modified", Content: har.Content{MimeType: "text/javascript"}}},
		{StartedDateTime: "2026-12-06T10:00:03Z", Time: 300, Request: har.Request{Method: "GET", URL: "https://shop.example/api/recommendations?limit=8"},
			Response: har.Response{Status: 500, StatusText: "Internal Server Error", Content: har.Content{Size: 21, MimeType: "application/json", Text: `{"error":"upstream"}`}}},
	} {
		line, err := har.MarshalEntry(&e)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(append(lines, line...), '\n')
	}
	path := profile.JournalPath(shop.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, lines, 0o644); err != nil {
		t.Fatal(err)
	}
}

var explorerThemes = []string{"dark", "light", "solarized-dark", "solarized-light", "github-light"}

func applyTheme(t *testing.T, ui *AppUI, id string) {
	t.Helper()
	ui.Settings.Theme = id
	settings.Apply(ui.Theme, ui.Settings)
	t.Cleanup(func() { theme.Apply(theme.Dark) })
}

func TestExplorerScreenshots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	for _, tc := range []struct {
		name string
		net  bool
		sz   image.Point
	}{
		{"explorer", false, image.Pt(1280, 720)},
		{"explorer-network", true, image.Pt(1280, 720)},
		{"explorer-network-narrow", true, image.Pt(820, 620)},
	} {
		for _, id := range explorerThemes {
			name := tc.name
			if id != "dark" {
				name += "-" + id
			}
			t.Run(name, func(t *testing.T) {
				renderScene(t, scene{name, func(ui *AppUI) {
					seedExplorer(t, tc.net)
					applyTheme(t, ui, id)
					ui.SidebarSection = explorerui.ID
					ui.SidebarWidth = 280
				}}, tc.sz)
			})
		}
	}
}

func TestExplorerInspectorScreenshot(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	for _, id := range explorerThemes {
		t.Run(id, func(t *testing.T) { explorerInspectorShot(t, id) })
	}
}

func explorerInspectorShot(t *testing.T, themeID string) {
	setupTestConfigDir(t)
	seedExplorer(t, true)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	seedTestData(ui)
	applyTheme(t, ui, themeID)
	ui.SidebarSection = explorerui.ID
	ui.SidebarWidth = 280
	sz := image.Pt(1280, 720)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	var router input.Router
	now := fixedTime
	frame := func() *op.Ops {
		now = now.Add(16 * time.Millisecond)
		ops := new(op.Ops)
		gtx := layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
			Source:      router.Source(),
			Now:         now,
		}
		ui.layoutApp(gtx)
		router.Frame(ops)
		return ops
	}
	deadline := time.Now().Add(5 * time.Second)
	for ui.Web.RecordedRequests() < 4 && time.Now().Before(deadline) {
		frame()
		time.Sleep(10 * time.Millisecond)
	}
	if got := ui.Web.RecordedRequests(); got != 4 {
		t.Fatalf("journal shows %d requests, want the 4 that were recorded before the restart", got)
	}
	frame()
	click := f32.Pt(450, 520)
	router.Queue(pointer.Event{Kind: pointer.Press, Position: click, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	frame()
	router.Queue(pointer.Event{Kind: pointer.Release, Position: click, Source: pointer.Mouse})
	frame()
	frame()
	ops := frame()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	dir := shotDir(t, "screenshots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "explorer-inspector"
	if themeID != "dark" {
		name += "-" + themeID
	}
	f, err := os.Create(filepath.Join(dir, name+"_1280x720.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func mb(v uint64) float64 { return float64(v) / (1 << 20) }

func snap() runtime.MemStats {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms
}

type idleRig struct {
	ui  *AppUI
	r   input.Router
	ops *op.Ops
	sz  image.Point
	now time.Time
}

func newIdleRig(t *testing.T) *idleRig {
	t.Helper()
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	return &idleRig{
		ui:  ui,
		ops: new(op.Ops),
		sz:  image.Pt(1280, 720),
		now: time.Unix(1700000000, 0),
	}
}

func (rig *idleRig) frame() {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.sz),
		Now:         rig.now,
		Source:      rig.r.Source(),
	}
	rig.ui.layoutApp(gtx)
	rig.r.Frame(rig.ops)
	rig.now = rig.now.Add(16 * time.Millisecond)
}

func (rig *idleRig) churn(frames int) (perFrame float64, opsBytes int) {
	for i := 0; i < 5; i++ {
		rig.frame()
	}
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	for i := 0; i < frames; i++ {
		rig.frame()
	}
	runtime.ReadMemStats(&b)
	return float64(b.TotalAlloc-a.TotalAlloc) / float64(frames) / (1 << 10), 0
}

func TestIdleAppMemory(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	base := snap()

	rig := newIdleRig(t)
	built := snap()

	rig.frame()
	first := snap()

	for i := 0; i < 30; i++ {
		rig.frame()
	}
	warm := snap()

	perFrame, _ := rig.churn(60)

	os.Stdout.WriteString("\n=== idle app (empty state, 1280x720) ===\n")
	t.Logf("base            heap=%7.2fMB sys=%7.2fMB", mb(base.HeapAlloc), mb(base.Sys))
	t.Logf("after NewAppUI  heap=%7.2fMB sys=%7.2fMB  (+%.2fMB)", mb(built.HeapAlloc), mb(built.Sys), mb(built.HeapAlloc-base.HeapAlloc))
	t.Logf("after 1 frame   heap=%7.2fMB sys=%7.2fMB  (+%.2fMB)", mb(first.HeapAlloc), mb(first.Sys), mb(first.HeapAlloc-built.HeapAlloc))
	t.Logf("after 31 frames heap=%7.2fMB sys=%7.2fMB  (+%.2fMB)", mb(warm.HeapAlloc), mb(warm.Sys), mb(warm.HeapAlloc-first.HeapAlloc))
	os.Stdout.WriteString("steady churn    " + strconv.FormatFloat(perFrame, 'f', 1, 64) + " KB/frame\n")

	if out := os.Getenv("IDLE_HEAP_PROFILE"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		if err := pprof.WriteHeapProfile(f); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		os.Stdout.WriteString("heap profile -> " + out + "\n")
	}
	runtime.KeepAlive(rig)
}

func TestIdleSectionMemory(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	sections := []string{"requests", "flows", "mitm", "har", "netlimit"}
	for _, sec := range sections {
		func() {
			rig := newIdleRig(t)
			before := snap()
			rig.ui.SetSidebarSection(sec)
			for i := 0; i < 20; i++ {
				rig.frame()
			}
			after := snap()
			perFrame, _ := rig.churn(60)
			t.Logf("section %-9s resident=%7.2fMB (+%.2fMB over idle) churn=%6.1f KB/frame", sec, mb(after.HeapAlloc), mb(after.HeapAlloc-before.HeapAlloc), perFrame)
			runtime.KeepAlive(rig)
		}()
	}
}

func TestTabScaling(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	rig := newIdleRig(t)
	for i := 0; i < 10; i++ {
		rig.frame()
	}
	one := snap()
	base := len(rig.ui.Tabs)

	for i := 0; i < 20; i++ {
		rig.ui.Tabs = append(rig.ui.Tabs, workspace.NewRequestTab("New request"))
	}
	for i := 0; i < 10; i++ {
		rig.frame()
	}
	many := snap()

	n := len(rig.ui.Tabs) - base
	os.Stdout.WriteString("\n=== tabs ===\n")
	t.Logf("%d tab(s)  heap=%7.2fMB", base, mb(one.HeapAlloc))
	t.Logf("+%d tabs   heap=%7.2fMB  => %.0f KB per empty tab", n, mb(many.HeapAlloc), float64(many.HeapAlloc-one.HeapAlloc)/float64(n)/1024)
	runtime.KeepAlive(rig)
}

func press(rig *uiRig, name key.Name, mods key.Modifiers) {
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
}

func TestShortcutsLeaveTheHiddenRequestTabAlone(t *testing.T) {
	for _, section := range []string{"flows", "mitm", "har", "netlimit"} {
		rig := newUIRig(t, image.Pt(800, 600))
		u := rig.ui
		u.TabBar = tabbar.NewStrip()
		tab := linkedTab(t, u, "hidden")
		u.ActiveIdx = 0
		u.SidebarSection = section
		rig.frame(func(gtx layout.Context) {
			u.contentShortcut(gtx, "S")
			u.contentShortcut(gtx, "W")
		})
		if got := tab.LinkedNode.Request.URL; got != "https://old.test" {
			t.Errorf("%s: Ctrl+S saved a request tab that is not on screen", section)
		}
		if len(u.Tabs) != 1 || u.Tabs[0] != tab || u.closeConfirm.Open {
			t.Errorf("%s: Ctrl+W acted on a request tab that is not on screen", section)
		}
	}
}

func TestCloseOthersCancelKeepsTheActiveTab(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	a := workspace.NewRequestTab("a")
	u.Tabs = append(u.Tabs, a)
	dirty := linkedTab(t, u, "dirty")
	c := workspace.NewRequestTab("c")
	u.Tabs = append(u.Tabs, c)
	dirty.IsDirty = true
	u.ActiveIdx = 0
	u.TabBar.TabCtxMenuOpen = true
	u.TabBar.TabCtxMenuIdx = 2
	u.TabCtxCloseOthers.Click()
	rig.frame(func(gtx layout.Context) { u.layoutApp(gtx) })
	if !u.closeConfirm.Open {
		t.Fatal("setup: closing a dirty tab must ask")
	}
	u.cancelCloseConfirm()
	if u.ActiveIdx != 0 {
		t.Fatalf("Cancel switched the active tab to %d", u.ActiveIdx)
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
	u.confirm = modal.Confirm{}
	u.SidebarSection = "flows"
	u.contentLeft = 250
	if u.flowUndoFilters() == nil || u.pressFocusTarget(f32.Pt(400, 300)) == nil {
		t.Fatal("setup: flow shortcuts must be armed without a modal")
	}
	if !u.scriptIsEmpty("no-such-script") {
		t.Fatal("a script with no file has nothing to lose")
	}
}

func TestEverySectionSurvivesARestart(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	u := rig.ui
	for _, sec := range []string{"requests", "flows", "har", "mitm", "netlimit", "explorer"} {
		u.SidebarSection = sec
		u.saveStateSync()
		again := &AppUI{
			Theme:            u.Theme,
			Window:           u.Window,
			SidebarSection:   "requests",
			dirtyCollections: make(map[string]*dirtyCollection),
			Settings:         u.Settings,
		}
		again.loadState()
		if again.SidebarSection != sec {
			t.Errorf("closed on section %q, reopened on %q", sec, again.SidebarSection)
		}
	}
	if restorableSection("bogus") {
		t.Error("an unknown section id from a damaged state file must not be restored")
	}
}

func TestSavedWindowSizeFollowsTheUIScaleMinimum(t *testing.T) {
	for _, tc := range []struct {
		w, h  int
		scale float32
		want  bool
	}{
		{1280, 720, 1, true},
		{480, 360, 1, true},
		{400, 300, 1, false},
		{400, 300, 0.75, true},
		{360, 270, 0.75, true},
		{300, 200, 0.75, false},
		{0, 0, 1, false},
		{700, 500, 1.5, false},
		{720, 540, 1.5, true},
	} {
		if got := savedWindowSizeUsable(tc.w, tc.h, tc.scale); got != tc.want {
			t.Errorf("saved %dx%d dp at UI scale %.2f: usable=%v, want %v (the window can be made that small at that scale)", tc.w, tc.h, tc.scale, got, tc.want)
		}
	}
}

func TestMenusOfATabCloseWhenAnotherTabBecomesActive(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	a, b := workspace.NewRequestTab("a"), workspace.NewRequestTab("b")
	u.Tabs = append(u.Tabs, a, b)
	u.ActiveIdx = 0
	t.Cleanup(func() {
		for _, tab := range u.Tabs {
			tab.CancelRequest()
			tab.MarkClosed()
		}
	})
	draw := func() { rig.frame(func(gtx layout.Context) { u.layoutApp(gtx) }) }
	draw()
	a.MethodListOpen = true
	a.RespCtx.Open = true
	draw()
	if !u.popupOpen {
		t.Fatal("setup: an open tab menu must count as a popup")
	}
	u.ActiveIdx = 1
	draw()
	draw()
	if u.popupOpen {
		t.Error("the popup backdrop stays after the tab with the open menu was left")
	}
	u.ActiveIdx = 0
	draw()
	if a.MethodListOpen || a.RespCtx.Open {
		t.Errorf("coming back to the tab its menus are open again (method=%v response=%v): they must close when the tab is left", a.MethodListOpen, a.RespCtx.Open)
	}
}

func review5EnvRig(t *testing.T) (*uiRig, *environments.EnvironmentUI) {
	t.Helper()
	rig := newUIRig(t, image.Pt(1000, 700))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	env := &environments.EnvironmentUI{Data: &model.ParsedEnvironment{
		ID:   "env-review5",
		Name: "Env",
		Vars: []model.EnvVar{{Key: "token", Value: "old"}},
	}}
	u.Environments = append(u.Environments, env)
	u.ActiveEnvID = env.Data.ID
	u.activeEnvDirty = true
	u.refreshActiveEnv()
	return rig, env
}

func review5TypeInVarPopup(u *AppUI, tab *workspace.RequestTab, value string) {
	u.VarPopup.OpenAt("token", "old", &tab.URLInput, struct{ Start, End int }{0, 9}, f32.Pt(300, 200), u.ActiveEnvID)
	u.VarPopup.Editor.SetText(value)
}

func TestReview5SendShortcutUsesTheValueTypedInTheVarPopup(t *testing.T) {
	got := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	rig, _ := review5EnvRig(t)
	u := rig.ui
	tab := workspace.NewRequestTab("req")
	tab.URLInput.SetText(srv.URL + "/{{token}}")
	u.Tabs = append(u.Tabs, tab)
	u.ActiveIdx = 0
	t.Cleanup(func() {
		tab.CancelRequest()
		tab.MarkClosed()
	})

	draw := func() layout.Context {
		return rig.frame(func(gtx layout.Context) { u.layoutApp(gtx) })
	}
	draw()
	review5TypeInVarPopup(u, tab, "new")
	draw()
	gtx := draw()
	gtx.Execute(key.FocusCmd{Tag: &u.VarPopup.Editor})
	draw()
	if !draw().Focused(&u.VarPopup.Editor) || !u.VarPopup.Changed() {
		t.Fatalf("setup: the popup field must be focused and hold an uncommitted value (open=%v)", u.VarPopup.Open)
	}
	press(rig, key.NameReturn, key.ModShortcut)
	draw()

	select {
	case path := <-got:
		if path != "/new" {
			t.Fatalf("Ctrl+Enter sent %q: the request went out with the old value of {{token}} although the popup on screen shows \"new\"", path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("setup: the request never reached the test server")
	}
}

func respTab(ui *AppUI) *workspace.RequestTab {
	withTab(ui)
	ui.SidebarSection = "requests"
	tab := ui.Tabs[0]
	tab.Method = "POST"
	tab.URLInput.SetText("https://api.example.com/v2/users/search?page=2&limit=50")
	tab.ReqEditor.SetText("{\n  \"query\": \"alice\",\n  \"filters\": {\"active\": true}\n}")
	tab.RespEditor.SetText("{\n  \"users\": [\n    {\"id\": 1, \"name\": \"alice\"}\n  ],\n  \"count\": 1\n}")
	tab.Status = "200 OK | 1.2 KB | 231 ms"
	tab.AddHeader("Authorization", "Bearer abcdef")
	tab.HeadersExpanded = true
	return tab
}

func adaptScenes() []scene {
	return []scene{
		{"adapt-sidebar-max", func(ui *AppUI) {
			respTab(ui)
			ui.SidebarWidth = 640
		}},
		{"adapt-hsplit-resp-min", func(ui *AppUI) {
			tab := respTab(ui)
			tab.LayoutMode = workspace.LayoutModeHoriz
			tab.SplitRatio = 0.95
		}},
		{"adapt-hsplit-req-min", func(ui *AppUI) {
			tab := respTab(ui)
			tab.LayoutMode = workspace.LayoutModeHoriz
			tab.SplitRatio = 0.05
		}},
		{"adapt-vstack-req-min", func(ui *AppUI) {
			tab := respTab(ui)
			tab.LayoutMode = workspace.LayoutModeVert
			tab.VStackRatio = 0.01
		}},
		{"adapt-vstack-resp-min", func(ui *AppUI) {
			tab := respTab(ui)
			tab.LayoutMode = workspace.LayoutModeVert
			tab.VStackRatio = 0.99
		}},
		{"adapt-ws-narrow", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			ui.Tabs = []*workspace.RequestTab{workspace.NewRequestTab("WS")}
			ui.ActiveIdx = 0
			tab := ui.Tabs[0]
			tab.Method = workspace.MethodWS
			tab.URLInput.SetText("wss://api.example.com/socket")
			s := tab.EnsureWS()
			s.OptionsExpanded = true
			s.UseMsgpackProto = true
			s.AddSubprotocol("graphql-transport-ws")
			s.SplitRatio = 0.2
			ui.SidebarWidth = 500
		}},
		{"adapt-ws-msgs-min", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			ui.Tabs = []*workspace.RequestTab{workspace.NewRequestTab("WS")}
			ui.ActiveIdx = 0
			tab := ui.Tabs[0]
			tab.Method = workspace.MethodWS
			tab.URLInput.SetText("wss://api.example.com/socket")
			s := tab.EnsureWS()
			s.OptionsExpanded = true
			s.SplitRatio = 0.95
		}},
		{"adapt-runner", func(ui *AppUI) {
			tab := respTab(ui)
			tab.RunOpen = true
		}},
		{"adapt-netlimit-narrow", func(ui *AppUI) {
			ui.SidebarSection = "netlimit"
			ui.SidebarWidth = 160
		}},
		{"adapt-mitm-inspector-min", func(ui *AppUI) {
			ui.SidebarSection = "mitm"
			ui.MITM.SplitRatio = 0.95
		}},
		{"adapt-mitm-table-min", func(ui *AppUI) {
			ui.SidebarSection = "mitm"
			ui.MITM.SplitRatio = 0.05
		}},
		{"adapt-har", func(ui *AppUI) {
			ui.SidebarSection = "har"
			ui.HARView.ApplyLoad([]byte(sampleHAR), "sample.har", nil)
		}},
		{"adapt-har-inspector-min", func(ui *AppUI) {
			ui.SidebarSection = "har"
			ui.HARView.ApplyLoad([]byte(sampleHAR), "sample.har", nil)
			ui.HARView.SplitRatio = 0.95
		}},
		{"adapt-har-table-min", func(ui *AppUI) {
			ui.SidebarSection = "har"
			ui.HARView.ApplyLoad([]byte(sampleHAR), "sample.har", nil)
			ui.HARView.SplitRatio = 0.05
		}},
		{"adapt-har-files", func(ui *AppUI) {
			ui.SidebarSection = "har"
			ui.HARView.ApplyLoad([]byte(sampleHAR), "sample.har", nil)
			ui.HARView.TopTab = harui.TabFiles
			ui.HARView.SplitRatio = 0.95
		}},
		{"adapt-settings-tiny", settingsScene(0)},
	}
}

const sampleHAR = `{
  "log": {
    "version": "1.2",
    "creator": {"name": "test", "version": "1.0"},
    "pages": [{"id": "page_1", "title": "Example page with a fairly long title", "startedDateTime": "2026-01-01T00:00:00Z", "pageTimings": {}}],
    "entries": [
      {
        "pageref": "page_1",
        "startedDateTime": "2026-01-01T00:00:01Z",
        "time": 231,
        "request": {
          "method": "GET",
          "url": "https://api.example.com/v2/users/search?page=2&limit=50&sort=name-descending",
          "headers": [{"name": "Accept", "value": "application/json"}, {"name": "Authorization", "value": "Bearer abcdef0123456789"}],
          "queryString": [],
          "bodySize": 0
        },
        "response": {
          "status": 200,
          "statusText": "OK",
          "headers": [{"name": "Content-Type", "value": "application/json; charset=utf-8"}],
          "content": {"size": 64, "mimeType": "application/json", "text": "{\"users\":[{\"id\":1,\"name\":\"alice\"}],\"count\":1}"},
          "bodySize": 64
        }
      },
      {
        "pageref": "page_1",
        "startedDateTime": "2026-01-01T00:00:02Z",
        "time": 87,
        "request": {
          "method": "POST",
          "url": "https://cdn.example.com/static/assets/js/very-long-bundle-name.materialized.min.js",
          "headers": [],
          "queryString": [],
          "bodySize": 0
        },
        "response": {
          "status": 404,
          "statusText": "Not Found",
          "headers": [{"name": "Content-Type", "value": "text/html"}],
          "content": {"size": 22, "mimeType": "text/html", "text": "<html>not found</html>"},
          "bodySize": 22
        }
      }
    ]
  }
}`

func TestAdaptScreenshots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	sizes := []image.Point{{X: 1280, Y: 800}, {X: 700, Y: 500}, {X: 560, Y: 400}}
	for _, sz := range sizes {
		for _, sc := range adaptScenes() {
			sc := sc
			sz := sz
			t.Run(sc.name, func(t *testing.T) {
				renderScene(t, sc, sz)
			})
		}
	}
}

func bodyTypeScenes() []scene {
	mk := func(mut func(*workspace.RequestTab)) func(*AppUI) {
		return func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			tab := respTab(ui)
			tab.LayoutMode = workspace.LayoutModeHoriz
			mut(tab)
		}
	}
	return []scene{
		{"bd-form-mixed", mk(func(t *workspace.RequestTab) {
			t.BodyType = model.BodyFormData
			t.FormParts = []*workspace.FormDataPart{
				workspace.NewFormPart("name", "alice", model.FormPartText, "", 0),
				workspace.NewFormPart("avatar", "", model.FormPartFile, "C:\\stub\\avatar.png", 34567),
				workspace.NewFormPart("empty", "", model.FormPartFile, "", 0),
			}
		})},
		{"bd-ue-fields", mk(func(t *workspace.RequestTab) {
			t.BodyType = model.BodyURLEncoded
			t.URLEncoded = []*workspace.URLEncodedPart{
				workspace.NewURLEncodedPart("user", "alice"),
				workspace.NewURLEncodedPart("limit", "50"),
			}
		})},
		{"bd-ue-empty", mk(func(t *workspace.RequestTab) {
			t.BodyType = model.BodyURLEncoded
		})},
		{"bd-binary-empty", mk(func(t *workspace.RequestTab) {
			t.BodyType = model.BodyBinary
		})},
		{"bd-binary-chosen", mk(func(t *workspace.RequestTab) {
			t.BodyType = model.BodyBinary
			t.BinaryFilePath = "C:\\stub\\payload.bin"
			t.BinaryFileSize = 123456
		})},
	}
}

func TestBodyTypeScreenshots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	for _, sc := range bodyTypeScenes() {
		sc := sc
		t.Run(sc.name, func(t *testing.T) {
			renderScene(t, sc, image.Point{X: 1280, Y: 800})
		})
	}
}

func renderGapScene(t *testing.T, setup func(*AppUI), sz image.Point) *image.RGBA {
	t.Helper()
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	seedTestData(ui)
	setup(ui)

	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	for i := 0; i < 2; i++ {
		ui.layoutApp(newShotGtx(new(op.Ops), sz))
	}
	ops := new(op.Ops)
	ui.layoutApp(newShotGtx(ops, sz))
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	return img
}

func pxAt(img *image.RGBA, x, y int) [3]uint8 {
	i := img.PixOffset(x, y)
	return [3]uint8{img.Pix[i], img.Pix[i+1], img.Pix[i+2]}
}

func gapRightOf(img *image.RGBA, x0, y int) int {
	bg := pxAt(img, x0+1, y)
	n := 0
	for x := x0 + 1; x < img.Rect.Max.X && pxAt(img, x, y) == bg; x++ {
		n++
	}
	return n
}

func gapLeftOfEdge(img *image.RGBA, y int) int {
	w := img.Rect.Max.X
	bg := pxAt(img, w-1, y)
	n := 0
	for x := w - 1; x >= 0 && pxAt(img, x, y) == bg; x-- {
		n++
	}
	return n
}

func TestBoundaryGapsUniform(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	sz := image.Point{X: 1280, Y: 800}
	http := func(hide bool, extraTabs int) func(*AppUI) {
		return func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			tab := respTab(ui)
			tab.LayoutMode = workspace.LayoutModeHoriz
			ui.Settings.HideSidebar = hide
			for i := 0; i < extraTabs; i++ {
				ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("Request number long "+string(rune('A'+i))))
			}
		}
	}

	const urlRowY = 100
	const bodyY = 400
	const tabRowY = 60
	const gutterW = 36

	open := renderGapScene(t, http(false, 0), sz)
	hidden := renderGapScene(t, http(true, 0), sz)
	tabs := renderGapScene(t, http(false, 14), sz)

	hiddenGap := gapRightOf(hidden, gutterW, bodyY)
	if hiddenGap < 2 || hiddenGap > 8 {
		t.Fatalf("hidden-sidebar gap out of expected range: %d", hiddenGap)
	}
	sidebarW := 250
	if got := gapRightOf(open, sidebarW, bodyY); got != hiddenGap {
		t.Errorf("open-sidebar gap %d, want %d (same as hidden)", got, hiddenGap)
	}
	if got := gapRightOf(open, sidebarW, urlRowY); got != hiddenGap {
		t.Errorf("open-sidebar gap at URL row %d, want %d", got, hiddenGap)
	}

	wantRight := hiddenGap + 1
	if got := gapLeftOfEdge(open, bodyY); got != wantRight {
		t.Errorf("right edge to response pane %d, want %d", got, wantRight)
	}
	if got := gapLeftOfEdge(open, urlRowY); got != wantRight {
		t.Errorf("right edge to Send button %d, want %d", got, wantRight)
	}
	if got := gapLeftOfEdge(tabs, tabRowY); got != wantRight {
		t.Errorf("right edge to justified tab row %d, want %d", got, wantRight)
	}
}

func collapseHdrScenes() []scene {
	http := func(mode int, mut func(*workspace.RequestTab)) func(*AppUI) {
		return func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			tab := respTab(ui)
			tab.LayoutMode = mode
			if mut != nil {
				mut(tab)
			}
		}
	}
	ws := func(mut func(*workspace.WSSession)) func(*AppUI) {
		return func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			ui.SidebarSection = "requests"
			withTab(ui)
			tab := ui.Tabs[0]
			tab.Method = workspace.MethodWS
			tab.URLInput.SetText("wss://api.example.com/ws")
			tab.AddHeader("Origin", "https://example.com")
			s := tab.EnsureWS()
			if mut != nil {
				mut(s)
			}
		}
	}
	return []scene{
		{"ch-h-hdr-open", http(workspace.LayoutModeHoriz, nil)},
		{"ch-h-hdr-closed", http(workspace.LayoutModeHoriz, func(t *workspace.RequestTab) {
			t.HeadersExpanded = false
		})},
		{"ch-v-hdr-open", http(workspace.LayoutModeVert, nil)},
		{"ch-v-hdr-closed", http(workspace.LayoutModeVert, func(t *workspace.RequestTab) {
			t.HeadersExpanded = false
		})},
		{"ch-v-req-closed", http(workspace.LayoutModeVert, func(t *workspace.RequestTab) {
			t.ReqBodyCollapsed = true
			t.VStackRatio = 0.01
		})},
		{"ch-h-req-closed", http(workspace.LayoutModeHoriz, func(t *workspace.RequestTab) {
			t.ReqBodyCollapsed = true
		})},
		{"ch-v-resp-closed", http(workspace.LayoutModeVert, func(t *workspace.RequestTab) {
			t.RespBodyCollapsed = true
			t.VStackRatio = 0.99
		})},
		{"ch-ws-open", ws(nil)},
		{"ch-ws-hdr-closed", ws(func(s *workspace.WSSession) {
			s.HeadersCollapsed = true
		})},
		{"ch-ws-compose-closed", ws(func(s *workspace.WSSession) {
			s.ComposeCollapsed = true
		})},
		{"ch-ws-msgs-closed", ws(func(s *workspace.WSSession) {
			s.MessagesCollapsed = true
		})},
	}
}

func TestCollapseHdrScreenshots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	for _, sc := range collapseHdrScenes() {
		sc := sc
		t.Run(sc.name, func(t *testing.T) {
			renderScene(t, sc, image.Point{X: 1280, Y: 800})
		})
	}
}

func TestEnvRowPopupShots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	sz := image.Pt(900, 500)
	twoEnvs := func(ui *AppUI) {
		ui.SidebarSection = "requests"
		e2 := &environments.EnvironmentUI{Data: &model.ParsedEnvironment{ID: "env2", Name: "Staging", HighlightColor: "#22c55e"}}
		e2.InitEditor()
		ui.Environments = append(ui.Environments, e2)
	}
	renderScene(t, scene{"envrow-editing", func(ui *AppUI) {
		twoEnvs(ui)
		ui.EditingEnv = ui.Environments[1]
	}}, sz)
	renderScene(t, scene{"envrow-colorpicker", func(ui *AppUI) {
		twoEnvs(ui)
		ui.EnvColorEnvID = "env2"
		ui.EnvColorPicker.Open(colorpicker.KindEnv, 0, environments.HighlightColor(ui.Environments[1].Data), colorpicker.Anchor{X: 200, Y: 120})
	}}, sz)
	renderScene(t, scene{"envrow-nodemenu-ref", func(ui *AppUI) {
		twoEnvs(ui)
		ui.VisibleCols[1].MenuOpen = true
	}}, sz)
}

func TestFlowBodySelectionSeamsRealFonts(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	setupTestConfigDir(t)
	sz := image.Pt(1200, 800)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skip(err)
	}
	defer win.Release()
	var r input.Router
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.SidebarSection = "flows"
	frame := func() {
		ops := new(op.Ops)
		gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Source: r.Source(), Now: time.Now()}
		ui.layoutApp(gtx)
		r.Frame(ops)
		if err := win.Frame(ops); err != nil {
			t.Fatal(err)
		}
	}
	shot := func() *image.RGBA {
		img := image.NewRGBA(image.Rectangle{Max: sz})
		if err := win.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		return img
	}
	frame()
	frame()
	ed := ui.Flow
	n := flow.NewNode(flow.KindRequest, 120, 120)
	n.BodyEd.SetText("aaaa    aaaa\nbbbb    bbbb\ncccc    cccc\ndddd    dddd")
	ed.Scenario.Nodes = append(ed.Scenario.Nodes, n)
	frame()
	frame()
	plain := shot()
	ce := n.CanvasBodyEditor()
	r.Source().Execute(key.FocusCmd{Tag: ce})
	frame()
	ce.SetCaret(0, ce.Len())
	frame()
	frame()
	sel := shot()

	var diffRect image.Rectangle
	first := true
	for y := 0; y < sz.Y; y++ {
		for x := 0; x < sz.X; x++ {
			if plain.RGBAAt(x, y) != sel.RGBAAt(x, y) {
				p := image.Rect(x, y, x+1, y+1)
				if first {
					diffRect, first = p, false
				} else {
					diffRect = diffRect.Union(p)
				}
			}
		}
	}
	if first {
		t.Fatal("no selection highlight found")
	}
	x := diffRect.Min.X + 3
	firstHi, lastHi := -1, -1
	var rows []bool
	for y := diffRect.Min.Y; y < diffRect.Max.Y; y++ {
		hi := plain.RGBAAt(x, y) != sel.RGBAAt(x, y)
		rows = append(rows, hi)
		if hi {
			if firstHi < 0 {
				firstHi = y
			}
			lastHi = y
		}
	}
	gaps := 0
	for i, hi := range rows {
		y := diffRect.Min.Y + i
		if y > firstHi && y < lastHi && !hi {
			gaps++
		}
	}
	t.Logf("diff=%v column x=%d highlight rows %d..%d gap rows=%d", diffRect, x, firstHi, lastHi, gaps)
	if gaps > 0 {
		t.Errorf("selection has %d unhighlighted rows between lines", gaps)
	}
	mid := (diffRect.Min.X + diffRect.Max.X) / 2
	base := sel.RGBAAt(mid, firstHi+2)
	odd := 0
	for y := firstHi; y <= lastHi; y++ {
		if c := sel.RGBAAt(mid, y); c != base {
			odd++
			t.Logf("row %d at the blank column x=%d = %v, want %v", y, mid, c, base)
		}
	}
	if odd > 0 {
		t.Errorf("%d rows of the multi-line selection are tinted differently (double-painted seams)", odd)
	}
}

func httpSplitScenes() []scene {
	mk := func(themeID string, mode int) func(*AppUI) {
		return func(ui *AppUI) {
			ui.Settings.Theme = themeID
			settings.Apply(ui.Theme, ui.Settings)
			tab := respTab(ui)
			tab.LayoutMode = mode
		}
	}
	return []scene{
		{"httpsplit-h-dark", mk("dark", workspace.LayoutModeHoriz)},
		{"httpsplit-v-dark", mk("dark", workspace.LayoutModeVert)},
		{"httpsplit-h-dracula", mk("dracula", workspace.LayoutModeHoriz)},
		{"httpsplit-v-dracula", mk("dracula", workspace.LayoutModeVert)},
		{"httpsplit-h-reqcollapsed", func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			tab := respTab(ui)
			tab.LayoutMode = workspace.LayoutModeHoriz
			tab.ReqBodyCollapsed = true
		}},
		{"httpsplit-v-reqcollapsed", func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			tab := respTab(ui)
			tab.LayoutMode = workspace.LayoutModeVert
			tab.ReqBodyCollapsed = true
			tab.VStackRatio = 0.01
		}},
		{"httpsplit-v-respcollapsed", func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			tab := respTab(ui)
			tab.LayoutMode = workspace.LayoutModeVert
			tab.RespBodyCollapsed = true
			tab.VStackRatio = 0.99
		}},
	}
}

func TestHTTPSplitScreenshots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	for _, sc := range httpSplitScenes() {
		sc := sc
		t.Run(sc.name, func(t *testing.T) {
			renderScene(t, sc, image.Point{X: 1280, Y: 800})
		})
	}
}

func menuShotItems() []widgets.MenuItem {
	return []widgets.MenuItem{
		{Label: "Open", Click: new(widget.Clickable)},
		{Label: "Copy", Icon: widgets.IconDup, Shortcut: "Ctrl+C", Click: new(widget.Clickable)},
		{Label: "Pinned", Checked: true, Click: new(widget.Clickable)},
		{Label: "Rename", Icon: widgets.IconRename, Bold: true, Click: new(widget.Clickable)},
		{Label: "/mono/path", Mono: true, Click: new(widget.Clickable)},
		{Label: "Colored", LabelCol: color.NRGBA{R: 90, G: 200, B: 250, A: 255}, Click: new(widget.Clickable)},
		{Separator: true},
		{Label: "Disabled", Disabled: true, Click: new(widget.Clickable)},
		{Label: "Delete", Icon: widgets.IconDel, Shortcut: "Del", Danger: true, Click: new(widget.Clickable)},
	}
}

func encodeMenuShot(t *testing.T, win *headless.Window, ops *op.Ops, name string) {
	t.Helper()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	dir := shotDir(t, "screenshots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", filepath.Join(dir, name+".png"))
}

func TestMenuStatesShot(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	sz := image.Pt(480, 520)
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)

	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	items := menuShotItems()
	ops := new(op.Ops)
	gtx := newShotGtx(ops, sz)
	paint.FillShape(gtx.Ops, ui.Theme.Bg, clip.Rect{Max: sz}.Op())
	st := op.Offset(image.Pt(40, 40)).Push(gtx.Ops)
	widgets.MenuList(gtx, ui.Theme, nil, widgets.MenuMinWidthDp, items)
	st.Pop()

	encodeMenuShot(t, win, ops, "menu-states_"+strconv.Itoa(sz.X)+"x"+strconv.Itoa(sz.Y))
}

func TestMenuStatesHoverShot(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	sz := image.Pt(480, 520)
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)

	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	items := menuShotItems()
	target := items[2].Click
	var r input.Router

	frame := func(evs ...pointer.Event) {
		ops := new(op.Ops)
		gtx := newShotGtx(ops, sz)
		gtx.Source = r.Source()
		for _, e := range evs {
			r.Queue(e)
		}
		paint.FillShape(gtx.Ops, ui.Theme.Bg, clip.Rect{Max: sz}.Op())
		st := op.Offset(image.Pt(40, 40)).Push(gtx.Ops)
		widgets.MenuList(gtx, ui.Theme, nil, widgets.MenuMinWidthDp, items)
		st.Pop()
		r.Frame(ops)
	}

	var hy float32
	for y := float32(44); y < 260; y += 2 {
		frame(mv(60, y))
		frame()
		if target.Hovered() {
			hy = y
			break
		}
	}
	if hy == 0 {
		t.Skip("could not locate the 3rd item row to hover")
	}

	ops := new(op.Ops)
	gtx := newShotGtx(ops, sz)
	gtx.Source = r.Source()
	r.Queue(mv(60, hy))
	paint.FillShape(gtx.Ops, ui.Theme.Bg, clip.Rect{Max: sz}.Op())
	st := op.Offset(image.Pt(40, 40)).Push(gtx.Ops)
	widgets.MenuList(gtx, ui.Theme, nil, widgets.MenuMinWidthDp, items)
	st.Pop()

	encodeMenuShot(t, win, ops, "menu-states-hover_"+strconv.Itoa(sz.X)+"x"+strconv.Itoa(sz.Y))
	r.Frame(ops)
}

func mv(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, y)}
}

func TestPhantomHoverControl(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	d := newPhantomDriver(t, false)
	var hy float32
	for y := float32(40); y < 300; y += 4 {
		d.settle(mv(120, y))
		if len(d.hoveredCols()) == 1 {
			hy = y
			break
		}
		d.settle(mv(900, 300))
	}
	d.settle(mv(120, hy))
	if got := d.hoveredCols(); len(got) != 1 {
		t.Fatalf("expected one hovered row, got %v", got)
	}
	d.settle(mv(900, 300))
	if got := d.hoveredCols(); len(got) != 0 {
		t.Fatalf("control failed: rows still hovered after moving away: %v", got)
	}
}

func TestStickyBandHoverControl(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	d := newPhantomDriver(t, false)
	for i := 0; i < 6; i++ {
		d.tick(scroll(120, 200, 40))
	}
	d.settle()
	for y := float32(48); y < 90; y += 2 {
		d.settle(mv(120, y))
		if len(d.stickyHovered()) == 1 {
			break
		}
	}
	d.settle(mv(900, 300))
	if got := d.stickyHovered(); len(got) != 0 {
		t.Fatalf("band row stayed highlighted after cursor left: %v", got)
	}
}

func TestMenuIconHoverZone(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	d := newPhantomDriver(t, false)
	for i := 0; i < 3; i++ {
		d.tick(scroll(120, 200, 40))
	}
	d.settle()

	var rowY float32
	for y := float32(60); y < 300; y += 4 {
		d.settle(mv(40, y))
		if len(d.hoveredCols()) == 1 {
			rowY = y
			break
		}
	}
	if rowY == 0 {
		t.Skip("no row found")
	}

	d.settle(mv(40, rowY))
	if got := d.menuHoveredCols(); len(got) != 0 {
		t.Fatalf("menu icon hovered while cursor is on the left of the row: %v", got)
	}
	rowName := d.hoveredCols()

	var menuOn []string
	for x := float32(d.ui.SidebarWidth); x > float32(d.ui.SidebarWidth)-60; x -= 2 {
		d.settle(mv(x, rowY))
		if len(d.menuHoveredCols()) == 1 {
			menuOn = d.menuHoveredCols()
			break
		}
	}
	if len(menuOn) == 0 {
		t.Fatalf("could not hover the ⋮ zone on the right of row %v", rowName)
	}
	t.Logf("⋮ zone hovered for %v", menuOn)
	if strings.Join(menuOn, ",") != strings.Join(rowName, ",") {
		t.Fatalf("⋮ hover is on a different row (%v) than the row hover (%v)", menuOn, rowName)
	}
}

func TestWheelOverScrollbar(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	d := newPhantomDriver(t, false)
	d.settle()

	var rowY float32
	for y := float32(60); y < 300; y += 4 {
		d.settle(mv(40, y))
		if len(d.hoveredCols()) == 1 {
			rowY = y
			break
		}
	}
	if rowY == 0 {
		t.Skip("no row found")
	}

	maxRowX := float32(0)
	for x := float32(d.ui.SidebarWidth); x > 0; x -= 1 {
		d.settle(mv(x, rowY))
		if len(d.hoveredCols()) == 1 {
			maxRowX = x
			break
		}
	}
	if maxRowX == 0 {
		t.Skip("could not locate the body's right edge")
	}
	scrollbarX := maxRowX + 5

	d.settle(mv(scrollbarX, rowY))
	if got := d.hoveredCols(); len(got) != 0 {
		t.Fatalf("expected to be over the scrollbar (no row hover) at x=%v, got %v", scrollbarX, got)
	}

	beforeFirst, beforeOff := d.ui.ColList.Position.First, d.ui.ColList.Position.Offset
	d.tick(scroll(scrollbarX, rowY, 60))
	d.tick()
	afterFirst, afterOff := d.ui.ColList.Position.First, d.ui.ColList.Position.Offset

	t.Logf("scroll over scrollbar at x=%v: First %d->%d Offset %d->%d", scrollbarX, beforeFirst, afterFirst, beforeOff, afterOff)
	if afterFirst == beforeFirst && afterOff == beforeOff {
		t.Fatalf("wheel over the scrollbar did not scroll the list (First %d, Offset %d unchanged)", beforeFirst, beforeOff)
	}
}

func startEchoWSServer(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					_ = c.Close()
					return
				}
				res, err := ws.Upgrade(c, br, req, ws.UpgradeOptions{})
				if err != nil {
					_ = c.Close()
					return
				}
				conn := res.Conn
				for {
					op, payload, err := conn.ReadMessage()
					if err != nil {
						return
					}
					if op == ws.OpText || op == ws.OpBinary {
						_ = conn.WriteMessage(op, payload)
					}
				}
			}(c)
		}
	}()
	return "ws://" + l.Addr().String()
}

func protoParityScenes(t *testing.T) []scene {
	wsURL := startEchoWSServer(t)
	return []scene{
		{"pp-http", func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			respTab(ui)
		}},
		{"pp-ws-open", func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			ui.SidebarSection = "requests"
			withTab(ui)
			tab := ui.Tabs[0]
			tab.Method = workspace.MethodWS
			tab.URLInput.SetText(wsURL)
			tab.AddHeader("Origin", "https://example.com")
			s := tab.EnsureWS()
			s.OptionsExpanded = true
			tab.WSConnect(context.Background(), nil, nil, nil)
			deadline := time.Now().Add(3 * time.Second)
			for s.State() != workspace.WSStateOpen && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			tab.WSSendText(`{"hello":"world"}`)
			time.Sleep(150 * time.Millisecond)
			s.Selected = 1
		}},
		{"pp-gql", func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			ui.SidebarSection = "requests"
			withTab(ui)
			tab := ui.Tabs[0]
			tab.Method = workspace.MethodGraphQL
			tab.URLInput.SetText("https://api.example.com/graphql")
			tab.AddHeader("Authorization", "Bearer abcdef")
			tab.HeadersExpanded = true
			g := tab.EnsureGQL()
			g.Query.SetText("query Users($limit: Int) {\n  users(limit: $limit) {\n    id\n    name\n  }\n}")
			g.Variables.SetText("{\n  \"limit\": 50\n}")
			tab.RespEditor.SetText("{\n  \"data\": {\n    \"users\": [\n      {\"id\": 1, \"name\": \"alice\"}\n    ]\n  }\n}")
			tab.Status = "Ready"
		}},
		{"pp-flow-ws", func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			ui.SidebarSection = "flows"
			ui.Flow = flow.NewEditor()
			ui.Flow.AddRequestNode(flow.TabRequest{
				Name:      "Ping socket",
				Kind:      flow.KindWSRequest,
				URL:       "wss://api.example.com/ws",
				Headers:   [][2]string{{"Origin", "https://example.com"}},
				Subprotos: []string{"graphql-ws"},
				WSMessage: `{"type":"ping"}`,
				WSOpcode:  "TEXT",
			})
			ui.Flow.AddRequestNode(flow.TabRequest{
				Name:     "Fetch users",
				Kind:     flow.KindGQLRequest,
				URL:      "https://api.example.com/graphql",
				GQLQuery: "query { users { id } }",
				GQLVars:  `{"limit": 10}`,
			})
		}},
		{"pp-tabctx", func(ui *AppUI) {
			ui.Settings.Theme = "dark"
			settings.Apply(ui.Theme, ui.Settings)
			respTab(ui)
			ui.TabBar.TabCtxMenuOpen = true
			ui.TabBar.TabCtxMenuIdx = 0
			ui.TabBar.TabCtxMenuPos = f32.Pt(40, 30)
		}},
	}
}

func TestProtoParityScreenshots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	for _, sc := range protoParityScenes(t) {
		sc := sc
		t.Run(sc.name, func(t *testing.T) {
			renderScene(t, sc, image.Point{X: 1280, Y: 800})
		})
	}
}

func diffBox(a, b *image.RGBA, r image.Rectangle) image.Rectangle {
	var out image.Rectangle
	first := true
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				p := image.Rect(x, y, x+1, y+1)
				if first {
					out, first = p, false
				} else {
					out = out.Union(p)
				}
			}
		}
	}
	return out
}

func TestRowButtonHoverShots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	for _, th := range []string{"dark", "light"} {
		t.Run(th, func(t *testing.T) { runRowButtonHoverShots(t, th) })
	}
}

func runRowButtonHoverShots(t *testing.T, themeID string) {
	mkReq := func(name string) *collections.CollectionNode {
		return &collections.CollectionNode{Name: name, Request: &model.ParsedRequest{Method: "GET"}}
	}
	root := &collections.CollectionNode{Name: "COLLECTION", IsFolder: true, Expanded: true}
	f1 := &collections.CollectionNode{Name: "Folder-1", IsFolder: true, Expanded: true}
	for i := 0; i < 30; i++ {
		f1.Children = append(f1.Children, mkReq("f1-req-"+strconv.Itoa(i)))
	}
	root.Children = []*collections.CollectionNode{f1}
	for i := 0; i < 5; i++ {
		root.Children = append(root.Children, mkReq("root-req-"+strconv.Itoa(i)))
	}
	col := &collections.ParsedCollection{ID: "hov", Name: "COLLECTION", Root: root}
	collections.AssignParents(root, nil, col)

	setupTestConfigDir(t)
	for _, name := range []string{"script-one", "script-two"} {
		ed := flow.NewEditor()
		ed.CreateNew()
		if err := flow.RenameScenario(ed.Scenario.ID, name); err != nil {
			t.Fatal(err)
		}
	}
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Settings.Theme = themeID
	settings.Apply(ui.Theme, ui.Settings)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true
	ui.EnvsExpanded = true
	ui.ScriptsExpanded = true
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.Environments = []*environments.EnvironmentUI{
		{Data: &model.ParsedEnvironment{ID: "e1", Name: "Development"}},
		{Data: &model.ParsedEnvironment{ID: "e2", Name: "Production"}},
	}
	ui.updateVisibleCols()

	sz := image.Pt(900, 700)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	var geomNames []string
	sidebar.DebugBandGeom = func(names []string, _ []int, _ int) { geomNames = names }
	defer func() { sidebar.DebugBandGeom = nil }()

	r := new(input.Router)
	now := fixedTime
	gtxFor := func(ops *op.Ops) layout.Context {
		return layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()}
	}
	dir := shotDir(t, "rowhover", themeID)
	os.MkdirAll(dir, 0o755)
	crop := image.Rect(0, 0, 0, 0)
	save := func(name string, src *image.RGBA) {
		f, _ := os.Create(filepath.Join(dir, name+".png"))
		defer f.Close()
		png.Encode(f, src.SubImage(crop))
	}
	frame := func(events ...pointer.Event) *image.RGBA {
		for _, e := range events {
			r.Queue(e)
		}
		now = now.Add(16 * time.Millisecond)
		ops := new(op.Ops)
		ui.layoutApp(gtxFor(ops))
		r.Frame(ops)
		win.Frame(ops)
		img := image.NewRGBA(image.Rectangle{Max: win.Size()})
		win.Screenshot(img)
		return img
	}
	move := func(x, y float32) *image.RGBA {
		frame(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
		return frame()
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	w := ui.SidebarWidth
	crop = image.Rect(0, 0, w+8, sz.Y)
	menuX := float32(w - 19)
	gearX := float32(w - 63)
	swatchX := float32(w - 41)
	labelX := float32(60)
	t.Logf("sidebar width %d", w)

	report := func(label string, x, y float32, hovered func() bool) {
		base := move(labelX, y)
		on := move(x, y)
		if hovered != nil && !hovered() {
			t.Errorf("%s: pointer at (%v,%v) does not hover the button", label, x, y)
		}
		box := diffBox(base, on, image.Rect(0, int(y)-40, w, int(y)+40))
		t.Logf("%-14s at y=%v: hover diff box %v (size %dx%d)", label, y, box, box.Dx(), box.Dy())
		save(label, on)
	}

	findY := func(cond func() bool, x float32) float32 {
		for y := float32(0); y < float32(sz.Y); y += 2 {
			move(x, y)
			if cond() {
				return y
			}
		}
		return -1
	}

	req := f1.Children[0]
	if y := findY(func() bool { return req.MenuHovered }, menuX); y < 0 {
		t.Fatal("node menu button never hovered")
	} else {
		report("node_menu", menuX, y+4, func() bool { return req.MenuBtn.Hovered() })
	}

	e2 := ui.Environments[1]
	if y := findY(func() bool { return e2.MenuHovered }, menuX); y < 0 {
		t.Fatal("env menu button never hovered")
	} else {
		report("env_menu", menuX, y+4, func() bool { return e2.MenuBtn.Hovered() })
		report("env_gear", gearX, y+4, func() bool { return e2.QuickEditBtn.Hovered() })
		report("env_swatch", swatchX, y+4, func() bool { return e2.SelectBtn.Hovered() })
	}

	if len(ui.ScriptRows) < 2 {
		t.Fatalf("script rows = %d, want 2", len(ui.ScriptRows))
	}
	s2 := ui.ScriptRows[1]
	if y := findY(func() bool { return s2.MenuHovered }, menuX); y < 0 {
		t.Fatal("script menu button never hovered")
	} else {
		report("script_menu", menuX, y+4, func() bool { return s2.MenuBtn.Hovered() })
	}

	for step := 0; step < 40; step++ {
		frame(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 200), Scroll: f32.Pt(0, 3)})
		for _, nm := range geomNames {
			if nm == f1.Name && ui.ColList.Position.First > 3 {
				y := findY(func() bool { return f1.StickyHovered && f1.StickyMenuBtn.Hovered() }, menuX)
				if y < 0 {
					t.Fatal("band menu button never hovered")
				}
				report("band_menu", menuX, y+4, func() bool { return f1.StickyMenuBtn.Hovered() })
				return
			}
		}
	}
	t.Fatal("Folder-1 never entered the sticky band")
}

var shotSizes = []image.Point{
	{X: 1280, Y: 800},
	{X: 480, Y: 360},
}

var fixedTime = time.Unix(1700000000, 0)

type scene struct {
	name  string
	setup func(*AppUI)
}

func seedTestData(ui *AppUI) {
	req := &model.ParsedRequest{Name: "Get users", Method: "GET", URL: "{{base_url}}/users"}
	root := &collections.CollectionNode{Name: "Sample API", IsFolder: true, Expanded: true}
	child := &collections.CollectionNode{Name: "Get users", Request: req, Parent: root, Depth: 1}
	root.Children = []*collections.CollectionNode{child}
	col := &collections.ParsedCollection{ID: "col1", Name: "Sample API", Root: root}
	root.Collection = col
	child.Collection = col
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	env := &environments.EnvironmentUI{Data: &model.ParsedEnvironment{
		ID:             "env1",
		Name:           "Production",
		Vars:           []model.EnvVar{{Key: "base_url", Value: "https://api.example.com"}},
		HighlightColor: "#3b82f6",
	}}
	env.InitEditor()
	ui.Environments = []*environments.EnvironmentUI{env}
	ui.ActiveEnvID = "env1"
	ui.refreshActiveEnv()
}

func withTab(ui *AppUI) {
	ui.Tabs = []*workspace.RequestTab{workspace.NewRequestTab("Get users")}
	ui.ActiveIdx = 0
}

func settingsScene(cat int) func(*AppUI) {
	return func(ui *AppUI) {
		ui.SettingsOpen = true
		if ui.SettingsState == nil {
			ui.SettingsState = settings.NewEditor(ui.Settings)
		}
		ui.SettingsState.Category = cat
	}
}

func sceneList() []scene {
	return []scene{
		{"requests-empty", func(ui *AppUI) { ui.SidebarSection = "requests" }},
		{"requests-tab", func(ui *AppUI) { ui.SidebarSection = "requests"; withTab(ui) }},
		{"search-response", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			withTab(ui)
			tab := ui.Tabs[0]
			tab.RespEditor.SetText("{\n  \"users\": [\n    {\"id\": 1, \"name\": \"alice\"},\n    {\"id\": 2, \"name\": \"bob\"},\n    {\"id\": 3, \"name\": \"carol\"}\n  ],\n  \"count\": 3\n}")
			tab.RespSearch.Open = true
			tab.RespSearch.Editor.SetText("name")
		}},
		{"var-body", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			withTab(ui)
			tab := ui.Tabs[0]
			tab.ReqEditor.SetText("{\n  \"url\": \"{{base_url}}/users\",\n  \"token\": \"{{missing_var}}\",\n  \"raw\": {{base_url}}\n}")
		}},
		{"search-request", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			withTab(ui)
			tab := ui.Tabs[0]
			tab.ReqEditor.SetText("{\n  \"name\": \"alice\",\n  \"role\": \"name-holder\",\n  \"nickname\": \"ally\"\n}")
			tab.ReqSearch.Open = true
			tab.ReqSearch.Editor.SetText("name")
		}},
		{"ws-tab", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			ui.Tabs = []*workspace.RequestTab{workspace.NewRequestTab("WS")}
			ui.ActiveIdx = 0
			tab := ui.Tabs[0]
			tab.Method = workspace.MethodWS
			tab.URLInput.SetText("wss://ws.example.com/websocket")
			tab.AddHeader("Origin", "https://app.example.com")
			s := tab.EnsureWS()
			s.OptionsExpanded = true
			s.UseMsgpackProto = true
			s.AddSubprotocol("graphql-transport-ws")
			s.ProtoCmdEditor.SetText("6")
			s.ComposerEditor.SetText("{\n  \"hello\": \"world\"\n}")
		}},
		{"req-params", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			withTab(ui)
			tab := ui.Tabs[0]
			tab.URLInput.SetText("https://api.example.com/users?page=2&limit=50&sort=name")
			tab.ReqSubTab = 1
			tab.HeadersExpanded = true
		}},
		{"req-auth", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			withTab(ui)
			tab := ui.Tabs[0]
			tab.ReqSubTab = 2
			tab.AuthType = 2
			tab.AuthUser.SetText("admin")
			tab.AuthPass.SetText("s3cr3t")
			tab.HeadersExpanded = true
			tab.FitHeaders = true
		}},
		{"req-cookies", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			withTab(ui)
			tab := ui.Tabs[0]
			tab.ReqSubTab = 3
			for _, kv := range [][2]string{{"session_id", "abc123"}, {"theme", "dark"}} {
				c := &workspace.HeaderItem{}
				c.Key.SetText(kv[0])
				c.Value.SetText(kv[1])
				tab.Cookies = append(tab.Cookies, c)
			}
			tab.HeadersExpanded = true
		}},
		{"flows", func(ui *AppUI) { ui.SidebarSection = "flows" }},
		{"mitm", func(ui *AppUI) { ui.SidebarSection = "mitm" }},
		{"mitm-populated", func(ui *AppUI) {
			ui.SidebarSection = "mitm"
			st := &ui.MITM
			st.Ensure()
			f := st.Store.Add(&mitm.Flow{Kind: mitm.FlowHTTP, Src: mitm.SrcForward, Method: "GET",
				Host: "api.example.com", Port: "443", Path: "/users?id=7", URL: "https://api.example.com/users?id=7",
				StatusCode: 200, Status: "200 OK", RespSize: 1820, Started: fixedTime.Add(-40 * time.Millisecond), Ended: fixedTime,
				ReqHeaders:  [][2]string{{"Host", "api.example.com"}, {"Accept", "application/json"}},
				RespHeaders: [][2]string{{"Content-Type", "application/json"}, {"Server", "nginx"}},
				ReqBody:     []byte(`{"q":"x"}`), RespBody: []byte(`{"users":[{"id":7,"name":"Ada"}]}`)})
			st.Store.Add(&mitm.Flow{Kind: mitm.FlowHTTP, Src: mitm.SrcReverse, TargetDomain: "shop.example.com",
				Method: "POST", Host: "shop.example.com", Path: "/cart", StatusCode: 302, Status: "302 Found",
				RespSize: 64, Started: fixedTime.Add(-12 * time.Millisecond), Ended: fixedTime})
			st.Store.Add(&mitm.Flow{Kind: mitm.FlowHTTP, Src: mitm.SrcForward, Method: "GET",
				Host: "cdn.example.com", Path: "/app.js", StatusCode: 404, Status: "404", RespSize: 12,
				Started: fixedTime.Add(-5 * time.Millisecond), Ended: fixedTime})
			st.Store.SetAnnotation(f.ID, "green", "login call")
			st.Selected = f.ID
			st.Proxy.Targets.Add(&mitm.Target{Domain: "shop.example.com", Upstream: mitm.UpstreamAuto, TLS: mitm.TLSDecrypt})
			st.Proxy.MR.Add(mitm.MatchReplaceRule{Enabled: true, Type: mitm.MRResponse, Area: mitm.MRHeader, Pattern: "Content-Security-Policy", Comment: "strip CSP"})
			st.Proxy.ScopeR.Add(mitm.ScopeRule{Enabled: true, Kind: mitm.ScopeInclude, Field: "host", Pattern: "example.com"})
			st.SecTargetsOpen, st.SecMROpen, st.SecScopeOpen = true, true, true
			st.SecTLSOpen = false
		}},
		{"mitm-binary", func(ui *AppUI) {
			ui.SidebarSection = "mitm"
			st := &ui.MITM
			st.Ensure()
			png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x10\x00\x00\x00\x10\x08\x06\x00\x00\x00\x1f\xf3\xffa\x00\x00\x00\x01sRGB\x00\xae\xce\x1c\xe9")
			f := st.Store.Add(&mitm.Flow{Kind: mitm.FlowHTTP, Src: mitm.SrcForward, Method: "GET",
				Host: "cdn.example.com", Port: "443", Path: "/logo.png", URL: "https://cdn.example.com/logo.png",
				StatusCode: 200, Status: "200 OK", RespSize: int64(len(png)), Started: fixedTime.Add(-20 * time.Millisecond), Ended: fixedTime,
				ReqHeaders:  [][2]string{{"Host", "cdn.example.com"}, {"Accept", "image/*"}},
				RespHeaders: [][2]string{{"Content-Type", "image/png"}},
				RespBody:    png})
			st.Selected = f.ID
			st.ActTab = 1
			st.RenderMode = 1
			st.SecTab = 1
			st.BodySearch.Open = true
			st.BodySearch.WholeWord = true
			st.BodySearch.Editor.SetText("49")
		}},
		{"netlimit", func(ui *AppUI) { ui.SidebarSection = "netlimit" }},
		{"env-editor", func(ui *AppUI) { ui.EditingEnv = ui.Environments[0] }},
		{"settings-appearance", settingsScene(0)},
		{"settings-sizes", settingsScene(1)},
		{"settings-http", settingsScene(2)},
		{"settings-advanced", settingsScene(3)},
		{"sidebar-collapsed", func(ui *AppUI) { ui.Settings.HideSidebar = true; withTab(ui) }},
		{"tabbar-hidden", func(ui *AppUI) { ui.Settings.HideTabBar = true; withTab(ui) }},
		{"overlay-tab-ctx", func(ui *AppUI) {
			withTab(ui)
			ui.TabBar.TabCtxMenuOpen = true
			ui.TabBar.TabCtxMenuIdx = 0
			ui.TabBar.TabCtxMenuPos = f32.Pt(40, 20)
		}},
		{"overlay-cols-menu", func(ui *AppUI) { withTab(ui); ui.ColsMenuOpen = true }},
		{"overlay-envs-menu", func(ui *AppUI) { withTab(ui); ui.EnvsMenuOpen = true }},
		{"overlay-env-colorpicker", func(ui *AppUI) {
			withTab(ui)
			ui.EnvColorEnvID = "env1"
			ui.EnvColorPicker.Open(colorpicker.KindEnv, 0, color.NRGBA{R: 59, G: 130, B: 246, A: 255}, colorpicker.Anchor{X: 120, Y: 420})
		}},
		{"overlay-send-menu", func(ui *AppUI) { withTab(ui); ui.Tabs[0].SendMenuOpen = true }},
		{"overlay-method-list", func(ui *AppUI) { withTab(ui); ui.Tabs[0].MethodListOpen = true }},
		{"overlay-protocol-list", func(ui *AppUI) { withTab(ui); ui.Tabs[0].ProtocolListOpen = true }},
		{"requests-multitab", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			ui.Tabs = []*workspace.RequestTab{
				workspace.NewRequestTab("Get users"),
				workspace.NewRequestTab("Create user"),
				workspace.NewRequestTab("Delete user"),
				workspace.NewRequestTab("List orders"),
			}
			ui.ActiveIdx = 1
		}},
		{"tabbar-limited-rows", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			ui.Settings.LimitTabRows = true
			ui.Settings.MaxTabRows = 3
			ui.Tabs = nil
			for i := 0; i < 40; i++ {
				ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("Request number "+strconv.Itoa(i+1)))
			}
			ui.ActiveIdx = 38
		}},
		{"tabbar-expanded-rows", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			ui.Settings.LimitTabRows = true
			ui.Settings.MaxTabRows = 3
			ui.Tabs = nil
			for i := 0; i < 40; i++ {
				ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("Request number "+strconv.Itoa(i+1)))
			}
			ui.ActiveIdx = 2
			ui.TabBar.ExpandRows = true
		}},
		{"tabbar-maxrows1", func(ui *AppUI) {
			ui.SidebarSection = "requests"
			ui.Settings.LimitTabRows = true
			ui.Settings.MaxTabRows = 1
			ui.Tabs = nil
			for i := 0; i < 40; i++ {
				ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("Request number "+strconv.Itoa(i+1)))
			}
			ui.ActiveIdx = 39
		}},
	}
}

type regionJSON struct {
	Name string `json:"name"`
	Rect [4]int `json:"rect"`
}

type manifestJSON struct {
	Scene   string       `json:"scene"`
	Size    [2]int       `json:"size"`
	Regions []regionJSON `json:"regions"`
}

func buildRegions(ui *AppUI, probes map[string]layout.Dimensions, sz image.Point) []regionJSON {
	var out []regionJSON
	titleH := 0
	if d, ok := probes["titlebar"]; ok {
		w := d.Size.X
		if w == 0 {
			w = sz.X
		}
		titleH = d.Size.Y
		out = append(out, regionJSON{"titlebar", [4]int{0, 0, w, titleH}})
	}
	if d, ok := probes["content"]; ok {
		w := d.Size.X
		if w == 0 {
			w = sz.X
		}
		out = append(out, regionJSON{"content", [4]int{0, titleH, w, titleH + d.Size.Y}})
	}
	if d, ok := probes["sidebar"]; ok {
		sw := d.Size.X
		sh := d.Size.Y
		out = append(out, regionJSON{"sidebar", [4]int{0, titleH, sw, titleH + sh}})
		divider := 4
		if ui.hideSidebar() {
			divider = 0
		}
		out = append(out, regionJSON{"main", [4]int{sw + divider, titleH, sz.X, titleH + sh}})
	}
	return out
}

func newShotGtx(ops *op.Ops, sz image.Point) layout.Context {
	return layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
		Now:         fixedTime,
	}
}

func renderScene(t *testing.T, sc scene, sz image.Point) {
	t.Helper()
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	seedTestData(ui)
	if sc.setup != nil {
		sc.setup(ui)
	}

	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	for i := 0; i < 2; i++ {
		ui.layoutApp(newShotGtx(new(op.Ops), sz))
	}

	probes := map[string]layout.Dimensions{}
	probeRegion = func(name string, d layout.Dimensions) { probes[name] = d }
	ops := new(op.Ops)
	ui.layoutApp(newShotGtx(ops, sz))
	probeRegion = nil

	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}

	dir := shotDir(t, "screenshots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	name := sc.name + "_" + strconv.Itoa(sz.X) + "x" + strconv.Itoa(sz.Y)
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	man := manifestJSON{Scene: name, Size: [2]int{sz.X, sz.Y}, Regions: buildRegions(ui, probes, sz)}
	mb, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".layout.json"), mb, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScreenshots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	for _, sz := range shotSizes {
		sz := sz
		for _, sc := range sceneList() {
			sc := sc
			t.Run(sc.name+"_"+strconv.Itoa(sz.X)+"x"+strconv.Itoa(sz.Y), func(t *testing.T) {
				renderScene(t, sc, sz)
			})
		}
	}
}

func TestScrollGutterShots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	for _, th := range []string{"dark", "light"} {
		t.Run(th, func(t *testing.T) { runScrollGutterShots(t, th) })
	}
}

func runScrollGutterShots(t *testing.T, themeID string) {
	mkReq := func(name string) *collections.CollectionNode {
		return &collections.CollectionNode{Name: name, Request: &model.ParsedRequest{Method: "GET"}}
	}
	root := &collections.CollectionNode{Name: "COLLECTION", IsFolder: true, Expanded: true}
	for i := 0; i < 40; i++ {
		root.Children = append(root.Children, mkReq("req-"+strconv.Itoa(i)))
	}
	col := &collections.ParsedCollection{ID: "sg", Name: "COLLECTION", Root: root}
	collections.AssignParents(root, nil, col)

	setupTestConfigDir(t)
	for i := 0; i < 30; i++ {
		ed := flow.NewEditor()
		ed.CreateNew()
		if err := flow.RenameScenario(ed.Scenario.ID, "script-"+padZero(strconv.Itoa(i), 2)); err != nil {
			t.Fatal(err)
		}
	}
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Settings.Theme = themeID
	settings.Apply(ui.Theme, ui.Settings)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true
	ui.EnvsExpanded = true
	ui.ScriptsExpanded = true
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	for i := 0; i < 30; i++ {
		ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: &model.ParsedEnvironment{ID: "e" + strconv.Itoa(i), Name: "Environment " + padZero(strconv.Itoa(i), 2)}})
	}
	ui.SidebarEnvHeight = 150
	ui.SidebarScriptsHeight = 150
	ui.updateVisibleCols()
	ui.openRequestInTab(root.Children[2])

	sz := image.Pt(900, 700)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	r := new(input.Router)
	now := fixedTime
	gtxFor := func(ops *op.Ops) layout.Context {
		return layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()}
	}
	dir := shotDir(t, "scrollgutter", themeID)
	os.MkdirAll(dir, 0o755)
	frame := func(events ...pointer.Event) *image.RGBA {
		for _, e := range events {
			r.Queue(e)
		}
		now = now.Add(16 * time.Millisecond)
		ops := new(op.Ops)
		ui.layoutApp(gtxFor(ops))
		r.Frame(ops)
		win.Frame(ops)
		img := image.NewRGBA(image.Rectangle{Max: win.Size()})
		win.Screenshot(img)
		return img
	}
	move := func(x, y float32) *image.RGBA {
		frame(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
		return frame()
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	w := ui.SidebarWidth
	{
		full := frame()
		f, _ := os.Create(filepath.Join(dir, "full.png"))
		png.Encode(f, full.SubImage(image.Rect(0, 0, w+8, sz.Y)))
		f.Close()
	}
	t.Logf("sidebar width %d; cols first=%d offlast=%d; envs first=%d offlast=%d; scripts first=%d offlast=%d",
		w, ui.ColList.Position.First, ui.ColList.Position.OffsetLast, ui.EnvList.Position.First, ui.EnvList.Position.OffsetLast,
		ui.ScriptList.Position.First, ui.ScriptList.Position.OffsetLast)
	save := func(name string, img *image.RGBA, y int) {
		f, _ := os.Create(filepath.Join(dir, name+".png"))
		defer f.Close()
		png.Encode(f, img.SubImage(image.Rect(w-80, y-30, w+8, y+40)))
	}
	rowOf := func(img *image.RGBA, y int) string {
		s := ""
		for x := w - 24; x <= w+1; x++ {
			c := img.RGBAAt(x, y)
			s += " " + padZero(strconv.FormatUint(uint64(c.R), 16), 2) + padZero(strconv.FormatUint(uint64(c.G), 16), 2) + padZero(strconv.FormatUint(uint64(c.B), 16), 2)
		}
		return s
	}
	findY := func(cond func() bool, x float32) float32 {
		for y := float32(0); y < float32(sz.Y); y += 2 {
			move(x, y)
			if cond() {
				return y
			}
		}
		return -1
	}
	node := root.Children[5]
	if y := findY(func() bool { return node.RowHovered }, 60); y < 0 {
		t.Fatal("node never hovered")
	} else {
		img := move(60, y+4)
		t.Logf("node hover row y=%v:%s", y+4, rowOf(img, int(y+4)))
		save("cols_hover", img, int(y+4))
	}
	active := root.Children[2]
	if y := findY(func() bool { return active.RowHovered }, 60); y >= 0 {
		img := move(60, 5)
		t.Logf("node active row y=%v:%s", y+4, rowOf(img, int(y+4)))
		save("cols_active", img, int(y+4))
	}
	env := ui.Environments[1]
	if y := findY(func() bool { return env.RowHovered }, 60); y < 0 {
		t.Fatal("env never hovered")
	} else {
		img := move(60, y+4)
		t.Logf("env hover row y=%v:%s", y+4, rowOf(img, int(y+4)))
		save("envs_hover", img, int(y+4))
	}
	for i := 0; i < 6; i++ {
		frame(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 200), Scroll: f32.Pt(0, 3)})
	}
	if y := findY(func() bool { return root.StickyHovered }, 60); y < 0 {
		t.Fatal("sticky band row never hovered")
	} else {
		img := move(60, y+4)
		t.Logf("band hover row y=%v:%s", y+4, rowOf(img, int(y+4)))
		save("band_hover", img, int(y+4))
	}
	scr := ui.ScriptRows[1]
	if y := findY(func() bool { return scr.RowHovered }, 60); y < 0 {
		t.Fatal("script never hovered")
	} else {
		img := move(60, y+4)
		t.Logf("script hover row y=%v:%s", y+4, rowOf(img, int(y+4)))
		save("scripts_hover", img, int(y+4))
	}
}

func TestStickyDupMenuShots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	mkReq := func(name string) *collections.CollectionNode {
		return &collections.CollectionNode{Name: name, Request: &model.ParsedRequest{Method: "GET"}}
	}
	root := &collections.CollectionNode{Name: "COLLECTION", IsFolder: true, Expanded: true}
	f1 := &collections.CollectionNode{Name: "Folder-1", IsFolder: true, Expanded: true}
	for i := 0; i < 6; i++ {
		f1.Children = append(f1.Children, mkReq("f1-req-"+strconv.Itoa(i)))
	}
	long := &collections.CollectionNode{Name: "Very long folder name that wraps onto a second line", IsFolder: true, Expanded: true}
	for i := 0; i < 8; i++ {
		long.Children = append(long.Children, mkReq("long-req-"+strconv.Itoa(i)))
	}
	root.Children = []*collections.CollectionNode{f1, long}
	for i := 0; i < 25; i++ {
		root.Children = append(root.Children, mkReq("root-req-"+strconv.Itoa(i)))
	}
	col := &collections.ParsedCollection{ID: "dup", Name: "COLLECTION", Root: root}
	collections.AssignParents(root, nil, col)

	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	sz := image.Pt(900, 600)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	var geomNames []string
	var geomYs []int
	sidebar.DebugBandGeom = func(names []string, ys []int, _ int) { geomNames, geomYs = names, ys }
	defer func() { sidebar.DebugBandGeom = nil }()
	type menuDraw struct {
		name        string
		anchorY, rh int
	}
	var menus []menuDraw
	sidebar.DebugNodeMenu = func(name string, y, rh int) { menus = append(menus, menuDraw{name, y, rh}) }
	defer func() { sidebar.DebugNodeMenu = nil }()

	r := new(input.Router)
	now := fixedTime
	gtxFor := func(ops *op.Ops) layout.Context {
		return layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()}
	}
	dir := shotDir(t, "sticky")
	os.MkdirAll(dir, 0o755)
	save := func(name string, src *image.RGBA) {
		f, _ := os.Create(filepath.Join(dir, name+".png"))
		defer f.Close()
		png.Encode(f, src.SubImage(image.Rect(0, 0, ui.SidebarWidth+8, 260)))
	}
	frame := func(shot string, events ...pointer.Event) {
		for _, e := range events {
			r.Queue(e)
		}
		now = now.Add(16 * time.Millisecond)
		menus = menus[:0]
		ops := new(op.Ops)
		ui.layoutApp(gtxFor(ops))
		r.Frame(ops)
		if shot != "" {
			win.Frame(ops)
			img := image.NewRGBA(image.Rectangle{Max: win.Size()})
			win.Screenshot(img)
			save(shot, img)
		}
	}
	for i := 0; i < 3; i++ {
		frame("")
	}
	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0
	t.Logf("sidebar width %d, long row h=%d, req row h=%d", ui.SidebarWidth, long.RowHeightPx, f1.Children[0].RowHeightPx)

	idxLong := -1
	for i, n := range ui.VisibleCols {
		if n == long {
			idxLong = i
		}
	}
	inBand := func() (int, bool) {
		for i, nm := range geomNames {
			if nm == long.Name {
				return geomYs[i], true
			}
		}
		return 0, false
	}
	shotN := 0
	for step := 0; step < 80; step++ {
		frame("", pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 300), Scroll: f32.Pt(0, 3)})
		y, ok := inBand()
		if !ok {
			continue
		}
		first := ui.ColList.Position.First
		t.Logf("step %02d First=%d Off=%d idxLong=%d band=%v ys=%v longY=%d", step, first, ui.ColList.Position.Offset, idxLong, geomNames, geomYs, y)
		if shotN < 4 {
			frame("dup_" + padZero(strconv.Itoa(shotN), 2) + "_plain")
			long.MenuOpen = true
			frame("dup_" + padZero(strconv.Itoa(shotN), 2) + "_menu")
			t.Logf("  menus drawn: %v", menus)
			if len(menus) != 1 {
				t.Errorf("menu for %q drawn %d times: %v", long.Name, len(menus), menus)
			}
			if bandBottom := y + 24; menus[0].anchorY != y {
				t.Errorf("menu anchored at %d, want band row y %d (band bottom %d)", menus[0].anchorY, y, bandBottom)
			}
			long.MenuOpen = false
			frame("")
			shotN++
		}
		if first > idxLong+3 {
			break
		}
	}
}

func TestStickyScrollShots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	path := os.Getenv("STICKY_COLLECTION")
	if path == "" {
		t.Skip("set STICKY_COLLECTION to a collection .json to capture sticky screenshots")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no collection at %s: %v", path, err)
	}
	col, err := collections.ParseCollection(bytes.NewReader(data), "shot")
	if err != nil || col == nil {
		t.Fatalf("parse collection: %v", err)
	}

	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true
	ui.Collections = []*collections.CollectionUI{{Data: col}}

	var expand func(n *collections.CollectionNode)
	expand = func(n *collections.CollectionNode) {
		n.Expanded = true
		for _, c := range n.Children {
			expand(c)
		}
	}
	expand(col.Root)
	ui.updateVisibleCols()
	t.Logf("visible nodes: %d", len(ui.VisibleCols))

	sz := image.Pt(900, 800)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	var lastRendered []string
	sidebar.DebugSticky = func(first int, names []string) { lastRendered = names }
	defer func() { sidebar.DebugSticky = nil }()
	var reserve, bandH int
	sidebar.DebugBand = func(r, b int) { reserve, bandH = r, b }
	defer func() { sidebar.DebugBand = nil }()

	r := new(input.Router)
	now := fixedTime
	gtxFor := func(ops *op.Ops) layout.Context {
		return layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
			Now:         now,
			Source:      r.Source(),
		}
	}

	for i := 0; i < 3; i++ {
		ops := new(op.Ops)
		ui.layoutApp(gtxFor(ops))
		r.Frame(ops)
	}

	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0

	dir := shotDir(t, "sticky")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cropW := ui.SidebarWidth + 8
	if cropW > sz.X {
		cropW = sz.X
	}

	save := func(name string, src *image.RGBA) {
		sub := src.SubImage(image.Rect(0, 0, cropW, sz.Y))
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, sub); err != nil {
			t.Fatal(err)
		}
	}

	const step = 4.0
	for frame := 0; frame < 44; frame++ {
		r.Queue(pointer.Event{
			Kind:     pointer.Scroll,
			Source:   pointer.Mouse,
			Position: f32.Pt(120, 420),
			Scroll:   f32.Pt(0, step),
		})
		now = now.Add(16 * time.Millisecond)
		ops := new(op.Ops)
		ui.layoutApp(gtxFor(ops))
		r.Frame(ops)
		if err := win.Frame(ops); err != nil {
			t.Fatalf("frame %d: %v", frame, err)
		}
		img := image.NewRGBA(image.Rectangle{Max: win.Size()})
		if err := win.Screenshot(img); err != nil {
			t.Fatalf("screenshot %d: %v", frame, err)
		}
		name, entering := "?", false
		if f := ui.ColList.Position.First; f >= 0 && f < len(ui.VisibleCols) {
			n := ui.VisibleCols[f]
			name = n.Name
			entering = (n.IsFolder || n.Depth == 0) && n.Expanded &&
				f+1 < len(ui.VisibleCols) && ui.VisibleCols[f+1].Parent == n
		}
		t.Logf("frame %02d reserve=%d bandH=%d: First=%d Offset=%d top=%q entering=%v rendered=%v",
			frame, reserve, bandH,
			ui.ColList.Position.First, ui.ColList.Position.Offset, name, entering, lastRendered)
		save("scroll_"+padZero(strconv.Itoa(frame), 2), img)
	}
}

func shotDir(t testing.TB, parts ...string) string {
	base := os.Getenv("RETE_SHOT_DIR")
	if base == "" {
		base = t.TempDir()
	}
	return filepath.Join(append([]string{base}, parts...)...)
}

func seedCollection(ui *AppUI, folders, perFolder int) {
	root := &collections.CollectionNode{Name: "Big API", IsFolder: true, Expanded: true}
	col := &collections.ParsedCollection{ID: "big", Name: "Big API", Root: root}
	root.Collection = col
	for f := 0; f < folders; f++ {
		folder := &collections.CollectionNode{
			Name: "group-" + padZero(strconv.Itoa(f), 2), IsFolder: true, Expanded: true,
			Parent: root, Depth: 1, Collection: col,
		}
		for i := 0; i < perFolder; i++ {
			req := &model.ParsedRequest{
				Name:   "request-" + padZero(strconv.Itoa(f), 2) + "-" + padZero(strconv.Itoa(i), 3),
				Method: "GET",
				URL:    "{{base_url}}/group/" + strconv.Itoa(f) + "/item/" + strconv.Itoa(i),
			}
			folder.Children = append(folder.Children, &collections.CollectionNode{
				Name: req.Name, Request: req, Parent: folder, Depth: 2, Collection: col,
			})
		}
		root.Children = append(root.Children, folder)
	}
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()
}

func seedEnvironments(ui *AppUI, envs, vars int) {
	ui.Environments = nil
	for e := 0; e < envs; e++ {
		vs := make([]model.EnvVar, vars)
		for i := range vs {
			vs[i] = model.EnvVar{
				Key:   "var_" + padZero(strconv.Itoa(i), 3),
				Value: "value-" + strconv.Itoa(e) + "-" + strconv.Itoa(i) + "-with-some-length",
			}
		}
		env := &environments.EnvironmentUI{Data: &model.ParsedEnvironment{
			ID:   "env" + strconv.Itoa(e),
			Name: "Environment " + strconv.Itoa(e),
			Vars: vs,
		}}
		ui.Environments = append(ui.Environments, env)
	}
	if envs > 0 {
		ui.ActiveEnvID = "env0"
		ui.refreshActiveEnv()
	}
}

func TestSectionsWithData(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	os.Stdout.WriteString("\n=== sections with data ===\n")

	cases := []struct {
		name  string
		setup func(*idleRig)
	}{
		{"baseline (empty)", func(rig *idleRig) {}},
		{"collections 20x50", func(rig *idleRig) { seedCollection(rig.ui, 20, 50) }},
		{"collections 100x100", func(rig *idleRig) { seedCollection(rig.ui, 100, 100) }},
		{"environments 10x200", func(rig *idleRig) { seedEnvironments(rig.ui, 10, 200) }},
		{"env editor open 200", func(rig *idleRig) {
			seedEnvironments(rig.ui, 10, 200)
			rig.ui.EditingEnv = rig.ui.Environments[0]
			rig.ui.Environments[0].InitEditor()
		}},
		{"env editor open 2000", func(rig *idleRig) {
			seedEnvironments(rig.ui, 1, 2000)
			rig.ui.EditingEnv = rig.ui.Environments[0]
			rig.ui.Environments[0].InitEditor()
		}},
		{"flows section", func(rig *idleRig) { rig.ui.SetSidebarSection("flows") }},
		{"netlimit section", func(rig *idleRig) { rig.ui.SetSidebarSection("netlimit") }},
		{"mitm section", func(rig *idleRig) { rig.ui.SetSidebarSection("mitm") }},
		{"har section", func(rig *idleRig) { rig.ui.SetSidebarSection("har") }},
	}

	for _, c := range cases {
		rig := newIdleRig(t)
		before := snap()
		c.setup(rig)
		for i := 0; i < 20; i++ {
			rig.frame()
		}
		after := snap()
		churn, _ := rig.churn(60)
		t.Logf("%-22s retained=%7.2fMB (+%6.2fMB)  churn=%8.1f KB/frame", c.name, mb(after.HeapAlloc), mb(after.HeapAlloc-before.HeapAlloc), churn)
		runtime.KeepAlive(rig)
	}
}

func TestOpenRequestInTab_DoesNotBlockOnUnreachableBodyFile(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("needs a UNC path that blocks os.Stat")
	}
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui
	node := reqNode("upload", 1)
	node.Request.BodyType = model.BodyBinary
	node.Request.BinaryPath = `\\10.255.255.1\share\body.bin`

	done := make(chan struct{})
	start := time.Now()
	go func() {
		ui.openRequestInTab(node)
		close(done)
	}()
	select {
	case <-done:
		if d := time.Since(start); d > 500*time.Millisecond {
			t.Fatalf("opening a request with an unreachable body file blocked the caller for %v", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("opening a request with an unreachable body file blocked the caller for more than 3s")
	}
}

func TestOpenRequestInTab_FileSizeArrivesAsync(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui
	path := filepath.Join(t.TempDir(), "body.bin")
	if err := os.WriteFile(path, make([]byte, 1234), 0o600); err != nil {
		t.Fatal(err)
	}
	node := reqNode("upload", 1)
	node.Request.BodyType = model.BodyBinary
	node.Request.BinaryPath = path
	ui.openRequestInTab(node)
	rt := ui.Tabs[len(ui.Tabs)-1]
	deadline := time.Now().Add(2 * time.Second)
	for rt.BinaryFileSize == 0 && time.Now().Before(deadline) {
		ui.drainUITasks()
		time.Sleep(5 * time.Millisecond)
	}
	if rt.BinaryFileSize != 1234 {
		t.Fatalf("binary body size = %d, want 1234", rt.BinaryFileSize)
	}
}

func TestFlushSaveState_MarshalsOffTheFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui
	tab := workspace.NewRequestTab("big")
	tab.ReqEditor.SetText(strings.Repeat("{\"k\":\"v\",\"n\":[1,2,3]}\n", (16<<20)/22))
	ui.Tabs = append(ui.Tabs, tab)

	state := ui.buildStateSnapshot()
	m0 := time.Now()
	if _, err := persist.MarshalIndentEasy(&state, "  "); err != nil {
		t.Fatal(err)
	}
	marshalDur := time.Since(m0)

	ui.saveNeeded = true
	ui.saveMarkedAt = time.Now().Add(-time.Minute)
	f0 := time.Now()
	ui.flushSaveState()
	flushDur := time.Since(f0)
	ui.stateSaveWG.Wait()

	if flushDur > marshalDur/2 {
		t.Fatalf("flushSaveState spent %v on the calling goroutine; marshalling the same state takes %v, so it is still done in the frame", flushDur, marshalDur)
	}
	data, err := os.ReadFile(persist.StateFilePath())
	if err != nil || len(data) < 16<<20 {
		t.Fatalf("state file not written completely: err=%v size=%d", err, len(data))
	}
}

func TestFlushCollectionSaves_DoesNotRearmTimerEveryFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	ui.markCollectionDirty(colWithID("pending-col"))
	armed := ui.collectionFlushArms
	for i := 0; i < 10; i++ {
		ui.flushCollectionSaves()
	}
	if got := ui.collectionFlushArms - armed; got != 0 {
		t.Fatalf("10 frames with one pending save armed %d extra timers; each one wakes the window again", got)
	}
}

func bigCollection(id string) *collections.ParsedCollection {
	root := &collections.CollectionNode{Name: "root", IsFolder: true}
	col := &collections.ParsedCollection{ID: id, Name: id, Root: root}
	root.Collection = col
	body := strings.Repeat("x", 400)
	for f := 0; f < 50; f++ {
		fld := &collections.CollectionNode{Name: "folder", IsFolder: true, Parent: root, Collection: col, Depth: 1}
		for i := 0; i < 100; i++ {
			fld.Children = append(fld.Children, &collections.CollectionNode{Name: "req", Parent: fld, Collection: col, Depth: 2,
				Request: &model.ParsedRequest{Name: "req", Method: "POST", URL: "https://example.com/api/v1/items", Body: body,
					Headers: map[string]string{"Content-Type": "application/json", "Authorization": "Bearer {{token}}"}}})
		}
		root.Children = append(root.Children, fld)
	}
	return col
}

func TestFlushCollectionSaves_EncodesOffTheFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	col := bigCollection("big-col")

	s0 := time.Now()
	_, data := collections.Snapshot(col)
	snapDur := time.Since(s0)
	if len(data) < 1<<20 {
		t.Fatalf("fixture too small: %d bytes", len(data))
	}

	ui.markCollectionDirty(col)
	ui.dirtyCollections[col.ID].last = time.Now().Add(-2 * collectionSaveDebounce)
	f0 := time.Now()
	ui.flushCollectionSaves()
	flushDur := time.Since(f0)
	ui.collectionSaveWG.Wait()

	if flushDur > snapDur*2/3 {
		t.Fatalf("flushCollectionSaves spent %v on the calling goroutine; a full snapshot+encode takes %v, so the JSON encoding still runs in the frame", flushDur, snapDur)
	}
	written, err := os.ReadFile(filepath.Join(persist.CollectionsDir(), col.ID+".json"))
	if err != nil || len(written) != len(data) {
		t.Fatalf("collection file wrong: err=%v size=%d want %d", err, len(written), len(data))
	}
}

func TestStartupBreakdown(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	setupTestConfigDir(t)

	a := snap()
	coll := fonts.Collection()
	b := snap()

	sh := text.NewShaper(text.WithCollection(coll))
	c := snap()

	shNoSys := text.NewShaper(text.NoSystemFonts(), text.WithCollection(coll))
	d := snap()

	th := material.NewTheme()
	th.Shaper = sh
	e := snap()

	ui := NewAppUI()
	ui.Window = new(app.Window)
	f := snap()

	os.Stdout.WriteString("\n=== startup breakdown ===\n")
	t.Logf("font collection (%2d faces)  +%6.2fMB", len(coll), mb(b.HeapAlloc-a.HeapAlloc))
	t.Logf("shaper (system fonts on)    +%6.2fMB", mb(c.HeapAlloc-b.HeapAlloc))
	t.Logf("shaper (system fonts off)   +%6.2fMB", mb(d.HeapAlloc-c.HeapAlloc))
	t.Logf("material theme              +%6.2fMB", mb(e.HeapAlloc-d.HeapAlloc))
	t.Logf("NewAppUI (2nd shaper etc)   +%6.2fMB", mb(f.HeapAlloc-e.HeapAlloc))
	t.Logf("total                        %6.2fMB", mb(f.HeapAlloc))
	runtime.KeepAlive(sh)
	runtime.KeepAlive(shNoSys)
	runtime.KeepAlive(th)
	runtime.KeepAlive(ui)
}

func TestTasksScreenshots(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	sz := image.Point{X: 1100, Y: 700}
	for _, sc := range tasksScenes() {
		sc := sc
		t.Run(sc.name, func(t *testing.T) {
			renderScene(t, sc, sz)
		})
	}
}

func isolateConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "rete-test")
	persist.SetConfigOverride(cfg)
	t.Cleanup(func() { persist.SetConfigOverride("") })
	switch {
	case os.Getenv("APPDATA") != "":
		t.Setenv("AppData", dir)
	default:
		t.Setenv("XDG_CONFIG_HOME", dir)
	}
	return cfg
}

type uiRig struct {
	ui  *AppUI
	r   input.Router
	sz  image.Point
	now time.Time
}

func newUIRig(t *testing.T, sz image.Point) *uiRig {
	t.Helper()
	isolateConfig(t)
	u := &AppUI{
		Theme:            material.NewTheme(),
		Window:           new(app.Window),
		SidebarSection:   "requests",
		SidebarWidth:     250,
		dirtyCollections: make(map[string]*dirtyCollection),
		Settings:         model.DefaultSettings(),
		windowSize:       sz,
	}
	u.rootCtx, u.rootCancel = context.WithCancel(context.Background())
	t.Cleanup(u.rootCancel)
	return &uiRig{ui: u, sz: sz, now: time.Unix(1700000000, 0)}
}

func (rig *uiRig) gtx() layout.Context {
	rig.now = rig.now.Add(16 * time.Millisecond)
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.sz),
		Source:      rig.r.Source(),
		Now:         rig.now,
	}
}

func (rig *uiRig) frame(fn func(gtx layout.Context)) layout.Context {
	gtx := rig.gtx()
	fn(gtx)
	rig.r.Frame(gtx.Ops)
	return gtx
}

func colWithID(id string) *collections.ParsedCollection {
	return &collections.ParsedCollection{
		ID:   id,
		Name: id,
		Root: &collections.CollectionNode{Name: id, IsFolder: true},
	}
}

func TestFlushCollectionSaves_EmptyClearsTimerFlag(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	ui.collectionFlushTimerSet = true

	ui.flushCollectionSaves()

	if ui.collectionFlushTimerSet {
		t.Error("flushCollectionSaves left the timer flag set with nothing dirty")
	}
}

func TestFlushCollectionSaves_WritesDueCollection(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui

	col := colWithID("due-col")
	ui.markCollectionDirty(col)
	ui.dirtyCollections[col.ID].last = time.Now().Add(-2 * collectionSaveDebounce)

	ui.flushCollectionSaves()
	ui.collectionSaveWG.Wait()

	if len(ui.dirtyCollections) != 0 {
		t.Errorf("dirtyCollections = %d entries, want the due entry drained", len(ui.dirtyCollections))
	}
	path := filepath.Join(persist.CollectionsDir(), col.ID+".json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("collection file not written to %s: %v", path, err)
	}
}

func TestFlushCollectionSaves_HoldsUndebouncedEntry(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui

	col := colWithID("fresh-col")
	ui.markCollectionDirty(col)

	ui.flushCollectionSaves()
	ui.collectionSaveWG.Wait()

	if len(ui.dirtyCollections) != 1 {
		t.Fatalf("dirtyCollections = %d entries, want the fresh entry retained", len(ui.dirtyCollections))
	}
	if !ui.collectionFlushTimerSet {
		t.Error("a pending entry did not reschedule the flush timer")
	}
	path := filepath.Join(persist.CollectionsDir(), col.ID+".json")
	if _, err := os.Stat(path); err == nil {
		t.Error("an undebounced collection was written to disk immediately")
	}
}

func TestFlushCollectionSaves_SkipsDeletedCollection(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui

	col := colWithID("gone-col")
	ui.markCollectionDirty(col)
	ui.dirtyCollections[col.ID].last = time.Now().Add(-2 * collectionSaveDebounce)
	ui.deletedCollections = map[string]struct{}{col.ID: {}}

	ui.flushCollectionSaves()
	ui.collectionSaveWG.Wait()

	if len(ui.dirtyCollections) != 0 {
		t.Errorf("deleted collection left %d dirty entries", len(ui.dirtyCollections))
	}
	path := filepath.Join(persist.CollectionsDir(), col.ID+".json")
	if _, err := os.Stat(path); err == nil {
		t.Error("a deleted collection was resurrected on disk")
	}
}

func TestFlushCollectionSaves_SkipsEmptySnapshot(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui

	rootless := &collections.ParsedCollection{ID: "no-root", Name: "no-root"}
	ui.markCollectionDirty(rootless)
	ui.dirtyCollections[rootless.ID].last = time.Now().Add(-2 * collectionSaveDebounce)

	ui.flushCollectionSaves()
	ui.collectionSaveWG.Wait()

	if len(ui.dirtyCollections) != 0 {
		t.Errorf("dirtyCollections = %d entries, want drained", len(ui.dirtyCollections))
	}
	path := filepath.Join(persist.CollectionsDir(), rootless.ID+".json")
	if _, err := os.Stat(path); err == nil {
		t.Error("a collection with an empty snapshot produced a file")
	}
}

func TestFlushCollectionSaves_MixedDueAndPending(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui

	due := colWithID("mixed-due")
	fresh := colWithID("mixed-fresh")
	ui.markCollectionDirty(due)
	ui.markCollectionDirty(fresh)
	ui.dirtyCollections[due.ID].last = time.Now().Add(-2 * collectionSaveDebounce)

	ui.flushCollectionSaves()
	ui.collectionSaveWG.Wait()

	if _, ok := ui.dirtyCollections[due.ID]; ok {
		t.Error("due collection was not drained")
	}
	if _, ok := ui.dirtyCollections[fresh.ID]; !ok {
		t.Error("fresh collection was drained too early")
	}
	if _, err := os.Stat(filepath.Join(persist.CollectionsDir(), due.ID+".json")); err != nil {
		t.Errorf("due collection file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(persist.CollectionsDir(), fresh.ID+".json")); err == nil {
		t.Error("fresh collection was written despite the debounce")
	}
}

func TestSaveEnvironmentAsync(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui

	ui.saveEnvironmentAsync(nil)
	ui.envSaveWG.Wait()

	env := &model.ParsedEnvironment{
		ID:   "env-1",
		Name: "Staging",
		Vars: []model.EnvVar{{Key: "host", Value: "stg.example.com"}},
	}
	ui.saveEnvironmentAsync(env)
	ui.envSaveWG.Wait()

	path := filepath.Join(persist.EnvironmentsDir(), env.ID+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("environment not written to %s: %v", path, err)
	}
	if len(data) == 0 {
		t.Error("environment file is empty")
	}
}

func TestSaveEnvironmentAsync_ConcurrentWritesSettle(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui

	for i := 0; i < 8; i++ {
		env := &model.ParsedEnvironment{
			ID:   "env-multi",
			Name: "Env",
			Vars: []model.EnvVar{{Key: "n", Value: string(rune('a' + i))}},
		}
		ui.saveEnvironmentAsync(env)
	}
	ui.envSaveWG.Wait()

	if _, err := os.Stat(filepath.Join(persist.EnvironmentsDir(), "env-multi.json")); err != nil {
		t.Fatalf("environment file missing after concurrent writes: %v", err)
	}
}

func TestRenderColorPickerOverlay_ClampsIntoViewport(t *testing.T) {
	cases := []struct {
		name   string
		size   image.Point
		anchor colorpicker.Anchor
	}{
		{"top-left", image.Pt(800, 600), colorpicker.Anchor{X: 10, Y: 10}},
		{"bottom-right", image.Pt(800, 600), colorpicker.Anchor{X: 790, Y: 590}},
		{"far-off-right", image.Pt(800, 600), colorpicker.Anchor{X: 5000, Y: 20}},
		{"far-off-bottom", image.Pt(800, 600), colorpicker.Anchor{X: 20, Y: 5000}},
		{"negative", image.Pt(800, 600), colorpicker.Anchor{X: -400, Y: -400}},
		{"viewport-smaller-than-picker", image.Pt(100, 80), colorpicker.Anchor{X: 50, Y: 40}},
		{"zero-viewport", image.Pt(0, 0), colorpicker.Anchor{X: 0, Y: 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newUIRig(t, tc.size)
			p := &colorpicker.State{}
			p.Open(colorpicker.KindEnv, 0, rig.ui.Theme.Palette.ContrastBg, tc.anchor)

			rig.frame(func(gtx layout.Context) {
				rig.ui.renderColorPickerOverlay(gtx, p)
			})

			if !p.IsOpen() {
				t.Error("rendering alone closed the picker")
			}
		})
	}
}

func TestRenderColorPickerOverlay_BackdropPressOutsideCloses(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	p := &colorpicker.State{}
	p.Open(colorpicker.KindEnv, 0, rig.ui.Theme.Palette.ContrastBg, colorpicker.Anchor{X: 20, Y: 20})

	rig.frame(func(gtx layout.Context) { rig.ui.renderColorPickerOverlay(gtx, p) })

	rig.r.Queue(pointer.Event{
		Kind:     pointer.Press,
		Position: f32.Pt(700, 500),
		Buttons:  pointer.ButtonPrimary,
		Source:   pointer.Mouse,
	})
	rig.frame(func(gtx layout.Context) { rig.ui.renderColorPickerOverlay(gtx, p) })

	if p.IsOpen() {
		t.Error("a press on the backdrop outside the picker did not close it")
	}
}

func TestRenderColorPickerOverlay_PressInsidePickerKeepsOpen(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	p := &colorpicker.State{}
	p.Open(colorpicker.KindEnv, 0, rig.ui.Theme.Palette.ContrastBg, colorpicker.Anchor{X: 20, Y: 20})

	rig.frame(func(gtx layout.Context) { rig.ui.renderColorPickerOverlay(gtx, p) })

	rig.r.Queue(pointer.Event{
		Kind:     pointer.Press,
		Position: f32.Pt(40, 40),
		Buttons:  pointer.ButtonPrimary,
		Source:   pointer.Mouse,
	})
	rig.frame(func(gtx layout.Context) { rig.ui.renderColorPickerOverlay(gtx, p) })

	if !p.IsOpen() {
		t.Error("a press inside the picker body closed it")
	}
}

func TestLayoutColorPickerOverlay_UsesSettingsPicker(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	rig.ui.SettingsState = settings.NewEditor(rig.ui.Settings)
	rig.ui.SettingsState.ColorPicker.Open(
		colorpicker.KindEnv, 0, rig.ui.Theme.Palette.ContrastBg,
		colorpicker.Anchor{X: 990, Y: 690},
	)

	rig.frame(func(gtx layout.Context) { rig.ui.layoutColorPickerOverlay(gtx) })

	if !rig.ui.SettingsState.ColorPicker.IsOpen() {
		t.Error("layoutColorPickerOverlay closed the settings picker")
	}

	rig.r.Queue(pointer.Event{
		Kind:     pointer.Press,
		Position: f32.Pt(20, 20),
		Buttons:  pointer.ButtonPrimary,
		Source:   pointer.Mouse,
	})
	rig.frame(func(gtx layout.Context) { rig.ui.layoutColorPickerOverlay(gtx) })

	if rig.ui.SettingsState.ColorPicker.IsOpen() {
		t.Error("backdrop press did not close the settings picker")
	}
}

func TestFlowHost_EnvOptionsAndVars(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	ui := rig.ui
	ui.Environments = []*environments.EnvironmentUI{
		{Data: &model.ParsedEnvironment{ID: "e1", Name: "Dev", Vars: []model.EnvVar{
			{Key: "host", Value: "dev.example.com"},
			{Key: "blank", Value: ""},
		}}},
		{Data: &model.ParsedEnvironment{ID: "e2", Name: "Prod", Vars: []model.EnvVar{
			{Key: "host", Value: "prod.example.com"},
		}}},
		nil,
		{Data: nil},
	}
	ui.activeEnvVars = map[string]string{"host": "active.example.com"}

	h := ui.flowHost()

	opts := h.EnvOptions()
	if len(opts) != 3 {
		t.Fatalf("EnvOptions len = %d, want 3 (active + 2 named)", len(opts))
	}
	if opts[0].ID != "" || opts[0].Name != "Active environment" {
		t.Errorf("first option = %+v, want the active-environment sentinel", opts[0])
	}
	if opts[1].ID != "e1" || opts[2].ID != "e2" {
		t.Errorf("named options = %v, want e1 then e2", []string{opts[1].ID, opts[2].ID})
	}

	if got := h.EnvVars(""); got["host"] != "active.example.com" {
		t.Errorf(`EnvVars("")["host"] = %q, want the active snapshot`, got["host"])
	}
	e1 := h.EnvVars("e1")
	if e1["host"] != "dev.example.com" {
		t.Errorf(`EnvVars("e1")["host"] = %q, want dev.example.com`, e1["host"])
	}
	if _, ok := e1["blank"]; ok {
		t.Error("EnvVars included an empty-valued variable")
	}
	if got := h.EnvVars("missing"); got != nil {
		t.Errorf("EnvVars(unknown) = %v, want nil", got)
	}
}

func TestFlowHost_ExternalDragGating(t *testing.T) {
	cases := []struct {
		name      string
		section   string
		active    bool
		node      *collections.CollectionNode
		wantDrag  bool
		wantLabel string
	}{
		{"armed", "flows", true, &collections.CollectionNode{Name: "req-a"}, true, "req-a"},
		{"wrong section", "requests", true, &collections.CollectionNode{Name: "req-a"}, false, ""},
		{"not dragging", "flows", false, &collections.CollectionNode{Name: "req-a"}, false, ""},
		{"no node", "flows", true, nil, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1200, 800))
			ui := rig.ui
			ui.SidebarSection = tc.section
			ui.DragNodeActive = tc.active
			ui.DraggedNode = tc.node
			ui.DragNodeWinPos = f32.Pt(11, 22)

			h := ui.flowHost()
			if h.ExternalDrag != tc.wantDrag {
				t.Errorf("ExternalDrag = %v, want %v", h.ExternalDrag, tc.wantDrag)
			}
			if h.ExternalDragLabel != tc.wantLabel {
				t.Errorf("ExternalDragLabel = %q, want %q", h.ExternalDragLabel, tc.wantLabel)
			}
			if h.ExternalDragPos != ui.DragNodeWinPos {
				t.Errorf("ExternalDragPos = %v, want %v", h.ExternalDragPos, ui.DragNodeWinPos)
			}
		})
	}
}

func TestLayoutFlowSection_CreatesEditorLazily(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	ui := rig.ui
	ui.SidebarSection = "flows"

	if ui.Flow != nil {
		t.Fatal("precondition: Flow must start nil")
	}
	rig.frame(func(gtx layout.Context) { ui.layoutFlowSection(gtx) })

	if ui.Flow == nil {
		t.Fatal("layoutFlowSection did not create the flow editor")
	}
	created := ui.Flow
	rig.frame(func(gtx layout.Context) { ui.layoutFlowSection(gtx) })
	if ui.Flow != created {
		t.Error("layoutFlowSection replaced the existing editor on a second frame")
	}
}

func TestDropNodeOnFlowCanvas_Guards(t *testing.T) {
	req := &collections.CollectionNode{
		Name:    "get-user",
		Request: &model.ParsedRequest{Name: "get-user"},
	}
	cases := []struct {
		name        string
		section     string
		makeEditor  bool
		editingEnv  bool
		settingsOpn bool
	}{
		{"wrong section", "requests", true, false, false},
		{"no editor", "flows", false, false, false},
		{"editing env", "flows", true, true, false},
		{"settings open", "flows", true, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1200, 800))
			ui := rig.ui
			ui.SidebarSection = "flows"
			if tc.makeEditor {
				rig.frame(func(gtx layout.Context) { ui.layoutFlowSection(gtx) })
			}
			ui.SidebarSection = tc.section
			if tc.editingEnv {
				ui.EditingEnv = &environments.EnvironmentUI{}
			}
			ui.SettingsOpen = tc.settingsOpn
			ui.DragNodeWinPos = f32.Pt(float32(rig.sz.X)/2, float32(rig.sz.Y)/2)

			if ui.dropNodeOnFlowCanvas(req) {
				t.Error("dropNodeOnFlowCanvas accepted a drop that should have been rejected")
			}
		})
	}
}

func TestDropNodeOnFlowCanvas_NilNode(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	ui := rig.ui
	ui.SidebarSection = "flows"
	rig.frame(func(gtx layout.Context) { ui.layoutFlowSection(gtx) })

	if ui.dropNodeOnFlowCanvas(nil) {
		t.Error("dropNodeOnFlowCanvas accepted a nil node")
	}
}

func TestDropNodeOnFlowCanvas_AddsRequestNode(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	ui := rig.ui
	ui.SidebarSection = "flows"
	rig.frame(func(gtx layout.Context) { ui.layoutFlowSection(gtx) })
	rig.frame(func(gtx layout.Context) { ui.layoutFlowSection(gtx) })

	before := len(ui.Flow.Scenario.Nodes)
	ui.DragNodeWinPos = f32.Pt(float32(rig.sz.X)/2, float32(rig.sz.Y)/2)
	req := &collections.CollectionNode{
		Name:    "get-user",
		Request: &model.ParsedRequest{Name: "get-user", URL: "https://example.com/u"},
	}

	if !ui.dropNodeOnFlowCanvas(req) {
		t.Fatal("dropping a request onto the laid-out canvas was rejected")
	}
	if got := len(ui.Flow.Scenario.Nodes); got != before+1 {
		t.Errorf("node count = %d, want %d", got, before+1)
	}
}

func TestDropNodeOnFlowCanvas_OutsideCanvasRejected(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	ui := rig.ui
	ui.SidebarSection = "flows"
	rig.frame(func(gtx layout.Context) { ui.layoutFlowSection(gtx) })
	rig.frame(func(gtx layout.Context) { ui.layoutFlowSection(gtx) })

	before := len(ui.Flow.Scenario.Nodes)
	ui.DragNodeWinPos = f32.Pt(-500, -500)
	req := &collections.CollectionNode{
		Name:    "get-user",
		Request: &model.ParsedRequest{Name: "get-user"},
	}

	if ui.dropNodeOnFlowCanvas(req) {
		t.Error("a drop far outside the canvas was accepted")
	}
	if got := len(ui.Flow.Scenario.Nodes); got != before {
		t.Errorf("node count changed to %d after a rejected drop, want %d", got, before)
	}
}

func TestHideSidebarHook(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui

	ui.Settings.HideSidebar = false
	if ui.hideSidebar() {
		t.Error("HideSidebar() = true with the setting off")
	}
	ui.Settings.HideSidebar = true
	if !ui.hideSidebar() {
		t.Error("HideSidebar() = false with the setting on")
	}
	if ui.hideSidebar() != ui.hideSidebar() {
		t.Error("HideSidebar hook disagrees with hideSidebar")
	}
}

func reqNode(name string, depth int) *collections.CollectionNode {
	return &collections.CollectionNode{
		Name:    name,
		Depth:   depth,
		Request: &model.ParsedRequest{Name: name},
	}
}

func colWithTree(id string, root *collections.CollectionNode) *collections.CollectionUI {
	pc := &collections.ParsedCollection{ID: id, Name: id, Root: root}
	var mark func(n *collections.CollectionNode)
	mark = func(n *collections.CollectionNode) {
		n.Collection = pc
		for _, c := range n.Children {
			c.Parent = n
			mark(c)
		}
	}
	mark(root)
	return &collections.CollectionUI{Data: pc}
}

func TestRelinkTabs_ResolvesPendingNode(t *testing.T) {
	leaf := reqNode("get-user", 1)
	root := node("root", true, true, 0, leaf)
	col := colWithTree("c1", root)

	tab := workspace.NewRequestTab("t")
	tab.PendingColID = "c1"
	tab.PendingNodePath = []int{0}

	ui := &AppUI{}
	ui.Collections = []*collections.CollectionUI{col}
	ui.Tabs = []*workspace.RequestTab{tab}
	ui.relinkTabs()

	if tab.LinkedNode != leaf {
		t.Fatalf("LinkedNode = %v, want the leaf node", tab.LinkedNode)
	}
	if tab.PendingColID != "" {
		t.Errorf("PendingColID = %q, want cleared", tab.PendingColID)
	}
	if tab.PendingNodePath != nil {
		t.Errorf("PendingNodePath = %v, want nil", tab.PendingNodePath)
	}
}

func TestRelinkTabs_LeavesUnresolvable(t *testing.T) {
	cases := []struct {
		name    string
		colID   string
		path    []int
		wantCol string
	}{
		{"unknown collection", "nope", []int{0}, "nope"},
		{"path out of range", "c1", []int{5}, "c1"},
		{"path into missing child", "c1", []int{0, 3}, "c1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := node("root", true, true, 0, reqNode("get-user", 1))
			col := colWithTree("c1", root)

			tab := workspace.NewRequestTab("t")
			tab.PendingColID = c.colID
			tab.PendingNodePath = c.path

			ui := &AppUI{}
			ui.Collections = []*collections.CollectionUI{col}
			ui.Tabs = []*workspace.RequestTab{tab}
			ui.relinkTabs()

			if tab.LinkedNode != nil {
				t.Error("LinkedNode was set from an unresolvable path")
			}
			if tab.PendingColID != c.wantCol {
				t.Errorf("PendingColID = %q, want %q retained for a later retry", tab.PendingColID, c.wantCol)
			}
		})
	}
}

func TestRelinkTabs_SkipsFolderNodes(t *testing.T) {
	folder := node("fld", true, false, 1)
	root := node("root", true, true, 0, folder)
	col := colWithTree("c1", root)

	tab := workspace.NewRequestTab("t")
	tab.PendingColID = "c1"
	tab.PendingNodePath = []int{0}

	ui := &AppUI{}
	ui.Collections = []*collections.CollectionUI{col}
	ui.Tabs = []*workspace.RequestTab{tab}
	ui.relinkTabs()

	if tab.LinkedNode != nil {
		t.Error("a folder node (no Request) was linked to a request tab")
	}
}

func TestRelinkTabs_IgnoresAlreadyLinkedAndUnpending(t *testing.T) {
	leaf := reqNode("a", 1)
	other := reqNode("b", 1)
	root := node("root", true, true, 0, leaf, other)
	col := colWithTree("c1", root)

	linked := workspace.NewRequestTab("linked")
	linked.LinkedNode = other
	linked.PendingColID = "c1"
	linked.PendingNodePath = []int{0}

	plain := workspace.NewRequestTab("plain")

	ui := &AppUI{}
	ui.Collections = []*collections.CollectionUI{col}
	ui.Tabs = []*workspace.RequestTab{linked, plain}
	ui.relinkTabs()

	if linked.LinkedNode != other {
		t.Error("relinkTabs overwrote an already-linked tab")
	}
	if plain.LinkedNode != nil {
		t.Error("relinkTabs linked a tab with no pending reference")
	}
}

func TestRevealLinkedNode_ExpandsAncestors(t *testing.T) {
	leaf := reqNode("deep", 2)
	folder := node("fld", true, false, 1, leaf)
	root := node("root", true, false, 0, folder)
	col := colWithTree("c1", root)

	tab := workspace.NewRequestTab("t")
	tab.LinkedNode = leaf

	ui := &AppUI{}
	ui.Collections = []*collections.CollectionUI{col}
	ui.Tabs = []*workspace.RequestTab{tab}
	ui.revealLinkedNode(tab)

	if !folder.Expanded {
		t.Error("parent folder was not expanded")
	}
	if !root.Expanded {
		t.Error("root was not expanded")
	}
	if len(ui.VisibleCols) == 0 {
		t.Error("visible collections were not rebuilt after expanding")
	}
}

func TestRevealLinkedNode_NoopCases(t *testing.T) {
	ui := &AppUI{}
	ui.revealLinkedNode(nil)

	tab := workspace.NewRequestTab("t")
	ui.revealLinkedNode(tab)

	orphan := reqNode("orphan", 1)
	tab.LinkedNode = orphan
	ui.revealLinkedNode(tab)

	if len(ui.VisibleCols) != 0 {
		t.Error("revealLinkedNode rebuilt visible list for an unreachable node")
	}
}

func node(name string, folder, expanded bool, depth int, children ...*collections.CollectionNode) *collections.CollectionNode {
	n := &collections.CollectionNode{
		Name:     name,
		IsFolder: folder,
		Expanded: expanded,
		Depth:    depth,
		Children: children,
	}
	for _, c := range children {
		c.Parent = n
	}
	return n
}

func visibleNames(ui *AppUI) []string {
	out := make([]string, 0, len(ui.VisibleCols))
	for _, n := range ui.VisibleCols {
		out = append(out, n.Name)
	}
	return out
}

func eqNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestUpdateVisibleCols(t *testing.T) {
	cases := []struct {
		name string
		root *collections.CollectionNode
		want []string
	}{
		{
			"collapsed root hides children",
			node("root", true, false, 0, node("a", false, false, 1)),
			[]string{"root"},
		},
		{
			"expanded root shows children",
			node("root", true, true, 0, node("a", false, false, 1), node("b", false, false, 1)),
			[]string{"root", "a", "b"},
		},
		{
			"collapsed folder hides its subtree",
			node("root", true, true, 0,
				node("fld", true, false, 1, node("deep", false, false, 2))),
			[]string{"root", "fld"},
		},
		{
			"expanded folder shows subtree",
			node("root", true, true, 0,
				node("fld", true, true, 1, node("deep", false, false, 2))),
			[]string{"root", "fld", "deep"},
		},
		{
			"expanded request leaf does not recurse",
			node("root", true, true, 0,
				node("req", false, true, 1, node("hidden", false, false, 2))),
			[]string{"root", "req"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ui := &AppUI{}
			ui.Collections = []*collections.CollectionUI{
				{Data: &collections.ParsedCollection{ID: "c1", Root: c.root}},
			}
			ui.updateVisibleCols()
			if got := visibleNames(ui); !eqNames(got, c.want) {
				t.Errorf("visible = %v, want %v", got, c.want)
			}
		})
	}
}

func TestUpdateVisibleCols_MultipleCollections(t *testing.T) {
	ui := &AppUI{}
	ui.Collections = []*collections.CollectionUI{
		{Data: &collections.ParsedCollection{ID: "c1", Root: node("r1", true, true, 0, node("a", false, false, 1))}},
		{Data: &collections.ParsedCollection{ID: "c2", Root: node("r2", true, false, 0, node("b", false, false, 1))}},
	}
	ui.updateVisibleCols()
	want := []string{"r1", "a", "r2"}
	if got := visibleNames(ui); !eqNames(got, want) {
		t.Errorf("visible = %v, want %v", got, want)
	}
}

func TestUpdateVisibleCols_RepeatedCallsStable(t *testing.T) {
	ui := &AppUI{}
	ui.Collections = []*collections.CollectionUI{
		{Data: &collections.ParsedCollection{ID: "c1", Root: node("root", true, true, 0,
			node("a", false, false, 1), node("b", false, false, 1))}},
	}
	ui.updateVisibleCols()
	first := visibleNames(ui)
	ui.updateVisibleCols()
	ui.updateVisibleCols()
	if got := visibleNames(ui); !eqNames(got, first) {
		t.Errorf("visible drifted across calls: %v then %v", first, got)
	}
}

func TestUpdateVisibleCols_ShrinkAfterCollapse(t *testing.T) {
	root := node("root", true, true, 0, node("a", false, false, 1), node("b", false, false, 1))
	ui := &AppUI{}
	ui.Collections = []*collections.CollectionUI{
		{Data: &collections.ParsedCollection{ID: "c1", Root: root}},
	}
	ui.updateVisibleCols()
	if len(ui.VisibleCols) != 3 {
		t.Fatalf("len(VisibleCols) = %d, want 3", len(ui.VisibleCols))
	}
	root.Expanded = false
	ui.updateVisibleCols()
	if got := visibleNames(ui); !eqNames(got, []string{"root"}) {
		t.Errorf("visible = %v, want [root]", got)
	}
	for _, n := range ui.VisibleCols {
		if n == nil {
			t.Error("VisibleCols contains nil after shrink")
		}
	}
}

func envUI(id string, vars ...model.EnvVar) *environments.EnvironmentUI {
	return &environments.EnvironmentUI{Data: &model.ParsedEnvironment{ID: id, Name: id, Vars: vars}}
}

func TestRefreshActiveEnv(t *testing.T) {
	ui := &AppUI{}
	ui.Environments = []*environments.EnvironmentUI{
		envUI("e1", model.EnvVar{Key: "host", Value: "a.test"}, model.EnvVar{Key: "empty", Value: ""}),
		envUI("e2", model.EnvVar{Key: "host", Value: "b.test"}),
	}
	ui.ActiveEnvID = "e1"

	ui.refreshActiveEnv()
	if ui.activeEnvVars != nil {
		t.Fatal("refreshActiveEnv ran while not dirty")
	}

	ui.activeEnvDirty = true
	ui.refreshActiveEnv()
	if ui.activeEnvVars["host"] != "a.test" {
		t.Errorf("host = %q, want a.test", ui.activeEnvVars["host"])
	}
	if _, ok := ui.activeEnvVars["empty"]; ok {
		t.Error("empty-valued var was included in active env vars")
	}
	if ui.activeEnvDirty {
		t.Error("refreshActiveEnv left dirty flag set")
	}

	ui.ActiveEnvID = "e2"
	ui.activeEnvDirty = true
	ui.refreshActiveEnv()
	if ui.activeEnvVars["host"] != "b.test" {
		t.Errorf("host = %q, want b.test", ui.activeEnvVars["host"])
	}

	ui.ActiveEnvID = "missing"
	ui.activeEnvDirty = true
	ui.refreshActiveEnv()
	if ui.activeEnvVars != nil {
		t.Errorf("activeEnvVars = %v, want nil for unknown env", ui.activeEnvVars)
	}
}

func TestActiveEnvVarsSkipDisabled(t *testing.T) {
	src := `{"name":"Demo","values":[
		{"key":"base","value":"https://dev.example.com","enabled":true},
		{"key":"base","value":"https://prod.example.com","enabled":false},
		{"key":"token","value":"secret-test","enabled":false},
		{"key":"legacy","value":"old","disabled":true}
	]}`
	env, err := environments.ParseEnvironment(strings.NewReader(src), "e1")
	if err != nil {
		t.Fatalf("ParseEnvironment: %v", err)
	}
	ui := &AppUI{}
	ui.Environments = []*environments.EnvironmentUI{{Data: env}}
	ui.ActiveEnvID = "e1"
	ui.activeEnvDirty = true
	ui.refreshActiveEnv()
	if got := ui.activeEnvVars["base"]; got != "https://dev.example.com" {
		t.Errorf("base = %q, the disabled duplicate must not override the enabled value", got)
	}
	if v, ok := ui.activeEnvVars["token"]; ok {
		t.Errorf("disabled token is substituted as %q", v)
	}
	if v, ok := ui.activeEnvVars["legacy"]; ok {
		t.Errorf("legacy disabled var is substituted as %q", v)
	}

	host := ui.flowHost()
	byID := host.EnvVars("e1")
	if got := byID["base"]; got != "https://dev.example.com" {
		t.Errorf("flow env base = %q, the disabled duplicate must not override the enabled value", got)
	}
	if v, ok := byID["token"]; ok {
		t.Errorf("flow env substitutes the disabled token as %q", v)
	}
}

func TestActiveEnvSnapshot(t *testing.T) {
	ui := &AppUI{}
	if ui.activeEnvSnapshot() != nil {
		t.Error("snapshot of nil vars should be nil")
	}

	ui.activeEnvVars = map[string]string{"a": "1", "b": "2"}
	snap := ui.activeEnvSnapshot()
	if len(snap) != 2 || snap["a"] != "1" || snap["b"] != "2" {
		t.Fatalf("snapshot = %v, want {a:1 b:2}", snap)
	}

	snap["a"] = "mutated"
	delete(snap, "b")
	if ui.activeEnvVars["a"] != "1" || ui.activeEnvVars["b"] != "2" {
		t.Errorf("mutating snapshot changed source: %v", ui.activeEnvVars)
	}
}

func TestSetSidebarSection_HARHidesAndRestores(t *testing.T) {
	ui := &AppUI{}
	ui.SidebarSection = "requests"
	ui.Settings.HideSidebar = false

	ui.SetSidebarSection("har")
	if !ui.hideSidebar() {
		t.Error("entering har did not hide sidebar")
	}
	if ui.Settings.HideSidebar {
		t.Error("the har view must not overwrite the user's Hide sidebar preference")
	}
	if ui.SidebarSection != "har" {
		t.Errorf("SidebarSection = %q, want har", ui.SidebarSection)
	}

	ui.SetSidebarSection("requests")
	if ui.hideSidebar() {
		t.Error("leaving har did not restore sidebar visibility")
	}
}

func TestSetSidebarSection_PreservesHiddenPreference(t *testing.T) {
	ui := &AppUI{}
	ui.SidebarSection = "requests"
	ui.Settings.HideSidebar = true

	ui.SetSidebarSection("har")
	if !ui.hideSidebar() {
		t.Error("har should keep sidebar hidden")
	}
	ui.SetSidebarSection("requests")
	if !ui.hideSidebar() || !ui.Settings.HideSidebar {
		t.Error("the hidden preference was lost after visiting har")
	}
}

func TestHideSidebarSettingEditableWhileHARIsShown(t *testing.T) {
	ui := &AppUI{}
	ui.SidebarSection = "requests"
	ui.Settings.HideSidebar = false
	ui.SetSidebarSection("har")
	ui.Settings.HideSidebar = true
	ui.SetSidebarSection("requests")
	if !ui.Settings.HideSidebar {
		t.Error("a Hide sidebar change made while the har view was open was discarded")
	}
}

func TestSetSidebarSection_ReentryDoesNotClobberSaved(t *testing.T) {
	ui := &AppUI{}
	ui.SidebarSection = "requests"
	ui.Settings.HideSidebar = false

	ui.SetSidebarSection("har")
	ui.SetSidebarSection("har")
	ui.SetSidebarSection("requests")
	if ui.Settings.HideSidebar {
		t.Error("re-entering har clobbered the saved sidebar preference")
	}
}

func TestSetSidebarSection_NonHARTransitions(t *testing.T) {
	ui := &AppUI{}
	ui.SidebarSection = "requests"
	ui.Settings.HideSidebar = false
	ui.SetSidebarSection("flows")
	if ui.Settings.HideSidebar {
		t.Error("non-har transition should not hide sidebar")
	}
	if ui.hideSidebar() {
		t.Error("hideSidebar() disagrees with Settings.HideSidebar")
	}
}

func TestWindowPosSnapshotRoundTrip(t *testing.T) {
	ui := &AppUI{}
	if got := ui.buildStateSnapshot(); got.WindowXPx != nil || got.WindowYPx != nil {
		t.Fatalf("no position seen yet: must not persist one (%v,%v)", got.WindowXPx, got.WindowYPx)
	}

	ui.winXPx, ui.winYPx, ui.winPosSet = -1720, 0, true
	state := ui.buildStateSnapshot()
	if state.WindowXPx == nil || state.WindowYPx == nil {
		t.Fatalf("position not persisted: %+v", state)
	}
	if *state.WindowXPx != -1720 || *state.WindowYPx != 0 {
		t.Errorf("got %d,%d want -1720,0", *state.WindowXPx, *state.WindowYPx)
	}

	loaded := &AppUI{}
	loaded.applyWindowState(state)
	if !loaded.winPosSet || loaded.winXPx != -1720 || loaded.winYPx != 0 {
		t.Errorf("position not restored: set=%v %d,%d", loaded.winPosSet, loaded.winXPx, loaded.winYPx)
	}

	missing := &AppUI{}
	missing.applyWindowState(persist.AppState{WindowXPx: intPtrTest(10)})
	if missing.winPosSet {
		t.Errorf("a half-written position must be ignored")
	}
}

func intPtrTest(i int) *int { return &i }

func TestRestoreWindowPosWithoutHandle(t *testing.T) {
	ui := &AppUI{winPosSet: true, winXPx: 100, winYPx: 100}
	if ui.restoreWindowPos() {
		t.Errorf("restore must fail without a native window handle so the caller falls back to centering")
	}
}

func padZero(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}

func intsText(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = strconv.Itoa(n)
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func waitBackgroundSaves(ui *AppUI) {
	ui.stateSaveWG.Wait()
	ui.collectionSaveWG.Wait()
	ui.envSaveWG.Wait()
}

func TestFlushSaves(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.saveNeeded = true
	ui.flushSaveState()
	waitBackgroundSaves(ui)

	col := &collections.ParsedCollection{ID: "c1", Root: &collections.CollectionNode{}}
	ui.markCollectionDirty(col)
	ui.flushCollectionSavesSync()
	if len(ui.dirtyCollections) != 0 {
		t.Errorf("dirty collections not cleared")
	}
}

func TestAppUI_AllLayoutPaths(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Constraints: layout.Exact(image.Pt(1024, 768)),
	}

	ui.TabBar.TabCtxMenuOpen = true
	ui.VarPopup.Open = true
	ui.activeEnvDirty = true
	ui.saveNeeded = true

	ui.layoutApp(gtx)
	ui.layoutContent(gtx)

	oldHover := widgets.GlobalVarHover
	t.Cleanup(func() { widgets.GlobalVarHover = oldHover })
	widgets.GlobalVarHover = &widgets.VarHoverState{Name: "k", Pos: f32.Pt(10, 10)}
	ui.layoutApp(gtx)

	ui.VarPopup.Name = "k"
	ui.activeEnvVars = map[string]string{"k": "v"}
	ui.layoutApp(gtx)
}

func savedTab(t *testing.T, ui *AppUI) persist.TabState {
	t.Helper()
	if !ui.saveNeeded {
		t.Fatal("toggling a pane did not schedule a state save")
	}
	ui.saveStateSync()
	waitBackgroundSaves(ui)
	state := persist.Load()
	if len(state.Tabs) != 1 {
		t.Fatalf("persisted tabs = %d, want 1", len(state.Tabs))
	}
	return state.Tabs[0]
}

func TestHTTPPaneCollapsePersistsInBothLayouts(t *testing.T) {
	for _, lm := range []struct {
		name string
		mode int
	}{
		{"vertical", workspace.LayoutModeVert},
		{"horizontal", workspace.LayoutModeHoriz},
	} {
		t.Run(lm.name, func(t *testing.T) {
			rig := newAppSliderRig(t)
			tab := rig.ui.Tabs[0]
			tab.LayoutMode = lm.mode
			for i := 0; i < 4; i++ {
				rig.frame()
			}
			rig.ui.saveNeeded = false

			tab.ReqCollapseBtn.Click()
			tab.RespCollapseBtn.Click()
			tab.ViewGeneratedBtn.Click()
			for i := 0; i < 3; i++ {
				rig.frame()
			}
			if !tab.ReqBodyCollapsed || !tab.RespBodyCollapsed || tab.HeadersExpanded {
				t.Fatalf("panes did not collapse: req=%v resp=%v headersExpanded=%v",
					tab.ReqBodyCollapsed, tab.RespBodyCollapsed, tab.HeadersExpanded)
			}

			ts := savedTab(t, rig.ui)
			if !ts.ReqCollapsed || !ts.RespCollapsed || ts.HeadersExpanded {
				t.Fatalf("saved state lost the collapse flags: req=%v resp=%v headers=%v",
					ts.ReqCollapsed, ts.RespCollapsed, ts.HeadersExpanded)
			}

			restored := workspace.TabFromState(ts)
			if !restored.ReqBodyCollapsed || !restored.RespBodyCollapsed || restored.HeadersExpanded {
				t.Fatalf("restart reopened the panes: req=%v resp=%v headers=%v",
					restored.ReqBodyCollapsed, restored.RespBodyCollapsed, restored.HeadersExpanded)
			}

			rig.ui.saveNeeded = false
			tab.ReqCollapseBtn.Click()
			for i := 0; i < 3; i++ {
				rig.frame()
			}
			if tab.ReqBodyCollapsed {
				t.Fatal("second click must expand the request pane again")
			}
			if ts := savedTab(t, rig.ui); ts.ReqCollapsed {
				t.Error("expanding the request pane was not persisted")
			}
		})
	}
}

func TestWSPaneCollapsePersists(t *testing.T) {
	rig := newAppSliderRig(t)
	tab := rig.ui.Tabs[0]
	tab.Method = workspace.MethodWS
	tab.URLInput.SetText("wss://echo.test/ws")
	tab.EnsureWS()
	for i := 0; i < 4; i++ {
		rig.frame()
	}
	rig.ui.saveNeeded = false

	tab.WS.ComposeCollapseBtn.Click()
	tab.WS.MessagesCollapseBtn.Click()
	tab.WS.HeadersCollapseBtn.Click()
	tab.WS.OptionsBtn.Click()
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	s := tab.WS
	if !s.ComposeCollapsed || !s.MessagesCollapsed || !s.HeadersCollapsed || !s.OptionsExpanded {
		t.Fatalf("ws panes did not toggle: compose=%v messages=%v headers=%v options=%v",
			s.ComposeCollapsed, s.MessagesCollapsed, s.HeadersCollapsed, s.OptionsExpanded)
	}

	ts := savedTab(t, rig.ui)
	if ts.WS == nil {
		t.Fatal("ws state not persisted")
	}
	if !ts.WS.ComposeCollapsed || !ts.WS.MessagesCollapsed || !ts.WS.HeadersCollapsed || !ts.WS.OptionsExpanded {
		t.Fatalf("saved ws state lost the collapse flags: %+v", ts.WS)
	}

	restored := workspace.TabFromState(ts).WS
	if restored == nil {
		t.Fatal("ws session not restored")
	}
	if !restored.ComposeCollapsed || !restored.MessagesCollapsed || !restored.HeadersCollapsed || !restored.OptionsExpanded {
		t.Errorf("restart reopened the ws panes: %+v", restored)
	}
}

func TestActiveEnvSnapshotOfNewApp(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	if snap := ui.activeEnvSnapshot(); snap != nil {
		t.Errorf("expected nil snapshot when activeEnvVars nil")
	}
	ui.activeEnvVars = map[string]string{"k": "v", "x": "y"}
	snap := ui.activeEnvSnapshot()
	if len(snap) != 2 || snap["k"] != "v" || snap["x"] != "y" {
		t.Errorf("snapshot mismatch: %v", snap)
	}

	snap["k"] = "MUT"
	if ui.activeEnvVars["k"] != "v" {
		t.Errorf("snapshot should be independent copy")
	}
}

func TestRefreshActiveEnv_EmptyValuesAndMissingEnv(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	env := &model.ParsedEnvironment{
		ID:   "e1",
		Name: "E1",
		Vars: []model.EnvVar{
			{Key: "ok", Value: "v"},
			{Key: "also", Value: "v2"},
			{Key: "empty", Value: ""},
		},
	}
	ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: env})
	ui.ActiveEnvID = "e1"
	ui.activeEnvDirty = true
	ui.refreshActiveEnv()
	if _, ok := ui.activeEnvVars["ok"]; !ok {
		t.Errorf("var with value missing")
	}
	if _, ok := ui.activeEnvVars["also"]; !ok {
		t.Errorf("var with value missing")
	}
	if _, ok := ui.activeEnvVars["empty"]; ok {
		t.Errorf("empty-value var should be excluded")
	}

	ui.activeEnvVars = map[string]string{"sentinel": "1"}
	ui.activeEnvDirty = false
	ui.refreshActiveEnv()
	if ui.activeEnvVars["sentinel"] != "1" {
		t.Errorf("expected no-op when not dirty")
	}

	ui.ActiveEnvID = "missing"
	ui.activeEnvDirty = true
	ui.refreshActiveEnv()
	if ui.activeEnvVars != nil {
		t.Errorf("expected nil when no matching env")
	}
}

func TestNewVariableResolvesAfterEditorCommit(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	env := &model.ParsedEnvironment{ID: "e1", Name: "E1"}
	envUI := &environments.EnvironmentUI{Data: env}
	envUI.InitEditor()
	ui.Environments = append(ui.Environments, envUI)
	ui.EditingEnv = envUI
	ui.ActiveEnvID = "e1"

	envUI.Rows = append(envUI.Rows, &environments.EnvVarRow{})
	envUI.Rows[0].KeyEditor.SetText("base")
	envUI.Rows[0].ValEditor.SetText("http://api")

	ui.commitEditingEnv()
	ui.refreshActiveEnv()

	if got := ui.activeEnvVars["base"]; got != "http://api" {
		t.Fatalf("a freshly added {{base}} must resolve to its value; got %q", got)
	}
}

func findGtx(r *input.Router) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1200, 800)),
		Source:      r.Source(),
	}
}

func findRig(t *testing.T) (*AppUI, *workspace.RequestTab) {
	t.Helper()
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	if len(ui.Tabs) == 0 {
		t.Fatal("expected a request tab to exist")
	}
	tab := ui.Tabs[ui.ActiveIdx]
	tab.RespEditor.SetText(`{"name":"value"}`)
	return ui, tab
}

func TestFindShortcut_InertInSectionsWithoutText(t *testing.T) {
	for _, section := range []string{"mitm", "netlimit", "flows"} {
		t.Run(section, func(t *testing.T) {
			ui, tab := findRig(t)
			ui.SidebarSection = section

			var r input.Router
			ui.findShortcut(findGtx(&r))

			if tab.RespSearch.Open || tab.ReqSearch.Open {
				t.Errorf("Ctrl+F in the %s section opened a search on the hidden request tab", section)
			}
		})
	}
}

func TestFindShortcut_OpensInTheWorkspace(t *testing.T) {
	ui, tab := findRig(t)
	ui.SidebarSection = "requests"

	var r input.Router
	ui.findShortcut(findGtx(&r))

	if !tab.RespSearch.Open {
		t.Error("Ctrl+F in the workspace must open the response search")
	}
}

func TestFindShortcut_GoesToTheHARViewer(t *testing.T) {
	ui, tab := findRig(t)
	ui.SidebarSection = "har"

	var r input.Router
	ui.findShortcut(findGtx(&r))

	if tab.RespSearch.Open || tab.ReqSearch.Open {
		t.Error("Ctrl+F in the HAR section must not reach the request tab")
	}
}

func TestHARSection_RoutingThroughLayoutApp(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harDropDoc), "capture.har", nil)

	var r input.Router
	sz := image.Pt(1200, 700)
	for i := 0; i < 2; i++ {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
			Source:      r.Source(),
			Now:         time.Unix(1700000000, 0),
		}
		ui.layoutApp(gtx)
		r.Frame(gtx.Ops)
	}
}

type scriptDragRig struct {
	t  *testing.T
	ui *AppUI
	r  input.Router
	sz image.Point
}

func newScriptDragRig(t *testing.T, names ...string) *scriptDragRig {
	t.Helper()
	setupTestConfigDir(t)
	dir := persist.FlowsDir()
	for i, name := range names {
		data := "{\"id\":\"s" + strconv.Itoa(i+1) + "\",\"name\":" + strconv.Quote(name) + ",\"nodes\":[]}"
		if err := os.WriteFile(filepath.Join(dir, "s"+strconv.Itoa(i+1)+".json"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ScriptsExpanded = true
	rig := &scriptDragRig{t: t, ui: ui, sz: image.Pt(900, 600)}
	rig.frames(3)
	return rig
}

func (rig *scriptDragRig) frame(events ...pointer.Event) *op.Ops {
	ops := new(op.Ops)
	for _, e := range events {
		rig.r.Queue(e)
	}
	rig.ui.layoutApp(layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.sz),
		Now:         time.Unix(1700000000, 0),
		Source:      rig.r.Source(),
	})
	rig.r.Frame(ops)
	return ops
}

func (rig *scriptDragRig) frames(n int) {
	for i := 0; i < n; i++ {
		rig.frame()
	}
}

func (rig *scriptDragRig) rowY(idx int) float32 {
	h := rig.ui.scriptRowH
	if h <= 0 {
		rig.t.Fatal("script row height must be measured before driving the drag")
	}
	titleBarH := 30
	return float32(titleBarH + rig.ui.scriptsDivY + 1 + 26 + idx*h + h/2)
}

func (rig *scriptDragRig) rowIDs() []string {
	var out []string
	for _, r := range rig.ui.ScriptRows {
		out = append(out, r.ID)
	}
	return out
}

func pressAt(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)}
}

func dragTo(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)}
}

func release(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(x, y)}
}

func TestScriptDragReordersAndPersists(t *testing.T) {
	rig := newScriptDragRig(t, "One", "Two", "Three")
	before := rig.rowIDs()
	if len(before) != 3 {
		t.Fatalf("expected 3 script rows, got %v", before)
	}
	first := before[0]
	h := float32(rig.ui.scriptRowH)
	x := float32(100)
	y := rig.rowY(0)

	rig.frame(pressAt(x, y))
	rig.frame(dragTo(x, y+10))
	rig.frame(dragTo(x, y+10+2*h))
	rig.frame(release(x, y+10+2*h))
	rig.frames(2)

	after := rig.rowIDs()
	if after[2] != first || after[0] == first {
		t.Fatalf("dragging the first row two rows down should make it last: before %v after %v", before, after)
	}
	var stored []string
	for _, inf := range flow.ListScenarios() {
		stored = append(stored, inf.ID)
	}
	if "["+strings.Join(stored, " ")+"]" != "["+strings.Join(after, " ")+"]" {
		t.Fatalf("persisted order %v must match the sidebar order %v", stored, after)
	}

	if err := flow.RenameScenario(after[1], "Renamed"); err != nil {
		t.Fatal(err)
	}
	rig.frames(2)
	if got := rig.rowIDs(); "["+strings.Join(got, " ")+"]" != "["+strings.Join(after, " ")+"]" {
		t.Errorf("renaming (which rewrites the file) must not move the row: %v, want %v", got, after)
	}
}

func TestStickyNonFirstSubfolderSwap(t *testing.T) {
	for _, seed := range []int64{1, 2, 3, 7, 13, 42, 99, 2024} {
		t.Run("seed-"+strconv.FormatInt(seed, 10), func(t *testing.T) {
			setupTestConfigDir(t)
			ui := NewAppUI()
			ui.Window = new(app.Window)
			ui.Tabs = nil
			ui.SidebarSection = "requests"
			ui.ColsExpanded = true

			rng := rand.New(rand.NewSource(seed))
			mkReq := func() *collections.CollectionNode {
				return &collections.CollectionNode{Name: randStickyName(rng), Request: &model.ParsedRequest{Method: "GET"}}
			}
			root := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			p := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			a := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			b := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			for i := 0; i < 2+rng.Intn(3); i++ {
				a.Children = append(a.Children, mkReq())
			}
			for i := 0; i < 2+rng.Intn(3); i++ {
				b.Children = append(b.Children, mkReq())
			}
			p.Children = append(p.Children, a, b)
			for i := 0; i < 2; i++ {
				p.Children = append(p.Children, mkReq())
			}
			root.Children = append(root.Children, p)
			q := &collections.CollectionNode{Name: randStickyName(rng), IsFolder: true, Expanded: true}
			for i := 0; i < 6; i++ {
				q.Children = append(q.Children, mkReq())
			}
			root.Children = append(root.Children, q)

			col := &collections.ParsedCollection{ID: "c1", Name: root.Name, Root: root}
			collections.AssignParents(root, nil, col)
			ui.Collections = []*collections.CollectionUI{{Data: col}}
			ui.updateVisibleCols()

			aIdx, bIdx := -1, -1
			for i, n := range ui.VisibleCols {
				switch n {
				case a:
					aIdx = i
				case b:
					bIdx = i
				}
			}

			var names []string
			var bottom int
			sidebar.DebugBandGeom = func(n []string, _ []int, bt int) {
				names = append(names[:0], n...)
				bottom = bt
			}
			defer func() { sidebar.DebugBandGeom = nil }()

			sz := image.Pt(900, 480)
			now := time.Unix(1700000000, 0)
			r := new(input.Router)
			frame := func() {
				ops := new(op.Ops)
				ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
				r.Frame(ops)
			}
			for i := 0; i < 3; i++ {
				frame()
			}
			ui.ColList.Position.First = 0
			ui.ColList.Position.Offset = 0
			frame()

			rowH := ui.colRowH
			if rowH <= 0 {
				rowH = 24
			}
			depthOf := func(n *collections.CollectionNode) int { return stickyDepthOf(n) }
			bVisible := false
			dips, dipDesc := 0, ""
			for step := 0; step < 4000; step++ {
				before := ui.ColList.Position.First*100000 + ui.ColList.Position.Offset
				names, bottom = names[:0], 0
				r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 130), Scroll: f32.Pt(0, 6)})
				now = now.Add(16 * time.Millisecond)
				frame()
				f := ui.ColList.Position.First
				if f < 0 || f >= len(ui.VisibleCols) {
					continue
				}
				top := ui.VisibleCols[f]
				for _, nm := range names {
					if nm == b.Name {
						bVisible = true
					}
				}
				if depthOf(top) >= 3 && bottom < 3*rowH-2 {
					dips++
					if dipDesc == "" {
						dipDesc = "step " + strconv.Itoa(step) + " First=" + strconv.Itoa(f) + "(" + strconv.Quote(top.Name) + ") depth=" + strconv.Itoa(depthOf(top)) + " bottom=" + strconv.Itoa(bottom) + " names=" + "[" + strings.Join(names, " ") + "]"
					}
				}
				if ui.ColList.Position.First*100000+ui.ColList.Position.Offset == before {
					break
				}
			}
			if aIdx < 0 || bIdx < 0 {
				t.Fatalf("could not locate subfolders A=%d B=%d", aIdx, bIdx)
			}
			if !bVisible {
				t.Fatal("the non-first subfolder B never appeared in the band")
			}
			if dips > 0 {
				t.Fatalf("band dipped below depth-2 while inside a depth-2 subtree in %d frame(s) (subfolder swap not smooth): %s", dips, dipDesc)
			}
		})
	}
}

func TestStickyBandDoesNotLagList(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true

	root := &collections.CollectionNode{Name: "root", IsFolder: true, Expanded: true}
	col := &collections.ParsedCollection{ID: "c1", Name: "root", Root: root}
	cur := root
	for _, nm := range []string{"A", "B", "C", "D"} {
		f := &collections.CollectionNode{Name: nm, IsFolder: true, Expanded: true}
		cur.Children = append(cur.Children, f)
		cur = f
	}
	for i := 0; i < 40; i++ {
		cur.Children = append(cur.Children, &collections.CollectionNode{
			Name: "req-" + strconv.Itoa(i), Request: &model.ParsedRequest{Method: "GET"},
		})
	}
	collections.AssignParents(root, nil, col)
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	ancestorsOf := func(n *collections.CollectionNode) []string {
		var out []string
		for p := n.Parent; p != nil; p = p.Parent {
			out = append([]string{p.Name}, out...)
		}
		return out
	}

	rowH := func(i int) int {
		if i >= 0 && i < len(ui.VisibleCols) {
			if h := ui.VisibleCols[i].RowHeightPx; h > 0 {
				return h
			}
		}
		if ui.colRowH > 0 {
			return ui.colRowH
		}
		return 24
	}
	rowUnderBand := func(bandH int) int {
		y := -ui.ColList.Position.Offset
		for i := ui.ColList.Position.First; i < len(ui.VisibleCols); i++ {
			h := rowH(i)
			if y+h > bandH {
				return i
			}
			y += h
		}
		return len(ui.VisibleCols) - 1
	}
	expectedBand := func(i int) []string {
		n := ui.VisibleCols[i]
		out := ancestorsOf(n)
		if (n.IsFolder || n.Depth == 0) && n.Expanded &&
			i+1 < len(ui.VisibleCols) && ui.VisibleCols[i+1].Parent == n {
			out = append(out, n.Name)
		}
		return out
	}

	absScroll := func(ui *AppUI) int {
		p := ui.ColList.Position.Offset
		for i := 0; i < ui.ColList.Position.First && i < len(ui.VisibleCols); i++ {
			h := ui.VisibleCols[i].RowHeightPx
			if h <= 0 {
				h = ui.colRowH
			}
			p += h
		}
		return p
	}

	var lastRendered []string
	sidebar.DebugSticky = func(_ int, names []string) { lastRendered = names }
	defer func() { sidebar.DebugSticky = nil }()
	var reserve, bandH int
	sidebar.DebugBand = func(r, b int) { reserve, bandH = r, b }
	defer func() { sidebar.DebugBand = nil }()

	sz := image.Pt(900, 760)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		gtx := layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
			Now:         now,
			Source:      r.Source(),
		}
		ui.layoutApp(gtx)
		r.Frame(ops)
	}

	frame()

	maxAnc := 0
	prevEffective := absScroll(ui) - reserve
	streak, worst := 0, 0
	for step := 0; step < 80; step++ {
		r.Queue(pointer.Event{
			Kind:     pointer.Scroll,
			Source:   pointer.Mouse,
			Position: f32.Pt(120, 400),
			Scroll:   f32.Pt(0, 6),
		})
		now = now.Add(16 * time.Millisecond)
		frame()

		first := ui.ColList.Position.First
		if first < 0 || first >= len(ui.VisibleCols) {
			continue
		}
		_ = rowUnderBand
		if bandH > 0 {
			want := expectedBand(first)
			if len(want) > maxAnc {
				maxAnc = len(want)
			}
			if "["+strings.Join(lastRendered, " ")+"]" == "["+strings.Join(want, " ")+"]" {
				streak = 0
			} else {
				streak++
				if streak > worst {
					worst = streak
				}
				if streak > 6 {
					t.Fatalf("step %d: sticky band did not match the top row's scope for %d frames — First=%d\n  rendered = %v\n  reach-up expects = %v",
						step, streak, first, lastRendered, want)
				}
			}
		}
		effective := absScroll(ui) - reserve
		if effective < prevEffective-2 {
			t.Fatalf("step %d: content scrolled BACKWARDS — First=%d Offset=%d reserve=%d: effective %d -> %d",
				step, first, ui.ColList.Position.Offset, reserve, prevEffective, effective)
		}
		prevEffective = effective
	}

	if maxAnc < 4 {
		t.Fatalf("scroll only ever reached %d pinned ancestors; the test never exercised the deep boundaries", maxAnc)
	}
}

func TestStickyBandDoesNotLurchAtSiblingFolder(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true

	root := &collections.CollectionNode{Name: "root", IsFolder: true, Expanded: true}
	col := &collections.ParsedCollection{ID: "c1", Name: "root", Root: root}
	for _, fn := range []string{"fldA", "fldB", "fldC", "fldD"} {
		f := &collections.CollectionNode{Name: fn, IsFolder: true, Expanded: true}
		for i := 0; i < 25; i++ {
			f.Children = append(f.Children, &collections.CollectionNode{
				Name: fn + "-req-" + strconv.Itoa(i), Request: &model.ParsedRequest{Method: "GET"},
			})
		}
		root.Children = append(root.Children, f)
	}
	collections.AssignParents(root, nil, col)
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	absScroll := func(ui *AppUI) int {
		p := ui.ColList.Position.Offset
		for i := 0; i < ui.ColList.Position.First && i < len(ui.VisibleCols); i++ {
			h := ui.VisibleCols[i].RowHeightPx
			if h <= 0 {
				h = ui.colRowH
			}
			p += h
		}
		return p
	}

	var lastRendered []string
	sidebar.DebugSticky = func(_ int, names []string) { lastRendered = names }
	defer func() { sidebar.DebugSticky = nil }()
	var reserve, bandH int
	sidebar.DebugBand = func(r, b int) { reserve, bandH = r, b }
	defer func() { sidebar.DebugBand = nil }()

	sz := image.Pt(900, 760)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		gtx := layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
			Now:         now,
			Source:      r.Source(),
		}
		ui.layoutApp(gtx)
		r.Frame(ops)
	}

	frame()

	const delta = 6
	forwardMax := delta + 4
	prevEffective := absScroll(ui) - reserve
	seen := map[string]bool{}
	for step := 0; step < 320; step++ {
		r.Queue(pointer.Event{
			Kind:     pointer.Scroll,
			Source:   pointer.Mouse,
			Position: f32.Pt(120, 400),
			Scroll:   f32.Pt(0, delta),
		})
		now = now.Add(16 * time.Millisecond)
		frame()

		if len(lastRendered) > 0 {
			seen[lastRendered[len(lastRendered)-1]] = true
		}
		_ = bandH
		effective := absScroll(ui) - reserve
		if effective < prevEffective-4 {
			t.Fatalf("step %d: content scrolled BACKWARDS: effective %d -> %d (First=%d Offset=%d band=%v)",
				step, prevEffective, effective, ui.ColList.Position.First, ui.ColList.Position.Offset, lastRendered)
		}
		if effective > prevEffective+forwardMax {
			t.Fatalf("step %d: content LURCHED FORWARD: effective %d -> %d (+%d > scroll %d) (First=%d Offset=%d band=%v)",
				step, prevEffective, effective, effective-prevEffective, delta,
				ui.ColList.Position.First, ui.ColList.Position.Offset, lastRendered)
		}
		prevEffective = effective
	}

	for _, fn := range []string{"fldB", "fldC"} {
		if !seen[fn] {
			t.Fatalf("scroll never pinned %q as innermost; sibling boundaries not exercised (seen=%v)", fn, seen)
		}
	}
}

func TestStickySiblingPushOutSlidesNotVanish(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true

	root := &collections.CollectionNode{Name: "root", IsFolder: true, Expanded: true}
	col := &collections.ParsedCollection{ID: "c1", Name: "root", Root: root}
	for _, fn := range []string{"A", "B", "C", "D", "E"} {
		f := &collections.CollectionNode{Name: fn, IsFolder: true, Expanded: true}
		for i := 0; i < 10; i++ {
			f.Children = append(f.Children, &collections.CollectionNode{
				Name: fn + "-r" + strconv.Itoa(i), Request: &model.ParsedRequest{Method: "GET"}})
		}
		root.Children = append(root.Children, f)
	}
	collections.AssignParents(root, nil, col)
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	var band []string
	sidebar.DebugSticky = func(_ int, n []string) { band = append(band[:0], n...) }
	defer func() { sidebar.DebugSticky = nil }()
	var bandH int
	sidebar.DebugBand = func(_, b int) { bandH = b }
	defer func() { sidebar.DebugBand = nil }()

	sz := image.Pt(900, 800)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
		r.Frame(ops)
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0
	frame()

	rowH := ui.colRowH
	if rowH <= 0 {
		rowH = 24
	}
	twoRow := 2*rowH + 4

	type fr struct {
		deepest string
		h       int
	}
	var frames []fr
	for step := 0; step < 900; step++ {
		before := ui.ColList.Position.First*10000 + ui.ColList.Position.Offset
		r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 420), Scroll: f32.Pt(0, 6)})
		now = now.Add(16 * time.Millisecond)
		frame()
		d := ""
		if len(band) > 0 {
			d = band[len(band)-1]
		}
		frames = append(frames, fr{d, bandH})
		if ui.ColList.Position.First*10000+ui.ColList.Position.Offset == before {
			break
		}
	}

	siblings := map[string]bool{"A": true, "B": true, "C": true, "D": true, "E": true}
	slidOut := 0
	run := 0
	minHInRun := 1 << 30
	prevDeepest := ""
	flush := func(next string) {
		if siblings[prevDeepest] && run >= 2 && minHInRun < twoRow-rowH/2 && siblings[next] && next != prevDeepest {
			slidOut++
		}
	}
	for _, f := range frames {
		if siblings[f.deepest] && f.h > twoRow {
			t.Fatalf("band extended past two rows (%d > %d) for top-level folder %q — it grew instead of pushing out", f.h, twoRow, f.deepest)
		}
		if f.deepest == prevDeepest {
			run++
			if f.h < minHInRun {
				minHInRun = f.h
			}
		} else {
			flush(f.deepest)
			prevDeepest = f.deepest
			run = 1
			minHInRun = f.h
		}
	}
	if slidOut < 2 {
		t.Fatalf("only %d sibling-folder transitions showed the leaving folder sliding out; expected the push-out at several boundaries", slidOut)
	}
}

func TestStickyNoJumpAtNestedSubfolder(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true

	mkReq := func(name string) *collections.CollectionNode {
		return &collections.CollectionNode{Name: name, Request: &model.ParsedRequest{Method: "GET"}}
	}
	root := &collections.CollectionNode{Name: "root", IsFolder: true, Expanded: true}
	f1 := &collections.CollectionNode{Name: "F1", IsFolder: true, Expanded: true}
	f1.Children = []*collections.CollectionNode{mkReq("f1-r0"), mkReq("f1-r1"), mkReq("f1-r2")}
	f2 := &collections.CollectionNode{Name: "F2sub", IsFolder: true, Expanded: true}
	for i := 0; i < 40; i++ {
		f2.Children = append(f2.Children, mkReq("f2-r"+strconv.Itoa(i)))
	}
	f1.Children = append(f1.Children, f2, mkReq("f1-after"))
	root.Children = []*collections.CollectionNode{f1}
	for i := 0; i < 10; i++ {
		root.Children = append(root.Children, mkReq("root-r"+strconv.Itoa(i)))
	}
	c := &collections.ParsedCollection{ID: "nest", Name: "root", Root: root}
	collections.AssignParents(root, nil, c)
	ui.Collections = []*collections.CollectionUI{{Data: c}}
	ui.updateVisibleCols()

	absScroll := func(ui *AppUI) int {
		p := ui.ColList.Position.Offset
		for i := 0; i < ui.ColList.Position.First && i < len(ui.VisibleCols); i++ {
			h := ui.VisibleCols[i].RowHeightPx
			if h <= 0 {
				h = ui.colRowH
			}
			p += h
		}
		return p
	}

	var lastRendered []string
	sidebar.DebugSticky = func(_ int, names []string) { lastRendered = names }
	defer func() { sidebar.DebugSticky = nil }()
	var reserve, bandH int
	sidebar.DebugBand = func(r, b int) { reserve, bandH = r, b }
	defer func() { sidebar.DebugBand = nil }()

	sz := image.Pt(900, 760)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
		r.Frame(ops)
	}
	frame()

	const delta = 6
	forwardMax := delta + 4
	prevEffective := absScroll(ui) - reserve
	sawSub := false
	for step := 0; step < 90; step++ {
		r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 400), Scroll: f32.Pt(0, delta)})
		now = now.Add(16 * time.Millisecond)
		frame()
		if len(lastRendered) > 0 && lastRendered[len(lastRendered)-1] == "F2sub" {
			sawSub = true
		}
		if reserve > bandH {
			t.Fatalf("step %d: reserve=%d exceeds bandH=%d", step, reserve, bandH)
		}
		effective := absScroll(ui) - reserve
		if effective < prevEffective-4 {
			t.Fatalf("step %d: content scrolled BACKWARDS at subfolder: effective %d -> %d (First=%d Off=%d reserve=%d band=%v)",
				step, prevEffective, effective, ui.ColList.Position.First, ui.ColList.Position.Offset, reserve, lastRendered)
		}
		if effective > prevEffective+forwardMax {
			t.Fatalf("step %d: content LURCHED FORWARD at subfolder: effective %d -> %d (+%d > scroll %d) (First=%d Off=%d reserve=%d band=%v)",
				step, prevEffective, effective, effective-prevEffective, delta, ui.ColList.Position.First, ui.ColList.Position.Offset, reserve, lastRendered)
		}
		prevEffective = effective
	}
	if !sawSub {
		t.Fatal("scroll never pinned F2sub as the innermost header; the nested-subfolder boundary was not exercised")
	}
}

func TestStickyRealCollectionScrollTopToBottom(t *testing.T) {
	cols := loadRealCollections(t)
	if len(cols) == 0 {
		t.Skip("no real collections found (set STICKY_COLLECTION or populate %APPDATA%/rete/collections)")
	}

	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true
	ui.Collections = cols

	var expand func(n *collections.CollectionNode)
	expand = func(n *collections.CollectionNode) {
		n.Expanded = true
		for _, c := range n.Children {
			expand(c)
		}
	}
	for _, cu := range cols {
		if cu.Data != nil && cu.Data.Root != nil {
			expand(cu.Data.Root)
		}
	}
	ui.updateVisibleCols()
	t.Logf("collections=%d visible nodes=%d", len(cols), len(ui.VisibleCols))
	if len(ui.VisibleCols) < 10 {
		t.Skipf("collection too small to exercise scrolling (%d nodes)", len(ui.VisibleCols))
	}

	absScroll := func() int {
		p := ui.ColList.Position.Offset
		for i := 0; i < ui.ColList.Position.First && i < len(ui.VisibleCols); i++ {
			h := ui.VisibleCols[i].RowHeightPx
			if h <= 0 {
				h = ui.colRowH
			}
			p += h
		}
		return p
	}

	var lastRendered []string
	sidebar.DebugSticky = func(_ int, names []string) { lastRendered = names }
	defer func() { sidebar.DebugSticky = nil }()
	var reserve, bandH int
	sidebar.DebugBand = func(r, b int) { reserve, bandH = r, b }
	defer func() { sidebar.DebugBand = nil }()

	sz := image.Pt(900, 800)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
		r.Frame(ops)
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0
	frame()

	const delta = 6
	const tol = 6
	topName := func() (string, int, bool) {
		f := ui.ColList.Position.First
		if f < 0 || f >= len(ui.VisibleCols) {
			return "?", -1, false
		}
		n := ui.VisibleCols[f]
		entering := (n.IsFolder || n.Depth == 0) && n.Expanded &&
			f+1 < len(ui.VisibleCols) && ui.VisibleCols[f+1].Parent == n
		return n.Name, n.Depth, entering
	}

	type jerk struct{ msg string }
	scrollDir := func(dir string, sign int) (int, []jerk) {
		prevEff := absScroll() - reserve
		stall, frames := 0, 0
		var jerks []jerk
		for step := 0; step < 6000; step++ {
			r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 420), Scroll: f32.Pt(0, float32(sign*delta))})
			now = now.Add(16 * time.Millisecond)
			before := absScroll()
			frame()
			frames++
			eff := absScroll() - reserve
			d := eff - prevEff
			name, depth, entering := topName()
			var bad string
			if sign > 0 {
				if d < -tol {
					bad = "BACKWARDS d=" + strconv.Itoa(d)
				} else if d > delta+tol {
					bad = "FORWARD-LURCH d=" + strconv.Itoa(d) + " (>scroll " + strconv.Itoa(delta) + ")"
				}
			} else {
				if d > tol {
					bad = "FORWARD d=" + strconv.Itoa(d)
				} else if d < -(delta + tol) {
					bad = "BACKWARD-LURCH d=" + strconv.Itoa(d) + " (>scroll " + strconv.Itoa(delta) + ")"
				}
			}
			if bad != "" {
				jerks = append(jerks, jerk{dir + " step " + strconv.Itoa(step) + ": " + bad + " top=" + strconv.Quote(name) + " depth=" + strconv.Itoa(depth) + " entering=" + strconv.FormatBool(entering) + " First=" + strconv.Itoa(ui.ColList.Position.First) + " Off=" + strconv.Itoa(ui.ColList.Position.Offset) + " reserve=" + strconv.Itoa(reserve) + " bandH=" + strconv.Itoa(bandH) + " band=" + "[" + strings.Join(lastRendered, " ") + "]"})
			}
			prevEff = eff
			if absScroll() == before {
				if stall++; stall >= 3 {
					break
				}
			} else {
				stall = 0
			}
		}
		return frames, jerks
	}

	downFrames, downJerks := scrollDir("down", +1)
	if ui.ColList.Position.First == 0 {
		t.Fatal("scrolling down never advanced past the first node")
	}
	t.Logf("scrolled to bottom in %d frames (First=%d); %d jerks", downFrames, ui.ColList.Position.First, len(downJerks))
	upFrames, upJerks := scrollDir("up", -1)
	t.Logf("scrolled back toward top in %d frames (First=%d Off=%d); %d jerks", upFrames, ui.ColList.Position.First, ui.ColList.Position.Offset, len(upJerks))

	all := append(downJerks, upJerks...)
	if len(all) > 0 {
		const show = 25
		for i, j := range all {
			if i >= show {
				t.Logf("... and %d more", len(all)-show)
				break
			}
			t.Log(j.msg)
		}
		t.Fatalf("real collection scroll produced %d content jerks (see above)", len(all))
	}
}

func TestStickyRealCollectionBandMatchesContent(t *testing.T) {
	cols := loadRealCollections(t)
	if len(cols) == 0 {
		t.Skip("no real collections found (set STICKY_COLLECTION or populate %APPDATA%/rete/collections)")
	}

	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true
	ui.Collections = cols

	var expand func(n *collections.CollectionNode)
	expand = func(n *collections.CollectionNode) {
		n.Expanded = true
		for _, c := range n.Children {
			expand(c)
		}
	}
	for _, cu := range cols {
		if cu.Data != nil && cu.Data.Root != nil {
			expand(cu.Data.Root)
		}
	}
	ui.updateVisibleCols()
	if len(ui.VisibleCols) < 10 {
		t.Skipf("collection too small (%d nodes)", len(ui.VisibleCols))
	}

	ancestorsOf := func(n *collections.CollectionNode) []string {
		var out []string
		for p := n.Parent; p != nil; p = p.Parent {
			out = append([]string{p.Name}, out...)
		}
		return out
	}
	rowH := func(i int) int {
		if i >= 0 && i < len(ui.VisibleCols) {
			if h := ui.VisibleCols[i].RowHeightPx; h > 0 {
				return h
			}
		}
		if ui.colRowH > 0 {
			return ui.colRowH
		}
		return 24
	}
	rowUnderBand := func(bandH int) int {
		y := -ui.ColList.Position.Offset
		for i := ui.ColList.Position.First; i < len(ui.VisibleCols); i++ {
			h := rowH(i)
			if y+h > bandH {
				return i
			}
			y += h
		}
		return len(ui.VisibleCols) - 1
	}
	expectedBand := func(i int) []string {
		n := ui.VisibleCols[i]
		out := ancestorsOf(n)
		if (n.IsFolder || n.Depth == 0) && n.Expanded &&
			i+1 < len(ui.VisibleCols) && ui.VisibleCols[i+1].Parent == n {
			out = append(out, n.Name)
		}
		return out
	}

	var lastRendered []string
	sidebar.DebugSticky = func(_ int, names []string) { lastRendered = names }
	defer func() { sidebar.DebugSticky = nil }()
	var bandH int
	sidebar.DebugBand = func(_, b int) { bandH = b }
	defer func() { sidebar.DebugBand = nil }()

	sz := image.Pt(900, 800)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
		r.Frame(ops)
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0
	frame()

	const maxStreak = 10
	var mism []string
	checks, streak, worst, mismTotal := 0, 0, 0, 0
	for step := 0; step < 1400; step++ {
		before := ui.ColList.Position.Offset + ui.ColList.Position.First
		r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 420), Scroll: f32.Pt(0, 6)})
		now = now.Add(16 * time.Millisecond)
		frame()
		if bandH <= 0 {
			streak = 0
			continue
		}
		_ = rowUnderBand
		first := ui.ColList.Position.First
		want := expectedBand(first)
		checks++
		if "["+strings.Join(lastRendered, " ")+"]" == "["+strings.Join(want, " ")+"]" {
			streak = 0
		} else {
			streak++
			mismTotal++
			if streak > worst {
				worst = streak
			}
			if len(mism) < 20 {
				mism = append(mism, "step "+strconv.Itoa(step)+" (streak "+strconv.Itoa(streak)+"): band="+"["+strings.Join(lastRendered, " ")+"]"+" but top row "+strconv.Quote(ui.VisibleCols[first].Name)+" reach-up chain is "+"["+strings.Join(want, " ")+"]"+" (First="+strconv.Itoa(ui.ColList.Position.First)+" Off="+strconv.Itoa(ui.ColList.Position.Offset)+" bandH="+strconv.Itoa(bandH)+")")
			}
		}
		if ui.ColList.Position.Offset+ui.ColList.Position.First == before {
			break
		}
	}
	t.Logf("compared %d frames; %d mismatched (all transitions); worst consecutive streak = %d", checks, mismTotal, worst)
	if worst > maxStreak {
		for _, m := range mism {
			t.Log(m)
		}
		t.Fatalf("sticky band lagged the content for %d consecutive frames (> %d) — a persistent lag, not a transition", worst, maxStreak)
	}
}

func TestStickyRealCollectionNoDuplicateUnderBand(t *testing.T) {
	cols := loadRealCollections(t)
	if len(cols) == 0 {
		t.Skip("no real collections found (set STICKY_COLLECTION or populate %APPDATA%/rete/collections)")
	}

	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true
	ui.Collections = cols

	var expand func(n *collections.CollectionNode)
	expand = func(n *collections.CollectionNode) {
		n.Expanded = true
		for _, c := range n.Children {
			expand(c)
		}
	}
	for _, cu := range cols {
		if cu.Data != nil && cu.Data.Root != nil {
			expand(cu.Data.Root)
		}
	}
	ui.updateVisibleCols()
	if len(ui.VisibleCols) < 10 {
		t.Skipf("collection too small (%d nodes)", len(ui.VisibleCols))
	}

	rowH := func(i int) int {
		if i >= 0 && i < len(ui.VisibleCols) {
			if h := ui.VisibleCols[i].RowHeightPx; h > 0 {
				return h
			}
		}
		if ui.colRowH > 0 {
			return ui.colRowH
		}
		return 24
	}
	rowTop := func(i int) int {
		y := -ui.ColList.Position.Offset
		for j := ui.ColList.Position.First; j < i && j < len(ui.VisibleCols); j++ {
			y += rowH(j)
		}
		return y
	}
	rowUnderBand := func(bandH int) int {
		y := -ui.ColList.Position.Offset
		for i := ui.ColList.Position.First; i < len(ui.VisibleCols); i++ {
			h := rowH(i)
			if y+h > bandH {
				return i
			}
			y += h
		}
		return len(ui.VisibleCols) - 1
	}

	var lastRendered []string
	stickyFirst := -1
	sidebar.DebugSticky = func(first int, names []string) { stickyFirst, lastRendered = first, names }
	defer func() { sidebar.DebugSticky = nil }()
	pinnedNode := func() *collections.CollectionNode {
		if stickyFirst < 0 || stickyFirst >= len(ui.VisibleCols) || len(lastRendered) == 0 {
			return nil
		}
		name := lastRendered[len(lastRendered)-1]
		for n := ui.VisibleCols[stickyFirst]; n != nil; n = n.Parent {
			if n.Name == name {
				return n
			}
		}
		return nil
	}
	var bandH int
	sidebar.DebugBand = func(_, b int) { bandH = b }
	defer func() { sidebar.DebugBand = nil }()

	sz := image.Pt(900, 800)
	now := time.Unix(1700000000, 0)
	r := new(input.Router)
	frame := func() {
		ops := new(op.Ops)
		ui.layoutApp(layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()})
		r.Frame(ops)
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0
	frame()

	var dups []string
	for step := 0; step < 1400; step++ {
		before := ui.ColList.Position.Offset + ui.ColList.Position.First
		r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 420), Scroll: f32.Pt(0, 6)})
		now = now.Add(16 * time.Millisecond)
		frame()
		if bandH <= 0 || len(lastRendered) == 0 {
			if ui.ColList.Position.Offset+ui.ColList.Position.First == before {
				break
			}
			continue
		}
		ui_ := rowUnderBand(bandH)
		under := ui.VisibleCols[ui_]
		isFolderUnder := (under.IsFolder || under.Depth == 0) && under.Expanded &&
			ui_+1 < len(ui.VisibleCols) && ui.VisibleCols[ui_+1].Parent == under
		peek := rowTop(ui_) + rowH(ui_) - bandH
		if isFolderUnder && pinnedNode() == under && peek > 2 {
			if len(dups) < 20 {
				dups = append(dups, "step "+strconv.Itoa(step)+": "+strconv.Quote(under.Name)+" pinned AND its real row peeks "+strconv.Itoa(peek)+"px below the band (First="+strconv.Itoa(ui.ColList.Position.First)+" Off="+strconv.Itoa(ui.ColList.Position.Offset)+" bandH="+strconv.Itoa(bandH)+" band="+"["+strings.Join(lastRendered, " ")+"]"+")")
			}
		}
		if ui.ColList.Position.Offset+ui.ColList.Position.First == before {
			break
		}
	}
	if len(dups) > 0 {
		for _, d := range dups {
			t.Log(d)
		}
		t.Fatalf("sticky header duplicated with its list row in %d+ frames (no smooth transition)", len(dups))
	}
}

func loadRealCollections(t *testing.T) []*collections.CollectionUI {
	t.Helper()
	var paths []string
	if p := os.Getenv("STICKY_COLLECTION"); p != "" {
		paths = []string{p}
	} else {
		dir := filepath.Join(os.Getenv("APPDATA"), "rete", "collections")
		matches, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		paths = matches
	}
	var out []*collections.CollectionUI
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		col, err := collections.ParseCollection(bytes.NewReader(data), filepath.Base(p))
		if err != nil || col == nil || col.Root == nil {
			continue
		}
		out = append(out, &collections.CollectionUI{Data: col})
	}
	return out
}

func TestTabBarLayout(t *testing.T) {
	setupTestConfigDir(t)
	win := new(app.Window)
	ui := NewAppUI()
	ui.Window = win

	ui.Tabs = nil
	ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("T1"))
	ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("T2 long title for multi words test"))
	ui.ActiveIdx = 0

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1024, 768)),
		Now:         time.Now(),
	}

	ui.layoutTabBar(gtx)

	ui.Tabs[1].TabBtn.Click()
	ui.layoutTabBar(gtx)
	if ui.ActiveIdx != 1 {
		t.Errorf("expected tab 1 active, got %d", ui.ActiveIdx)
	}

	ui.TabBar.AddTabBtn.Click()
	ui.layoutContent(gtx)
	if len(ui.Tabs) != 3 {
		t.Errorf("expected 3 tabs after add, got %d", len(ui.Tabs))
	}

	ui.closeTab(0)
	if len(ui.Tabs) != 2 {
		t.Errorf("expected 2 tabs after close")
	}

	_ = material.NewTheme()
}

type holderRig struct {
	t  *testing.T
	ui *AppUI
	r  input.Router
	sz image.Point
}

func newHolderRig(t *testing.T) *holderRig {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ScriptsExpanded = false

	root := &collections.CollectionNode{Name: "Sample API", IsFolder: true, Expanded: true}
	col := &collections.ParsedCollection{ID: "col1", Name: "Sample API", Root: root}
	root.Collection = col
	for i := 0; i < 4; i++ {
		name := "Request " + strconv.Itoa(i)
		root.Children = append(root.Children, &collections.CollectionNode{
			Name: name, Request: &model.ParsedRequest{Name: name, Method: "GET"}, Parent: root, Depth: 1, Collection: col,
		})
	}
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()
	for i := 0; i < 3; i++ {
		env := &environments.EnvironmentUI{Data: &model.ParsedEnvironment{
			ID: "env" + strconv.Itoa(i), Name: "Env " + strconv.Itoa(i), HighlightColor: "#3b82f6",
		}}
		env.InitEditor()
		ui.Environments = append(ui.Environments, env)
	}
	rig := &holderRig{t: t, ui: ui, sz: image.Pt(900, 600)}
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	return rig
}

func (rig *holderRig) frame(events ...pointer.Event) *op.Ops {
	ops := new(op.Ops)
	for _, e := range events {
		rig.r.Queue(e)
	}
	rig.ui.layoutApp(layout.Context{
		Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.sz), Now: fixedTime, Source: rig.r.Source(),
	})
	rig.r.Frame(ops)
	return ops
}

func (rig *holderRig) shoot(name string, ops *op.Ops) *image.RGBA {
	win, err := headless.NewWindow(rig.sz.X, rig.sz.Y)
	if err != nil {
		rig.t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		rig.t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		rig.t.Fatalf("screenshot: %v", err)
	}
	dir := shotDir(rig.t, "screenshots")
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		rig.t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		rig.t.Fatal(err)
	}
	return img
}

func expectHolderColor(t *testing.T, img *image.RGBA, x, y int, label string) {
	t.Helper()
	got := img.RGBAAt(x, y)
	want := theme.BgDark
	if got.R != want.R || got.G != want.G || got.B != want.B {
		t.Errorf("%s placeholder pixel at (%d,%d) = %v, want theme.BgDark %v", label, x, y, got, color.NRGBA(want))
	}
}

func TestDragHolderPaintedWithThemeBg(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	const titleBar = 30
	rig := newHolderRig(t)
	x := float32(120)

	h := rig.ui.colRowH
	if h <= 0 {
		t.Fatal("col row height not measured")
	}
	y := float32(titleBar + 27 + h + h/2)
	rig.frame(pressAt(x, y))
	rig.frame(dragTo(x, y+10))
	if rig.ui.DraggedNode == nil || !rig.ui.DragNodeActive {
		t.Fatalf("node drag not active: dragged=%v active=%v", rig.ui.DraggedNode, rig.ui.DragNodeActive)
	}
	ops := rig.frame(dragTo(x, y+10+float32(2*h)))
	img := rig.shoot("dragholder-node_900x600", ops)
	expectHolderColor(t, img, 200, int(y), "node")
	rig.frame(release(x, y+10+float32(2*h)))
	rig.frame()

	eh := rig.ui.envRowH
	if eh <= 0 {
		t.Fatal("env row height not measured")
	}
	ey := float32(titleBar + rig.ui.envDivY + 27 + eh/2)
	rig.frame(pressAt(x, ey))
	rig.frame(dragTo(x, ey+10))
	if rig.ui.DraggedEnv == nil || !rig.ui.DragEnvActive {
		t.Fatalf("env drag not active: dragged=%v active=%v", rig.ui.DraggedEnv, rig.ui.DragEnvActive)
	}
	ops = rig.frame(dragTo(x, ey+10+float32(2*eh)))
	img = rig.shoot("dragholder-env_900x600", ops)
	expectHolderColor(t, img, 200, int(ey), "env")
	rig.frame(release(x, ey+10+float32(2*eh)))
}

type phantomDriver struct {
	t  *testing.T
	ui *AppUI
	r  input.Router
	sz image.Point
}

func newPhantomDriver(t *testing.T, envHeavy bool) *phantomDriver {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"

	root := &collections.CollectionNode{Name: "Sample API", IsFolder: true, Expanded: true}
	col := &collections.ParsedCollection{ID: "col1", Name: "Sample API", Root: root}
	root.Collection = col
	sub := &collections.CollectionNode{Name: "Endpoints", IsFolder: true, Expanded: true, Parent: root, Depth: 1, Collection: col}
	root.Children = append(root.Children, sub)
	for i := 0; i < 40; i++ {
		sub.Children = append(sub.Children, &collections.CollectionNode{
			Name:    "Request " + padZero(strconv.Itoa(i), 2),
			Request: &model.ParsedRequest{Name: "Request " + padZero(strconv.Itoa(i), 2), Method: "GET"},
			Parent:  sub, Depth: 2, Collection: col,
		})
	}
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	nEnv := 3
	if envHeavy {
		nEnv = 30
		ui.ColsExpanded = false
		ui.ScriptsExpanded = false
	}
	for i := 0; i < nEnv; i++ {
		env := &environments.EnvironmentUI{Data: &model.ParsedEnvironment{
			ID: "env" + padZero(strconv.Itoa(i), 2), Name: "Environment " + padZero(strconv.Itoa(i), 2), HighlightColor: "#3b82f6",
		}}
		env.InitEditor()
		ui.Environments = append(ui.Environments, env)
	}

	return &phantomDriver{t: t, ui: ui, sz: image.Pt(1100, 520)}
}

func (d *phantomDriver) gtx(ops *op.Ops) layout.Context {
	return layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(d.sz),
		Now:         fixedTime,
		Source:      d.r.Source(),
	}
}

func (d *phantomDriver) tick(events ...pointer.Event) {
	ops := new(op.Ops)
	for _, e := range events {
		d.r.Queue(e)
	}
	d.ui.layoutApp(d.gtx(ops))
	d.r.Frame(ops)
}

func (d *phantomDriver) settle(events ...pointer.Event) { d.tick(events...); d.tick() }

func scroll(x, y, dy float32) pointer.Event {
	return pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(x, y), Scroll: f32.Pt(0, dy)}
}

func (d *phantomDriver) hoveredCols() []string {
	var out []string
	for _, n := range d.ui.VisibleCols {
		if n.RowHovered {
			out = append(out, n.Name)
		}
	}
	return out
}

func (d *phantomDriver) hoveredEnvs() []string {
	var out []string
	for _, e := range d.ui.Environments {
		if e.RowHovered {
			out = append(out, e.Data.Name)
		}
	}
	return out
}

func (d *phantomDriver) stickyHovered() []string {
	var out []string
	for _, n := range d.ui.VisibleCols {
		if n.StickyHovered {
			out = append(out, n.Name)
		}
	}
	return out
}

func (d *phantomDriver) menuHoveredCols() []string {
	var out []string
	for _, n := range d.ui.VisibleCols {
		if n.MenuHovered {
			out = append(out, n.Name)
		}
	}
	return out
}

func (d *phantomDriver) shootOps(name string, ops *op.Ops) {
	win, err := headless.NewWindow(d.sz.X, d.sz.Y)
	if err != nil {
		d.t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		d.t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		d.t.Fatalf("screenshot: %v", err)
	}
	phantomShotDir := shotDir(d.t, "phantom")
	if err := os.MkdirAll(phantomShotDir, 0o755); err != nil {
		d.t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(phantomShotDir, name+".png"))
	if err != nil {
		d.t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		d.t.Fatal(err)
	}
	d.t.Logf("wrote %s", filepath.Join(phantomShotDir, name+".png"))
}

func TestPhantomHoverResizeLag(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	d := newPhantomDriver(t, false)
	for i := 0; i < 4; i++ {
		d.tick(scroll(120, 200, 40))
	}
	d.settle()

	const cy = 180
	d.settle(mv(120, cy))
	before := d.hoveredCols()
	if len(before) != 1 {
		t.Skipf("need exactly one hovered row, got %v", before)
	}
	target := before[0]

	d.ui.ColList.Position.First += 2

	ops := new(op.Ops)
	d.ui.layoutApp(d.gtx(ops))
	during := d.hoveredCols()
	d.shootOps("fixed_resize_shift", ops)
	d.r.Frame(ops)

	settledOps := new(op.Ops)
	d.ui.layoutApp(d.gtx(settledOps))
	settled := d.hoveredCols()
	d.r.Frame(settledOps)

	t.Logf("cursor fixed at y=%d (was over %q before shift)  |  shift frame paints %v  ->  next frame paints %v", cy, target, during, settled)
	if len(during) != 1 || len(settled) != 1 || during[0] != settled[0] {
		t.Fatalf("hover lagged the content shift: shift frame painted %v, next frame painted %v (want one identical row, no lag)", during, settled)
	}
	if during[0] == target {
		t.Fatalf("after shifting the list under a fixed cursor the highlight is still on the pre-shift row %q (phantom not fixed)", target)
	}
	t.Logf("FIXED: shift frame already highlights %v (the row now under the cursor), no phantom", during)
}

func TestPhantomHoverEnvResizeLag(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	d := newPhantomDriver(t, true)
	for i := 0; i < 4; i++ {
		d.tick(scroll(120, 200, 40))
	}
	d.settle()

	const cy = 180
	d.settle(mv(120, cy))
	before := d.hoveredEnvs()
	if len(before) != 1 {
		t.Skipf("need exactly one hovered env row, got %v", before)
	}

	target := before[0]
	d.ui.EnvList.Position.First += 2
	ops := new(op.Ops)
	d.ui.layoutApp(d.gtx(ops))
	during := d.hoveredEnvs()
	d.shootOps("fixed_env_resize_shift", ops)
	d.r.Frame(ops)

	settledOps := new(op.Ops)
	d.ui.layoutApp(d.gtx(settledOps))
	settled := d.hoveredEnvs()
	d.r.Frame(settledOps)

	t.Logf("cursor fixed at y=%d (was over %q)  |  env shift frame paints %v  ->  next frame paints %v", cy, target, during, settled)
	if len(during) != 1 || len(settled) != 1 || during[0] != settled[0] {
		t.Fatalf("env hover lagged the content shift: shift frame painted %v, next frame painted %v (want identical, no lag)", during, settled)
	}
	t.Logf("FIXED in Environments: shift frame already highlights %v, no phantom", during)
}

func TestStickyBandHoverNoLag(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	d := newPhantomDriver(t, false)
	for i := 0; i < 6; i++ {
		d.tick(scroll(120, 200, 40))
	}
	d.settle()
	if d.ui.ColList.Position.First == 0 {
		t.Skip("list did not scroll; no band")
	}

	var bandY float32
	for y := float32(48); y < 90; y += 2 {
		d.settle(mv(120, y))
		if len(d.stickyHovered()) == 1 {
			bandY = y
			break
		}
	}
	if bandY == 0 {
		t.Skip("could not hover a band row")
	}
	t.Logf("band hovered at y=%v: %v", bandY, d.stickyHovered())

	d.ui.ColList.Position.First += 3

	ops := new(op.Ops)
	d.ui.layoutApp(d.gtx(ops))
	during := d.stickyHovered()
	d.r.Frame(ops)

	d.tick()
	settled := d.stickyHovered()

	t.Logf("after shift: band shift-frame=%v  next-frame=%v", during, settled)
	if len(during) > 1 {
		t.Fatalf("more than one band row highlighted at once: %v", during)
	}
	if strings.Join(during, ",") != strings.Join(settled, ",") {
		t.Fatalf("sticky band hover lagged the shift: shift frame=%v, next frame=%v", during, settled)
	}
}

func TestScriptDragShot(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	rig := newScriptDragRig(t, "One", "Two", "Three")
	h := float32(rig.ui.scriptRowH)
	x := float32(100)
	y := rig.rowY(0)
	rig.frame(pressAt(x, y))
	rig.frame(dragTo(x, y+10))
	ops := rig.frame(dragTo(x, y+10+1.5*h))

	win, err := headless.NewWindow(rig.sz.X, rig.sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	dir := shotDir(t, "screenshots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "scriptdrag-mid_900x600.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestStickyScrollSynthetic(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	mkReq := func(name string) *collections.CollectionNode {
		return &collections.CollectionNode{Name: name, Request: &model.ParsedRequest{Method: "GET"}}
	}
	root := &collections.CollectionNode{Name: "COLLECTION", IsFolder: true, Expanded: true}
	f1 := &collections.CollectionNode{Name: "Folder-1", IsFolder: true, Expanded: true}
	f1.Children = []*collections.CollectionNode{mkReq("f1-req-0"), mkReq("f1-req-1"), mkReq("f1-req-2")}
	f2 := &collections.CollectionNode{Name: "Folder-2-sub", IsFolder: true, Expanded: true}
	for i := 0; i < 4; i++ {
		f2.Children = append(f2.Children, mkReq("f2-req-"+strconv.Itoa(i)))
	}
	f1.Children = append(f1.Children, f2)
	for i := 0; i < 4; i++ {
		f1.Children = append(f1.Children, mkReq("f1-after-"+strconv.Itoa(i)))
	}
	tail := []*collections.CollectionNode{f1}
	for i := 0; i < 25; i++ {
		tail = append(tail, mkReq("root-req-"+strconv.Itoa(i)))
	}
	root.Children = tail
	col := &collections.ParsedCollection{ID: "syn", Name: "COLLECTION", Root: root}
	collections.AssignParents(root, nil, col)

	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "requests"
	ui.ColsExpanded = true
	ui.Collections = []*collections.CollectionUI{{Data: col}}
	ui.updateVisibleCols()

	sz := image.Pt(900, 800)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	var lastRendered []string
	sidebar.DebugSticky = func(_ int, names []string) { lastRendered = names }
	defer func() { sidebar.DebugSticky = nil }()
	var reserve, bandH int
	sidebar.DebugBand = func(r, b int) { reserve, bandH = r, b }
	defer func() { sidebar.DebugBand = nil }()

	r := new(input.Router)
	now := fixedTime
	gtxFor := func(ops *op.Ops) layout.Context {
		return layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: now, Source: r.Source()}
	}
	for i := 0; i < 3; i++ {
		ops := new(op.Ops)
		ui.layoutApp(gtxFor(ops))
		r.Frame(ops)
	}
	ui.ColList.Position.First = 0
	ui.ColList.Position.Offset = 0

	dir := shotDir(t, "sticky")
	os.MkdirAll(dir, 0o755)
	cropW := ui.SidebarWidth + 8
	save := func(name string, src *image.RGBA) {
		f, _ := os.Create(filepath.Join(dir, name+".png"))
		defer f.Close()
		png.Encode(f, src.SubImage(image.Rect(0, 0, cropW, sz.Y)))
	}

	abs := func() int {
		p := ui.ColList.Position.Offset
		for i := 0; i < ui.ColList.Position.First && i < len(ui.VisibleCols); i++ {
			h := ui.VisibleCols[i].RowHeightPx
			if h <= 0 {
				h = ui.colRowH
			}
			p += h
		}
		return p
	}
	prevEff := abs() - reserve
	for frame := 0; frame < 60; frame++ {
		r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(120, 420), Scroll: f32.Pt(0, 4)})
		now = now.Add(16 * time.Millisecond)
		ops := new(op.Ops)
		ui.layoutApp(gtxFor(ops))
		r.Frame(ops)
		win.Frame(ops)
		img := image.NewRGBA(image.Rectangle{Max: win.Size()})
		win.Screenshot(img)
		eff := abs() - reserve
		name := "?"
		if f := ui.ColList.Position.First; f >= 0 && f < len(ui.VisibleCols) {
			name = ui.VisibleCols[f].Name
		}
		t.Logf("syn %02d reserve=%d band=%d First=%d Off=%d eff=%d (d%+d) top=%q rendered=%v",
			frame, reserve, bandH, ui.ColList.Position.First, ui.ColList.Position.Offset, eff, eff-prevEff, name, lastRendered)
		prevEff = eff
		save("syn_"+padZero(strconv.Itoa(frame), 2), img)
	}
}

func tasksScenes() []scene {
	return []scene{
		{"tasks-node-menu-export", func(ui *AppUI) {
			withTab(ui)
			ui.ColsExpanded = true
			root := ui.VisibleCols[0]
			root.MenuOpen = true
			root.SubMenu.SetPath(4, 0)
		}},
		{"tasks-separators", func(ui *AppUI) {
			withTab(ui)
			ui.ColsExpanded, ui.EnvsExpanded, ui.ScriptsExpanded = true, true, true
			second := &collections.CollectionNode{Name: "Billing", IsFolder: true, Expanded: false}
			col2 := &collections.ParsedCollection{ID: "col2", Name: "Billing", Root: second}
			collections.AssignParents(second, nil, col2)
			ui.Collections = append(ui.Collections, collections.NewSeparator(""), &collections.CollectionUI{Data: col2})
			ui.updateVisibleCols()
			ui.Environments = append(ui.Environments,
				&environments.EnvironmentUI{Data: &model.ParsedEnvironment{ID: "sep_e"}, IsSeparator: true},
				&environments.EnvironmentUI{Data: &model.ParsedEnvironment{ID: "env2", Name: "Prod"}},
			)
			ed := flow.NewEditor()
			ed.CreateNew()
			_, _ = flow.AddScenarioSeparator("")
			ed2 := flow.NewEditor()
			ed2.CreateNew()
		}},
		{"tasks-close-confirm", func(ui *AppUI) {
			withTab(ui)
			tab := ui.Tabs[0]
			tab.LinkedNode = ui.VisibleCols[0].Children[0]
			tab.URLInput.SetText("{{base_url}}/users?page=2")
			tab.IsDirty = true
			ui.requestCloseTab(0)
		}},
		{"tasks-method-get", func(ui *AppUI) {
			withTab(ui)
			ui.Tabs[0].Method = "GET"
			ui.Tabs[0].URLInput.SetText("https://api.example.com/{{$randomUUID}}")
		}},
		{"tasks-method-post", func(ui *AppUI) {
			withTab(ui)
			ui.Tabs[0].Method = "POST"
			ui.Tabs[0].URLInput.SetText("https://api.example.com/{{$randomUUID}}")
		}},
	}
}

func TestLazyFontsRenderMultilingualResponse(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.SidebarSection = "requests"
	if len(ui.Tabs) == 0 {
		ui.Tabs = []*workspace.RequestTab{workspace.NewRequestTab("multilang")}
		ui.ActiveIdx = 0
	}

	sz := image.Pt(900, 620)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	shot := func(body string) image.Image {
		ui.Tabs[ui.ActiveIdx].RespEditor.SetText(body)
		for i := 0; i < 2; i++ {
			ui.layoutApp(renderGtx(new(op.Ops), sz))
		}
		ops := new(op.Ops)
		ui.layoutApp(renderGtx(ops, sz))
		if err := win.Frame(ops); err != nil {
			t.Fatalf("frame: %v", err)
		}
		img := image.NewRGBA(image.Rectangle{Max: win.Size()})
		if err := win.Screenshot(img); err != nil {
			t.Fatalf("screenshot: %v", err)
		}
		return img
	}

	blank := shot("{\n  \"a\": 1\n}")
	filled := shot("{\n  \"ru\": \"Привет\",\n  \"zh\": \"你好世界\",\n  \"he\": \"שלום\",\n  \"th\": \"สวัสดี\",\n  \"emoji\": \"🙂🚀🎉\"\n}")

	if ink(filled) <= ink(blank) {
		t.Fatalf("multilingual body drew no additional ink (blank=%d filled=%d)", ink(blank), ink(filled))
	}
	baseHues, emojiHues := distinctHues(blank), distinctHues(filled)
	if emojiHues < baseHues+4 {
		t.Errorf("color emoji bitmaps added no hues: plain body %d, multilingual body %d", baseHues, emojiHues)
	}
}

func renderGtx(ops *op.Ops, sz image.Point) layout.Context {
	return layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
		Now:         time.Unix(1700000000, 0),
	}
}

func ink(img image.Image) int {
	b := img.Bounds()
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r>>8 > 0x90 || g>>8 > 0x90 || bl>>8 > 0x90 {
				n++
			}
		}
	}
	return n
}

func distinctHues(img image.Image) int {
	b := img.Bounds()
	seen := map[uint32]bool{}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r32, g32, b32, _ := img.At(x, y).RGBA()
			r, g, bl := r32>>8, g32>>8, b32>>8
			maxc, minc := max3(r, g, bl), min3(r, g, bl)
			if maxc-minc < 0x50 {
				continue
			}
			seen[(r>>5)<<10|(g>>5)<<5|(bl>>5)] = true
		}
	}
	return len(seen)
}

func max3(a, b, c uint32) uint32 {
	if b > a {
		a = b
	}
	if c > a {
		a = c
	}
	return a
}

func min3(a, b, c uint32) uint32 {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}

func TestMinimizingAMaximizedWindowKeepsItMaximizedOnDisk(t *testing.T) {
	for _, start := range []app.WindowMode{app.Maximized, app.Fullscreen} {
		rig := newUIRig(t, image.Pt(1200, 800))
		u := rig.ui
		u.winShown = true
		u.winMode = start
		u.TitleBar.Maximized = true
		u.saveNeeded = false
		want := u.buildStateSnapshot().WindowMode

		u.applyWindowConfig(app.Windowed, true)

		if u.winMode != start {
			t.Errorf("minimizing a window in mode %v switched the remembered mode to %v", start, u.winMode)
		}
		if got := u.buildStateSnapshot().WindowMode; got != want || got == "" {
			t.Errorf("the state written to disk for a minimized window says %q, want %q", got, want)
		}
		if u.saveNeeded {
			t.Error("minimizing must not schedule a state save with the wrong mode")
		}
		if !u.TitleBar.Maximized {
			t.Error("the title bar forgot the window was maximized while it was minimized")
		}

		u.applyWindowConfig(app.Windowed, false)
		if u.winMode != app.Windowed || !u.saveNeeded || u.TitleBar.Maximized {
			t.Errorf("a real restore to a normal window must still be recorded: mode=%v save=%v", u.winMode, u.saveNeeded)
		}
	}
}

func TestWindowModeChangesAreIgnoredBeforeTheWindowIsShown(t *testing.T) {
	if mode, changed := nextWindowMode(app.Maximized, app.Windowed, false, false); mode != app.Maximized || changed {
		t.Errorf("a config event before the first show changed the mode to %v (changed=%v)", mode, changed)
	}
	if mode, changed := nextWindowMode(app.Windowed, app.Maximized, true, false); mode != app.Maximized || !changed {
		t.Errorf("maximizing a shown window gave %v (changed=%v)", mode, changed)
	}
	if _, changed := nextWindowMode(app.Maximized, app.Maximized, true, false); changed {
		t.Error("an unchanged mode must not ask for a save")
	}
}

func stubMinimized(t *testing.T, v bool) {
	t.Helper()
	prev := minimizedWindow
	minimizedWindow = func(uintptr) bool { return v }
	t.Cleanup(func() { minimizedWindow = prev })
}

func TestRunFramelessDrainsStalledTasksInOrderAndSaves(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	stubMinimized(t, false)

	ui.runFrameless()
	if ui.frameless {
		t.Fatal("an idle window must not switch to frameless mode")
	}

	col := colWithID("frameless-col")
	var order []int
	for i := 0; i < 3; i++ {
		ui.postUI(func() {
			order = append(order, i)
			if i == 1 {
				ui.saveState()
				ui.markCollectionDirty(col)
			}
		})
	}
	ui.runFrameless()
	if len(order) != 0 || ui.frameless {
		t.Fatalf("tasks ran before a frame could take them: %v", order)
	}

	ui.uiTaskMu.Lock()
	ui.uiTaskSince = time.Now().Add(-2 * uiFramelessDelay)
	ui.uiTaskMu.Unlock()
	ui.runFrameless()
	if len(order) != 3 || order[0] != 0 || order[1] != 1 || order[2] != 2 {
		t.Fatalf("order = %v, want [0 1 2]", order)
	}
	if !ui.frameless {
		t.Fatal("frameless mode was not latched")
	}

	ui.saveMarkedAt = time.Now().Add(-2 * stateSaveDebounce)
	ui.dirtyCollections[col.ID].last = time.Now().Add(-2 * collectionSaveDebounce)
	ui.runFrameless()
	waitBackgroundSaves(ui)
	if ui.saveNeeded || len(ui.dirtyCollections) != 0 {
		t.Fatalf("saves still pending: state=%v collections=%d", ui.saveNeeded, len(ui.dirtyCollections))
	}
	if _, err := os.Stat(persist.StateFilePath()); err != nil {
		t.Errorf("state not written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(persist.CollectionsDir(), col.ID+".json")); err != nil {
		t.Errorf("collection not written: %v", err)
	}

	ui.runFrameless()
	ui.drainUITasks()
	if len(order) != 3 {
		t.Errorf("tasks ran again: %v", order)
	}
}

func TestRunFramelessMinimizedRunsAtOnce(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	stubMinimized(t, true)

	ran := 0
	ui.postUI(func() { ran++ })
	ui.runFrameless()
	if ran != 1 || !ui.frameless {
		t.Fatalf("ran = %d, frameless = %v", ran, ui.frameless)
	}
	ui.postUI(func() { ran++ })
	stubMinimized(t, false)
	ui.runFrameless()
	if ran != 2 {
		t.Fatalf("a latched frameless window must keep draining, ran = %d", ran)
	}
}

func TestPostUIWaitingTracksOldestTask(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	if ui.uiTasksWaiting(0) {
		t.Fatal("an empty queue is not waiting")
	}
	ui.postUI(func() {})
	first := ui.uiTaskSince
	ui.postUI(func() {})
	if !ui.uiTaskSince.Equal(first) {
		t.Error("a later task moved the oldest timestamp")
	}
	if !ui.uiTasksWaiting(0) || ui.uiTasksWaiting(time.Hour) {
		t.Error("uiTasksWaiting does not compare against the oldest task")
	}
	ui.drainUITasks()
	if !ui.uiTaskSince.IsZero() || ui.uiTasksWaiting(0) {
		t.Error("draining did not reset the queue clock")
	}
}

func TestTableMenuClosesOnOutsideClick(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	tab := workspace.NewRequestTab("table")
	u.Tabs = append(u.Tabs, tab)
	u.ActiveIdx = 0
	t.Cleanup(func() {
		tab.CancelRequest()
		tab.MarkClosed()
	})
	draw := func() { rig.frame(func(gtx layout.Context) { u.layoutApp(gtx) }) }
	draw()
	for _, open := range []*bool{&tab.RespTable.MenuOpen, &tab.ReqTable.MenuOpen} {
		*open = true
		draw()
		if !u.popupOpen || !tab.ContextMenuOpen() {
			t.Fatal("an open table menu must count as a popup")
		}
		pos := f32.Pt(300, 400)
		rig.r.Queue(
			pointer.Event{Kind: pointer.Move, Position: pos, Source: pointer.Mouse},
			pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
			pointer.Event{Kind: pointer.Release, Position: pos, Source: pointer.Mouse},
		)
		draw()
		draw()
		if *open || tab.ContextMenuOpen() {
			t.Error("a left click outside the table menu must close it")
		}
	}
	tab.RespTable.MenuOpen, tab.ReqTable.MenuOpen = true, true
	tab.CloseContextMenus()
	if tab.RespTable.MenuOpen || tab.ReqTable.MenuOpen {
		t.Error("CloseContextMenus must close the table menus")
	}
}
