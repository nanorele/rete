package dropzones

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"rete/internal/ui/theme"
)

func TestDropZoneOverlayIsReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	var fails []string
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		for _, st := range []struct {
			name          string
			hovered, auto bool
		}{{"zone", false, false}, {"hovered zone", true, false}, {"auto zone", false, true}, {"hovered auto zone", true, true}} {
			fill, border, label := zoneColors(st.hovered, st.auto)
			if got := theme.ContrastRatio(label, theme.BgPopup); got < theme.TextContrast {
				fails = append(fails, fmt.Sprintf("%-20s %s label on its plate %.2f < %.1f", def.ID, st.name, got, float32(theme.TextContrast)))
			}
			for name, under := range map[string]color.NRGBA{"Bg": theme.Bg, "BgDark": theme.BgDark, "BgField": theme.BgField} {
				inside := theme.Composite(fill, under)
				line := theme.Composite(border, inside)
				if got := theme.ContrastRatio(line, inside); got < theme.IconContrast {
					fails = append(fails, fmt.Sprintf("%-20s %s outline over %s %.2f < %.1f (%v on %v)", def.ID, st.name, name, got, float32(theme.IconContrast), line, inside))
				}
				if got := theme.ContrastRatio(line, theme.BgPopup); got < theme.IconContrast {
					fails = append(fails, fmt.Sprintf("%-20s %s plate ring over %s %.2f < %.1f", def.ID, st.name, name, got, float32(theme.IconContrast)))
				}
			}
		}
	}
	if len(fails) > 0 {
		t.Errorf("%d unreadable pairs:\n%s", len(fails), strings.Join(fails, "\n"))
	}
}
