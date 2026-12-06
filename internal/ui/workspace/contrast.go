package workspace

import (
	"image/color"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
)

const (
	minTextContrast = 4.5
	minMarkContrast = 3
)

func readable(c color.NRGBA, surfaces ...color.NRGBA) color.NRGBA {
	return theme.Legible(c, minTextContrast, surfaces...)
}

func selectedRowFill() color.NRGBA {
	return theme.Composite(theme.AccentDim, theme.Bg)
}

func onRows(c color.NRGBA) color.NRGBA {
	return readable(c, theme.Bg, theme.BgHover, selectedRowFill())
}

func onPane(c color.NRGBA) color.NRGBA {
	return readable(c, widgets.KVSurface())
}

func onHeader(c color.NRGBA) color.NRGBA {
	return readable(c, theme.Bg, theme.BgHover)
}

func buttonHoverFill(bg color.NRGBA) color.NRGBA {
	toward := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	if (2*int(bg.R)+3*int(bg.G)+int(bg.B))/6 > 128 {
		toward = color.NRGBA{A: 255}
	}
	return theme.Mix(bg, toward, 0.125)
}

func miniBtnLabel(fg, bg color.NRGBA) color.NRGBA {
	return readable(fg, bg)
}

func miniBtnHoverFill(bg, label color.NRGBA) color.NRGBA {
	hover := theme.Mix(bg, theme.Fg, 0.12)
	if theme.ContrastRatio(label, hover) >= minTextContrast {
		return hover
	}
	if away := theme.Mix(bg, theme.Bg, 0.12); theme.ContrastRatio(label, away) > theme.ContrastRatio(label, hover) {
		return away
	}
	return hover
}

func methodButtonColor(method string) color.NRGBA {
	return readable(theme.MethodColor(method), theme.BgSecondary, buttonHoverFill(theme.BgSecondary))
}

func methodMenuColor(method string) color.NRGBA {
	return readable(theme.MethodColor(method), theme.BgMenu, theme.BgHover)
}

func exampleNameColor() color.NRGBA {
	return readable(theme.Accent, theme.Bg)
}

func saveIconColor() color.NRGBA {
	return theme.Legible(theme.Accent, minMarkContrast, theme.Bg, theme.BgHover)
}

func pinnedLayoutBorder() color.NRGBA {
	return theme.Legible(theme.Accent, minMarkContrast,
		theme.Bg, theme.BgHover, selectedRowFill(), theme.Composite(theme.AccentDim, theme.BgHover))
}

func runProgressFill() color.NRGBA {
	return theme.Legible(theme.Accent, minMarkContrast, theme.BgDark)
}

func runRunningColor() color.NRGBA {
	return onPane(theme.Accent)
}

func wsStatusErrorColor() color.NRGBA {
	return onHeader(theme.Danger)
}

func wsRowErrorColor() color.NRGBA {
	return onRows(theme.Danger)
}
