package theme

import (
	"image/color"
	"testing"

	"rete/internal/model"
)

func TestCustomThemeKeepsTranslucentFills(t *testing.T) {
	for _, def := range Registry {
		base := PaletteFor(def.ID, nil)
		ct := model.CustomTheme{ID: "c-" + def.ID, BasedOn: def.ID, Palette: PaletteToOverride(base), Syntax: SyntaxToOverride(base.Syntax)}
		got := PaletteFor(ct.ID, []model.CustomTheme{ct})
		if got != base {
			t.Errorf("%s: a custom theme created from it differs from it: AccentDim %v -> %v, VarFound %v -> %v, VarMissing %v -> %v, DividerLight %v -> %v, BgDragGhost %v -> %v",
				def.ID, base.AccentDim, got.AccentDim, base.VarFound, got.VarFound, base.VarMissing, got.VarMissing, base.DividerLight, got.DividerLight, base.BgDragGhost, got.BgDragGhost)
		}
	}
	p := ApplyOverride(Dark, model.ThemeColorOverride{AccentDim: "#ff8800", DividerLight: "#00ff00", Fg: "#eeeeee"})
	if p.AccentDim != (color.NRGBA{R: 0xff, G: 0x88, A: Dark.AccentDim.A}) {
		t.Errorf("overriding the selected-row tint must keep it a tint, got %v", p.AccentDim)
	}
	if p.DividerLight.A != Dark.DividerLight.A {
		t.Errorf("overriding the divider must keep its translucency, got %v", p.DividerLight)
	}
	if p.Fg != (color.NRGBA{R: 0xee, G: 0xee, B: 0xee, A: 255}) {
		t.Errorf("an opaque colour is replaced as typed, got %v", p.Fg)
	}
}

func TestIsValidID(t *testing.T) {
	customs := []model.CustomTheme{{ID: "my-custom"}}

	if !IsValidID("dark", nil) {
		t.Error("builtin 'dark' should be valid")
	}
	if !IsValidID("light", nil) {
		t.Error("builtin 'light' should be valid")
	}
	if !IsValidID("monokai", customs) {
		t.Error("builtin 'monokai' should be valid")
	}
	if !IsValidID("my-custom", customs) {
		t.Error("custom theme should be valid")
	}
	if IsValidID("my-custom", nil) {
		t.Error("custom not in list should be invalid")
	}
	if IsValidID("not-a-theme", customs) {
		t.Error("unknown id should be invalid")
	}
	if IsValidID("", customs) {
		t.Error("empty id should be invalid")
	}
	if IsValidID("", nil) {
		t.Error("empty id should be invalid (no customs)")
	}
}

func TestPaletteFor_Builtin(t *testing.T) {
	p := PaletteFor("dark", nil)
	if p.Bg != Dark.Bg {
		t.Errorf("expected Dark palette for 'dark', got Bg=%v", p.Bg)
	}
	p = PaletteFor("light", nil)
	if p.Bg != Light.Bg {
		t.Errorf("expected Light palette for 'light', got Bg=%v", p.Bg)
	}
}

func TestPaletteFor_UnknownFallsBackToDark(t *testing.T) {
	p := PaletteFor("does-not-exist", nil)
	if p.Bg != Dark.Bg {
		t.Errorf("unknown id should fall back to Dark, got Bg=%v", p.Bg)
	}
}

func TestPaletteFor_CustomWithKnownBase(t *testing.T) {
	customs := []model.CustomTheme{{
		ID:      "custom-light",
		Name:    "Custom Light",
		BasedOn: "light",
		Palette: model.ThemeColorOverride{Bg: "#123456"},
	}}
	p := PaletteFor("custom-light", customs)
	want := color.NRGBA{R: 0x12, G: 0x34, B: 0x56, A: 255}
	if p.Bg != want {
		t.Errorf("override not applied: got Bg=%v want %v", p.Bg, want)
	}

	if p.Fg != Light.Fg {
		t.Errorf("non-overridden Fg should come from base Light, got %v", p.Fg)
	}
}

func TestPaletteFor_CustomMissingBaseDefaultsToDark(t *testing.T) {
	customs := []model.CustomTheme{{
		ID:      "orphan",
		BasedOn: "no-such-theme",
	}}
	p := PaletteFor("orphan", customs)
	if p.Bg != Dark.Bg {
		t.Errorf("missing base should default to Dark, got Bg=%v", p.Bg)
	}
}

func TestPaletteFor_CustomSelfBasedOnDoesNotRecurse(t *testing.T) {

	customs := []model.CustomTheme{{ID: "loop", BasedOn: "loop"}}
	p := PaletteFor("loop", customs)
	if p.Bg != Dark.Bg {
		t.Errorf("self-based-on should fall back to Dark, got %v", p.Bg)
	}
}

func TestPaletteToOverride_RoundTripsHexFromColor(t *testing.T) {
	ov := PaletteToOverride(Dark)
	if ov.Bg != HexFromColor(Dark.Bg) {
		t.Errorf("Bg mismatch: %s vs %s", ov.Bg, HexFromColor(Dark.Bg))
	}
	if ov.Accent != HexFromColor(Dark.Accent) {
		t.Errorf("Accent mismatch: %s", ov.Accent)
	}
	if ov.DividerLight != HexFromColor(Dark.DividerLight) {
		t.Errorf("DividerLight mismatch: %s", ov.DividerLight)
	}
}

func TestSyntaxToOverride(t *testing.T) {
	ov := SyntaxToOverride(DarkPlusSyntax)
	if ov.Plain != HexFromColor(DarkPlusSyntax.Plain) {
		t.Errorf("Plain mismatch")
	}
	if ov.Bracket2 != HexFromColor(DarkPlusSyntax.Brackets[2]) {
		t.Errorf("Bracket2 mismatch: %s", ov.Bracket2)
	}
}
