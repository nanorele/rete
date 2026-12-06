package widgets

import (
	"image"
	"image/color"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
)

// HLine is a one-pixel separator across the available width.
func HLine(gtx layout.Context) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, max(gtx.Dp(unit.Dp(1)), 1))
	paint.FillShape(gtx.Ops, theme.Border, clip.Rect{Max: size}.Op())
	return layout.Dimensions{Size: size}
}

// ResizeHandle is the strip between two panes that is dragged to resize
// them: a hairline in the middle of the area it is given, in the accent
// colour while it is being dragged. The whole area takes the pointer, so the
// strip can be wider than the line it shows. axis is the direction of the
// drag; the caller reads the drag itself.
func ResizeHandle(gtx layout.Context, drag *gesture.Drag, axis gesture.Axis, fill color.NRGBA) layout.Dimensions {
	size := gtx.Constraints.Max
	if fill.A != 0 {
		paint.FillShape(gtx.Ops, fill, clip.Rect{Max: size}.Op())
	}
	col := resizeLineColor(drag.Dragging())
	line := max(gtx.Dp(unit.Dp(1)), 1)
	bar := image.Rect(0, (size.Y-line)/2, size.X, (size.Y-line)/2+line)
	cursor := pointer.CursorRowResize
	if axis == gesture.Horizontal {
		bar = image.Rect((size.X-line)/2, 0, (size.X-line)/2+line, size.Y)
		cursor = pointer.CursorColResize
	}
	paint.FillShape(gtx.Ops, col, clip.Rect(bar).Op())
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	cursor.Add(gtx.Ops)
	drag.Add(gtx.Ops)
	event.Op(gtx.Ops, drag)
	return layout.Dimensions{Size: size}
}

// ColorSwatch is a small square button filled with a colour: the handle of a
// colour picker. open marks the swatch whose picker is showing.
func ColorSwatch(gtx layout.Context, btn *widget.Clickable, open bool, col color.NRGBA) layout.Dimensions {
	size := image.Pt(gtx.Dp(unit.Dp(20)), gtx.Dp(unit.Dp(20)))
	gtx.Constraints = layout.Exact(size)
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		border := gtx.Dp(unit.Dp(1))
		if open {
			border = gtx.Dp(unit.Dp(2))
		}
		borderC := swatchBorderColor(open || btn.Hovered())
		paint.FillShape(gtx.Ops, borderC, clip.Rect{Max: size}.Op())
		inner := clip.Rect(image.Rect(border, border, size.X-border, size.Y-border))
		paint.FillShape(gtx.Ops, theme.Bg, inner.Op())
		paint.FillShape(gtx.Ops, col, inner.Op())
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	})
}

func resizeLineColor(dragging bool) color.NRGBA {
	if dragging {
		return theme.AccentMark
	}
	return theme.Border
}

func swatchBorderColor(active bool) color.NRGBA {
	if active {
		return theme.AccentMark
	}
	return theme.BorderLight
}
