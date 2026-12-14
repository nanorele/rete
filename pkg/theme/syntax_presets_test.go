package theme

import (
	"image/color"
	"testing"
)

func TestWithSyntax(t *testing.T) {
	p := Palette{Bg: color.NRGBA{R: 1}}
	out := WithSyntax(p, MonokaiSyntax)
	if out.Bg != p.Bg {
		t.Error("WithSyntax must preserve palette fields")
	}
	if out.Syntax != MonokaiSyntax {
		t.Error("WithSyntax must set Syntax")
	}
}

func TestDeriveSyntax_BranchesByLuminance(t *testing.T) {
	dark := Palette{
		Bg:      color.NRGBA{R: 20, G: 20, B: 20, A: 255},
		Fg:      color.NRGBA{R: 200, G: 200, B: 200, A: 255},
		FgMuted: color.NRGBA{R: 150, G: 150, B: 150, A: 255},
		FgDim:   color.NRGBA{R: 120, G: 120, B: 120, A: 255},
		Accent:  color.NRGBA{R: 14, G: 99, B: 156, A: 255},
	}
	light := Palette{
		Bg:      color.NRGBA{R: 245, G: 245, B: 245, A: 255},
		Fg:      color.NRGBA{R: 40, G: 40, B: 40, A: 255},
		FgMuted: color.NRGBA{R: 100, G: 100, B: 100, A: 255},
		FgDim:   color.NRGBA{R: 120, G: 120, B: 120, A: 255},
		Accent:  color.NRGBA{R: 14, G: 99, B: 156, A: 255},
	}
	ds := DeriveSyntax(dark)
	ls := DeriveSyntax(light)
	if ds.Brackets == ls.Brackets {
		t.Error("dark and light should choose different bracket sets")
	}
	if ds.Plain != dark.Fg || ls.Plain != light.Fg {
		t.Error("Plain should be Fg in both branches")
	}
}
