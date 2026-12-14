package theme

import (
	"image/color"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	searchTextFloor = SearchTextContrast - 0.1
	searchFillFloor = 1.6
	searchRestFloor = 1.25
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
		add("bracket", "Bracket"+strconv.Itoa(i), b, IconContrast, editors...)
	}
	searched := append(tokens, namedColor{"Comment", Syntax.Comment})
	for i, b := range Syntax.Brackets {
		searched = append(searched, namedColor{"Bracket" + strconv.Itoa(i), b})
	}
	for _, tok := range searched {
		for _, bg := range editors {
			active := SearchFill(tok.col, bg.col, true)
			rest := Composite(SearchFill(tok.col, bg.col, false), bg.col)
			out = append(out,
				contrastCheck{"search", tok.name + " on active match/" + bg.name, tok.col, active, searchTextFloor},
				contrastCheck{"search", tok.name + " on match/" + bg.name, tok.col, rest, searchTextFloor},
				contrastCheck{"searchFill", "active match of " + tok.name + " on " + bg.name, active, bg.col, searchFillFloor},
				contrastCheck{"searchFill", "match of " + tok.name + " on " + bg.name, rest, bg.col, searchRestFloor},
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
		out = append(out, padRight(id, 20)+" "+padRight(g, 12)+" "+padLeft(strconv.Itoa(w.n), 2)+" pairs, worst "+strconv.FormatFloat(float64(w.ratio), 'f', 2, 32)+" < "+strconv.FormatFloat(float64(w.min), 'f', 1, 32)+"  "+w.what)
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

func TestRegistry_AllIDsValid(t *testing.T) {
	if len(Registry) == 0 {
		t.Fatal("Registry must be non-empty")
	}
	seen := map[string]bool{}
	for _, d := range Registry {
		if d.ID == "" {
			t.Errorf("registry entry has empty ID: %+v", d)
		}
		if seen[d.ID] {
			t.Errorf("duplicate ID in Registry: %s", d.ID)
		}
		seen[d.ID] = true
		if !IsValidID(d.ID, nil) {
			t.Errorf("IsValidID should accept %q", d.ID)
		}
	}
}

func padRight(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}

func padLeft(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat(" ", n-len(s)) + s
}
