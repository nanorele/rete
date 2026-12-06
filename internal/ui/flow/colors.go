package flow

import (
	"image/color"

	"rete/internal/ui/theme"
)

var (
	runningColor = color.NRGBA{R: 235, G: 180, B: 60, A: 255}
	okColor      = color.NRGBA{R: 70, G: 190, B: 100, A: 255}
	warnColor    = color.NRGBA{R: 235, G: 180, B: 60, A: 255}
)

type legKey struct {
	fg  color.NRGBA
	min float32
	n   int
	bgs [6]color.NRGBA
}

var legCache = map[legKey]color.NRGBA{}

func legible(fg color.NRGBA, min float32, bgs ...color.NRGBA) color.NRGBA {
	if len(bgs) > 6 {
		return theme.Legible(fg, min, bgs...)
	}
	k := legKey{fg: fg, min: min, n: len(bgs)}
	copy(k.bgs[:], bgs)
	if c, ok := legCache[k]; ok {
		return c
	}
	if len(legCache) >= 1024 {
		clear(legCache)
	}
	c := theme.Legible(fg, min, append([]color.NRGBA(nil), bgs...)...)
	legCache[k] = c
	return c
}

func markOn(c color.NRGBA, bgs ...color.NRGBA) color.NRGBA {
	return legible(c, theme.IconContrast, bgs...)
}

func textOn(c color.NRGBA, bgs ...color.NRGBA) color.NRGBA {
	return legible(c, theme.TextContrast, bgs...)
}

func canvasFill() color.NRGBA { return theme.BgDark }

func cardFill() color.NRGBA { return theme.BgPopup }

func loopFill() color.NRGBA {
	body := theme.BgPopup
	body.A = 130
	return theme.Composite(body, canvasFill())
}

func loopFootFill() color.NRGBA {
	tint := kindColor(KindLoop)
	tint.A = 22
	return theme.Composite(tint, loopFill())
}

func panelRowFills() []color.NRGBA {
	return []color.NRGBA{theme.Bg, theme.BgHover, theme.Mix(theme.Bg, theme.BgHover, 0.5)}
}

func entryFills() []color.NRGBA {
	return []color.NRGBA{theme.BgField, theme.BgHover}
}

func blockDeleteFill() color.NRGBA {
	return theme.Mix(theme.BgHover, theme.Danger, 0.25)
}

func hoverFill(bg color.NRGBA) color.NRGBA {
	return theme.Mix(bg, theme.Fg, 0.12)
}

func stateColor(st int, idle color.NRGBA) color.NRGBA {
	switch st {
	case StRunning:
		return runningColor
	case StOK:
		return okColor
	case StFail:
		return theme.Danger
	}
	return idle
}

func accentMark() color.NRGBA {
	return markOn(theme.Accent, canvasFill(), cardFill(), loopFill(), theme.Bg, theme.BgHover, theme.BgPopup)
}

func focusBorder() color.NRGBA {
	return markOn(theme.Accent, theme.BgField, theme.Bg)
}

func edgeStroke(st int, selected bool) color.NRGBA {
	if selected && st == StIdle {
		return accentMark()
	}
	return markOn(stateColor(st, theme.BorderLight), canvasFill())
}

func nodeOutline(st int, selected bool) color.NRGBA {
	switch {
	case selected && st == StIdle:
		return accentMark()
	case st == StIdle:
		return theme.BorderLight
	}
	return markOn(stateColor(st, theme.BorderLight), canvasFill(), cardFill(), loopFill())
}

func infoText(st int) color.NRGBA {
	return textOn(stateColor(st, theme.FgMuted), canvasFill())
}

func kindStripe(k NodeKind) color.NRGBA { return markOn(kindColor(k), cardFill()) }

func kindIcon(k NodeKind) color.NRGBA { return markOn(kindColor(k), theme.BgPopup, theme.BgHover) }

func kindTitle(k NodeKind) color.NRGBA { return textOn(kindColor(k), theme.Bg) }

func kindSlot(k NodeKind) color.NRGBA { return markOn(kindColor(k), canvasFill()) }

func loopText() color.NRGBA { return textOn(kindColor(KindLoop), loopFill(), loopFootFill()) }

func warnMark(bg color.NRGBA) color.NRGBA { return markOn(warnColor, bg) }

func warnText(bg color.NRGBA) color.NRGBA { return textOn(warnColor, bg) }

func statusCodeColor(code int, ok bool) color.NRGBA {
	base := okColor
	switch {
	case !ok:
		base = theme.Danger
	case code >= 300 && code < 400:
		base = runningColor
	}
	return textOn(base, entryFills()...)
}

func runDot(st runState) color.NRGBA {
	base := okColor
	switch {
	case !st.done:
		base = runningColor
	case st.failed || st.stopped:
		base = theme.Danger
	}
	return markOn(base, panelRowFills()...)
}

func blockDeleteIcon() color.NRGBA { return markOn(theme.Danger, blockDeleteFill()) }

func chipColors(active, hovered bool) (bg, fg color.NRGBA) {
	switch {
	case active:
		return theme.BtnPrimary, theme.BtnPrimaryFg
	case hovered:
		return theme.BgHover, theme.FgMuted
	}
	return theme.BgField, theme.FgMuted
}

func chipStateMark() color.NRGBA {
	return markOn(theme.Accent, theme.BtnPrimary, theme.BgField, theme.BgHover, theme.Bg)
}
