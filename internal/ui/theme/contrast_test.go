package theme

import (
	"fmt"
	"image/color"
	"sort"
	"strings"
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

const (
	searchTextFloor = SearchTextContrast - 0.1
	searchFillFloor = 1.4
)

type namedColor struct {
	name string
	col  color.NRGBA
}

func appliedSurfaces() []namedColor {
	return []namedColor{
		{"Bg", Bg}, {"BgDark", BgDark}, {"BgField", BgField}, {"BgMenu", BgMenu}, {"BgPopup", BgPopup},
		{"BgHover", BgHover}, {"BgSecondary", BgSecondary}, {"BgLoadMore", BgLoadMore},
	}
}

func appliedSelectedRows() []namedColor {
	return []namedColor{
		{"sel/Bg", Composite(AccentDim, Bg)}, {"sel/BgDark", Composite(AccentDim, BgDark)},
		{"sel/BgField", Composite(AccentDim, BgField)}, {"sel/BgHover", Composite(AccentDim, BgHover)},
	}
}

func appliedEditorSurfaces() []namedColor {
	return []namedColor{{"Bg", Bg}, {"BgField", BgField}, {"KVSurface", Mix(Bg, BgField, 0.4)}}
}

func appliedChecks() []contrastCheck {
	var out []contrastCheck
	add := func(group, fgName string, fg color.NRGBA, min float32, bgs ...namedColor) {
		for _, bg := range bgs {
			out = append(out, contrastCheck{group, fgName + " on " + bg.name, fg, bg.col, min})
		}
	}
	textSurfaces := append(appliedSurfaces(), appliedSelectedRows()...)
	add("Fg", "Fg", Fg, TextContrast, textSurfaces...)
	add("Fg", "Fg", Fg, TextContrast, namedColor{"Selection/Bg", Composite(Selection, Bg)}, namedColor{"Selection/BgField", Composite(Selection, BgField)})
	add("FgHint", "FgHint", FgHint, TextContrast, textSurfaces...)
	add("FgMuted", "FgMuted", FgMuted, TextContrast, textSurfaces...)
	add("FgDim", "FgDim", FgDim, TextContrast, textSurfaces...)

	add("onFill", "AccentFg", AccentFg, TextContrast, namedColor{"Accent", Accent}, namedColor{"AccentHover", AccentHover})
	add("onFill", "DangerFg", DangerFg, TextContrast, namedColor{"Danger", Danger}, namedColor{"Cancel", Cancel})
	add("onFill", "CloseHoverFg", CloseHoverFg, TextContrast, namedColor{"CloseHover", CloseHover})
	add("onFill", "BtnPrimaryFg", BtnPrimaryFg, TextContrast,
		namedColor{"BtnPrimary/Bg", Composite(BtnPrimary, Bg)},
		namedColor{"BtnPrimary/BgField", Composite(BtnPrimary, BgField)},
		namedColor{"BtnPrimary/BgDark", Composite(BtnPrimary, BgDark)})

	links := []namedColor{{"Bg", Bg}, {"BgDark", BgDark}, {"BgField", BgField}, {"BgMenu", BgMenu}, {"BgPopup", BgPopup}, {"BgHover", BgHover}}
	add("AccentText", "AccentText", AccentText, TextContrast, links...)
	add("DangerText", "DangerText", DangerText, TextContrast, links...)

	methodBgs := append([]namedColor{{"Bg", Bg}, {"BgHover", BgHover}, {"BgField", BgField}, {"BgDark", BgDark}}, appliedSelectedRows()...)
	for _, m := range []string{"GET", "POST", "PUT", "DELETE", "HEAD", "PATCH", "OPTIONS", "QUERY", "?"} {
		add("method", m, MethodColor(m), TextContrast, methodBgs...)
	}

	editors := appliedEditorSurfaces()
	tokens := []namedColor{
		{"Plain", Syntax.Plain}, {"String", Syntax.String}, {"Number", Syntax.Number}, {"Bool", Syntax.Bool},
		{"Null", Syntax.Null}, {"Key", Syntax.Key}, {"Punctuation", Syntax.Punctuation}, {"Operator", Syntax.Operator},
		{"Keyword", Syntax.Keyword}, {"Type", Syntax.Type},
	}
	for _, tok := range tokens {
		add("syntax", tok.name, tok.col, TextContrast, editors...)
	}
	add("comment", "Comment", Syntax.Comment, IconContrast, editors...)
	for i, b := range Syntax.Brackets {
		add("bracket", fmt.Sprintf("Bracket%d", i), b, IconContrast, editors...)
	}
	for _, tok := range append(tokens, namedColor{"Comment", Syntax.Comment}) {
		for _, bg := range editors {
			active := SearchFill(tok.col, bg.col, true)
			rest := Composite(SearchFill(tok.col, bg.col, false), bg.col)
			out = append(out,
				contrastCheck{"search", tok.name + " on active match/" + bg.name, tok.col, active, searchTextFloor},
				contrastCheck{"search", tok.name + " on match/" + bg.name, tok.col, rest, searchTextFloor},
				contrastCheck{"searchFill", "active match of " + tok.name + " on " + bg.name, active, bg.col, searchFillFloor},
			)
		}
	}

	add("disabled", "FgDisabled", FgDisabled, DisabledContrast, appliedSurfaces()...)
	add("border", "Border", Border, BorderContrast, namedColor{"Bg", Bg})
	add("border", "BorderLight", BorderLight, BorderContrast, namedColor{"Bg", Bg})
	add("thumb", "ScrollThumb", Composite(ScrollThumb, Bg), ThumbContrast, namedColor{"Bg", Bg})
	add("thumb", "EditorScroll", EditorScroll, ThumbContrast, editors...)

	add("focus", "FocusRing", FocusRing, IconContrast, namedColor{"Bg", Bg}, namedColor{"BgField", BgField}, namedColor{"BgDark", BgDark}, namedColor{"FocusRingInner", FocusRingInner})
	for _, fill := range []namedColor{{"Accent", Accent}, {"BtnPrimary", Composite(BtnPrimary, Bg)}} {
		best := FocusRing
		if ContrastRatio(FocusRingInner, fill.col) > ContrastRatio(FocusRing, fill.col) {
			best = FocusRingInner
		}
		add("focus", "focus ring pair", best, IconContrast, fill)
	}
	return out
}

func contrastFailures(id string) []string {
	type worst struct {
		ratio float32
		min   float32
		what  string
		n     int
	}
	groups := map[string]*worst{}
	for _, c := range appliedChecks() {
		bg := c.bg
		bg.A = 255
		got := ContrastRatio(c.fg, bg)
		if got >= c.min {
			continue
		}
		w := groups[c.group]
		if w == nil {
			w = &worst{ratio: got, min: c.min, what: c.what}
			groups[c.group] = w
		}
		w.n++
		if got < w.ratio {
			w.ratio, w.min, w.what = got, c.min, c.what
		}
	}
	if d, f := ContrastRatio(FgDisabled, Bg), ContrastRatio(Fg, Bg); d*1.5 > f {
		groups["disabledVsFg"] = &worst{ratio: d, min: f / 1.5, what: "FgDisabled must stay clearly below Fg on Bg", n: 1}
	}
	names := make([]string, 0, len(groups))
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	var out []string
	for _, g := range names {
		w := groups[g]
		out = append(out, fmt.Sprintf("%-20s %-12s %2d pairs, worst %.2f < %.1f  %s", id, g, w.n, w.ratio, w.min, w.what))
	}
	return out
}

func restoreThemeAfter(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { Apply(Dark) })
}

func TestPaletteContrastGuarantee(t *testing.T) {
	restoreThemeAfter(t)
	var all []string
	for _, def := range Registry {
		Apply(PaletteFor(def.ID, nil))
		all = append(all, contrastFailures(def.ID)...)
	}
	if len(all) > 0 {
		t.Errorf("contrast failures (theme, group, failing pairs, worst pair):\n%s", strings.Join(all, "\n"))
	}
}

func TestPaletteContrastKeepsReadableColours(t *testing.T) {
	restoreThemeAfter(t)
	for _, def := range Registry {
		p := def.Palette
		if Harden(p) != p {
			t.Errorf("%s: a registered palette is not a fixed point of Harden", def.ID)
		}
		if Guard(p) != p {
			t.Errorf("%s: Guard moved colours of a built-in palette", def.ID)
		}
	}
	raw := MakeTheme(
		color.NRGBA{R: 30, G: 30, B: 30, A: 255},
		color.NRGBA{R: 230, G: 230, B: 230, A: 255},
		color.NRGBA{R: 120, G: 190, B: 255, A: 255},
		color.NRGBA{R: 255, G: 120, B: 120, A: 255},
		false,
	)
	Apply(raw)
	if Fg != raw.Fg || Accent != raw.Accent || Danger != raw.Danger {
		t.Errorf("readable Fg/Accent/Danger were changed: %v %v %v", Fg, Accent, Danger)
	}
	if AccentText != raw.Accent || DangerText != raw.Danger {
		t.Errorf("a fill that already reads as text was changed: AccentText %v DangerText %v", AccentText, DangerText)
	}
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
