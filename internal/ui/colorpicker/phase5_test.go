package colorpicker

import (
	"testing"

	"rete/internal/ui/theme"
)

func TestSVCursorRingIsVisibleOnEveryColour(t *testing.T) {
	worst, worstAt := float32(21), [3]float32{}
	fails := 0
	for h := float32(0); h < 360; h += 15 {
		for s := float32(0); s <= 1.001; s += 0.1 {
			for v := float32(0); v <= 1.001; v += 0.1 {
				under := hsvToRGB(h, s, v)
				ring := theme.Composite(svRingColor(h, s, v), under)
				got := theme.ContrastRatio(ring, under)
				if got < worst {
					worst, worstAt = got, [3]float32{h, s, v}
				}
				if got < theme.IconContrast {
					fails++
				}
			}
		}
	}
	if fails > 0 {
		t.Errorf("the SV cursor ring is below %.0f:1 on %d sampled colours; worst %.2f at H=%.0f S=%.1f V=%.1f (%v)",
			float32(theme.IconContrast), fails, worst, worstAt[0], worstAt[1], worstAt[2], hsvToRGB(worstAt[0], worstAt[1], worstAt[2]))
	}
}

func TestPickerChromeIsReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		if got := theme.ContrastRatio(theme.FgMuted, theme.BgField); got < theme.TextContrast {
			t.Errorf("%s: Close label on its button %.2f", def.ID, got)
		}
		if got := theme.ContrastRatio(theme.FgMuted, theme.BgHover); got < theme.TextContrast {
			t.Errorf("%s: Close label on its hovered button %.2f", def.ID, got)
		}
	}
}
