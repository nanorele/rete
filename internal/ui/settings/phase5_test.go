package settings

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"rete/internal/model"
	"rete/internal/ui/theme"

	"github.com/nanorele/gio/widget/material"
)

func TestSettingsColoursAreReadableOnEveryTheme(t *testing.T) {
	th := material.NewTheme()
	t.Cleanup(func() { Apply(th, model.AppSettings{Theme: "dark"}) })
	var fails []string
	for _, def := range theme.Registry {
		Apply(th, model.AppSettings{Theme: def.ID})
		check := func(what string, fg, bg color.NRGBA, min float32) {
			bg.A = 255
			if got := theme.ContrastRatio(fg, bg); got < min {
				fails = append(fails, fmt.Sprintf("%-20s %-46s %.2f < %.1f (%v on %v)", def.ID, what, got, min, fg, bg))
			}
		}
		check("category", theme.FgMuted, theme.Bg, theme.TextContrast)
		check("hovered category", theme.FgMuted, theme.BgSecondary, theme.TextContrast)
		check("active category", th.Fg, theme.BgHover, theme.TextContrast)
		check("header button", th.Fg, theme.Border, theme.TextContrast)
		check("hovered header button", th.Fg, theme.BorderLight, theme.TextContrast)
		check("armed reset button", theme.DangerFg, theme.Danger, theme.TextContrast)
		check("hovered armed reset button", theme.DangerFg, dangerHoverFill(), theme.TextContrast)
		for _, m := range Methods {
			check("default method "+m, theme.MethodColor(m), theme.BgField, theme.TextContrast)
		}
		check("option chip", theme.Fg, theme.BgField, theme.TextContrast)
		check("selected option border on Bg", selectedBorderColor(), theme.Bg, theme.IconContrast)
		check("selected option border on BgField", selectedBorderColor(), theme.BgField, theme.IconContrast)
		check("spoiler chevron on hover", theme.FgMuted, theme.BgHover, theme.IconContrast)
		check("Reset all", theme.FgMuted, theme.Bg, theme.TextContrast)
		check("Reset all hovered", resetHoverTextColor(), theme.BgHover, theme.TextContrast)
		check("colour reset icon", theme.FgMuted, theme.BgField, theme.IconContrast)
		check("colour reset icon hovered", theme.FgMuted, theme.BgHover, theme.IconContrast)
		check("hint", theme.FgMuted, theme.Bg, theme.TextContrast)
		check("multi-line placeholder", theme.FgDim, theme.BgField, theme.TextContrast)
		check("focused multi-line border", theme.FocusRing, theme.BgField, theme.IconContrast)
		check("new theme name error", theme.DangerText, theme.Bg, theme.TextContrast)
		check("new theme tile caption", theme.FgMuted, theme.BgField, theme.TextContrast)
		check("tile delete icon", theme.FgMuted, theme.BgField, theme.IconContrast)
		check("armed tile delete icon", theme.DangerFg, theme.Danger, theme.IconContrast)
		for _, tile := range theme.Registry {
			check("tile label of "+tile.ID, tileLabelColor(tile.Palette), tile.Palette.Bg, theme.TextContrast)
		}
	}
	customs := []model.CustomTheme{
		{ID: "c-grey", Name: "grey on grey", BasedOn: "dark", Palette: model.ThemeColorOverride{Bg: "#404040", Fg: "#505050"}},
		{ID: "c-light", Name: "light on light", BasedOn: "light", Palette: model.ThemeColorOverride{Bg: "#f0f0f0", Fg: "#e0e0e0"}},
		{ID: "c-mid", Name: "mid", BasedOn: "nord", Palette: model.ThemeColorOverride{Bg: "#808080", Fg: "#909090"}},
	}
	for _, c := range customs {
		p := theme.PaletteFor(c.ID, customs)
		if got := theme.ContrastRatio(tileLabelColor(p), p.Bg); got < theme.TextContrast {
			fails = append(fails, fmt.Sprintf("%-20s tile label %.2f < %.1f (%v on %v)", c.ID, got, float32(theme.TextContrast), tileLabelColor(p), p.Bg))
		}
		Apply(th, model.AppSettings{Theme: c.ID, CustomThemes: customs})
		if got := theme.ContrastRatio(th.Fg, th.Bg); got < theme.OverrideContrast-0.01 {
			fails = append(fails, fmt.Sprintf("%-20s applied text %.2f < %.1f (%v on %v)", c.ID, got, float32(theme.OverrideContrast), th.Fg, th.Bg))
		}
	}
	if len(fails) > 0 {
		t.Errorf("%d unreadable pairs:\n%s", len(fails), strings.Join(fails, "\n"))
	}
}
