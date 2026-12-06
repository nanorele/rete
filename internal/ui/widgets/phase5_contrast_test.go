package widgets

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type pairCheck struct {
	what string
	fg   color.NRGBA
	bg   color.NRGBA
	min  float32
}

func runPairChecks(t *testing.T, checks func() []pairCheck) {
	t.Helper()
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	var fails []string
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		for _, c := range checks() {
			bg := c.bg
			bg.A = 255
			if got := theme.ContrastRatio(c.fg, bg); got < c.min {
				fails = append(fails, fmt.Sprintf("%-20s %-44s %.2f < %.1f (%v on %v)", def.ID, c.what, got, c.min, c.fg, bg))
			}
		}
	}
	if len(fails) > 0 {
		t.Errorf("%d unreadable pairs:\n%s", len(fails), strings.Join(fails, "\n"))
	}
}

func fieldSurfaces() map[string]color.NRGBA {
	return map[string]color.NRGBA{"Bg": theme.Bg, "BgField": theme.BgField, "KVSurface": KVSurface()}
}

func TestVarChipTextIsReadableOnEveryTheme(t *testing.T) {
	runPairChecks(t, func() []pairCheck {
		var out []pairCheck
		for name, bg := range fieldSurfaces() {
			for chip, fill := range map[string]color.NRGBA{"VarFound": theme.VarFound, "VarMissing": theme.VarMissing} {
				over := theme.Composite(fill, bg)
				out = append(out,
					pairCheck{"Fg on " + chip + " chip over " + name, theme.Fg, over, theme.TextContrast},
					pairCheck{chip + " chip visible on " + name, over, bg, 1.12},
				)
			}
		}
		return out
	})
}

func TestFieldAndIndicatorColoursOnEveryTheme(t *testing.T) {
	runPairChecks(t, func() []pairCheck {
		var out []pairCheck
		for name, bg := range fieldSurfaces() {
			out = append(out,
				pairCheck{"Fg on " + name, theme.Fg, bg, theme.TextContrast},
				pairCheck{"FgHint on " + name, theme.FgHint, bg, theme.TextContrast},
				pairCheck{"focused field border on " + name, fieldBorderColor(true), bg, theme.IconContrast},
				pairCheck{"active KV divider on " + name, kvDividerColor(true), bg, theme.IconContrast},
				pairCheck{"dragged resize line on " + name, resizeLineColor(true), bg, theme.IconContrast},
				pairCheck{"open swatch border on " + name, swatchBorderColor(true), bg, theme.IconContrast},
				pairCheck{"focus ring on " + name, theme.FocusRing, bg, theme.IconContrast},
				pairCheck{"editor scroll thumb on " + name, theme.EditorScroll, bg, theme.ThumbContrast},
				pairCheck{"viewer scroll thumb on " + name, theme.Composite(theme.ScrollThumb, bg), bg, theme.ThumbContrast},
			)
		}
		tc := tableColors()
		out = append(out,
			pairCheck{"table header text", tc.HeaderFg, tc.HeaderBg, theme.TextContrast},
			pairCheck{"table resize handle", tc.ResizeHandle, tc.HeaderBg, theme.IconContrast},
			pairCheck{"square button icon on hover", theme.Fg, theme.BgHover, theme.TextContrast},
			pairCheck{"focus ring on BgDark", theme.FocusRing, theme.BgDark, theme.IconContrast},
			pairCheck{"focus ring against its inner ring", theme.FocusRing, theme.FocusRingInner, theme.IconContrast},
		)
		for _, hovered := range []bool{false, true} {
			fill, icon := deleteButtonColors(hovered)
			out = append(out, pairCheck{fmt.Sprintf("delete icon on its fill (hover=%v)", hovered), icon, fill, theme.IconContrast})
		}
		return out
	})
}

func TestButtonTextIsReadableOnEveryTheme(t *testing.T) {
	th := material.NewTheme()
	var clk widget.Clickable
	runPairChecks(t, func() []pairCheck {
		primary, danger := PrimaryButton(th, &clk, "x"), DangerButton(th, &clk, "x")
		out := []pairCheck{
			{"primary button text", primary.Color, primary.Background, theme.TextContrast},
			{"danger button text", danger.Color, danger.Background, theme.TextContrast},
		}
		for _, c := range []struct {
			name             string
			outline, surface color.NRGBA
		}{
			{"danger outline on BgPopup", theme.Danger, theme.BgPopup},
			{"accent outline on Bg", theme.Accent, theme.Bg},
			{"fg outline on BgField", theme.Fg, theme.BgField},
		} {
			for _, hovered := range []bool{false, true} {
				fill, text := outlineButtonColors(c.outline, c.surface, hovered)
				out = append(out, pairCheck{fmt.Sprintf("outline button text: %s (hover=%v)", c.name, hovered), text, fill, theme.TextContrast})
			}
		}
		return out
	})
}

func TestSwitchStatesAreVisibleOnEveryTheme(t *testing.T) {
	runPairChecks(t, func() []pairCheck {
		on, off, track := switchColors(theme.Accent)
		out := []pairCheck{
			{"switch on thumb vs track", on, track, theme.IconContrast},
			{"switch off thumb vs track", off, track, theme.IconContrast},
			{"switch track vs Bg", track, theme.Bg, theme.ThumbContrast},
		}
		for name, bg := range map[string]color.NRGBA{"Bg": theme.Bg, "BgDark": theme.BgDark, "BgField": theme.BgField, "BgPopup": theme.BgPopup} {
			out = append(out,
				pairCheck{"switch on thumb vs " + name, on, bg, theme.IconContrast},
				pairCheck{"switch off thumb vs " + name, off, bg, theme.IconContrast},
			)
		}
		return out
	})
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		if on, off, _ := switchColors(theme.Accent); on == off {
			t.Errorf("%s: the on and off thumbs are the same colour %v", def.ID, on)
		}
	}
}

func TestTextFieldFocusBorderOnEveryTheme(t *testing.T) {
	runPairChecks(t, func() []pairCheck {
		focused, idle := fieldBorderColor(true), fieldBorderColor(false)
		out := []pairCheck{{"focused border vs the idle border", focused, idle, 1.5}}
		for name, bg := range map[string]color.NRGBA{
			"BgField (the field itself)": theme.BgField, "KVSurface": KVSurface(), "Bg": theme.Bg, "BgDark": theme.BgDark,
			"BgMenu": theme.BgMenu, "BgPopup": theme.BgPopup, "BgHover": theme.BgHover,
		} {
			out = append(out, pairCheck{"focused text-field border on " + name, focused, bg, theme.IconContrast})
		}
		return out
	})
	if fieldBorderColor(true) != theme.FocusRing {
		t.Error("the focused text-field border must be the theme's focus-ring colour")
	}
}
