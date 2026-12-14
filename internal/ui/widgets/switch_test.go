package widgets

import (
	"image/color"
	"testing"

	"rete/internal/ui/theme"
)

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
