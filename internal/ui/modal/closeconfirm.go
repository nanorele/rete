package modal

import (
	"strconv"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type CloseChoice int

const (
	CloseUndecided CloseChoice = iota
	CloseSave
	CloseDiscard
	CloseCancel
)

type CloseConfirm struct {
	Open       bool
	Tabs       []*workspace.RequestTab
	Dirty      []*workspace.RequestTab
	SaveBtn    widget.Clickable
	DiscardBtn widget.Clickable
	CancelBtn  widget.Clickable
	focused    bool
	tag        struct{}
}

func (c *CloseConfirm) Update(gtx layout.Context) CloseChoice {
	for c.SaveBtn.Clicked(gtx) {
		return CloseSave
	}
	for c.DiscardBtn.Clicked(gtx) {
		return CloseDiscard
	}
	for c.CancelBtn.Clicked(gtx) {
		return CloseCancel
	}
	if name, pressed := Keys(gtx); pressed {
		if name == key.NameEscape {
			return CloseCancel
		}
		return CloseSave
	}
	return CloseUndecided
}

func (c *CloseConfirm) Layout(gtx layout.Context, th *material.Theme, takeFocus func(layout.Context)) {
	if !c.focused {
		c.focused = true
		takeFocus(gtx)
	}
	Layout(gtx, &c.tag, func(gtx layout.Context) layout.Dimensions { return c.layoutPanel(gtx, th) })
}

func CloseMessage(dirty []*workspace.RequestTab) (string, []string) {
	if len(dirty) == 1 {
		return "Do you want to save the changes you made to " + dirty[0].GetCleanTitle() + "?", nil
	}
	const shown = 8
	names := make([]string, 0, shown+1)
	for i, t := range dirty {
		if i == shown {
			names = append(names, "…and "+strconv.Itoa(len(dirty)-shown)+" more")
			break
		}
		names = append(names, t.GetCleanTitle())
	}
	return "Do you want to save the changes to the following " + strconv.Itoa(len(dirty)) + " requests?", names
}

func (c *CloseConfirm) layoutPanel(gtx layout.Context, th *material.Theme) layout.Dimensions {
	title, names := CloseMessage(c.Dirty)
	return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(13), title)
				lbl.Font.Weight = font.Bold
				return lbl.Layout(gtx)
			}),
		}
		for _, n := range names {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th, unit.Sp(12), "• "+n)
						lbl.MaxLines = 1
						lbl.Truncator = "…"
						return lbl.Layout(gtx)
					})
				}),
			)
		}
		children = append(children,
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(12), "Your changes will be lost if you don't save them.")
				lbl.Color = theme.FgMuted
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				inset := buttonInset()
				return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := widgets.PrimaryButton(th, &c.SaveBtn, "Save")
						btn.Inset = inset
						return btn.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.OutlineButton(gtx, th, &c.DiscardBtn, "Don't Save", theme.Danger, theme.BgPopup, inset)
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
