package widgets

import (
	"image/color"
	"testing"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/widget/material"
)

// TestMenuTextIsReadableOnEveryTheme checks the colours of popup menus on
// every built-in theme, with a text colour that suits the theme and with ones
// that do not: a menu is drawn by many callers, and not all of them hand it a
// colour chosen for its surface.
func TestMenuTextIsReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	for _, def := range theme.Registry {
		theme.Apply(def.Palette)
		for name, fg := range map[string]color.NRGBA{
			"theme": theme.Fg, "black": {A: 255}, "white": {R: 255, G: 255, B: 255, A: 255},
		} {
			th := material.NewTheme()
			th.Palette.Fg = fg
			c := menuColors(th)
			for _, bg := range []color.NRGBA{c.Surface, c.Hover} {
				bg.A = 255
				for role, check := range map[string]struct {
					col color.NRGBA
					min float32
				}{
					"text": {c.Fg, menuTextContrast}, "shortcut": {c.Muted, menuTextContrast},
					"danger": {c.Danger, menuTextContrast}, "disabled": {c.Disabled, menuDisabledContrast},
				} {
					if got := theme.ContrastRatio(check.col, bg); got < check.min {
						t.Errorf("%s, %s text given: menu %s has contrast %.2f < %.1f (%v on %v)", def.ID, name, role, got, check.min, check.col, bg)
					}
				}
			}
		}
		// A text colour the theme already makes readable is kept as it is.
		th := material.NewTheme()
		th.Palette.Fg = theme.Fg
		if theme.ContrastRatio(theme.Fg, theme.BgMenu) >= menuTextContrast && theme.ContrastRatio(theme.Fg, theme.BgHover) >= menuTextContrast {
			if got := menuColors(th).Fg; got != theme.Fg {
				t.Errorf("%s: a readable text colour was changed from %v to %v", def.ID, theme.Fg, got)
			}
		}
	}
}
