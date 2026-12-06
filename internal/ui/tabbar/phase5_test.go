package tabbar

import (
	"fmt"
	"strings"
	"testing"

	"rete/internal/ui/theme"
)

func TestTabColoursAreReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	var fails []string
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		for _, st := range []struct {
			name            string
			active, hovered bool
		}{{"inactive", false, false}, {"inactive hovered", false, true}, {"active", true, false}, {"active hovered", true, true}} {
			bg, fg := tabColors(st.active, st.hovered)
			if got := theme.ContrastRatio(fg, bg); got < theme.TextContrast {
				fails = append(fails, fmt.Sprintf("%-20s %s tab title %.2f < %.1f (%v on %v)", def.ID, st.name, got, float32(theme.TextContrast), fg, bg))
			}
			if got := theme.ContrastRatio(fg, closeHoverFill()); got < theme.IconContrast {
				fails = append(fails, fmt.Sprintf("%-20s %s tab close icon on its hover fill %.2f < %.1f", def.ID, st.name, got, float32(theme.IconContrast)))
			}
			if st.active {
				if got := theme.ContrastRatio(activeTabMarkColor(), bg); got < theme.IconContrast {
					fails = append(fails, fmt.Sprintf("%-20s %s tab marker %.2f < %.1f (%v on %v)", def.ID, st.name, got, float32(theme.IconContrast), activeTabMarkColor(), bg))
				}
			}
		}
		if got := theme.ContrastRatio(theme.Fg, theme.Composite(theme.BgDragGhost, theme.BgDark)); got < theme.TextContrast {
			fails = append(fails, fmt.Sprintf("%-20s dragged tab title %.2f", def.ID, got))
		}
		if got := theme.ContrastRatio(theme.FgMuted, theme.BgHover); got < theme.IconContrast {
			fails = append(fails, fmt.Sprintf("%-20s add-tab icon on hover %.2f", def.ID, got))
		}
	}
	if len(fails) > 0 {
		t.Errorf("%d unreadable pairs:\n%s", len(fails), strings.Join(fails, "\n"))
	}
}
