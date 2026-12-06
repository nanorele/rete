package settings

import (
	"image"
	"testing"

	"rete/internal/model"
	"rete/internal/ui/theme"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func TestAuditDefaultHeadersMultiLine(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Category = 2
	rig.frames(2)
	rig.e.DefaultHdrEdit.SetText("Accept: application/json\nX-Trace: 1")
	rig.frames(2)
	if got := rig.e.DefaultHdrEdit.Text(); got != "Accept: application/json\nX-Trace: 1" {
		t.Fatalf("the default headers field must keep one header per line, got %q", got)
	}
	end := rig.e.DefaultHdrEdit.Len()
	rig.e.DefaultHdrEdit.SetCaret(end, end)
	rig.e.DefaultHdrEdit.Insert("\nX-More: 2")
	if got := len(textToHeaders(rig.e.DefaultHdrEdit.Text())); got != 3 {
		t.Errorf("typing a new line must add a header, parsed %d header(s) from %q", got, rig.e.DefaultHdrEdit.Text())
	}
}

func TestAuditResetAllClearsSyntax(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)
	rig.e.putThemeOverride(0, "#111111")
	rig.e.putOverride(0, "#222222")
	rig.e.SyntaxOverrideEditors[0].SetText("#222222")
	rig.frame()
	rig.clickN(&rig.e.ThemeColorResetAllBtn, 1)
	if rig.e.Draft.SyntaxOverrides != nil {
		t.Errorf("Reset all in the colours header must also drop the syntax overrides listed under it, got %+v", rig.e.Draft.SyntaxOverrides)
	}
	if got := rig.e.SyntaxOverrideEditors[0].Text(); got != "" {
		t.Errorf("syntax editor not cleared: %q", got)
	}
}

func TestAuditHTTPGridsWrapWhenNarrow(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	gtx := rig.gtx()
	gtx.Constraints = layout.Constraints{Max: image.Pt(200, 4000)}
	if d := methodGrid(rig.host.Theme, rig.e, gtx); d.Size.Y <= 28 {
		t.Errorf("8 method tiles in 200px must wrap to several rows, grid height %d", d.Size.Y)
	}
	if d := acceptEncodingGrid(rig.host.Theme, rig.e, gtx); d.Size.Y <= 28 {
		t.Errorf("8 encoding tiles in 200px must wrap to several rows, grid height %d", d.Size.Y)
	}
	gtx.Constraints = layout.Constraints{Max: image.Pt(900, 4000)}
	if d := methodGrid(rig.host.Theme, rig.e, gtx); d.Size.Y != 28 || d.Size.X != 900 {
		t.Errorf("a wide method grid must stay on one full-width row, got %v", d.Size)
	}
}

func TestAuditCustomThemeDeleteStaysInTile(t *testing.T) {
	th := material.NewTheme()
	var btn, del widget.Clickable
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 2, PxPerSp: 2},
		Constraints: layout.Constraints{Max: image.Pt(2000, 2000)},
	}
	const tileW, tileH = 280, 144
	d := themeTileFixedCustom(th, &btn, &del, theme.Registry[0], false, true, tileW, tileH, false)(gtx)
	if d.Size.X != tileW {
		t.Errorf("at 2x scale the delete button must stay inside the %dpx tile, the tile stack is %dpx wide", tileW, d.Size.X)
	}
}

func TestAuditCreateThemeOnEnter(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.frame()
	rig.clickN(&rig.e.NewThemeBtn, 1)
	rig.frames(2)
	rig.e.NewThemeNameEditor.SetText("Ocean")
	rig.r.Source().Execute(key.FocusCmd{Tag: &rig.e.NewThemeNameEditor})
	rig.frames(2)
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	rig.frames(2)
	if len(rig.e.Draft.CustomThemes) != 1 {
		t.Fatalf("Enter in the name field must create the theme, custom themes = %d", len(rig.e.Draft.CustomThemes))
	}
	if rig.e.NewThemeDialogOpen {
		t.Error("creating a theme must close the dialog")
	}
}

func TestAuditStepperFocusMapReset(t *testing.T) {
	cur := model.DefaultSettings()
	e := NewEditor(cur)
	intStepperUpdate(makeGtx(200, 30), &e.UISizeEditor, 14, 10, 28)
	if len(stepperWasFocused) == 0 {
		t.Fatal("setup: the stepper must be tracked")
	}
	NewEditor(cur)
	if n := len(stepperWasFocused); n != 0 {
		t.Errorf("a new settings editor must not keep the editors of the previous one alive, %d tracked", n)
	}
}

func TestAuditApplyKeepsHTTPClient(t *testing.T) {
	resetHTTPClient(t)
	s := model.DefaultSettings()
	Apply(nil, s)
	c := HTTPClient
	s.Theme = "light"
	s.UITextSize++
	Apply(nil, s)
	if HTTPClient != c {
		t.Error("a non-network settings change must keep the HTTP client and its idle connections")
	}
	s.Proxy = "http://127.0.0.1:8899"
	Apply(nil, s)
	if HTTPClient == c {
		t.Error("a proxy change must rebuild the HTTP client")
	}
}

func TestAuditCreateThemeEmptyNameShowsHint(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.frame()
	rig.clickN(&rig.e.NewThemeBtn, 1)
	rig.clickN(&rig.e.NewThemeCreateBtn, 1)
	if !rig.e.NewThemeNameMissing {
		t.Fatal("Create with an empty name must flag the missing name")
	}
	if len(rig.e.Draft.CustomThemes) != 0 || !rig.e.NewThemeDialogOpen {
		t.Fatal("Create with an empty name must keep the dialog open and add nothing")
	}
	rig.e.NewThemeNameEditor.SetText("Ocean")
	rig.clickN(&rig.e.NewThemeCreateBtn, 1)
	if len(rig.e.Draft.CustomThemes) != 1 || rig.e.NewThemeNameMissing {
		t.Errorf("a named theme must be created and the hint cleared, themes=%d missing=%v", len(rig.e.Draft.CustomThemes), rig.e.NewThemeNameMissing)
	}
}
