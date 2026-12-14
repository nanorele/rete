package modal

import (
	"image"
	"image/color"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
)

func Keys(gtx layout.Context) (key.Name, bool) {
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: key.NameReturn},
			key.Filter{Name: key.NameEnter},
			key.Filter{Name: key.NameTab, Optional: key.ModShift},
		)
		if !ok {
			return "", false
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			return key.NameEscape, true
		case key.NameReturn, key.NameEnter:
			return key.NameReturn, true
		}
	}
}

func Layout(gtx layout.Context, tag event.Tag, panel layout.Widget) {
	size := gtx.Constraints.Max
	macro := op.Record(gtx.Ops)
	paint.FillShape(gtx.Ops, color.NRGBA{A: 120}, clip.Rect{Max: size}.Op())
	scrim := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, tag)
	pointer.CursorDefault.Add(gtx.Ops)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll}); !ok {
			break
		}
	}
	scrim.Pop()

	panelW := gtx.Dp(unit.Dp(400))
	if maxW := size.X - gtx.Dp(unit.Dp(32)); panelW > maxW {
		panelW = maxW
	}
	pGtx := gtx
	pGtx.Constraints.Min = image.Pt(panelW, 0)
	pGtx.Constraints.Max = image.Pt(panelW, size.Y-gtx.Dp(unit.Dp(32)))
	rec := op.Record(gtx.Ops)
	dims := panel(pGtx)
	call := rec.Stop()

	pos := image.Pt((size.X-dims.Size.X)/2, (size.Y-dims.Size.Y)/2)
	if pos.Y < 0 {
		pos.Y = 0
	}
	off := op.Offset(pos).Push(gtx.Ops)
	widgets.MenuShadow(gtx, dims.Size)
	widgets.PaintPopupSurface(gtx, dims.Size, 6, theme.BgPopup, widgets.MenuBorderColor())
	call.Add(gtx.Ops)
	off.Pop()
	op.Defer(gtx.Ops, macro.Stop())
}

func buttonInset() layout.Inset {
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(14), Right: unit.Dp(14)}
}
