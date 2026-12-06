package theme

import "image/color"

const (
	TextContrast     = 4.5
	IconContrast     = 3
	OverrideContrast = 3
	DisabledContrast = 1.5
	BorderContrast   = 1.2
	ThumbContrast    = 1.5

	SearchTextContrast = searchFillMinText
)

var SelectionFill = color.NRGBA{R: 14, G: 99, B: 156, A: 96}

type floors struct {
	text    float32
	onFill  float32
	token   float32
	comment float32
	bracket float32
}

var (
	builtinFloors  = floors{text: TextContrast, onFill: TextContrast, token: TextContrast, comment: IconContrast, bracket: IconContrast}
	overrideFloors = floors{text: OverrideContrast, onFill: OverrideContrast, token: OverrideContrast, comment: OverrideContrast, bracket: OverrideContrast}
)

func present(cs ...color.NRGBA) []color.NRGBA {
	out := make([]color.NRGBA, 0, len(cs))
	for _, c := range cs {
		if c.A == 0 {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (p Palette) Surfaces() []color.NRGBA {
	return present(p.Bg, p.BgDark, p.BgField, p.BgMenu, p.BgPopup, p.BgHover, p.BgSecondary, p.BgLoadMore)
}

func (p Palette) rowSurfaces() []color.NRGBA {
	return present(p.Bg, p.BgDark, p.BgField, p.BgHover)
}

func (p Palette) SelectedRowFills() []color.NRGBA {
	if p.AccentDim.A == 0 {
		return nil
	}
	under := p.rowSurfaces()
	out := make([]color.NRGBA, 0, len(under))
	for _, bg := range under {
		out = append(out, Composite(p.AccentDim, bg))
	}
	return out
}

func (p Palette) EditorSurfaces() []color.NRGBA {
	return present(p.Bg, p.BgField)
}

func (p Palette) SelectedTextFills() []color.NRGBA {
	under := p.EditorSurfaces()
	out := make([]color.NRGBA, 0, len(under))
	for _, bg := range under {
		out = append(out, Composite(SelectionFill, bg))
	}
	return out
}

func (p Palette) TextSurfaces() []color.NRGBA {
	return append(p.Surfaces(), p.SelectedRowFills()...)
}

func (p Palette) LinkSurfaces() []color.NRGBA {
	return present(p.Bg, p.BgDark, p.BgField, p.BgMenu, p.BgPopup, p.BgHover)
}

func legibleIfSet(c color.NRGBA, ratio float32, bgs []color.NRGBA) color.NRGBA {
	if c.A == 0 || len(bgs) == 0 {
		return c
	}
	a := c.A
	out := Legible(c, ratio, bgs...)
	out.A = a
	return out
}

func textOnFills(fg color.NRGBA, ratio float32, fills ...*color.NRGBA) color.NRGBA {
	var set []color.NRGBA
	for _, f := range fills {
		if f.A != 0 {
			set = append(set, *f)
		}
	}
	if fg.A == 0 || len(set) == 0 {
		return fg
	}
	worst := func(c color.NRGBA) float32 {
		low := float32(21)
		for _, f := range set {
			low = min(low, ContrastRatio(c, f))
		}
		return low
	}
	if worst(fg) >= ratio {
		return fg
	}
	if best := BestTextOn(set...); worst(best) > worst(fg) {
		fg = best
	}
	if worst(fg) >= ratio {
		return fg
	}
	for _, f := range fills {
		if f.A != 0 {
			*f = ContrastBgFor(*f, fg, ratio)
		}
	}
	return fg
}

func harden(p Palette, f floors) Palette {
	surfaces := p.Surfaces()
	if len(surfaces) == 0 {
		return p
	}
	text := p.TextSurfaces()
	p.Fg = legibleIfSet(p.Fg, f.text, append(append([]color.NRGBA(nil), text...), p.SelectedTextFills()...))
	secondary := func(c color.NRGBA) color.NRGBA {
		out := legibleIfSet(c, f.text, text)
		if out != c && p.Bg.A != 0 && p.Fg.A != 0 && ContrastRatio(out, p.Bg) > ContrastRatio(p.Fg, p.Bg) {
			out = p.Fg
			out.A = c.A
		}
		return out
	}
	p.FgHint = secondary(p.FgHint)
	p.FgMuted = secondary(p.FgMuted)
	p.FgDim = secondary(p.FgDim)
	p.FgDisabled = legibleIfSet(p.FgDisabled, DisabledContrast, surfaces)
	p.AccentFg = textOnFills(p.AccentFg, f.onFill, &p.Accent, &p.AccentHover)
	p.DangerFg = textOnFills(p.DangerFg, f.onFill, &p.Danger, &p.Cancel)
	if p.Bg.A != 0 {
		p.Border = legibleIfSet(p.Border, BorderContrast, []color.NRGBA{p.Bg})
		p.BorderLight = legibleIfSet(p.BorderLight, BorderContrast, []color.NRGBA{p.Bg})
	}
	p.ScrollThumb = legibleIfSet(p.ScrollThumb, ThumbContrast, p.EditorSurfaces())
	p.Syntax = hardenSyntax(p, f)
	return p
}

func hardenSyntax(p Palette, f floors) SyntaxPalette {
	s := p.Syntax
	if (s == SyntaxPalette{}) {
		return s
	}
	bgs := p.EditorSurfaces()
	fix := func(c color.NRGBA, ratio float32) color.NRGBA {
		return legibleIfSet(c, ratio, bgs)
	}
	s.Plain = fix(s.Plain, f.token)
	s.String = fix(s.String, f.token)
	s.Number = fix(s.Number, f.token)
	s.Bool = fix(s.Bool, f.token)
	s.Null = fix(s.Null, f.token)
	s.Key = fix(s.Key, f.token)
	s.Punctuation = fix(s.Punctuation, f.token)
	s.Operator = fix(s.Operator, f.token)
	s.Keyword = fix(s.Keyword, f.token)
	s.Type = fix(s.Type, f.token)
	s.Comment = fix(s.Comment, f.comment)
	for i := range s.Brackets {
		s.Brackets[i] = fix(s.Brackets[i], f.bracket)
	}
	return s
}

func Harden(p Palette) Palette {
	return harden(p, builtinFloors)
}

func Guard(p Palette) Palette {
	return harden(p, overrideFloors)
}

func hardened(defs []Def) []Def {
	out := make([]Def, len(defs))
	for i, d := range defs {
		d.Palette = Harden(d.Palette)
		out[i] = d
	}
	return out
}
