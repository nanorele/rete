package har

import (
	"image/color"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
)

// minTextContrast is the contrast text keeps against the surface it is drawn
// on: the WCAG AA level for body text. Method, status and accent colours come
// from fixed palettes and theme accents, which are not chosen for the row and
// panel fills they end up on, so they are corrected where they are used.
const minTextContrast = 4.5

// readable returns c, moved as little as needed to keep minTextContrast
// against every one of the surfaces it may be drawn on.
func readable(c color.NRGBA, surfaces ...color.NRGBA) color.NRGBA {
	return theme.Legible(c, minTextContrast, surfaces...)
}

// onRows makes a colour readable in a request row, whichever state the row
// is in: plain, hovered or selected.
func onRows(c color.NRGBA) color.NRGBA {
	selected := theme.Composite(theme.AccentDim, theme.Bg)
	return readable(c, theme.Bg, theme.BgHover, selected)
}

// onBar makes a colour readable on a toolbar strip.
func onBar(c color.NRGBA) color.NRGBA { return readable(c, theme.BgDark) }

// onPane makes a colour readable inside a headers pane.
func onPane(c color.NRGBA) color.NRGBA { return readable(c, widgets.KVSurface()) }
