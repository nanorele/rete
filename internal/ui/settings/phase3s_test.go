package settings

import (
	"image"
	"image/color"
	"testing"

	"rete/internal/model"
	"rete/internal/ui/colorpicker"
	"rete/internal/ui/theme"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/unit"
)

func (rig *editorRig) move(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
}

func TestF3NewThemeFormScrollsIntoViewAndFocuses(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 360))
	rig.e.Category = 0
	rig.frames(2)
	rig.clickN(&rig.e.NewThemeBtn, 1)
	rig.frames(3)
	if !rig.e.NewThemeDialogOpen {
		t.Fatal("setup: the form must be open")
	}
	if !rig.r.Source().Focused(&rig.e.NewThemeNameEditor) {
		t.Error("opening the new-theme form must focus its name field")
	}
	if rig.e.ContentList.Position.First == 0 && rig.e.ContentList.Position.Offset == 0 {
		t.Error("in a 360px window the form opens below the fold, the list must scroll to it")
	}
}

func TestF3ResetNeedsConfirmAndKeepsCustomThemes(t *testing.T) {
	rig := newEditorRig(t, image.Pt(800, 600))
	rig.e.Draft.UITextSize = 27
	rig.e.Draft.CustomThemes = []model.CustomTheme{{ID: "custom-a", Name: "A", BasedOn: "dark"}}
	rig.frame()
	rig.clickN(&rig.e.ResetBtn, 1)
	if rig.e.Draft.UITextSize != 27 {
		t.Fatal("the first click on Reset to defaults must only ask for confirmation")
	}
	rig.clickN(&rig.e.ResetBtn, 1)
	def := model.DefaultSettings()
	if rig.e.Draft.UITextSize != def.UITextSize {
		t.Fatalf("the confirming click must reset, UITextSize = %d", rig.e.Draft.UITextSize)
	}
	if len(rig.e.Draft.CustomThemes) != 1 {
		t.Errorf("Reset to defaults must keep user-created themes, got %d", len(rig.e.Draft.CustomThemes))
	}
}

func TestF3CustomThemeDeleteConfirmsAndFallsBackToBase(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Draft.CustomThemes = []model.CustomTheme{{ID: "custom-b", Name: "B", BasedOn: "light"}}
	rig.e.Draft.Theme = "custom-b"
	rig.e.Draft.ThemeOverrides = map[string]model.ThemeColorOverride{"custom-b": {}}
	rig.e.Draft.SyntaxOverrides = map[string]model.ThemeSyntaxOverride{"custom-b": {}}
	rig.frames(2)
	rig.clickN(&rig.e.CustomThemeDelBtns[0], 1)
	if len(rig.e.Draft.CustomThemes) != 1 {
		t.Fatal("the first click on a theme's delete button must only ask for confirmation")
	}
	rig.clickN(&rig.e.CustomThemeDelBtns[0], 1)
	if len(rig.e.Draft.CustomThemes) != 0 {
		t.Fatal("the confirming click must delete the theme")
	}
	if rig.e.Draft.Theme != "light" {
		t.Errorf("deleting the active custom theme must fall back to its base theme, got %q", rig.e.Draft.Theme)
	}
	if _, ok := rig.e.Draft.ThemeOverrides["custom-b"]; ok {
		t.Error("the deleted theme's colour overrides must be dropped")
	}
	if _, ok := rig.e.Draft.SyntaxOverrides["custom-b"]; ok {
		t.Error("the deleted theme's syntax overrides must be dropped")
	}
}

func TestF3EscClosesFormAndPicker(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.frame()
	esc := func() {
		rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
		rig.frames(2)
	}
	rig.clickN(&rig.e.NewThemeBtn, 1)
	rig.frames(2)
	esc()
	if rig.e.NewThemeDialogOpen {
		t.Error("Esc must close the new-theme form")
	}
	rig.e.ColorPicker.Open(colorpicker.KindTheme, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255}, colorpicker.Anchor{X: 100, Y: 100})
	rig.frames(2)
	esc()
	if rig.e.ColorPicker.IsOpen() {
		t.Error("Esc must close the colour picker")
	}
}

func TestF3SwitchLabelToggles(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.e.Category = 0
	rig.frames(2)
	hit := false
	for y := float32(40); y < 700 && !hit; y += 4 {
		for _, x := range []float32{330, 380, 430} {
			rig.move(x, y)
			if rig.e.HideTabBar.Hovered() {
				hit = true
				break
			}
		}
	}
	if !hit {
		t.Error("the title and hint of a switch row must be part of the switch's click target")
	}
}

func TestF3SettingsButtonsShowHand(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.frames(2)
	found := false
	for y := float32(40); y < 400 && !found; y += 4 {
		rig.move(60, y)
		found = rig.e.CategoryBtn[1].Hovered()
	}
	if !found {
		t.Fatal("setup: could not find the second category button")
	}
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("a settings category button must show the hand cursor, got %v", got)
	}
}

func TestF3TilesGrowWithTextSize(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	gtx := rig.gtx()
	gtx.Metric = unit.Metric{PxPerDp: 1, PxPerSp: 2.5}
	gtx.Constraints = layout.Constraints{Max: image.Pt(900, 4000)}
	if d := methodGrid(rig.host.Theme, rig.e, gtx); d.Size.Y < gtx.Sp(unit.Sp(11))+8 {
		t.Errorf("at a large UI text size the method tiles must be tall enough for their label (%dpx line), tile height %d", gtx.Sp(unit.Sp(11)), d.Size.Y)
	}
	_ = theme.Registry
}
