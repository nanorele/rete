package workspace

import (
	"image"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type menuOrigin struct {
	pt image.Point
	ok bool
}

func (m *menuOrigin) capture(gtx layout.Context, btn *widget.Clickable) {
	m.ok = false
	h := btn.History()
	if len(h) == 0 || widgets.GlobalWindowSize.X <= 0 || widgets.GlobalWindowSize.Y <= 0 {
		return
	}
	last := h[len(h)-1]
	if last.Cancelled || !last.End.Equal(gtx.Now) {
		return
	}
	p := last.Position
	m.pt = image.Pt(int(widgets.GlobalPointerPos.X)-p.X, int(widgets.GlobalPointerPos.Y)-p.Y)
	m.ok = true
}

func deferPlacedMenu(gtx layout.Context, th *material.Theme, tag event.Tag, origin menuOrigin, btn image.Point, alignRight bool, minWidthDp int, items []widgets.MenuItem) {
	gap := gtx.Dp(unit.Dp(2))
	if origin.ok && !alignRight && origin.pt.X+gtx.Dp(unit.Dp(float32(minWidthDp))) > widgets.GlobalWindowSize.X {
		alignRight = true
	}
	x := 0
	if alignRight {
		x = btn.X
	}
	if !origin.ok {
		widgets.DeferMenuAt(gtx, th, tag, widgets.MenuAnchor{Pt: image.Pt(x, btn.Y+gap), AlignRight: alignRight}, minWidthDp, items)
		return
	}
	win := widgets.GlobalWindowSize
	gtx.Constraints.Max.X = win.X
	defer op.Offset(image.Pt(-origin.pt.X, 0)).Push(gtx.Ops).Pop()
	x += origin.pt.X
	keepIn := image.Pt(win.X, 0)
	below := widgets.MenuAnchor{Pt: image.Pt(x, btn.Y+gap), AlignRight: alignRight, Clamp: keepIn}
	limit := win.Y - origin.pt.Y
	flipped := widgets.MenuAnchor{Pt: image.Pt(x, -gap), AlignRight: alignRight, AlignBottom: true, Clamp: keepIn}
	if origin.pt.Y < limit-btn.Y {
		flipped = widgets.MenuAnchor{Pt: image.Pt(x, limit), AlignRight: alignRight, AlignBottom: true, Clamp: keepIn}
	}
	widgets.DeferMenuFlipAt(gtx, th, tag, below, flipped, limit, minWidthDp, items)
}
