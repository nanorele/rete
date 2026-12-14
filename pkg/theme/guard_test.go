package theme

import (
	"image/color"
	"testing"
)

func chroma(c color.NRGBA) int {
	hi := max(int(c.R), int(c.G), int(c.B))
	lo := min(int(c.R), int(c.G), int(c.B))
	return hi - lo
}

func syntaxColors(s SyntaxPalette) map[string]color.NRGBA {
	return map[string]color.NRGBA{
		"Plain": s.Plain, "String": s.String, "Number": s.Number, "Bool": s.Bool, "Null": s.Null, "Key": s.Key,
		"Punctuation": s.Punctuation, "Operator": s.Operator, "Keyword": s.Keyword, "Type": s.Type, "Comment": s.Comment,
		"Bracket0": s.Brackets[0], "Bracket1": s.Brackets[1], "Bracket2": s.Brackets[2],
	}
}

func TestAdjustForContrastOnMidToneBackground(t *testing.T) {
	bg := color.NRGBA{R: 158, G: 190, B: 211, A: 255}
	fg := color.NRGBA{R: 38, G: 127, B: 153, A: 255}
	got := AdjustForContrast(fg, bg, 3)
	if r := ContrastRatio(got, bg); r < 3 {
		t.Fatalf("AdjustForContrast(%v on %v, 3) = %v with contrast %.2f: a background just under mid luminance can only be cleared by darkening", fg, bg, got, r)
	}
	if chroma(got) < 20 {
		t.Errorf("the colour lost its hue: %v", got)
	}
	if lg := Legible(fg, 3, bg); chroma(lg) < 20 {
		t.Errorf("Legible fell back to black or white although darkening reaches the ratio: %v", lg)
	}
}

func TestHardenKeepsThemeIdentity(t *testing.T) {
	for i, base := range registryBase {
		got := Registry[i].Palette
		raw := base.Palette
		if got.Bg != raw.Bg || got.BgDark != raw.BgDark || got.BgField != raw.BgField || got.BgMenu != raw.BgMenu ||
			got.BgPopup != raw.BgPopup || got.BgHover != raw.BgHover || got.BgSecondary != raw.BgSecondary ||
			got.BgLoadMore != raw.BgLoadMore || got.AccentDim != raw.AccentDim || got.VarFound != raw.VarFound ||
			got.VarMissing != raw.VarMissing || got.DividerLight != raw.DividerLight || got.White != raw.White {
			t.Errorf("%s: Harden changed a surface or a fill it must leave alone", base.ID)
		}
		if d := maxChannelDelta(got.Accent, raw.Accent); d > 16 {
			t.Errorf("%s: Accent moved by %d levels (%v -> %v)", base.ID, d, raw.Accent, got.Accent)
		}
		if d := maxChannelDelta(got.Danger, raw.Danger); d > 16 {
			t.Errorf("%s: Danger moved by %d levels (%v -> %v)", base.ID, d, raw.Danger, got.Danger)
		}
		before, after := syntaxColors(raw.Syntax), syntaxColors(got.Syntax)
		for name, c := range before {
			if chroma(c) >= 40 && chroma(after[name]) < chroma(c)/3 {
				t.Errorf("%s: syntax %s lost its hue (%v -> %v)", base.ID, name, c, after[name])
			}
		}
		if chroma(raw.Fg) >= 20 && chroma(got.Fg) < chroma(raw.Fg)/3 {
			t.Errorf("%s: Fg lost its tint (%v -> %v)", base.ID, raw.Fg, got.Fg)
		}
		for name, c := range map[string]color.NRGBA{"FgHint": got.FgHint, "FgMuted": got.FgMuted, "FgDim": got.FgDim} {
			if ContrastRatio(c, got.Bg) > ContrastRatio(got.Fg, got.Bg) {
				t.Errorf("%s: %s %v ended up stronger than Fg %v", base.ID, name, c, got.Fg)
			}
		}
		if ContrastRatio(got.FgDisabled, got.Bg)*1.5 > ContrastRatio(got.Fg, got.Bg) {
			t.Errorf("%s: FgDisabled %v is not clearly below Fg %v", base.ID, got.FgDisabled, got.Fg)
		}
	}
}

func TestHardenIsIdempotentAndGuardLeavesBuiltinsAlone(t *testing.T) {
	for _, def := range Registry {
		if Harden(def.Palette) != def.Palette {
			t.Errorf("%s: Harden is not idempotent", def.ID)
		}
		if Guard(def.Palette) != def.Palette {
			t.Errorf("%s: Guard changed a built-in palette", def.ID)
		}
	}
	if MakeTheme(registryBase[2].Palette.Bg, registryBase[2].Palette.Fg, color.NRGBA{R: 166, G: 226, B: 46, A: 255}, color.NRGBA{R: 249, G: 38, B: 114, A: 255}, false) != Harden(makeTheme(registryBase[2].Palette.Bg, registryBase[2].Palette.Fg, color.NRGBA{R: 166, G: 226, B: 46, A: 255}, color.NRGBA{R: 249, G: 38, B: 114, A: 255}, false)) {
		t.Error("MakeTheme must return a hardened palette")
	}
}

func TestGuardSkipsUnsetColours(t *testing.T) {
	p := Palette{
		Bg:     color.NRGBA{R: 30, G: 30, B: 30, A: 255},
		Fg:     color.NRGBA{R: 200, G: 200, B: 200, A: 255},
		Accent: color.NRGBA{R: 14, G: 99, B: 156, A: 255},
	}
	p.AccentFg = color.NRGBA{R: 7, G: 8, B: 9, A: 255}
	if got := Guard(p); got != p {
		t.Errorf("Guard changed a partial palette whose set pairs are above %v:1: %+v", OverrideContrast, got)
	}
	if got := Guard(Palette{}); got != (Palette{}) {
		t.Errorf("Guard changed an empty palette: %+v", got)
	}
}

func maxChannelDelta(a, b color.NRGBA) int {
	d := func(x, y uint8) int {
		v := int(x) - int(y)
		if v < 0 {
			v = -v
		}
		return v
	}
	m := d(a.R, b.R)
	if v := d(a.G, b.G); v > m {
		m = v
	}
	if v := d(a.B, b.B); v > m {
		m = v
	}
	return m
}

func TestBorderContrastFloor(t *testing.T) {
	for _, def := range Registry {
		def := def
		t.Run(def.ID, func(t *testing.T) {
			p := def.Palette
			borderMin, borderLightMin := float32(1.185), float32(1.485)
			if RelLuminance(p.Bg) > 0.5 {
				borderMin, borderLightMin = 1.375, 1.695
			}
			if r := ContrastRatio(p.Border, p.Bg); r < borderMin {
				t.Errorf("%s: Border contrast %.3f < %.3f (border=%v bg=%v)", def.Name, r, borderMin, p.Border, p.Bg)
			}
			if r := ContrastRatio(p.BorderLight, p.Bg); r < borderLightMin {
				t.Errorf("%s: BorderLight contrast %.3f < %.3f (border=%v bg=%v)", def.Name, r, borderLightMin, p.BorderLight, p.Bg)
			}
		})
	}
}
