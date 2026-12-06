package colorpicker

import (
	"image"
	"image/color"
	"math"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func clamp01(x float32) float32 {
	if x != x || x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

func hsvToRGB(h, s, v float32) color.NRGBA {
	s = clamp01(s)
	v = clamp01(v)
	if s <= 0 {
		c := uint8(v*255 + 0.5)
		return color.NRGBA{R: c, G: c, B: c, A: 255}
	}
	hh := h
	if hh != hh {
		hh = 0
	}
	hh = float32(math.Mod(float64(hh), 360))
	if hh < 0 {
		hh += 360
	}
	hh /= 60
	i := int(hh)
	if i > 5 {
		i = 5
	}
	f := hh - float32(i)
	p := v * (1 - s)
	q := v * (1 - s*f)
	t := v * (1 - s*(1-f))
	var r, g, b float32
	switch i {
	case 0:
		r, g, b = v, t, p
	case 1:
		r, g, b = q, v, p
	case 2:
		r, g, b = p, v, t
	case 3:
		r, g, b = p, q, v
	case 4:
		r, g, b = t, p, v
	default:
		r, g, b = v, p, q
	}
	return color.NRGBA{
		R: uint8(r*255 + 0.5),
		G: uint8(g*255 + 0.5),
		B: uint8(b*255 + 0.5),
		A: 255,
	}
}

func rgbToHSV(c color.NRGBA) (h, s, v float32) {
	r := float32(c.R) / 255
	g := float32(c.G) / 255
	b := float32(c.B) / 255
	mx := r
	if g > mx {
		mx = g
	}
	if b > mx {
		mx = b
	}
	mn := r
	if g < mn {
		mn = g
	}
	if b < mn {
		mn = b
	}
	v = mx
	delta := mx - mn
	if mx > 0 {
		s = delta / mx
	}
	if delta == 0 {
		return 0, 0, v
	}
	switch mx {
	case r:
		h = 60 * float32(modf32((g-b)/delta, 6))
	case g:
		h = 60 * ((b-r)/delta + 2)
	case b:
		h = 60 * ((r-g)/delta + 4)
	}
	if h < 0 {
		h += 360
	}
	return
}

func modf32(a, m float32) float32 {
	if m <= 0 || a != a {
		return 0
	}
	r := float32(math.Mod(float64(a), float64(m)))
	if r < 0 {
		r += m
	}
	return r
}

type Kind uint8

const (
	KindNone Kind = iota
	KindSyntax
	KindTheme
	KindEnv
	// KindCustom is a picker opened by a section for a colour of its own;
	// the section is told about every change.
	KindCustom
)

type State struct {
	Kind     Kind
	OpenIdx  int
	H        float32
	S        float32
	V        float32
	LastHSV  [3]float32
	svDrag   gesture.Drag
	hueDrag  gesture.Drag
	CloseBtn widget.Clickable
	Backdrop struct{}
	Anchor   Anchor
}

type Anchor struct {
	X, Y float32
}

func (p *State) IsOpen() bool { return p.Kind != KindNone }

func (p *State) Open(kind Kind, idx int, c color.NRGBA, anchor Anchor) {
	p.Kind = kind
	p.OpenIdx = idx
	p.H, p.S, p.V = rgbToHSV(c)
	p.LastHSV = [3]float32{p.H, p.S, p.V}
	p.Anchor = anchor
}

func (p *State) Close() {
	p.Kind = KindNone
	p.OpenIdx = -1
	p.H, p.S, p.V = 0, 0, 0
	p.LastHSV = [3]float32{}
	p.Anchor = Anchor{}
}

func (p *State) Color() color.NRGBA {
	return hsvToRGB(p.H, p.S, p.V)
}

func rowHeight(gtx layout.Context) int {
	h := gtx.Dp(unit.Dp(22))
	if t := gtx.Sp(unit.Sp(11))*3/2 + gtx.Dp(unit.Dp(4)); t > h {
		h = t
	}
	return h
}

func Size(gtx layout.Context) image.Point {
	svH := gtx.Dp(unit.Dp(140))
	hueH := gtx.Dp(unit.Dp(14))
	gap := gtx.Dp(unit.Dp(6))
	previewH := rowHeight(gtx)
	innerPad := gtx.Dp(unit.Dp(10))
	return image.Pt(gtx.Dp(unit.Dp(240)), innerPad+svH+gap+hueH+gap+previewH+innerPad)
}

func Render(gtx layout.Context, th *material.Theme, p *State) layout.Dimensions {
	drawn := [3]float32{p.H, p.S, p.V}
	width := gtx.Dp(unit.Dp(240))
	svH := gtx.Dp(unit.Dp(140))
	hueH := gtx.Dp(unit.Dp(14))
	gap := gtx.Dp(unit.Dp(6))
	previewW := gtx.Dp(unit.Dp(40))
	previewH := rowHeight(gtx)
	innerPad := gtx.Dp(unit.Dp(10))
	totalH := Size(gtx).Y

	cardSize := image.Pt(width, totalH)
	border := gtx.Dp(unit.Dp(1))
	if border < 1 {
		border = 1
	}

	widgets.MenuShadow(gtx, cardSize)
	rr := gtx.Dp(unit.Dp(widgets.MenuRadiusDp))
	paint.FillShape(gtx.Ops, theme.BorderLight, clip.UniformRRect(image.Rectangle{Max: cardSize}, rr).Op(gtx.Ops))
	innerCard := image.Rect(border, border, cardSize.X-border, cardSize.Y-border)
	paint.FillShape(gtx.Ops, theme.BgPopup, clip.UniformRRect(innerCard, rr).Op(gtx.Ops))

	innerOff := image.Pt(innerPad, innerPad)
	svW := width - 2*innerPad
	svRect := image.Rectangle{
		Min: innerOff,
		Max: image.Pt(innerOff.X+svW, innerOff.Y+svH),
	}

	hueColor := hsvToRGB(p.H, 1, 1)
	{
		stack := clip.Rect(svRect).Push(gtx.Ops)
		paint.LinearGradientOp{
			Stop1:  layout.FPt(svRect.Min),
			Stop2:  layout.FPt(image.Pt(svRect.Max.X, svRect.Min.Y)),
			Color1: color.NRGBA{R: 255, G: 255, B: 255, A: 255},
			Color2: hueColor,
		}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		paint.LinearGradientOp{
			Stop1:  layout.FPt(svRect.Min),
			Stop2:  layout.FPt(image.Pt(svRect.Min.X, svRect.Max.Y)),
			Color1: color.NRGBA{R: 0, G: 0, B: 0, A: 0},
			Color2: color.NRGBA{R: 0, G: 0, B: 0, A: 255},
		}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		stack.Pop()
	}

	cx := svRect.Min.X + int(clamp01(p.S)*float32(svW-1))
	cy := svRect.Min.Y + int((1-clamp01(p.V))*float32(svH-1))
	r := border * 5
	ringCol := svRingColor(p.H, p.S, p.V)
	paint.FillShape(gtx.Ops, ringCol, clip.Stroke{
		Path:  clip.Ellipse{Min: image.Pt(cx-r, cy-r), Max: image.Pt(cx+r, cy+r)}.Path(gtx.Ops),
		Width: float32(border * 2),
	}.Op())

	{
		stack := clip.Rect(svRect).Push(gtx.Ops)
		p.svDrag.Add(gtx.Ops)
		for {
			ev, ok := p.svDrag.Update(gtx.Metric, gtx.Source, gesture.Both)
			if !ok {
				break
			}
			if ev.Kind == pointer.Press || ev.Kind == pointer.Drag {
				x := int(ev.Position.X - float32(svRect.Min.X) + 0.5)
				y := int(ev.Position.Y - float32(svRect.Min.Y) + 0.5)
				if x < 0 {
					x = 0
				}
				if x > svW-1 {
					x = svW - 1
				}
				if y < 0 {
					y = 0
				}
				if y > svH-1 {
					y = svH - 1
				}
				if svW > 1 {
					p.S = float32(x) / float32(svW-1)
				}
				if svH > 1 {
					p.V = 1 - float32(y)/float32(svH-1)
				}
			}
		}
		stack.Pop()
	}

	hueY := svRect.Max.Y + gap
	hueRect := image.Rectangle{
		Min: image.Pt(innerOff.X, hueY),
		Max: image.Pt(innerOff.X+svW, hueY+hueH),
	}
	hueStops := [7]color.NRGBA{
		{R: 255, G: 0, B: 0, A: 255},
		{R: 255, G: 255, B: 0, A: 255},
		{R: 0, G: 255, B: 0, A: 255},
		{R: 0, G: 255, B: 255, A: 255},
		{R: 0, G: 0, B: 255, A: 255},
		{R: 255, G: 0, B: 255, A: 255},
		{R: 255, G: 0, B: 0, A: 255},
	}
	const hueSegments = 6
	for i := 0; i < hueSegments; i++ {
		segStartX := hueRect.Min.X + i*svW/hueSegments
		segEndX := hueRect.Min.X + (i+1)*svW/hueSegments
		segRect := image.Rectangle{
			Min: image.Pt(segStartX, hueRect.Min.Y),
			Max: image.Pt(segEndX, hueRect.Max.Y),
		}
		stack := clip.Rect(segRect).Push(gtx.Ops)
		paint.LinearGradientOp{
			Stop1:  layout.FPt(segRect.Min),
			Stop2:  layout.FPt(image.Pt(segRect.Max.X, segRect.Min.Y)),
			Color1: hueStops[i],
			Color2: hueStops[i+1],
		}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		stack.Pop()
	}
	hcx := hueRect.Min.X + int(p.H/360*float32(svW-1))
	cursorW := border * 2
	paint.FillShape(gtx.Ops, color.NRGBA{R: 30, G: 30, B: 30, A: 220}, clip.Rect{
		Min: image.Pt(hcx-cursorW/2-1, hueRect.Min.Y),
		Max: image.Pt(hcx+cursorW/2+1, hueRect.Max.Y),
	}.Op())
	paint.FillShape(gtx.Ops, color.NRGBA{R: 255, G: 255, B: 255, A: 240}, clip.Rect{
		Min: image.Pt(hcx-cursorW/2, hueRect.Min.Y),
		Max: image.Pt(hcx+cursorW/2, hueRect.Max.Y),
	}.Op())

	{
		stack := clip.Rect(hueRect).Push(gtx.Ops)
		p.hueDrag.Add(gtx.Ops)
		for {
			ev, ok := p.hueDrag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
			if !ok {
				break
			}
			if ev.Kind == pointer.Press || ev.Kind == pointer.Drag {
				x := int(ev.Position.X - float32(hueRect.Min.X) + 0.5)
				if x < 0 {
					x = 0
				}
				if x > svW-1 {
					x = svW - 1
				}
				if svW > 1 {
					p.H = float32(x) / float32(svW-1) * 360
				}
			}
		}
		stack.Pop()
	}

	rowY := hueRect.Max.Y + gap
	previewMin := image.Pt(innerOff.X, rowY)
	previewMax := image.Pt(previewMin.X+previewW, rowY+previewH)
	paint.FillShape(gtx.Ops, theme.BorderLight, clip.UniformRRect(image.Rectangle{Min: previewMin, Max: previewMax}, 3).Op(gtx.Ops))
	innerPreview := image.Rectangle{
		Min: image.Pt(previewMin.X+border, previewMin.Y+border),
		Max: image.Pt(previewMax.X-border, previewMax.Y-border),
	}
	paint.FillShape(gtx.Ops, p.Color(), clip.UniformRRect(innerPreview, 2).Op(gtx.Ops))

	closeW := gtx.Dp(unit.Dp(64))
	lblGtx := gtx
	lblGtx.Constraints = layout.Constraints{Max: image.Pt(svW, previewH)}
	lblMacro := op.Record(gtx.Ops)
	lbl := material.Label(th, unit.Sp(11), "Close")
	lbl.Color = theme.FgMuted
	lbl.MaxLines = 1
	lblDims := lbl.Layout(lblGtx)
	lblCall := lblMacro.Stop()
	if w := lblDims.Size.X + gtx.Dp(unit.Dp(16)); w > closeW {
		closeW = w
	}
	if room := svW - previewW - gap; closeW > room {
		closeW = room
	}
	closeMin := image.Pt(innerOff.X+svW-closeW, rowY)
	closeStack := op.Offset(closeMin).Push(gtx.Ops)
	closeGtx := gtx
	closeGtx.Constraints.Min = image.Pt(closeW, previewH)
	closeGtx.Constraints.Max = closeGtx.Constraints.Min
	p.CloseBtn.Layout(closeGtx, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Min
		pointer.CursorPointer.Add(gtx.Ops)
		bg := theme.BgField
		if p.CloseBtn.Hovered() {
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
		off := op.Offset(image.Pt((size.X-lblDims.Size.X)/2, (size.Y-lblDims.Size.Y)/2)).Push(gtx.Ops)
		lblCall.Add(gtx.Ops)
		off.Pop()
		return layout.Dimensions{Size: size}
	})
	closeStack.Pop()

	if drawn != [3]float32{p.H, p.S, p.V} {
		gtx.Execute(op.InvalidateCmd{})
	}
	return layout.Dimensions{Size: cardSize}
}

func svRingColor(h, s, v float32) color.NRGBA {
	under := hsvToRGB(h, clamp01(s), clamp01(v))
	light := color.NRGBA{R: 255, G: 255, B: 255, A: 230}
	dark := color.NRGBA{R: 30, G: 30, B: 30, A: 230}
	if theme.ContrastRatio(theme.Composite(dark, under), under) > theme.ContrastRatio(theme.Composite(light, under), under) {
		return dark
	}
	return light
}

var _ = event.Op
