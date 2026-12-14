package explorer

import (
	"image/color"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/widget/material"
)

type ink struct {
	name string
	min  float32
}

var (
	inkText     = ink{"text", 4.5}
	inkDisabled = ink{"disabled text", 3}
	inkMark     = ink{"marker", 3}
)

var inkAudit func(role ink, fg, bg color.NRGBA)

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

func legible(role ink, want, bg color.NRGBA) color.NRGBA {
	bg.A = 255
	out := theme.Legible(want, role.min, bg)
	if inkAudit != nil {
		inkAudit(role, out, bg)
	}
	return out
}

func textOn(bg color.NRGBA) color.NRGBA { return legible(inkText, theme.Fg, bg) }

func mutedOn(bg color.NRGBA) color.NRGBA { return legible(inkText, theme.FgMuted, bg) }

func disabledOn(bg color.NRGBA) color.NRGBA { return legible(inkDisabled, theme.FgDisabled, bg) }

func goodOn(bg color.NRGBA) color.NRGBA { return legible(inkText, theme.MethodGet, bg) }
func badOn(bg color.NRGBA) color.NRGBA  { return legible(inkText, theme.Danger, bg) }

func accentOn(bg color.NRGBA) color.NRGBA { return legible(inkText, theme.Accent, bg) }

func markOn(c, bg color.NRGBA) color.NRGBA { return legible(inkMark, c, bg) }

func labelOn(c, bg color.NRGBA) color.NRGBA { return legible(inkText, c, bg) }

const hintAlpha = 0xbb

func hintOver(fg, bg color.NRGBA) color.NRGBA {
	return theme.Mix(bg, fg, float32(hintAlpha)/255)
}

var inkHint = ink{"placeholder", 3}

func fieldTheme(th *material.Theme, bg color.NRGBA) *material.Theme {
	bg.A = 255
	fg := th.Fg
	fg.A = 255
	hint := func(c color.NRGBA) float32 { return theme.ContrastRatio(hintOver(c, bg), bg) }
	if hint(fg) < inkText.min {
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
