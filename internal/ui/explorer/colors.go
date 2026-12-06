package explorer

import (
	"image/color"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/widget/material"
)

// Every colour the section draws text, icons and markers with is chosen here,
// against the background it will actually sit on. Theme colours are a
// starting point: a palette guarantees its text against its main background
// only, while the section also puts text on side panels, hovered and selected
// rows, fields and buttons, and takes profile colours from a fixed list that
// knows nothing about the theme. Each use is therefore corrected to a minimum
// contrast for its role, towards light on dark surfaces and towards dark on
// light ones, and left alone when the theme already provides it.

// ink is the role a colour plays, with the contrast it must have against its
// background (WCAG 2 contrast ratio).
type ink struct {
	name string
	min  float32
}

var (
	// inkText is anything meant to be read: 4.5:1, the AA level for body
	// text, since most labels here are 10 to 12 sp.
	inkText = ink{"text", 4.5}
	// inkDisabled is the label of a control that cannot be used. It is
	// visibly weaker than text but still legible.
	inkDisabled = ink{"disabled text", 3}
	// inkMark is a shape that carries meaning without being read: a profile
	// dot or stripe, an icon of an unavailable button, a state indicator.
	inkMark = ink{"marker", 3}
)

// inkAudit, when set, is told about every colour handed out. Tests use it to
// check the colours a real layout ends up with.
var inkAudit func(role ink, fg, bg color.NRGBA)

// surface flattens a possibly translucent fill onto what lies beneath it.
func surface(fill, beneath color.NRGBA) color.NRGBA {
	if fill.A == 255 {
		return fill
	}
	if fill.A == 0 {
		return beneath
	}
	out := theme.Composite(fill, beneath)
	out.A = 255
	return out
}

// legible returns want, moved as little as needed to reach the contrast of
// its role against bg.
func legible(role ink, want, bg color.NRGBA) color.NRGBA {
	bg.A = 255
	out := theme.Legible(want, role.min, bg)
	if inkAudit != nil {
		inkAudit(role, out, bg)
	}
	return out
}

// textOn is the colour of primary text and active icons on bg.
func textOn(bg color.NRGBA) color.NRGBA { return legible(inkText, theme.Fg, bg) }

// mutedOn is the colour of secondary text on bg: captions, counters, hints.
func mutedOn(bg color.NRGBA) color.NRGBA { return legible(inkText, theme.FgMuted, bg) }

// disabledOn is the colour of the label or icon of an unavailable control.
func disabledOn(bg color.NRGBA) color.NRGBA { return legible(inkDisabled, theme.FgDisabled, bg) }

// goodOn and badOn are the colours of a positive and a negative status line.
func goodOn(bg color.NRGBA) color.NRGBA { return legible(inkText, theme.MethodGet, bg) }
func badOn(bg color.NRGBA) color.NRGBA  { return legible(inkText, theme.Danger, bg) }

// accentOn is the theme accent as the colour of text or of an active icon.
func accentOn(bg color.NRGBA) color.NRGBA { return legible(inkText, theme.Accent, bg) }

// markOn is a colour used as a marker (a dot, a stripe) on bg. The hue is
// kept as far as the contrast allows.
func markOn(c, bg color.NRGBA) color.NRGBA { return legible(inkMark, c, bg) }

// labelOn is an arbitrary colour used for text on bg.
func labelOn(c, bg color.NRGBA) color.NRGBA { return legible(inkText, c, bg) }

// hintAlpha is the opacity the text field widget draws its placeholder with,
// relative to the text colour.
const hintAlpha = 0xbb

// hintOver is the colour a placeholder ends up with for a text colour fg in
// a field filled with bg.
func hintOver(fg, bg color.NRGBA) color.NRGBA {
	return theme.Mix(bg, fg, float32(hintAlpha)/255)
}

// inkHint is the placeholder of a text field. It aims for the contrast of
// text; on a mid-tone field the widget's translucency puts that out of reach
// and the floor is what a marker gets.
var inkHint = ink{"placeholder", 3}

// fieldTheme returns the theme to draw a text field filled with bg with. The
// field widget derives the placeholder from the text colour by making it
// translucent, which on a low-contrast theme leaves the placeholder hard to
// read: the text colour is strengthened just enough for the placeholder to be
// readable too. On most themes the result is th itself.
func fieldTheme(th *material.Theme, bg color.NRGBA) *material.Theme {
	bg.A = 255
	fg := th.Fg
	fg.A = 255
	hint := func(c color.NRGBA) float32 { return theme.ContrastRatio(hintOver(c, bg), bg) }
	if hint(fg) < inkText.min {
		// Strengthen towards black or white, whichever gives the placeholder
		// more contrast, and stop as soon as it is enough.
		black := color.NRGBA{A: 255}
		white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		toward := white
		if hint(black) > hint(white) {
			toward = black
		}
		best := toward
		lo, hi := float32(0), float32(1)
		for i := 0; i < 12; i++ {
			mid := (lo + hi) / 2
			cand := theme.Mix(fg, toward, mid)
			if hint(cand) >= inkText.min {
				best, hi = cand, mid
			} else {
				lo = mid
			}
		}
		fg = best
	}
	if inkAudit != nil {
		inkAudit(inkText, fg, bg)
		inkAudit(inkHint, hintOver(fg, bg), bg)
	}
	if fg == th.Fg {
		return th
	}
	out := *th
	out.Fg = fg
	return &out
}
