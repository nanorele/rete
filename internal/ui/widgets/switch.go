package widgets

import (
	"image"
	"image/color"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/semantic"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type SwitchStyle struct {
	Theme       *material.Theme
	Switch      *widget.Bool
	Description string
	On          color.NRGBA
	Off         color.NRGBA
	Track       color.NRGBA
}

func Switch(th *material.Theme, sw *widget.Bool, description string) SwitchStyle {
	on, off, track := switchColors(th.Palette.ContrastBg)
	return SwitchStyle{
		Theme:       th,
		Switch:      sw,
		Description: description,
		On:          on,
		Off:         off,
		Track:       track,
	}
}

type switchPalette struct {
	in             [6]color.NRGBA
	on, off, track color.NRGBA
}

var switchMemo switchPalette

func switchColors(accent color.NRGBA) (on, off, track color.NRGBA) {
	in := [6]color.NRGBA{accent, theme.Bg, theme.Fg, theme.BgDark, theme.BgField, theme.BgPopup}
	if switchMemo.in == in && in[1].A != 0 {
		return switchMemo.on, switchMemo.off, switchMemo.track
	}
	track = theme.Legible(theme.Mix(theme.Bg, theme.Fg, 0.18), theme.ThumbContrast, theme.Bg, theme.BgDark, theme.BgPopup)
	against := []color.NRGBA{track, theme.Bg, theme.BgDark, theme.BgField, theme.BgPopup}
	on = theme.Legible(accent, theme.IconContrast, against...)
	off = theme.Legible(theme.Mix(theme.Bg, theme.Fg, 0.55), theme.IconContrast, against...)
	switchMemo = switchPalette{in: in, on: on, off: off, track: track}
	return on, off, track
}

func SwitchSize(gtx layout.Context) image.Point {
	return image.Pt(gtx.Dp(unit.Dp(36)), gtx.Dp(unit.Dp(20)))
}

func (s SwitchStyle) Layout(gtx layout.Context) layout.Dimensions {
	return s.LayoutRow(gtx, 0, nil)
}

func (s SwitchStyle) LayoutRow(gtx layout.Context, gap unit.Dp, label layout.Widget) layout.Dimensions {
	return s.layoutRow(gtx, gap, label, false)
}

func (s SwitchStyle) LayoutRowEnd(gtx layout.Context, gap unit.Dp, label layout.Widget) layout.Dimensions {
	return s.layoutRow(gtx, gap, label, true)
}

func (s SwitchStyle) layoutRow(gtx layout.Context, gap unit.Dp, label layout.Widget, trailing bool) layout.Dimensions {
	s.Switch.Update(gtx)
	return s.Switch.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if s.Description != "" {
			semantic.DescriptionOp(s.Description).Add(gtx.Ops)
		}
		semantic.Switch.Add(gtx.Ops)

		gtx.Constraints.Min = image.Point{}
		macro := op.Record(gtx.Ops)
		var dims layout.Dimensions
		switch {
		case label == nil:
			dims = s.draw(gtx)
		case trailing:
			dims = layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, label),
				layout.Rigid(layout.Spacer{Width: gap}.Layout),
				layout.Rigid(s.draw),
			)
		default:
			dims = layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(s.draw),
				layout.Rigid(layout.Spacer{Width: gap}.Layout),
				layout.Rigid(label),
			)
		}
		call := macro.Stop()

		area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		call.Add(gtx.Ops)
		area.Pop()
		return dims
	})
}

func (s SwitchStyle) draw(gtx layout.Context) layout.Dimensions {
	size := SwitchSize(gtx)
	trackH := gtx.Dp(unit.Dp(16))
	thumb := size.Y

	track := image.Rect(0, (thumb-trackH)/2, size.X, (thumb-trackH)/2+trackH)
	paint.FillShape(gtx.Ops, s.Track, clip.UniformRRect(track, trackH/2).Op(gtx.Ops))

	col := s.Off
	x := 0
	if s.Switch.Value {
		col = s.On
		x = size.X - thumb
	}
	if s.Switch.Hovered() {
		col = theme.Mix(col, theme.White, 0.18)
	}
	if !gtx.Enabled() {
		col = theme.Mix(col, theme.Bg, 0.5)
	}
	off := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
	paint.FillShape(gtx.Ops, col, clip.Ellipse{Max: image.Pt(thumb, thumb)}.Op(gtx.Ops))
	off.Pop()
	return layout.Dimensions{Size: size}
}
