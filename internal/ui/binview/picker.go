package binview

import (
	"image"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type Picker struct {
	Mode Mode
	btns [modeCount]widget.Clickable
}

func (p *Picker) Btn(m Mode) *widget.Clickable {
	return &p.btns[m]
}

func (p *Picker) Update(gtx layout.Context) bool {
	changed := false
	for i := range p.btns {
		for p.btns[i].Clicked(gtx) {
			if p.Mode != Mode(i) {
				p.Mode = Mode(i)
				changed = true
			}
		}
	}
	return changed
}

func (p *Picker) Layout(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return p.LayoutSized(gtx, th, unit.Sp(11), layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)})
}

func (p *Picker) LayoutSized(gtx layout.Context, th *material.Theme, sz unit.Sp, inset layout.Inset) layout.Dimensions {
	gap := gtx.Dp(unit.Dp(4))
	maxW := gtx.Constraints.Max.X
	cgtx := gtx
	cgtx.Constraints.Min = image.Point{}
	x, y, rowH, usedW := 0, 0, 0, 0
	for i := range p.btns {
		m := Mode(i)
		macro := op.Record(gtx.Ops)
		d := Chip(cgtx, th, &p.btns[i], m.Label(), p.Mode == m, sz, inset)
		call := macro.Stop()
		if x > 0 && x+d.Size.X > maxW {
			x = 0
			y += rowH + gap
			rowH = 0
		}
		st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
		x += d.Size.X + gap
		rowH = max(rowH, d.Size.Y)
		usedW = max(usedW, x-gap)
	}
	return layout.Dimensions{Size: image.Pt(usedW, y+rowH)}
}

func naturalWidth(gtx layout.Context, w layout.Widget) int {
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
	macro := op.Record(gtx.Ops)
	d := w(gtx)
	macro.Stop()
	return d.Size.X
}

func Chip(gtx layout.Context, th *material.Theme, clk *widget.Clickable, label string, on bool, sz unit.Sp, inset layout.Inset) layout.Dimensions {
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := theme.BgField
		fg := th.Fg
		if on {
			bg = theme.BtnPrimary
			fg = theme.BtnPrimaryFg
		} else if clk.Hovered() {
			bg = theme.BgHover
		}
		pointer.CursorPointer.Add(gtx.Ops)
		macro := op.Record(gtx.Ops)
		dims := inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := widgets.MonoLabel(th, sz, label)
			lbl.Color = fg
			lbl.MaxLines = 1
			return lbl.Layout(gtx)
		})
		call := macro.Stop()
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: dims.Size}.Op())
		widgets.PaintBorder1px(gtx, dims.Size, theme.Border)
		call.Add(gtx.Ops)
		return dims
	})
}

func Bar(gtx layout.Context, th *material.Theme, p *Picker, note string) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		caption := func(gtx layout.Context) layout.Dimensions {
			lbl := widgets.MonoLabel(th, unit.Sp(11), "binary")
			lbl.Color = theme.FgMuted
			lbl.MaxLines = 1
			return lbl.Layout(gtx)
		}
		gap := gtx.Dp(unit.Dp(8))
		avail := gtx.Constraints.Max.X
		chipsW := naturalWidth(gtx, func(gtx layout.Context) layout.Dimensions { return p.Layout(gtx, th) })
		captionW := naturalWidth(gtx, caption) + gap
		showCaption := captionW+chipsW <= avail
		if note != "" {
			noteW := naturalWidth(gtx, func(gtx layout.Context) layout.Dimensions {
				return widgets.MonoLabel(th, unit.Sp(11), note).Layout(gtx)
			})
			if !showCaption || captionW+chipsW+gap+noteW > avail {
				note = ""
			}
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !showCaption {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, caption)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.Layout(gtx, th)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if note == "" {
					return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
				}
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := widgets.MonoLabel(th, unit.Sp(11), note)
					lbl.Color = theme.FgMuted
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				})
			}),
		)
	})
}
