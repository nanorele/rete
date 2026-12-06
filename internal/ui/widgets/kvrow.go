package widgets

import (
	"image"
	"image/color"
	"time"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

const (
	kvDividerHitDp = 8
	kvKeyFloorDp   = 24
	kvValueMinDp   = 40
)

type keyWidthEntry struct {
	rev   uint64
	size  int
	width int
}

// KeyWidthCache memoises each key editor's rendered width. KVKeysMinWidth
// runs over every row of a KV table on every frame, and Editor.Text allocates
// a copy of the row's content, so an environment with a few thousand
// variables churned megabytes per frame just to find the widest key. The
// cache lives on the table's owner so it dies with the editors it keys.
type KeyWidthCache struct {
	m map[*widget.Editor]keyWidthEntry
}

func KVKeysMinWidth(gtx layout.Context, th *material.Theme, cache *KeyWidthCache, n int, keyAt func(i int) *widget.Editor) int {
	pad := gtx.Dp(unit.Dp(4))*2 + gtx.Dp(unit.Dp(2))
	size := gtx.Sp(unit.Sp(11))
	maxW := 0
	for i := 0; i < n; i++ {
		ed := keyAt(i)
		rev := ed.Revision()
		got, ok := cache.m[ed]
		if !ok || got.rev != rev || got.size != size {
			got = keyWidthEntry{
				rev:   rev,
				size:  size,
				width: MeasureTextWidthCached(gtx, th, unit.Sp(11), MonoFont, ed.Text()),
			}
			if cache.m == nil {
				cache.m = make(map[*widget.Editor]keyWidthEntry, n)
			}
			cache.m[ed] = got
		}
		if got.width > maxW {
			maxW = got.width
		}
	}
	minW := maxW + pad
	if floor := gtx.Dp(unit.Dp(kvKeyFloorDp)); minW < floor {
		minW = floor
	}
	return minW
}

func KVSurface() color.NRGBA {
	return theme.Mix(theme.Bg, theme.BgField, 0.4)
}

func DeleteButtonInside(gtx layout.Context) layout.Dimensions {
	return DeleteButtonInsideAlpha(gtx, 1)
}

func DeleteButtonInsideAlpha(gtx layout.Context, reveal float32) layout.Dimensions {
	return deleteButtonInside(gtx, reveal, false)
}

func deleteButtonInside(gtx layout.Context, reveal float32, hovered bool) layout.Dimensions {
	if reveal > 1 {
		reveal = 1
	}
	a := uint8(reveal * 255)
	base, icon := deleteButtonColors(hovered)
	bg := theme.WithAlpha(base, a)
	fg := theme.WithAlpha(icon, a)
	sz := gtx.Constraints.Min
	rect := clip.UniformRRect(image.Rectangle{Max: sz}, 2)
	paint.FillShape(gtx.Ops, bg, rect.Op(gtx.Ops))
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		is := gtx.Dp(unit.Dp(14))
		gtx.Constraints.Min = image.Point{X: is, Y: is}
		return IconDel.Layout(gtx, fg)
	})
}

func deleteButtonColors(hovered bool) (fill, icon color.NRGBA) {
	fill = theme.Mix(theme.Bg, theme.Danger, 0.6)
	if hovered {
		fill = theme.Mix(theme.Bg, theme.Danger, 0.85)
	}
	return fill, theme.ContrastOn(fill)
}

func kvDividerColor(active bool) color.NRGBA {
	if active {
		return theme.AccentMark
	}
	return theme.BorderLight
}

func kvResolveKeyW(stored float32, flexTotal, valueMin, minKey int, belowMin *bool) int {
	floored := belowMin == nil || !*belowMin
	w := int(stored)
	if stored <= 0 {
		w = minKey
	}
	floor := 0
	if floored {
		floor = minKey
		if w < minKey {
			w = minKey
		}
	}
	if maxKey := flexTotal - valueMin; w > maxKey {
		if maxKey >= floor {
			w = maxKey
		} else {
			w = floor
		}
	}
	if w > flexTotal {
		w = flexTotal
	}
	if w < 0 {
		w = 0
	}
	return w
}

func kvDragUpdate(gtx layout.Context, drag *gesture.Drag, keyW, lastX *float32, belowMin *bool, flexTotal, valueMin, minKey int) {
	dragFloor := gtx.Dp(unit.Dp(8))
	for {
		ev, ok := drag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			*lastX = ev.Position.X
			*keyW = float32(kvResolveKeyW(*keyW, flexTotal, valueMin, minKey, belowMin))
		case pointer.Drag:
			d := ev.Position.X - *lastX
			*lastX = ev.Position.X
			nw := *keyW + d
			if nw < float32(dragFloor) {
				nw = float32(dragFloor)
			}
			*keyW = nw
			if belowMin != nil {
				*belowMin = int(nw) < minKey
			}
		}
	}
}

func KVRowDragPrepass(gtx layout.Context, rowW, minKey int, keyW *float32, drag *gesture.Drag, lastX *float32, belowMin *bool) {
	if drag == nil || keyW == nil || rowW <= 0 {
		return
	}
	dividerW := gtx.Dp(unit.Dp(kvDividerHitDp))
	spacerW := gtx.Dp(unit.Dp(2))
	delW := gtx.Dp(unit.Dp(20))
	flexTotal := rowW - dividerW - spacerW - delW
	if flexTotal < 2 {
		flexTotal = 2
	}
	valueMin := gtx.Dp(unit.Dp(kvValueMinDp))
	kvDragUpdate(gtx, drag, keyW, lastX, belowMin, flexTotal, valueMin, minKey)
}

func KVRowHeight(gtx layout.Context, th *material.Theme) int {
	h := gtx.Dp(unit.Dp(26))
	lineH, _ := LineMetrics(gtx, th, unit.Sp(11))
	if t := lineH + 2*gtx.Dp(unit.Dp(5)); t > h {
		h = t
	}
	return h
}

type KVRowLine struct {
	Extend int
	Active bool
}

func KVRow(gtx layout.Context, th *material.Theme, key, value *widget.Editor, del *widget.Clickable, keyW *float32, drag *gesture.Drag, lastX *float32, belowMin *bool, minKey int, env map[string]string, rowHover *Hover, rowFade *Fade, lineOpt ...KVRowLine) layout.Dimensions {
	reveal := float32(1)
	if rowHover != nil && rowFade != nil {
		reveal = rowFade.Update(gtx, rowHover.Update(gtx.Source), 100*time.Millisecond)
	}
	fieldH := KVRowHeight(gtx, th)
	dividerW := gtx.Dp(unit.Dp(kvDividerHitDp))
	spacerW := gtx.Dp(unit.Dp(2))
	delW := gtx.Dp(unit.Dp(20))
	valueMin := gtx.Dp(unit.Dp(kvValueMinDp))

	flexTotal := gtx.Constraints.Max.X - dividerW - spacerW - delW
	if flexTotal < 2 {
		flexTotal = 2
	}

	if drag != nil && keyW != nil {
		kvDragUpdate(gtx, drag, keyW, lastX, belowMin, flexTotal, valueMin, minKey)
	}

	stored := float32(0)
	if keyW != nil {
		stored = *keyW
	}
	kw := kvResolveKeyW(stored, flexTotal, valueMin, minKey, belowMin)
	valueW := flexTotal - kw

	cell := func(w int, wdg layout.Widget) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Pt(w, fieldH)
			gtx.Constraints.Max = gtx.Constraints.Min
			return wdg(gtx)
		})
	}
	gap := func(w int) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(w, fieldH)}
		})
	}

	dims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		cell(kw, func(gtx layout.Context) layout.Dimensions {
			return TextFieldOverlayBg(gtx, th, key, "Key", false, env, 0, unit.Sp(11), KVSurface())
		}),
		gap(dividerW),
		cell(valueW, func(gtx layout.Context) layout.Dimensions {
			return TextFieldOverlayBg(gtx, th, value, "Value", false, env, 0, unit.Sp(11), KVSurface())
		}),
		gap(spacerW),
		cell(delW, func(gtx layout.Context) layout.Dimensions {
			if reveal <= 0 {
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}
			if reveal < 0.5 {
				return DeleteButtonInsideAlpha(gtx, reveal)
			}
			return del.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				pointer.CursorPointer.Add(gtx.Ops)
				return deleteButtonInside(gtx, reveal, del.Hovered())
			})
		}),
	)

	lineExtend := 0
	lineOptActive := false
	if len(lineOpt) > 0 {
		lineOptActive = lineOpt[0].Active
		lineExtend = lineOpt[0].Extend
	}
	if drag != nil {
		area := image.Rect(kw, 0, kw+dividerW, fieldH+lineExtend)
		st := clip.Rect(area).Push(gtx.Ops)
		pointer.CursorColResize.Add(gtx.Ops)
		drag.Add(gtx.Ops)
		event.Op(gtx.Ops, drag)
		st.Pop()
	}
	line := gtx.Dp(unit.Dp(1))
	lineActive := (drag != nil && drag.Dragging()) || lineOptActive
	col := kvDividerColor(lineActive)
	cx := kw + dividerW/2
	paint.FillShape(gtx.Ops, col, clip.Rect{Min: image.Pt(cx-line/2, 0), Max: image.Pt(cx-line/2+line, fieldH+lineExtend)}.Op())

	if rowHover != nil {
		pass := pointer.PassOp{}.Push(gtx.Ops)
		ov := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
		rowHover.Add(gtx.Ops)
		ov.Pop()
		pass.Pop()
	}

	return dims
}
