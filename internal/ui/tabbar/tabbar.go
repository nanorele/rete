package tabbar

import (
	"image"
	"image/color"
	"strings"
	"time"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/internal/ui/workspace"
	"rete/internal/utils"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type cachedTab struct {
	title string
	width int
	ppdp  float32
	ppsp  float32
}

type tabInfo struct {
	Idx        int
	NatWidth   int
	FinalWidth int
}

type Strip struct {
	AddTabBtn        widget.Clickable
	OverflowBtn      widget.Clickable
	ExpandRows       bool
	tabDragTag       struct{}
	TabDragIdx       int
	TabDragging      bool
	TabDragOriginX   float32
	TabDragOriginY   float32
	TabDragPressX    float32
	TabDragPressY    float32
	TabDragCurrentX  float32
	TabDragCurrentY  float32
	TabDragPressTime time.Time

	TabCtxMenuOpen bool
	TabCtxMenuIdx  int
	TabCtxMenuPos  f32.Point

	MidCloseIdx int

	widthCache   map[*workspace.RequestTab]cachedTab
	infoBuf      []tabInfo
	rowsBuf      [][]int
	rowBuf       []int
	rowWidthsBuf []int
}

func renderAddCell(th *material.Theme, clk *widget.Clickable, label string, sp unit.Sp, w, h int, drawTop, drawLeft bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = w
		gtx.Constraints.Max.X = w
		gtx.Constraints.Min.Y = h
		gtx.Constraints.Max.Y = h
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				bg := theme.BgDark
				if clk.Hovered() {
					bg = theme.BgHover
				}
				paint.FillShape(gtx.Ops, bg, clip.Rect{Max: gtx.Constraints.Min}.Op())
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = gtx.Constraints.Max
				defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
				pointer.CursorPointer.Add(gtx.Ops)
				return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = gtx.Constraints.Max
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = image.Point{}
						lbl := material.Label(th, sp, label)
						lbl.Color = th.Fg
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					})
				})
			}),
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				maxX := gtx.Constraints.Min.X
				maxY := gtx.Constraints.Min.Y
				t := max(gtx.Dp(1), 1)
				paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, maxY-t), Max: image.Pt(maxX, maxY)}.Op())
				paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(maxX-t, 0), Max: image.Pt(maxX, maxY)}.Op())
				if drawTop {
					paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(maxX, t)}.Op())
				}
				if drawLeft {
					paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(t, maxY)}.Op())
				}
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
		)
	}
}

func renderIconCell(clk *widget.Clickable, ic *widget.Icon, w, h int, drawTop, drawLeft bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = w
		gtx.Constraints.Max.X = w
		gtx.Constraints.Min.Y = h
		gtx.Constraints.Max.Y = h
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				bg := theme.BgDark
				if clk.Hovered() {
					bg = theme.BgHover
				}
				paint.FillShape(gtx.Ops, bg, clip.Rect{Max: gtx.Constraints.Min}.Op())
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = gtx.Constraints.Max
				defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
				pointer.CursorPointer.Add(gtx.Ops)
				return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = gtx.Constraints.Max
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						sz := gtx.Dp(unit.Dp(18))
						gtx.Constraints.Min = image.Pt(sz, sz)
						gtx.Constraints.Max = gtx.Constraints.Min
						return ic.Layout(gtx, theme.FgMuted)
					})
				})
			}),
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				maxX := gtx.Constraints.Min.X
				maxY := gtx.Constraints.Min.Y
				t := max(gtx.Dp(1), 1)
				paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, maxY-t), Max: image.Pt(maxX, maxY)}.Op())
				paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(maxX-t, 0), Max: image.Pt(maxX, maxY)}.Op())
				if drawTop {
					paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(maxX, t)}.Op())
				}
				if drawLeft {
					paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(t, maxY)}.Op())
				}
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
		)
	}
}

func NewStrip() *Strip {
	return &Strip{
		TabDragIdx:  -1,
		MidCloseIdx: -1,
		widthCache:  make(map[*workspace.RequestTab]cachedTab),
	}
}

func (s *Strip) Forget(tab *workspace.RequestTab) {
	delete(s.widthCache, tab)
}

var activeTabMarkMemo struct {
	in  [3]color.NRGBA
	out color.NRGBA
}

func activeTabMarkColor() color.NRGBA {
	in := [3]color.NRGBA{theme.AccentMark, theme.Bg, theme.BgSecondary}
	if activeTabMarkMemo.in != in || in[1].A == 0 {
		activeTabMarkMemo.in = in
		activeTabMarkMemo.out = theme.Legible(theme.AccentMark, theme.IconContrast, theme.Bg, theme.BgSecondary)
	}
	return activeTabMarkMemo.out
}

func closeHoverFill() color.NRGBA {
	return theme.Mix(theme.BgHover, theme.Fg, 0.14)
}

func tabColors(active, hovered bool) (bg, fg color.NRGBA) {
	bg, fg = theme.BgDark, theme.FgMuted
	if active {
		bg, fg = theme.Bg, theme.Fg
		if hovered {
			bg = theme.BgSecondary
		}
	} else if hovered {
		bg = theme.BgHover
	}
	return bg, fg
}

func layoutCloseGlyph(gtx layout.Context, dirty, hovered bool, fg color.NRGBA) layout.Dimensions {
	box := gtx.Dp(unit.Dp(20))
	size := image.Pt(box, box)
	if hovered {
		paint.FillShape(gtx.Ops, closeHoverFill(), clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(unit.Dp(4))).Op(gtx.Ops))
	}
	if dirty && !hovered {
		d := gtx.Dp(unit.Dp(8))
		o := (box - d) / 2
		paint.FillShape(gtx.Ops, fg, clip.Ellipse{Min: image.Pt(o, o), Max: image.Pt(o+d, o+d)}.Op(gtx.Ops))
		return layout.Dimensions{Size: size}
	}
	ic := gtx.Dp(unit.Dp(16))
	o := (box - ic) / 2
	off := op.Offset(image.Pt(o, o)).Push(gtx.Ops)
	igtx := gtx
	igtx.Constraints = layout.Exact(image.Pt(ic, ic))
	widgets.IconClose.Layout(igtx, fg)
	off.Pop()
	return layout.Dimensions{Size: size}
}

func measureTabWidth(gtx layout.Context, th *material.Theme, cleanTitle string) int {
	if len(strings.Fields(cleanTitle)) == 0 {
		cleanTitle = "New request"
	}
	words := strings.Fields(cleanTitle)

	var maxW int
	if len(words) <= 1 {
		maxW = widgets.MeasureTextWidth(gtx, th, unit.Sp(12), font.Font{}, cleanTitle)
	} else {
		mid := (len(words) + 1) / 2
		line1 := strings.Join(words[:mid], " ")
		line2 := strings.Join(words[mid:], " ")
		w1 := widgets.MeasureTextWidth(gtx, th, unit.Sp(12), font.Font{}, line1)
		w2 := widgets.MeasureTextWidth(gtx, th, unit.Sp(12), font.Font{}, line2)
		maxW = max(w1, w2)
	}

	totalW := maxW + gtx.Dp(unit.Dp(52))
	maxWidthLimit := gtx.Dp(unit.Dp(200))
	if totalW > maxWidthLimit {
		return maxWidthLimit
	}
	return totalW
}

func (s *Strip) Layout(
	gtx layout.Context,
	th *material.Theme,
	tabs *[]*workspace.RequestTab,
	activeIdx *int,
	limitRows bool,
	maxRows int,
	onRevealLinkedNode func(*workspace.RequestTab),
	onSave func(),
) layout.Dimensions {
	return layout.Inset{
		Top:    unit.Dp(0),
		Bottom: unit.Dp(8),
		Left:   unit.Dp(4),
		Right:  unit.Dp(4),
	}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		tabHeight := gtx.Dp(unit.Dp(36))
		closeBtnWidth := gtx.Dp(unit.Dp(28))
		addBtnW := gtx.Dp(unit.Dp(36))
		maxWidth := max(gtx.Constraints.Max.X, 0)

		infos := s.infoBuf[:0]
		for i, tab := range *tabs {
			cache, ok := s.widthCache[tab]
			if !ok || cache.title != tab.Title || cache.ppdp != gtx.Metric.PxPerDp || cache.ppsp != gtx.Metric.PxPerSp {
				natW := measureTabWidth(gtx, th, tab.GetCleanTitle())
				s.widthCache[tab] = cachedTab{title: tab.Title, width: natW, ppdp: gtx.Metric.PxPerDp, ppsp: gtx.Metric.PxPerSp}
				cache = s.widthCache[tab]
			}
			infos = append(infos, tabInfo{Idx: i, NatWidth: cache.width})
		}
		s.infoBuf = infos

		rows := s.rowsBuf[:0]
		var currentX int
		currentRow := s.rowBuf[:0]

		for i, t := range infos {
			w := t.NatWidth
			if currentX > 0 && currentX+w > maxWidth {
				rows = append(rows, currentRow)
				currentRow = nil
				currentX = 0
			}
			currentRow = append(currentRow, i)
			currentX += w
		}

		if currentX > 0 && currentX+addBtnW > maxWidth {
			rows = append(rows, currentRow)
			currentRow = nil
		}
		currentRow = append(currentRow, -1)
		rows = append(rows, currentRow)
		s.rowsBuf = rows
		s.rowBuf = currentRow

		overflowBtnW := addBtnW
		overflowActive := limitRows && maxRows > 0 && len(rows) > maxRows
		firstVisible := 0
		if overflowActive && !s.ExpandRows {
			firstVisible = len(rows) - maxRows
		}
		if !overflowActive {
			s.ExpandRows = false
		}

		for rIdx, row := range rows {
			isLastRow := rIdx == len(rows)-1

			rowTabsNatW := 0
			rowHasAddBtn := false
			for _, i := range row {
				if i >= 0 {
					rowTabsNatW += infos[i].NatWidth
				} else {
					rowHasAddBtn = true
				}
			}

			rowTotalNatW := rowTabsNatW
			if rowHasAddBtn {
				rowTotalNatW += addBtnW
			}
			if overflowActive && rIdx == firstVisible {
				rowTotalNatW += overflowBtnW
			}

			isChevronRow := overflowActive && rIdx == firstVisible
			extraSpace := maxWidth - rowTotalNatW

			// The last row normally keeps its tabs at natural (left-aligned) width.
			// But when it also carries the overflow chevron and would exceed the
			// frame, it must shrink like a justified row so the trailing + button
			// stays in view instead of overflowing to the right.
			if isLastRow && !(isChevronRow && extraSpace < 0) {
				for _, i := range row {
					if i >= 0 {
						infos[i].FinalWidth = infos[i].NatWidth
					}
				}
				continue
			}

			if rowTabsNatW > 0 && (extraSpace > 0 || isChevronRow) {
				allocated := 0
				lastTabInRowIdx := -1
				for j, i := range row {
					if i >= 0 {
						lastTabInRowIdx = j
					}
				}

				for j, i := range row {
					if i >= 0 {
						var add int
						if j == lastTabInRowIdx {
							add = extraSpace - allocated
						} else {
							share := float32(infos[i].NatWidth) / float32(rowTabsNatW)
							add = int(float32(extraSpace) * share)
						}
						allocated += add
						fw := infos[i].NatWidth + add
						if fw < 1 {
							fw = 1
						}
						infos[i].FinalWidth = fw
					}
				}
			} else {
				for _, i := range row {
					if i >= 0 {
						infos[i].FinalWidth = infos[i].NatWidth
					}
				}
			}
		}

		var vrows [][]int
		if overflowActive {
			vrows = make([][]int, 0, maxRows)
			first := make([]int, 0, len(rows[firstVisible])+1)
			first = append(first, -2)
			first = append(first, rows[firstVisible]...)
			vrows = append(vrows, first)
			for r := firstVisible + 1; r < len(rows); r++ {
				vrows = append(vrows, rows[r])
			}
		} else {
			vrows = rows
		}

		cellW := func(idx int) int {
			switch idx {
			case -1:
				return addBtnW
			case -2:
				return overflowBtnW
			default:
				return infos[idx].FinalWidth
			}
		}

		rowWidths := s.rowWidthsBuf[:0]
		for _, row := range vrows {
			w := 0
			for _, tIdx := range row {
				w += cellW(tIdx)
			}
			rowWidths = append(rowWidths, w)
		}
		s.rowWidthsBuf = rowWidths

		thf := float32(tabHeight)

		tabIdxAtXY := func(x, y float32, strict bool) int {
			rowIdx := int(y / thf)
			if rowIdx < 0 {
				rowIdx = 0
			}
			if rowIdx >= len(vrows) {
				rowIdx = len(vrows) - 1
			}
			row := vrows[rowIdx]
			acc := float32(0)
			for _, tIdx := range row {
				w := float32(cellW(tIdx))
				if x < acc+w {
					return tIdx
				}
				acc += w
			}
			if !strict && len(row) > 0 {
				last := row[len(row)-1]
				if last < 0 && len(row) > 1 {
					last = row[len(row)-2]
				}
				if last >= 0 {
					return last
				}
			}
			return -1
		}

		tabPosInRow := func(idx int) (row int, xOff float32) {
			for r, rr := range vrows {
				x := float32(0)
				for _, tIdx := range rr {
					if tIdx == idx {
						return r, x
					}
					if tIdx >= 0 || tIdx == -2 {
						x += float32(cellW(tIdx))
					}
				}
			}
			return 0, 0
		}

		swapTabs := func(a, b int) {
			(*tabs)[a], (*tabs)[b] = (*tabs)[b], (*tabs)[a]
			infos[a], infos[b] = infos[b], infos[a]
			switch *activeIdx {
			case a:
				*activeIdx = b
			case b:
				*activeIdx = a
			}
		}

		for {
			ev, ok := gtx.Event(pointer.Filter{
				Target: &s.tabDragTag,
				Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
			})
			if !ok {
				break
			}
			if pe, ok := ev.(pointer.Event); ok {
				switch pe.Kind {
				case pointer.Press:
					if pe.Buttons.Contain(pointer.ButtonPrimary) {
						hit := tabIdxAtXY(pe.Position.X, pe.Position.Y, true)
						if hit == -2 {
							s.ExpandRows = !s.ExpandRows
							break
						}
						if hit >= 0 {
							hitRow, xOff := tabPosInRow(hit)
							s.TabDragIdx = hit
							s.TabDragOriginX = pe.Position.X - xOff
							s.TabDragOriginY = pe.Position.Y - float32(hitRow)*thf
							s.TabDragPressX = pe.Position.X
							s.TabDragPressY = pe.Position.Y
							s.TabDragCurrentX = pe.Position.X
							s.TabDragCurrentY = pe.Position.Y
							s.TabDragging = false
							s.TabDragPressTime = gtx.Now
						}
					} else if pe.Buttons.Contain(pointer.ButtonSecondary) {
						hit := tabIdxAtXY(pe.Position.X, pe.Position.Y, true)
						if hit >= 0 {
							s.TabCtxMenuOpen = true
							s.TabCtxMenuIdx = hit
							s.TabCtxMenuPos = pe.Position
						}
					} else if pe.Buttons.Contain(pointer.ButtonTertiary) {
						if hit := tabIdxAtXY(pe.Position.X, pe.Position.Y, true); hit >= 0 {
							s.MidCloseIdx = hit
						}
					}
				case pointer.Drag:
					s.TabDragCurrentX = pe.Position.X
					s.TabDragCurrentY = pe.Position.Y
					if !s.TabDragging && s.TabDragIdx >= 0 {
						elapsed := gtx.Now.Sub(s.TabDragPressTime)
						dx := pe.Position.X - s.TabDragPressX
						dy := pe.Position.Y - s.TabDragPressY
						dist := dx*dx + dy*dy
						if elapsed > 150*time.Millisecond && dist > 100 {
							s.TabDragging = true
						}
					}
					if s.TabDragging && s.TabDragIdx >= 0 && s.TabDragIdx < len(*tabs) {
						target := tabIdxAtXY(pe.Position.X, pe.Position.Y, false)
						if target >= 0 && target != s.TabDragIdx {
							old := s.TabDragIdx
							if target > old {
								for i := old; i < target; i++ {
									swapTabs(i, i+1)
								}
							} else {
								for i := old; i > target; i-- {
									swapTabs(i, i-1)
								}
							}
							s.TabDragIdx = target
						}
					}
				case pointer.Release, pointer.Cancel:
					if s.TabDragging && onSave != nil {
						onSave()
					}
					s.TabDragging = false
					s.TabDragIdx = -1
				}
			}
		}

		tabBarHeight := len(vrows) * tabHeight
		clipStack := clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, tabBarHeight)}.Push(gtx.Ops)
		passStack := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &s.tabDragTag)

		var dragTabOX, dragTabOY int
		var dragTabW int

		rowChildren := make([]layout.FlexChild, len(vrows))
		for i := range vrows {
			rIdx := i
			row := vrows[rIdx]
			rowChildren[rIdx] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				children := make([]layout.FlexChild, 0, len(row))

				for j, tIdx := range row {
					if tIdx >= 0 {
						idx := tIdx
						finalW := infos[idx].FinalWidth
						children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = finalW
							gtx.Constraints.Max.X = finalW
							gtx.Constraints.Min.Y = tabHeight
							gtx.Constraints.Max.Y = tabHeight

							if s.TabDragging && s.TabDragIdx == idx {
								dragTabOX = int(s.TabDragCurrentX - s.TabDragOriginX)
								dragTabOY = int(s.TabDragCurrentY - s.TabDragOriginY)
								dragTabW = finalW
								paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: image.Pt(finalW, tabHeight)}.Op())
								t := max(gtx.Dp(1), 1)
								paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, tabHeight-t), Max: image.Pt(finalW, tabHeight)}.Op())
								paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(finalW-t, 0), Max: image.Pt(finalW, tabHeight)}.Op())
								if rIdx == 0 {
									paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(finalW, t)}.Op())
								}
								if j == 0 {
									paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(t, tabHeight)}.Op())
								}
								return layout.Dimensions{Size: image.Pt(finalW, tabHeight)}
							}

							tab := (*tabs)[idx]
							if tab.TabBtn.Clicked(gtx) {
								if !s.TabDragging {
									*activeIdx = idx
									s.TabCtxMenuOpen = false
									if onRevealLinkedNode != nil {
										onRevealLinkedNode(tab)
									}
								}
							}

							hovered := tab.TabBtn.Hovered() || tab.CloseBtn.Hovered()
							bgColor, fgColor := tabColors(idx == *activeIdx, hovered)

							return layout.Stack{}.Layout(gtx,
								layout.Expanded(func(gtx layout.Context) layout.Dimensions {
									paint.FillShape(gtx.Ops, bgColor, clip.Rect{Max: gtx.Constraints.Min}.Op())
									if idx == *activeIdx {
										paint.FillShape(gtx.Ops, activeTabMarkColor(), clip.Rect{Max: image.Point{X: gtx.Constraints.Min.X, Y: gtx.Dp(unit.Dp(2))}}.Op())
									}
									return layout.Dimensions{Size: gtx.Constraints.Min}
								}),
								layout.Stacked(func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
											gtx.Constraints.Min.X = gtx.Constraints.Max.X
											return tab.TabBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												gtx.Constraints.Min = gtx.Constraints.Max
												pointer.CursorPointer.Add(gtx.Ops)
												return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													topPad, bottomPad := unit.Dp(2), unit.Dp(2)
													if idx == *activeIdx {
														topPad, bottomPad = unit.Dp(3), unit.Dp(1)
													}
													return layout.Inset{Top: topPad, Bottom: bottomPad, Left: unit.Dp(10), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(th, unit.Sp(12), tab.GetCleanTitle())
														lbl.Color = fgColor
														lbl.MaxLines = 2
														lbl.Truncator = "..."
														return lbl.Layout(gtx)
													})
												})
											})
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = closeBtnWidth
											gtx.Constraints.Max.X = closeBtnWidth
											gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
											return tab.CloseBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												gtx.Constraints.Min = gtx.Constraints.Max
												pointer.CursorPointer.Add(gtx.Ops)
												return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													return layoutCloseGlyph(gtx, tab.IsDirty, tab.CloseBtn.Hovered(), fgColor)
												})
											})
										}),
									)
								}),
								layout.Expanded(func(gtx layout.Context) layout.Dimensions {
									maxX := gtx.Constraints.Min.X
									maxY := gtx.Constraints.Min.Y
									t := max(gtx.Dp(1), 1)
									paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, maxY-t), Max: image.Pt(maxX, maxY)}.Op())
									paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(maxX-t, 0), Max: image.Pt(maxX, maxY)}.Op())
									if rIdx == 0 {
										paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(maxX, t)}.Op())
									}
									if j == 0 {
										paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(t, maxY)}.Op())
									}
									return layout.Dimensions{Size: gtx.Constraints.Min}
								}),
							)
						}))
					} else if tIdx == -2 {
						ic := widgets.IconExpandMore
						if s.ExpandRows {
							ic = widgets.IconExpandLess
						}
						children = append(children, layout.Rigid(renderIconCell(&s.OverflowBtn, ic, overflowBtnW, tabHeight, rIdx == 0, j == 0)))
					} else {
						children = append(children, layout.Rigid(renderAddCell(th, &s.AddTabBtn, "+", unit.Sp(16), addBtnW, tabHeight, rIdx == 0, j == 0)))
					}
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
			})
		}
		listDims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, rowChildren...)

		passStack.Pop()
		clipStack.Pop()

		if s.TabDragging && s.TabDragIdx >= 0 && s.TabDragIdx < len(*tabs) {
			dragMacro := op.Record(gtx.Ops)
			op.Offset(image.Pt(dragTabOX, dragTabOY)).Add(gtx.Ops)
			dIdx := s.TabDragIdx
			dTab := (*tabs)[dIdx]
			dW := dragTabW
			if dW <= 0 {
				dW = infos[dIdx].FinalWidth
			}
			dGtx := gtx
			dGtx.Constraints.Min = image.Pt(dW, tabHeight)
			dGtx.Constraints.Max = dGtx.Constraints.Min
			paint.FillShape(dGtx.Ops, theme.BgDragGhost, clip.Rect{Max: dGtx.Constraints.Min}.Op())
			paint.FillShape(dGtx.Ops, activeTabMarkColor(), clip.Rect{Max: image.Point{X: dW, Y: dGtx.Dp(unit.Dp(2))}}.Op())
			layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(1), Left: unit.Dp(10), Right: unit.Dp(6)}.Layout(dGtx, func(gtx layout.Context) layout.Dimensions {
				t := utils.SanitizeText(dTab.Title)
				t = strings.ReplaceAll(t, "\n", " ")
				if strings.TrimSpace(t) == "" {
					t = "New request"
				}
				lbl := material.Label(th, unit.Sp(12), t)
				lbl.Color = theme.Fg
				lbl.MaxLines = 2
				lbl.Truncator = "..."
				return lbl.Layout(gtx)
			})
			op.Defer(gtx.Ops, dragMacro.Stop())
		}

		return listDims
	})
}
