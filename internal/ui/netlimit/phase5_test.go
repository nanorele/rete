package netlimit

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"rete/internal/ui/theme"
)

func TestNetlimitColoursAreReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	var fails []string
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		check := func(what string, fg, bg color.NRGBA, min float32) {
			bg.A = 255
			if got := theme.ContrastRatio(fg, bg); got < min {
				fails = append(fails, fmt.Sprintf("%-20s %-44s %.2f < %.1f (%v on %v)", def.ID, what, got, min, fg, bg))
			}
		}
		for name, bg := range map[string]color.NRGBA{"page": theme.Bg, "card": theme.BgDark} {
			check("error text on "+name, errorTextColor(), bg, theme.TextContrast)
			check("busy text on "+name, busyTextColor(), bg, theme.TextContrast)
			check("active state on "+name, activeStateColor(), bg, theme.TextContrast)
			check("failed diagnostic on "+name, diagValueColor(-1), bg, theme.TextContrast)
			check("passed diagnostic on "+name, diagValueColor(1), bg, theme.TextContrast)
			check("neutral diagnostic on "+name, diagValueColor(0), bg, theme.TextContrast)
			check("caption on "+name, theme.FgMuted, bg, theme.TextContrast)
			check("download series on "+name, theme.MethodGet, bg, theme.IconContrast)
			check("upload series on "+name, theme.MethodPost, bg, theme.IconContrast)
		}
		check("leftover-rules warning", theme.Fg, theme.Composite(theme.VarMissing, theme.Bg), theme.TextContrast)
		check("process row", theme.Fg, theme.BgField, theme.TextContrast)
		check("hovered process row", theme.Fg, theme.BgHover, theme.TextContrast)
		check("selected process row", theme.Fg, theme.Composite(theme.AccentDim, theme.BgField), theme.TextContrast)
		for _, b := range []struct {
			name   string
			bg, fg color.NRGBA
		}{
			{"primary button", theme.BtnPrimary, theme.BtnPrimaryFg},
			{"danger button", theme.Danger, theme.DangerFg},
			{"pause button", theme.BgSecondary, theme.Fg},
			{"pick button", theme.BgField, theme.Fg},
			{"inactive toggle and chip", theme.BgField, theme.FgMuted},
		} {
			check(b.name, b.fg, b.bg, theme.TextContrast)
			check("hovered "+b.name, b.fg, hoverFill(b.bg, b.fg), theme.TextContrast)
			if hoverFill(b.bg, b.fg) == b.bg {
				fails = append(fails, fmt.Sprintf("%-20s hovered %s does not change its fill", def.ID, b.name))
			}
		}
	}
	if len(fails) > 0 {
		t.Errorf("%d unreadable pairs:\n%s", len(fails), strings.Join(fails, "\n"))
	}
}
