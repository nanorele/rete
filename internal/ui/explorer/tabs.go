package explorer

import (
	"image"
	"image/color"
	"slices"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
)

const (
	tabHeightDp   = 36
	tabMinWidthDp = 96
	tabMaxWidthDp = 220
	tabStripeDp   = 3
)

func (s *Section) tabColor(t *Tab) color.NRGBA {
	if p := s.profile(t.ProfileID); p != nil {
		return profileColor(p.Data.Color)
	}
	return theme.FgDisabled
}

func tabRows(widths []int, addW, maxW int) [][]int {
	var rows [][]int
	var row []int
	x := 0
	for i, w := range widths {
		if x > 0 && x+w > maxW {
			rows = append(rows, row)
			row, x = nil, 0
		}
		row = append(row, i)
		x += w
	}
	if x > 0 && x+addW > maxW {
		rows = append(rows, row)
		row = nil
	}
	return append(rows, append(row, -1))
}

type stripCell struct {
	tab, sub int
	t        *Tab
	r        image.Rectangle
}

func (s *Section) cellAt(p image.Point) (tab, sub int) {
	for _, c := range s.cells {
		if p.In(c.r) {
			if i := slices.Index(s.Tabs, c.t); i >= 0 {
				return i, c.sub
			}
			return -1, -1
		}
	}
	return -1, -1
}

func (s *Section) tabAt(p image.Point) int {
	t, _ := s.cellAt(p)
	return t
}

func (s *Section) layoutTabs(gtx layout.Context) layout.Dimensions {
	th := s.host.Theme
	padX := gtx.Dp(unit.Dp(4))
	tabH := gtx.Dp(unit.Dp(tabHeightDp))
	addW := gtx.Dp(unit.Dp(36))
	closeW := gtx.Dp(unit.Dp(28))
	maxW := max(gtx.Constraints.Max.X-2*padX, addW)

	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &s.stripTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		hit, sub := s.cellAt(image.Pt(int(pe.Position.X), int(pe.Position.Y)))
		if hit < 0 || hit >= len(s.Tabs) {
			continue
		}
		switch {
		case pe.Buttons.Contain(pointer.ButtonSecondary):
			s.ctxOpen, s.ctxIdx = true, hit
			s.ctxPos = image.Pt(int(pe.Position.X)+padX, int(pe.Position.Y))
		case pe.Buttons.Contain(pointer.ButtonTertiary):
			if sub < len(s.Tabs[hit].wins) {
				s.closeWindowTab(hit, sub)
			}
		}
	}
	for i := 0; i < len(s.Tabs); i++ {
		t := s.Tabs[i]
		for t.TabBtn.Clicked(gtx) {
			s.ctxOpen = false
			s.setActive(i)
		}
		for j := range t.wins {
			for t.winBtns[j].Tab.Clicked(gtx) {
				s.ctxOpen = false
				s.setActive(i)
				s.pickWindowTab(t, j)
			}
		}
	}
	for i := len(s.Tabs) - 1; i >= 0; i-- {
		if i >= len(s.Tabs) {
			continue
		}
		t := s.Tabs[i]
		if t.CloseBtn.Clicked(gtx) {
			s.ctxOpen = false
			s.closeTab(i)
			continue
		}
		for j := len(t.wins) - 1; j >= 0; j-- {
			if t.winBtns[j].Close.Clicked(gtx) {
				s.ctxOpen = false
				s.closeWindowTab(i, j)
				break
			}
		}
	}
	for s.AddTabBtn.Clicked(gtx) {
		s.ctxOpen = false
		s.NewTab("")
	}

	tgtx := gtx
	tgtx.Constraints = layout.Constraints{Min: image.Pt(0, tabH), Max: image.Pt(maxW/2, tabH)}
	toolsRec := op.Record(gtx.Ops)
	tools := layout.Inset{Left: unit.Dp(4), Right: unit.Dp(6)}.Layout(tgtx, s.layoutStripTools)
	toolsCall := toolsRec.Stop()
	leadW := tools.Size.X
	maxW = max(maxW-leadW, addW)

	s.cells = s.cells[:0]
	for i, t := range s.Tabs {
		if len(t.wins) == 0 {
			s.cells = append(s.cells, stripCell{tab: i, sub: -1, t: t})
			continue
		}
		for j := range t.wins {
			s.cells = append(s.cells, stripCell{tab: i, sub: j, t: t})
		}
	}
	widths := make([]int, len(s.cells))
	minW, capW := gtx.Dp(unit.Dp(tabMinWidthDp)), gtx.Dp(unit.Dp(tabMaxWidthDp))
	for k, c := range s.cells {
		w := widgets.MeasureTextWidthCached(gtx, th, unit.Sp(12), font.Font{}, s.cellLabel(c)) + gtx.Dp(unit.Dp(30)) + closeW
		widths[k] = min(max(w, minW), min(capW, maxW))
	}
	rows := tabRows(widths, addW, maxW)

	s.stripRects = s.stripRects[:0]
	for range s.Tabs {
		s.stripRects = append(s.stripRects, image.Rectangle{})
	}
	height := len(rows) * tabH
	line := max(gtx.Dp(unit.Dp(1)), 1)

	lead := op.Offset(image.Pt(padX, 0)).Push(gtx.Ops)
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: image.Pt(leadW, height)}.Op())
	toolsCall.Add(gtx.Ops)
	lead.Pop()

	s.stripX = padX + leadW
	off := op.Offset(image.Pt(s.stripX, 0)).Push(gtx.Ops)
	area := clip.Rect{Max: image.Pt(maxW, height)}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &s.stripTag)
	for r, row := range rows {
		x := 0
		for c, idx := range row {
			w := addW
			if idx >= 0 {
				w = widths[idx]
				rect := image.Rect(x, r*tabH, x+w, (r+1)*tabH)
				s.cells[idx].r = rect
				if t := s.cells[idx].tab; s.stripRects[t].Empty() {
					s.stripRects[t] = rect
				} else {
					s.stripRects[t] = s.stripRects[t].Union(rect)
				}
			}
			cell := op.Offset(image.Pt(x, r*tabH)).Push(gtx.Ops)
			cgtx := gtx
			cgtx.Constraints = layout.Exact(image.Pt(w, tabH))
			if idx >= 0 {
				s.layoutTab(cgtx, s.cells[idx], closeW)
			} else {
				s.layoutAddCell(cgtx)
			}
			size := image.Pt(w, tabH)
			paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, size.Y-line), Max: size}.Op())
			paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(size.X-line, 0), Max: size}.Op())
			if r == 0 {
				paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Max: image.Pt(size.X, line)}.Op())
			}
			if c == 0 {
				paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Max: image.Pt(line, size.Y)}.Op())
			}
			cell.Pop()
			x += w
		}
	}
	pass.Pop()
	area.Pop()
	off.Pop()
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, height)}
}

func (s *Section) cellLabel(c stripCell) string {
	t := s.Tabs[c.tab]
	if c.sub >= 0 {
		return t.winLabel(c.sub)
	}
	return t.label()
}

func (s *Section) layoutTab(gtx layout.Context, c stripCell, closeW int) layout.Dimensions {
	th := s.host.Theme
	t := s.Tabs[c.tab]
	size := gtx.Constraints.Min
	active := c.tab == s.Active
	tabBtn, closeBtn := &t.TabBtn, &t.CloseBtn
	if c.sub >= 0 {
		tabBtn, closeBtn = &t.winBtns[c.sub].Tab, &t.winBtns[c.sub].Close
		active = active && t.wins[c.sub].Active
	}
	text := s.cellLabel(c)
	hovered := tabBtn.Hovered() || closeBtn.Hovered()
	bg := theme.BgDark
	switch {
	case active && hovered:
		bg = theme.BgSecondary
	case active:
		bg = theme.Bg
	case hovered:
		bg = theme.BgHover
	}
	fg := mutedOn(bg)
	if active {
		fg = textOn(bg)
	}
	col := markOn(s.tabColor(t), bg)
	if !active {
		col = theme.Mix(bg, col, 0.55)
	}
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
	paint.FillShape(gtx.Ops, col, clip.Rect{Max: image.Pt(size.X, gtx.Dp(unit.Dp(3)))}.Op())
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return tabBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = gtx.Constraints.Max
				if !active {
					pointer.CursorPointer.Add(gtx.Ops)
				}
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = image.Point{}
						return label(th, unit.Sp(12), text, fg).Layout(gtx)
					})
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(closeW, size.Y))
			return closeBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				pointer.CursorPointer.Add(gtx.Ops)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					box := gtx.Dp(unit.Dp(20))
					bsz := image.Pt(box, box)
					glyph := fg
					if closeBtn.Hovered() {
						fill := theme.Mix(theme.BgHover, theme.Fg, 0.14)
						glyph = textOn(fill)
						paint.FillShape(gtx.Ops, fill, clip.UniformRRect(image.Rectangle{Max: bsz}, gtx.Dp(unit.Dp(4))).Op(gtx.Ops))
					}
					ic := gtx.Dp(unit.Dp(16))
					o := op.Offset(image.Pt((box-ic)/2, (box-ic)/2)).Push(gtx.Ops)
					igtx := gtx
					igtx.Constraints = layout.Exact(image.Pt(ic, ic))
					widgets.IconClose.Layout(igtx, glyph)
					o.Pop()
					return layout.Dimensions{Size: bsz}
				})
			})
		}),
	)
}

func (s *Section) layoutAddCell(gtx layout.Context) layout.Dimensions {
	size := gtx.Constraints.Min
	enabled := s.selected() != nil
	bg := theme.BgDark
	if enabled && s.AddTabBtn.Hovered() {
		bg = theme.BgHover
	}
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
	draw := func(gtx layout.Context) layout.Dimensions {
		col := disabledOn(bg)
		if enabled {
			col = textOn(bg)
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Dp(unit.Dp(16))
			gtx.Constraints = layout.Exact(image.Pt(sz, sz))
			return widgets.IconAdd.Layout(gtx, col)
		})
	}
	if !enabled {
		return draw(gtx)
	}
	return s.AddTabBtn.Layout(gtx, draw)
}
