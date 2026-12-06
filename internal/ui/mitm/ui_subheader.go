package mitm

import (
	"image"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func (s *UIState) subHeader(gtx layout.Context) layout.Dimensions {
	return bgBar(gtx, theme.BgDark, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			totalW := gtx.Constraints.Max.X
			oneRow := totalW >= gtx.Dp(unit.Dp(900))
			compact := totalW < gtx.Dp(unit.Dp(560))
			tight := totalW < gtx.Dp(unit.Dp(420))
			clearEnabled := s.Store.Len() > 0 || s.Proxy.WS.Len() > 0

			controls := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.startBtn(gtx, tight) }),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if compact {
						return iconOnlyBtn(gtx, s.host.Theme, &s.ClearBtn, widgets.IconClear, clearEnabled)
					}
					return btn(gtx, s.host.Theme, &s.ClearBtn, "Clear", widgets.IconClear, theme.Border, s.host.Theme.Fg, clearEnabled)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.viewSwitcher(gtx, tight) }),
			}
			bindW := unit.Dp(150)
			if compact {
				bindW = unit.Dp(112)
			}
			if tight {
				bindW = unit.Dp(96)
			}
			filters := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(s.host.Theme, unit.Sp(11), "Bind:")
					lbl.Color = theme.FgMuted
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					w := gtx.Dp(bindW)
					if tight {
						w = gtx.Constraints.Max.X - gtx.Dp(unit.Dp(84))
					}
					w = max(min(w, gtx.Constraints.Max.X), 0)
					gtx.Constraints.Min.X = w
					gtx.Constraints.Max.X = w
					s.BindAddr.ReadOnly = s.Proxy.Running()
					if s.Proxy.Running() {
						return s.bindReadOnly(gtx)
					}
					return widgets.TextField(gtx, s.host.Theme, &s.BindAddr, "host:port", true, nil, 0, unit.Sp(12))
				}),
			}
			if s.View == ViewHistory {
				filters = append(filters,
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.hideStaticChip(gtx) }),
				)
			}
			filter := layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return s.filterBox(gtx, !oneRow)
				})
			})
			if tight {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						d := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, controls...)
						return fillWidth(gtx, d)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						d := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, filters...)
						return fillWidth(gtx, d)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, filter)
					}),
				)
			}
			filters = append(filters, layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout), filter)
			if oneRow {
				row := append(controls, layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout))
				row = append(row, filters...)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, row...)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					d := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, controls...)
					return fillWidth(gtx, d)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, filters...)
				}),
			)
		})
	})
}

func (s *UIState) bindReadOnly(gtx layout.Context) layout.Dimensions {
	addr := s.Proxy.Addr()
	if addr == "" {
		addr = s.BindAddr.Text()
	}
	macro := record(gtx)
	dims := layout.UniformInset(unit.Dp(4)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		lbl := widgets.MonoLabel(s.host.Theme, unit.Sp(12), addr)
		lbl.Color = theme.FgDim
		lbl.MaxLines = 1
		lbl.Truncator = "…"
		return lbl.Layout(gtx)
	})
	call := macro.Stop()
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: dims.Size}.Op())
	widgets.PaintBorder1px(gtx, dims.Size, theme.BorderLight)
	call.Add(gtx.Ops)
	return dims
}

func (s *UIState) hideStaticChip(gtx layout.Context) layout.Dimensions {
	return s.HideNoiseSw.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		on := s.HideNoiseSw.Value
		macro := record(gtx)
		dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(7), Right: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(s.host.Theme, unit.Sp(11), "Hide static")
			lbl.MaxLines = 1
			lbl.Color = theme.FgMuted
			if on {
				lbl.Color = theme.BtnPrimaryFg
			}
			return lbl.Layout(gtx)
		})
		call := macro.Stop()
		bg := theme.BgField
		if on {
			bg = theme.BtnPrimary
		} else if s.HideNoiseSw.Hovered() {
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: dims.Size}.Op())
		if !on {
			widgets.PaintBorder1px(gtx, dims.Size, theme.Border)
		}
		call.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// iconOnlyBtn is a compact square icon button used when the bar is narrow.
func iconOnlyBtn(gtx layout.Context, th *material.Theme, clk *widget.Clickable, ic *widget.Icon, enabled bool) layout.Dimensions {
	return clickableIf(gtx, clk, enabled, func(gtx layout.Context) layout.Dimensions {
		macro := record(gtx)
		dims := layout.UniformInset(unit.Dp(7)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(unit.Dp(16))
			gtx.Constraints.Min = image.Pt(s, s)
			gtx.Constraints.Max = gtx.Constraints.Min
			col := th.Fg
			if !enabled {
				col = theme.FgDim
			}
			return ic.Layout(gtx, col)
		})
		call := macro.Stop()
		paint.FillShape(gtx.Ops, btnFillColor(clk, theme.Border, enabled), clip.UniformRRect(image.Rectangle{Max: dims.Size}, gtx.Dp(unit.Dp(3))).Op(gtx.Ops))
		call.Add(gtx.Ops)
		if enabled {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return dims
	})
}

func (s *UIState) viewSwitcher(gtx layout.Context, tight bool) layout.Dimensions {
	segs := []struct {
		clk   *widget.Clickable
		label string
		id    string
	}{
		{&s.SegInterc, "Intercept", ViewIntercept},
		{&s.SegHistory, "History", ViewHistory},
		{&s.SegWS, "WebSockets", ViewWebSockets},
	}
	children := make([]layout.FlexChild, 0, len(segs))
	for i := range segs {
		sg := segs[i]
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return segBtn(gtx, s.host.Theme, sg.clk, sg.label, s.View == sg.id, tight)
		}))
	}
	macro := record(gtx)
	dims := layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
	call := macro.Stop()
	call.Add(gtx.Ops)
	// border around the whole segmented control
	widgets.PaintBorder1px(gtx, dims.Size, theme.Border)
	return dims
}

func segBtn(gtx layout.Context, th *material.Theme, clk *widget.Clickable, label string, active, tight bool) layout.Dimensions {
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		macro := record(gtx)
		pad := unit.Dp(12)
		if tight {
			pad = unit.Dp(5)
		}
		dims := layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: pad, Right: pad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(th, unit.Sp(12), label)
			lbl.MaxLines = 1
			if active {
				lbl.Color = theme.BtnPrimaryFg
				lbl.Font.Weight = font.Bold
			} else {
				lbl.Color = theme.FgMuted
			}
			return lbl.Layout(gtx)
		})
		call := macro.Stop()
		if active {
			paint.FillShape(gtx.Ops, theme.BtnPrimary, clip.Rect{Max: dims.Size}.Op())
		} else if clk.Hovered() {
			paint.FillShape(gtx.Ops, theme.BgHover, clip.Rect{Max: dims.Size}.Op())
		}
		call.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

func (s *UIState) filterBox(gtx layout.Context, fill bool) layout.Dimensions {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &s.filterTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
			gtx.Execute(key.FocusCmd{Tag: &s.Filter})
		}
	}
	w := gtx.Constraints.Max.X
	if !fill && w > gtx.Dp(unit.Dp(300)) {
		w = gtx.Dp(unit.Dp(300))
	}
	gtx.Constraints.Min.X = w
	gtx.Constraints.Max.X = w
	hasText := s.Filter.Text() != ""
	macro := record(gtx)
	dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				s := gtx.Dp(unit.Dp(14))
				gtx.Constraints.Min = image.Pt(s, s)
				gtx.Constraints.Max = gtx.Constraints.Min
				return widgets.IconSearch.Layout(gtx, theme.FgMuted)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				ed := material.Editor(s.host.Theme, &s.Filter, "filter flows…")
				ed.TextSize = unit.Sp(12)
				widgets.HandleEditorShortcuts(gtx, &s.Filter)
				return ed.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !hasText {
					return layout.Dimensions{}
				}
				return layout.Spacer{Width: unit.Dp(filterClearDp)}.Layout(gtx)
			}),
		)
	})
	call := macro.Stop()
	paint.FillShape(gtx.Ops, theme.BgField, clip.Rect{Max: dims.Size}.Op())
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	pointer.CursorText.Add(gtx.Ops)
	event.Op(gtx.Ops, &s.filterTag)
	call.Add(gtx.Ops)
	border := theme.Border
	if gtx.Focused(&s.Filter) {
		border = theme.Accent
	}
	widgets.PaintBorder1px(gtx, dims.Size, border)
	area.Pop()
	if hasText {
		s.filterClear(gtx, dims.Size)
	}
	return dims
}

const filterClearDp = 14

func (s *UIState) filterClear(gtx layout.Context, box image.Point) {
	ic := gtx.Dp(unit.Dp(filterClearDp))
	padL, padR := gtx.Dp(unit.Dp(4)), gtx.Dp(unit.Dp(6))
	bw := padL + ic + padR
	clr := &s.FilterClr
	st := op.Offset(image.Pt(box.X-bw, 0)).Push(gtx.Ops)
	gtx.Constraints = layout.Exact(image.Pt(bw, box.Y))
	clr.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		col := theme.FgMuted
		if clr.Hovered() {
			col = s.host.Theme.Fg
			paint.FillShape(gtx.Ops, rowBtnHover, clip.Rect{Max: gtx.Constraints.Min}.Op())
		}
		pointer.CursorPointer.Add(gtx.Ops)
		o := op.Offset(image.Pt(padL, (box.Y-ic)/2)).Push(gtx.Ops)
		igtx := gtx
		igtx.Constraints = layout.Exact(image.Pt(ic, ic))
		widgets.IconClose.Layout(igtx, col)
		o.Pop()
		return layout.Dimensions{Size: gtx.Constraints.Min}
	})
	st.Pop()
}
