package theme

import (
	"image/color"
	"testing"

	"rete/internal/model"
)

type contrastCheck struct {
	group string
	what  string
	fg    color.NRGBA
	bg    color.NRGBA
	min   float32
}

func TestOverrideContrastGuard(t *testing.T) {
	restoreThemeAfter(t)
	for _, def := range Registry {
		base := PaletteFor(def.ID, nil)

		deliberate := Mix(base.Bg, base.Fg, 0.5)
		deliberate = Legible(deliberate, OverrideContrast+0.2, base.TextSurfaces()...)
		p := ApplyOverride(base, model.ThemeColorOverride{FgMuted: HexFromColor(deliberate)})
		Apply(p)
		if FgMuted != deliberate {
			t.Errorf("%s: a deliberate FgMuted override at %.2f:1 was changed from %v to %v", def.ID, ContrastRatio(deliberate, base.Bg), deliberate, FgMuted)
		}

		near := Mix(base.Bg, base.Fg, 0.12)
		hex := HexFromColor(near)
		p = ApplyOverride(base, model.ThemeColorOverride{Fg: hex, FgMuted: hex, FgDim: hex, FgHint: hex, AccentFg: HexFromColor(base.Accent), DangerFg: HexFromColor(base.Danger)})
		p.Syntax = ApplySyntaxOverride(p.Syntax, model.ThemeSyntaxOverride{Plain: hex, String: hex, Comment: hex})
		Apply(p)
		for _, c := range []contrastCheck{
			{"", "Fg on Bg", Fg, Bg, OverrideContrast},
			{"", "Fg on BgField", Fg, BgField, OverrideContrast},
			{"", "Fg on BgHover", Fg, BgHover, OverrideContrast},
			{"", "FgMuted on Bg", FgMuted, Bg, OverrideContrast},
			{"", "FgDim on BgDark", FgDim, BgDark, OverrideContrast},
			{"", "FgHint on BgField", FgHint, BgField, OverrideContrast},
			{"", "AccentFg on Accent", AccentFg, Accent, OverrideContrast},
			{"", "DangerFg on Danger", DangerFg, Danger, OverrideContrast},
			{"", "Syntax.Plain on Bg", Syntax.Plain, Bg, OverrideContrast},
			{"", "Syntax.String on BgField", Syntax.String, BgField, OverrideContrast},
			{"", "Syntax.Comment on Bg", Syntax.Comment, Bg, OverrideContrast},
			{"", "BtnPrimaryFg on BtnPrimary", BtnPrimaryFg, BtnPrimary, TextContrast},
			{"", "AccentText on Bg", AccentText, Bg, TextContrast},
			{"", "DangerText on BgField", DangerText, BgField, TextContrast},
			{"", "GET on Bg", MethodGet, Bg, TextContrast},
			{"", "DELETE on BgField", MethodDelete, BgField, TextContrast},
			{"", "FocusRing on Bg", FocusRing, Bg, IconContrast},
		} {
			if got := ContrastRatio(c.fg, c.bg); got < c.min-0.005 {
				t.Errorf("%s with unreadable overrides: %s is %.2f < %.1f (%v on %v)", def.ID, c.what, got, c.min, c.fg, c.bg)
			}
		}

		surface := HexFromColor(base.Fg)
		flipped := ApplyOverride(base, model.ThemeColorOverride{
			Bg: surface, BgDark: surface, BgField: surface, BgMenu: surface, BgPopup: surface,
			BgHover: surface, BgSecondary: surface, BgLoadMore: surface,
		})
		Apply(flipped)
		for _, c := range []contrastCheck{
			{"", "Fg on Bg", Fg, Bg, OverrideContrast},
			{"", "FgMuted on Bg", FgMuted, Bg, OverrideContrast},
			{"", "AccentText on Bg", AccentText, Bg, TextContrast},
			{"", "DangerText on BgMenu", DangerText, BgMenu, TextContrast},
			{"", "POST on Bg", MethodPost, Bg, TextContrast},
			{"", "PUT on BgHover", MethodPut, BgHover, TextContrast},
			{"", "BtnPrimaryFg on BtnPrimary", BtnPrimaryFg, BtnPrimary, TextContrast},
			{"", "FocusRing on Bg", FocusRing, Bg, IconContrast},
		} {
			if got := ContrastRatio(c.fg, c.bg); got < c.min-0.005 {
				t.Errorf("%s with the background overridden to the text colour: %s is %.2f < %.1f (%v on %v)", def.ID, c.what, got, c.min, c.fg, c.bg)
			}
		}
	}
}

func TestApply_GlobalsAndDerivedFallbacks(t *testing.T) {

	saveBg, saveFg, saveAcc, saveAccFg := Bg, Fg, Accent, AccentFg
	saveDan, saveDanFg, saveSyn := Danger, DangerFg, Syntax
	defer func() {
		Bg, Fg, Accent, AccentFg = saveBg, saveFg, saveAcc, saveAccFg
		Danger, DangerFg, Syntax = saveDan, saveDanFg, saveSyn
	}()

	p := Palette{
		Bg:     color.NRGBA{R: 30, G: 30, B: 30, A: 255},
		Fg:     color.NRGBA{R: 200, G: 200, B: 200, A: 255},
		Accent: color.NRGBA{R: 14, G: 99, B: 156, A: 255},
		Danger: color.NRGBA{R: 200, G: 50, B: 50, A: 255},
	}
	Apply(p)
	if Bg != p.Bg || Fg != p.Fg {
		t.Error("Apply did not copy core fields")
	}
	if (AccentFg == color.NRGBA{}) {
		t.Error("AccentFg should be derived when zero")
	}
	if (DangerFg == color.NRGBA{}) {
		t.Error("DangerFg should be derived when zero")
	}
	if (Syntax == SyntaxPalette{}) {
		t.Error("Syntax should be derived when zero")
	}

	p2 := p
	p2.AccentFg = color.NRGBA{R: 7, G: 8, B: 9, A: 255}
	p2.DangerFg = color.NRGBA{R: 17, G: 18, B: 19, A: 255}
	p2.Syntax = MonokaiSyntax
	Apply(p2)
	if AccentFg != p2.AccentFg {
		t.Errorf("AccentFg should be preserved, got %v", AccentFg)
	}
	if DangerFg != p2.DangerFg {
		t.Errorf("DangerFg should be preserved, got %v", DangerFg)
	}
	if Syntax != MonokaiSyntax {
		t.Error("Syntax should be preserved")
	}
}

func TestApplyMethodAndMethodFor(t *testing.T) {
	save := MethodPalette{
		Get: MethodGet, Post: MethodPost, Put: MethodPut,
		Delete: MethodDelete, Head: MethodHead, Patch: MethodPatch,
		Options: MethodOptions, Query: MethodQuery, Fallback: MethodFallback,
	}
	defer ApplyMethod(save)

	ApplyMethod(MethodLight)
	if MethodGet != MethodLight.Get || MethodFallback != MethodLight.Fallback {
		t.Error("ApplyMethod did not propagate to globals")
	}
	ApplyMethod(MethodDark)
	if MethodGet != MethodDark.Get {
		t.Error("ApplyMethod (dark) did not propagate")
	}

	if MethodFor(color.NRGBA{R: 240, G: 240, B: 240, A: 255}) != MethodLight {
		t.Error("light bg should pick MethodLight")
	}
	if MethodFor(color.NRGBA{R: 20, G: 20, B: 20, A: 255}) != MethodDark {
		t.Error("dark bg should pick MethodDark")
	}
}

func TestMethodColor(t *testing.T) {
	tests := []struct {
		method   string
		expected color.NRGBA
	}{
		{"GET", MethodGet},
		{"POST", MethodPost},
		{"PUT", MethodPut},
		{"DELETE", MethodDelete},
		{"HEAD", MethodHead},
		{"PATCH", MethodPatch},
		{"OPTIONS", MethodOptions},
		{"QUERY", MethodQuery},
		{"UNKNOWN", MethodFallback},
		{"", MethodFallback},
	}

	for _, tc := range tests {
		got := MethodColor(tc.method)
		if got != tc.expected {
			t.Errorf("expected %v for %s, got %v", tc.expected, tc.method, got)
		}
	}
}
