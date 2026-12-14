package modal

import (
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type Confirm struct {
	Open      bool
	Title     string
	Detail    string
	OKLabel   string
	Do        func()
	OKBtn     widget.Clickable
	CancelBtn widget.Clickable
	focused   bool
	tag       struct{}
}

func (c *Confirm) Update(gtx layout.Context) (answered, ok bool) {
	for c.OKBtn.Clicked(gtx) {
		return true, true
	}
	for c.CancelBtn.Clicked(gtx) {
		return true, false
	}
	if name, pressed := Keys(gtx); pressed {
		return true, name == key.NameReturn
	}
	return false, false
}

func (c *Confirm) Layout(gtx layout.Context, th *material.Theme, takeFocus func(layout.Context)) {
	if !c.focused {
		c.focused = true
		takeFocus(gtx)
	}
	Layout(gtx, &c.tag, func(gtx layout.Context) layout.Dimensions { return c.layoutPanel(gtx, th) })
}

func (c *Confirm) layoutPanel(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(13), c.Title)
				lbl.Font.Weight = font.Bold
				lbl.MaxLines = 3
				lbl.Truncator = "…"
				return lbl.Layout(gtx)
			}),
		}
		if c.Detail != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th, unit.Sp(12), c.Detail)
					lbl.Color = theme.FgMuted
					return lbl.Layout(gtx)
				}),
			)
		}
		children = append(children,
			layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				inset := buttonInset()
				return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := widgets.DangerButton(th, &c.OKBtn, c.OKLabel)
						btn.Inset = inset
						return btn.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := widgets.FilledButton(th, &c.CancelBtn, "Cancel", theme.BgSecondary, th.Fg)
						btn.Inset = inset
						return btn.Layout(gtx)
					}),
				)
			}),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}
