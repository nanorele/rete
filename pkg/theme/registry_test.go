package theme

import (
	"image/color"
	"testing"
)

func TestFieldSurfaceDistinctFromBg(t *testing.T) {
	for _, def := range Registry {
		def := def
		t.Run(def.ID, func(t *testing.T) {
			p := def.Palette
			if d := maxChannelDelta(p.BgField, p.Bg); d < 8 {
				t.Errorf("%s: BgField %v too close to Bg %v (delta %d < 8)", def.Name, p.BgField, p.Bg, d)
			}
		})
	}
}

func TestMakeTheme_BasicShape(t *testing.T) {
	bg := color.NRGBA{R: 30, G: 30, B: 30, A: 255}
	fg := color.NRGBA{R: 200, G: 200, B: 200, A: 255}
	accent := color.NRGBA{R: 14, G: 99, B: 156, A: 255}
	danger := color.NRGBA{R: 200, G: 50, B: 50, A: 255}
	p := MakeTheme(bg, fg, accent, danger, false)
	if p.Bg != bg || p.Fg != fg || p.Accent != accent || p.Danger != danger {
		t.Error("MakeTheme should pass through the seeds")
	}
	if (p.Syntax == SyntaxPalette{}) {
		t.Error("MakeTheme should derive a non-zero Syntax")
	}

	pl := MakeTheme(
		color.NRGBA{R: 240, G: 240, B: 240, A: 255},
		color.NRGBA{R: 30, G: 30, B: 30, A: 255},
		accent, danger, true,
	)

	if pl.White == (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Error("light theme should use dark 'White'")
	}
}
