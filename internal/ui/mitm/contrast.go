package mitm

import (
	"image/color"

	"rete/internal/ui/theme"
)

const (
	minTextContrast = 4.5
	minMarkContrast = 3
)

func readable(c color.NRGBA, surfaces ...color.NRGBA) color.NRGBA {
	return theme.Legible(c, minTextContrast, surfaces...)
}

func marked(c color.NRGBA, surfaces ...color.NRGBA) color.NRGBA {
	return theme.Legible(c, minMarkContrast, surfaces...)
}

func selectedFill() color.NRGBA { return theme.Composite(theme.AccentDim, theme.Bg) }

func rowFill(highlight string, selected, hovered bool) color.NRGBA {
	switch {
	case selected:
		return selectedFill()
	case hovered:
		return theme.BgHover
	}
	if hl := highlightColor(highlight); hl != (color.NRGBA{}) {
		return hl
	}
	return theme.Bg
}

func onPane(c color.NRGBA) color.NRGBA  { return readable(c, theme.Bg) }
func onBar(c color.NRGBA) color.NRGBA   { return readable(c, theme.BgDark) }
func onGroup(c color.NRGBA) color.NRGBA { return readable(c, groupBg()) }
func onField(c color.NRGBA) color.NRGBA { return readable(c, theme.BgField) }

func tabAccent() color.NRGBA  { return readable(theme.Accent, theme.Bg, theme.BgDark) }
func chipAccent() color.NRGBA { return readable(theme.Accent, selectedFill()) }
func badgeFg() color.NRGBA    { return readable(theme.AccentFg, theme.Accent) }
func checkMark() color.NRGBA  { return marked(theme.AccentFg, theme.Accent) }

func checkBorder() color.NRGBA {
	return marked(theme.Mix(theme.Bg, theme.Fg, 0.45), theme.BgField, bodyBg())
}

func rowMoreIcon(c, fill color.NRGBA, hovered bool) color.NRGBA {
	if hovered {
		fill = theme.Composite(rowBtnHover, fill)
	}
	return marked(c, fill)
}

func btnFills(bg color.NRGBA) [3]color.NRGBA {
	return [3]color.NRGBA{bg, hoverTone(bg), theme.Mix(bg, theme.Bg, 0.2)}
}

func statusTone(f *Flow) (string, color.NRGBA) {
	switch {
	case f.Error != "":
		return "ERR", theme.Danger
	case f.StatusCode == 0:
		return "…", theme.FgMuted
	case f.StatusCode >= 500:
		return "", theme.Danger
	case f.StatusCode >= 400:
		return "", theme.MethodPost
	case f.StatusCode >= 300:
		return "", theme.Accent
	case f.StatusCode >= 200:
		return "", theme.MethodGet
	}
	return "", theme.FgMuted
}
