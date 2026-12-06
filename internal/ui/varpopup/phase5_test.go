package varpopup

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
)

func TestVarPopupColoursAreReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	var fails []string
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		check := func(what string, fg, bg color.NRGBA, min float32) {
			if got := theme.ContrastRatio(fg, bg); got < min {
				fails = append(fails, fmt.Sprintf("%-20s %-40s %.2f < %.1f (%v on %v)", def.ID, what, got, min, fg, bg))
			}
		}
		check("hint", theme.FgMuted, theme.BgMenu, theme.TextContrast)
		check("environment name", theme.Fg, theme.BgField, theme.TextContrast)
		check("environment name hovered", theme.Fg, theme.BgHover, theme.TextContrast)
		check("drop-down arrow", theme.FgMuted, theme.BgField, theme.IconContrast)
		check("drop-down arrow hovered", theme.FgMuted, theme.BgHover, theme.IconContrast)
		check("open environment button border", envButtonBorder(true), theme.BgField, theme.IconContrast)
		check("open environment button border on popup", envButtonBorder(true), theme.BgMenu, theme.IconContrast)
		check("environment list row", theme.Fg, theme.BgField, theme.TextContrast)
		check("environment list preview", theme.FgMuted, theme.BgField, theme.TextContrast)
		check("popup outline", widgets.MenuBorderColor(), theme.BgMenu, theme.ThumbContrast)
	}
	if len(fails) > 0 {
		t.Errorf("%d unreadable pairs:\n%s", len(fails), strings.Join(fails, "\n"))
	}
}
