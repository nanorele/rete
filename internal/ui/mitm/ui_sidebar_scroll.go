package mitm

import (
	"image"
	"time"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/widget/material"
)

const sidebarRowMax = 1e6

func (s *UIState) sidebarList(gtx layout.Context, rows []layout.Widget) layout.Dimensions {
	bar := material.Scrollbar(s.host.Theme, &s.SidebarList.Scrollbar)
	fullW := gtx.Constraints.Max.X
	gutter := 0
	if s.sbScrollable {
		gutter = gtx.Dp(bar.Width())
	}
	rowW := max(fullW-gutter, 0)

	s.sidebarThumbEvents(gtx)
	if len(s.sbRowH) != len(rows) || s.sbRowW != rowW {
		s.sbRowW = rowW
		if cap(s.sbRowH) < len(rows) {
			s.sbRowH = make([]int, len(rows))
		}
		s.sbRowH = s.sbRowH[:len(rows)]
		for i := range s.sbRowH {
			s.sbRowH[i] = -1
		}
	}

	minW := min(gtx.Constraints.Min.X, rowW)
	listMacro := op.Record(gtx.Ops)
	dims := s.SidebarList.List.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		gtx.Constraints.Min.X = minW
		gtx.Constraints.Max.X = rowW
		d := rows[i](gtx)
		s.sbRowH[i] = d.Size.Y
		d.Size.X = fullW
		return d
	})
	listCall := listMacro.Stop()
	hoverArea := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	s.sbHover.Add(gtx.Ops)
	listCall.Add(gtx.Ops)
	hoverArea.Pop()

	pos := s.SidebarList.Position
	scrollable := pos.First > 0 || pos.Offset > 0 || pos.BeforeEnd
	if scrollable != s.sbScrollable {
		s.sbScrollable = scrollable
		gtx.Execute(op.InvalidateCmd{})
	}
	show := scrollable && gutter > 0
	hovered := s.sbHover.Update(gtx.Source)
	fade := s.sbFade.Update(gtx, show && (hovered || s.sbDrag.Dragging()), 100*time.Millisecond)
	s.sbThumb = image.Rectangle{}
	if show {
		for i, h := range s.sbRowH {
			if h >= 0 {
				continue
			}
			cgtx := gtx
			cgtx.Constraints = layout.Constraints{Min: image.Pt(minW, 0), Max: image.Pt(rowW, sidebarRowMax)}
			m := op.Record(gtx.Ops)
			s.sbRowH[i] = rows[i](cgtx).Size.Y
			m.Stop()
		}
		s.sidebarThumb(gtx, bar, dims.Size, gutter, fade)
	}

	return dims
}

func (s *UIState) sidebarThumb(gtx layout.Context, bar material.ScrollbarStyle, size image.Point, gutter int, fade float32) {
	pos := s.SidebarList.Position
	total, off := 0, pos.Offset
	for i, h := range s.sbRowH {
		if i < pos.First {
			off += h
		}
		total += h
	}
	viewH := size.Y
	maxOff := total - viewH
	pad := gtx.Dp(bar.Track.MajorPadding)
	track := viewH - 2*pad
	if maxOff <= 0 || track <= 0 {
		return
	}
	off = min(max(off, 0), maxOff)
	length := max(int(int64(track)*int64(viewH)/int64(total)), min(gtx.Dp(bar.Indicator.MajorMinLen), track/2))
	y := pad + int(float64(track-length)*float64(off)/float64(maxOff)+0.5)
	s.sbTotal, s.sbViewH, s.sbPad, s.sbTrack = total, viewH, pad, track
	s.sbThumb = image.Rect(size.X-gutter, y, size.X, y+length)

	col := bar.Indicator.Color
	if s.sbThumbHover.Update(gtx.Source) || s.sbDrag.Dragging() {
		col = bar.Indicator.HoverColor
	}
	col.A = uint8(float32(col.A) * fade)
	minor := gtx.Dp(bar.Track.MinorPadding)
	body := image.Rect(s.sbThumb.Min.X+minor, y, s.sbThumb.Max.X-minor, y+length)
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(body, gtx.Dp(bar.Indicator.CornerRadius)).Op(gtx.Ops))

	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect(s.sbThumb).Push(gtx.Ops)
	pointer.CursorDefault.Add(gtx.Ops)
	s.sbDrag.Add(gtx.Ops)
	s.sbThumbHover.Add(gtx.Ops)
	area.Pop()
	pass.Pop()
}

func (s *UIState) sidebarThumbEvents(gtx layout.Context) {
	for {
		e, ok := s.sbDrag.Update(gtx.Metric, gtx.Source, gesture.Vertical)
		if !ok {
			break
		}
		switch e.Kind {
		case pointer.Press:
			s.sbGrabY = e.Position.Y - float32(s.sbThumb.Min.Y)
		case pointer.Drag:
			s.sidebarScrollTo(e.Position.Y - s.sbGrabY)
		}
	}
}

func (s *UIState) sidebarScrollTo(thumbTop float32) {
	span := s.sbTrack - s.sbThumb.Dy()
	maxOff := s.sbTotal - s.sbViewH
	if span <= 0 || maxOff <= 0 || len(s.sbRowH) == 0 {
		return
	}
	frac := (thumbTop - float32(s.sbPad)) / float32(span)
	frac = min(max(frac, 0), 1)
	off := int(frac*float32(maxOff) + 0.5)
	first := 0
	for first < len(s.sbRowH)-1 && off >= max(s.sbRowH[first], 0) {
		off -= max(s.sbRowH[first], 0)
		first++
	}
	s.SidebarList.Position.First = first
	s.SidebarList.Position.Offset = off
	s.SidebarList.Position.BeforeEnd = true
}
