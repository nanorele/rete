package widgets

import (
	"image/color"
	"strconv"
	"testing"

	"rete/internal/ui/theme"
)

func fieldSurfaces() map[string]color.NRGBA {
	return map[string]color.NRGBA{"Bg": theme.Bg, "BgField": theme.BgField, "KVSurface": KVSurface()}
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
			out = append(out, pairCheck{"delete icon on its fill (hover=" + strconv.FormatBool(hovered) + ")", icon, fill, theme.IconContrast})
		}
		return out
	})
}
