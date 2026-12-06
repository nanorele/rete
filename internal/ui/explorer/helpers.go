package explorer

import (
	"image"
	"image/color"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func profileColor(hex string) color.NRGBA {
	if c, ok := theme.ParseHex(hex); ok {
		c.A = 255
		return c
	}
	return theme.Accent
}

func dot(gtx layout.Context, dp unit.Dp, col color.NRGBA) layout.Dimensions {
	d := gtx.Dp(dp)
	paint.FillShape(gtx.Ops, col, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
	return layout.Dimensions{Size: image.Pt(d, d)}
}

func label(th *material.Theme, size unit.Sp, txt string, col color.NRGBA) material.LabelStyle {
	l := material.Label(th, size, txt)
	l.Color = col
	l.MaxLines = 1
	l.Truncator = "…"
	return l
}

// iconBtn is a square toolbar button drawn on a surface of colour under. A
// disabled button ignores clicks and is drawn weaker; an active one keeps a
// tint of the accent.
func iconBtn(gtx layout.Context, clk *widget.Clickable, ic *widget.Icon, enabled, active bool, under color.NRGBA) layout.Dimensions {
	box := gtx.Dp(unit.Dp(28))
	draw := func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(box, box)
		gtx.Constraints = layout.Exact(size)
		fill := under
		switch {
		case !enabled:
		case active:
			fill = surface(theme.AccentDim, under)
		case clk.Hovered():
			fill = theme.BgHover
		}
		if fill != under {
			paint.FillShape(gtx.Ops, fill, clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(unit.Dp(4))).Op(gtx.Ops))
		}
		col := textOn(fill)
		switch {
		case !enabled:
			col = disabledOn(fill)
		case active:
			col = accentOn(fill)
		}
		if enabled {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(unit.Dp(16))
			gtx.Constraints = layout.Exact(image.Pt(s, s))
			return ic.Layout(gtx, col)
		})
	}
	if !enabled {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// btnFill is the fill of a button in its current state, as an opaque colour.
func btnFill(clk *widget.Clickable, bg color.NRGBA, enabled bool) color.NRGBA {
	bg = surface(bg, theme.Bg)
	switch {
	case !enabled:
		return theme.Mix(bg, theme.Bg, 0.6)
	case clk.Pressed():
		return theme.Mix(bg, theme.Bg, 0.2)
	case clk.Hovered():
		return theme.Mix(bg, theme.Fg, 0.12)
	}
	return bg
}

// textBtn is a filled button with an optional icon. Its label takes the
// colour fg, corrected to stay readable on the fill of every state. With wide
// set it takes the full width offered.
func textBtn(gtx layout.Context, th *material.Theme, clk *widget.Clickable, txt string, ic *widget.Icon, bg, fg color.NRGBA, enabled, wide bool) layout.Dimensions {
	draw := func(gtx layout.Context) layout.Dimensions {
		if wide {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
		}
		minW := gtx.Constraints.Min.X
		fill := btnFill(clk, bg, enabled)
		col := labelOn(fg, fill)
		if !enabled {
			col = disabledOn(fill)
		}
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = max(minW-gtx.Dp(unit.Dp(20)), 0)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = 0
				var children []layout.FlexChild
				if ic != nil {
					children = append(children,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							s := gtx.Dp(unit.Dp(14))
							gtx.Constraints = layout.Exact(image.Pt(s, s))
							return ic.Layout(gtx, col)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					)
				}
				children = append(children, layout.Rigid(label(th, unit.Sp(12), txt, col).Layout))
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
		})
		call := macro.Stop()
		paint.FillShape(gtx.Ops, fill, clip.UniformRRect(image.Rectangle{Max: dims.Size}, gtx.Dp(unit.Dp(3))).Op(gtx.Ops))
		call.Add(gtx.Ops)
		if enabled {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return dims
	}
	if !enabled {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// segmented draws a row of mutually exclusive choices. enabled may be nil
// when every choice is available.
func segmented(gtx layout.Context, th *material.Theme, clicks []widget.Clickable, labels []string, selected int, enabled func(i int) bool) layout.Dimensions {
	children := make([]layout.FlexChild, 0, len(labels))
	for i := range labels {
		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			on := enabled == nil || enabled(i)
			clk := &clicks[i]
			draw := func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				h := gtx.Dp(unit.Dp(26))
				size := image.Pt(gtx.Constraints.Max.X, h)
				fill := theme.BgField
				col := mutedOn(fill)
				switch {
				case !on:
					col = disabledOn(fill)
				case i == selected:
					fill = surface(theme.BtnPrimary, theme.Bg)
					col = textOn(fill)
				case clk.Hovered():
					fill = theme.BgHover
					col = textOn(fill)
				}
				paint.FillShape(gtx.Ops, fill, clip.Rect{Max: size}.Op())
				widgets.PaintBorder1px(gtx, size, theme.Border)
				if on && i != selected {
					pointer.CursorPointer.Add(gtx.Ops)
				}
				gtx.Constraints = layout.Exact(size)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					l := label(th, unit.Sp(11), labels[i], col)
					if i == selected {
						l.Font.Weight = font.Medium
					}
					return l.Layout(gtx)
				})
			}
			if !on {
				return draw(gtx)
			}
			return clk.Layout(gtx, draw)
		}))
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
}

// fieldCaption is the caption above a form field lying on under.
func fieldCaption(th *material.Theme, txt string, under color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, label(th, unit.Sp(11), txt, mutedOn(under)).Layout)
	}
}

func field(th *material.Theme, ed *widget.Editor, hint string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return widgets.TextField(gtx, fieldTheme(th, theme.BgField), ed, hint, true, nil, 0, unit.Sp(12))
	}
}

func note(th *material.Theme, txt string, col color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(th, unit.Sp(11), txt)
		l.Color = col
		// Long enough for an explanation in a narrow sidebar.
		l.MaxLines = 8
		return l.Layout(gtx)
	}
}

// centeredMessage is the placeholder of an empty area whose colour is under.
func centeredMessage(gtx layout.Context, th *material.Theme, ic *widget.Icon, title, detail string, action layout.Widget, under color.NRGBA) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(460)))
		gtx.Constraints.Min = image.Point{}
		children := []layout.FlexChild{}
		if ic != nil {
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					s := gtx.Dp(unit.Dp(40))
					gtx.Constraints = layout.Exact(image.Pt(s, s))
					return ic.Layout(gtx, markOn(theme.FgDim, under))
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			)
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, unit.Sp(14), title)
			l.Color = textOn(under)
			l.Alignment = text.Middle
			return l.Layout(gtx)
		}))
		if detail != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Label(th, unit.Sp(12), detail)
					l.Color = mutedOn(under)
					l.Alignment = text.Middle
					return l.Layout(gtx)
				}),
			)
		}
		if action != nil {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
				layout.Rigid(action),
			)
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// dropdown is a button that opens a list: what is chosen, and a chevron. A
// mark that is not transparent puts a dot of that colour before the text and
// tints the outline. A wide dropdown takes the width it is given.
func dropdown(gtx layout.Context, th *material.Theme, clk *widget.Clickable, open bool, text string, mark color.NRGBA, wide bool) layout.Dimensions {
	bg := theme.BgField
	if clk.Hovered() || open {
		bg = theme.BgHover
	}
	outline := theme.BorderLight
	marked := mark.A != 0
	if marked {
		mark = markOn(mark, bg)
		outline = theme.Mix(bg, mark, 0.55)
	}
	if wide {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		macro := op.Record(gtx.Ops)
		d := layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			name := func(gtx layout.Context) layout.Dimensions {
				if !wide {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(140)))
				}
				gtx.Constraints.Min.X = 0
				l := label(th, unit.Sp(12), text, textOn(bg))
				l.Font.Weight = font.Medium
				d := l.Layout(gtx)
				if wide {
					// The chevron sits at the far end.
					d.Size.X = gtx.Constraints.Max.X
				}
				return d
			}
			children := make([]layout.FlexChild, 0, 4)
			if marked {
				children = append(children,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return dot(gtx, unit.Dp(8), mark) }),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
			}
			if wide {
				children = append(children, layout.Flexed(1, name))
			} else {
				children = append(children, layout.Rigid(name))
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Dp(unit.Dp(16))
				gtx.Constraints = layout.Exact(image.Pt(sz, sz))
				return widgets.IconDropDown.Layout(gtx, mutedOn(bg))
			}))
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		})
		call := macro.Stop()
		shape := clip.UniformRRect(image.Rectangle{Max: d.Size}, gtx.Dp(unit.Dp(4)))
		paint.FillShape(gtx.Ops, bg, shape.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, outline, clip.Stroke{Path: shape.Path(gtx.Ops), Width: float32(max(gtx.Dp(unit.Dp(1)), 1))}.Op())
		call.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		return d
	})
}

// disclosure is the heading of a part of a form that folds away: its title,
// what it is set to, and a chevron telling whether it is open. The whole row
// is the button. under is the colour it is drawn on.
func disclosure(gtx layout.Context, th *material.Theme, clk *widget.Clickable, open bool, title, state string, stateCol, under color.NRGBA) layout.Dimensions {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		macro := op.Record(gtx.Ops)
		d := layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					l := label(th, unit.Sp(11), title, mutedOn(under))
					l.Font.Weight = font.Bold
					return l.Layout(gtx)
				}),
				layout.Rigid(label(th, unit.Sp(11), state, stateCol).Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					sz := gtx.Dp(unit.Dp(18))
					gtx.Constraints = layout.Exact(image.Pt(sz, sz))
					ic := widgets.IconExpandMore
					if open {
						ic = widgets.IconExpandLess
					}
					return ic.Layout(gtx, mutedOn(under))
				}),
			)
		})
		call := macro.Stop()
		if clk.Hovered() {
			paint.FillShape(gtx.Ops, theme.Mix(under, theme.Fg, 0.06), clip.Rect{Max: d.Size}.Op())
		}
		call.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		return d
	})
}
