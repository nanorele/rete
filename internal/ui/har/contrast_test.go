package har

import (
	"image/color"
	"testing"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
)

func TestTableAndInspectorColorsAreReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	for _, def := range theme.Registry {
		theme.Apply(def.Palette)
		rows := []color.NRGBA{theme.Bg, theme.BgHover, theme.Composite(theme.AccentDim, theme.Bg)}
		check := func(what string, c color.NRGBA, bgs ...color.NRGBA) {
			for _, bg := range bgs {
				bg.A = 255
				if got := theme.ContrastRatio(c, bg); got < minTextContrast {
					t.Errorf("%s: %s has contrast %.2f < %.1f on %v", def.ID, what, got, minTextContrast, bg)
				}
			}
		}
		for _, code := range []int{0, 101, 200, 204, 301, 304, 404, 500} {
			check("status "+statusText2(code), onRows(statusColor(code)), rows...)
			check("inspector status", readable(statusColor(code), theme.Bg), theme.Bg)
		}
		for _, m := range []string{"GET", "POST", "PUT", "DELETE", "HEAD", "PATCH", "OPTIONS", "QUERY", "WS"} {
			check("method "+m, onRows(theme.MethodColor(m)), rows...)
		}
		check("muted cell", onRows(theme.FgMuted), rows...)
		check("file cell", onRows(theme.Fg), rows...)
		check("active tab", onBar(theme.Accent), theme.BgDark)
		check("inactive tab", onBar(theme.FgMuted), theme.BgDark)
		check("header name", onPane(theme.FgMuted), widgets.KVSurface())
		check("header value", onPane(theme.Fg), widgets.KVSurface())
		check("button label", readable(theme.Fg, theme.Border), theme.Border)
		check("placeholder", readable(theme.FgMuted, theme.Bg), theme.Bg)
	}
}

func statusText2(code int) string {
	if code == 0 {
		return "none"
	}
	return string(rune('0'+code/100)) + "xx"
}

func TestReadableKeepsColorsThatAlreadyWork(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	theme.Apply(theme.Dark)
	if got := onRows(theme.Fg); got != theme.Fg {
		t.Errorf("the foreground was changed on its own background: %v -> %v", theme.Fg, got)
	}
	if got := onRows(theme.MethodGet); got != theme.MethodGet {
		t.Errorf("a readable method color was changed: %v -> %v", theme.MethodGet, got)
	}
	if got := onRows(theme.Accent); got == theme.Accent {
		t.Errorf("the accent (contrast %.2f) was used for text unchanged", theme.ContrastRatio(theme.Accent, theme.Bg))
	} else if !(got.B > got.G && got.G > got.R) {
		t.Errorf("the corrected accent lost its hue: %v", got)
	}
}

func TestP5M3_PagesInfoAndToolbarColoursAreReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	for _, def := range theme.Registry {
		theme.Apply(def.Palette)
		check := func(what string, fg, bg color.NRGBA, min float32) {
			t.Helper()
			bg.A = 255
			if got := theme.ContrastRatio(fg, bg); got < min {
				t.Errorf("%s: %s has contrast %.2f < %.1f (fg %v on %v)", def.ID, what, got, min, fg, bg)
			}
		}
		check("title of the selected page", selectedPageTitle(), theme.Composite(theme.AccentDim, theme.Bg), minTextContrast)
		check("info section heading", infoHeading(), theme.Bg, minTextContrast)
		check("toolbar HAR icon", toolbarMark(), theme.BgDark, 3)
		check("toolbar error text", toolbarErrorText(), theme.BgDark, minTextContrast)
	}
}
