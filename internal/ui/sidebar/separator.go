package sidebar

import (
	"image"
	"image/color"

	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func separatorContent(gtx layout.Context, lbl material.LabelStyle) layout.Dimensions {
	lbl.Text = " "
	lbl.Color = color.NRGBA{}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return lbl.Layout(gtx)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			w := gtx.Constraints.Max.X
			h := gtx.Constraints.Min.Y
			line := max(1, gtx.Dp(unit.Dp(1)))
			y := (h - line) / 2
			paint.FillShape(gtx.Ops, theme.DividerLight, clip.Rect{Min: image.Pt(0, y), Max: image.Pt(w, y+line)}.Op())
			return layout.Dimensions{Size: image.Pt(w, h)}
		}),
	)
}

func deferHeaderMenu(gtx layout.Context, host *Host, open *bool, header image.Point, headerTop, sidebarH int, items []widgets.MenuItem) {
	gap := gtx.Dp(unit.Dp(2))
	below := widgets.MenuAnchor{Pt: image.Pt(header.X, header.Y+gap), Clamp: gtx.Constraints.Max}
	above := widgets.MenuAnchor{Pt: image.Pt(header.X, -gap), AlignRight: true, AlignBottom: true}
	limit := 0
	if sidebarH > 0 {
		limit = sidebarH - headerTop
	}
	widgets.DeferMenuFlipAt(gtx, host.Theme, open, below, above, limit, widgets.MenuMinWidthDp, items)
}

func deferRowMenu(gtx layout.Context, host *Host, open *bool, atPointer bool, ptr image.Point, clickY float32, items []widgets.MenuItem) {
	clamp := image.Pt(gtx.Constraints.Max.X, 0)
	below := widgets.MenuAnchor{Pt: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(24))), AlignRight: true, Clamp: clamp}
	above := widgets.MenuAnchor{Pt: image.Pt(gtx.Constraints.Max.X, -gtx.Dp(unit.Dp(4))), AlignRight: true, AlignBottom: true, Clamp: clamp}
	rowTop := int(clickY)
	if atPointer {
		below = ctxMenuAnchor(gtx, host, ptr, false)
		above = ctxMenuAnchor(gtx, host, ptr, true)
		rowTop = int(clickY) - ptr.Y
	}
	limit := 0
	if host.WindowSize != nil && host.WindowSize.Y > rowTop {
		limit = host.WindowSize.Y - rowTop
	}
	widgets.DeferMenuFlipBetween(gtx, host.Theme, open, below, above, -rowTop, limit, widgets.MenuMinWidthDp, items)
}

func separatorMenuItems(del *widget.Clickable) []widgets.MenuItem {
	return []widgets.MenuItem{{Label: "Delete", Click: del, Icon: widgets.IconDel, Danger: true}}
}

func countCollections(cols []*collections.CollectionUI) int {
	n := 0
	for _, c := range cols {
		if c != nil && c.Data != nil && !c.Data.IsSeparator() {
			n++
		}
	}
	return n
}

func countEnvironments(envs []*environments.EnvironmentUI) int {
	n := 0
	for _, e := range envs {
		if e != nil && !e.IsSeparator {
			n++
		}
	}
	return n
}

func countScripts(rows []*ScriptRow) int {
	n := 0
	for _, r := range rows {
		if r != nil && !r.IsSeparator {
			n++
		}
	}
	return n
}
