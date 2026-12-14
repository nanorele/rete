package har

import (
	"image/color"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
)

const minTextContrast = 4.5

func readable(c color.NRGBA, surfaces ...color.NRGBA) color.NRGBA {
	return theme.Legible(c, minTextContrast, surfaces...)
}

func onRows(c color.NRGBA) color.NRGBA {
	selected := theme.Composite(theme.AccentDim, theme.Bg)
	return readable(c, theme.Bg, theme.BgHover, selected)
}

func onBar(c color.NRGBA) color.NRGBA { return readable(c, theme.BgDark) }

func selectedPageTitle() color.NRGBA {
	return readable(theme.Accent, theme.Composite(theme.AccentDim, theme.Bg))
}

func infoHeading() color.NRGBA { return readable(theme.Accent, theme.Bg) }

func toolbarMark() color.NRGBA { return theme.Legible(theme.Accent, 3, theme.BgDark) }

func toolbarErrorText() color.NRGBA { return onBar(theme.Danger) }

func onPane(c color.NRGBA) color.NRGBA { return readable(c, widgets.KVSurface()) }
