package workspace

import (
	"image"
	"image/color"
	"io"
	"rete/internal/ui/settings"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"rete/pkg/syntax"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"golang.org/x/image/math/fixed"
)

func byteToRuneIdx(text []byte, byteIdx int) int {
	if byteIdx > len(text) {
		byteIdx = len(text)
	}
	n := 0
	i := 0
	for i < byteIdx {
		_, sz := utf8.DecodeRune(text[i:])
		if sz < 1 {
			sz = 1
		}
		i += sz
		n++
	}
	return n
}

func runeIdxToByte(text []byte, runeIdx int) int {
	n := 0
	i := 0
	for n < runeIdx && i < len(text) {
		_, sz := utf8.DecodeRune(text[i:])
		if sz < 1 {
			sz = 1
		}
		i += sz
		n++
	}
	return i
}

type ResponseViewer struct {
	textCore

	ctxTag     bool
	ctxPending bool
	ctxPos     image.Point
	ctxOrigin  menuOrigin
}

func (v *ResponseViewer) TakeContextPress() (image.Point, menuOrigin, bool) {
	if !v.ctxPending {
		return image.Point{}, menuOrigin{}, false
	}
	v.ctxPending = false
	return v.ctxPos, v.ctxOrigin, true
}

func (v *ResponseViewer) SelectionRange() (int, int) {
	s, e := v.selStart, v.selEnd
	if s > e {
		s, e = e, s
	}
	return max(s, 0), min(e, len(v.text))
}

func (v *ResponseViewer) SetSelection(start, end int) {
	v.selStart = min(max(start, 0), len(v.text))
	v.selEnd = min(max(end, 0), len(v.text))
	v.dragActive = false
	v.dragPosValid = false
}

func (v *ResponseViewer) TextGen() uint64 { return v.textGen }

func NewResponseViewer() *ResponseViewer {
	return &ResponseViewer{
		textCore: textCore{lineStarts: []int{0}},
	}
}

func (v *ResponseViewer) SetText(s string) {
	v.textGen++
	if v.tokPending {
		v.text = nil
	}
	if cap(v.text) < len(s) {
		v.text = make([]byte, 0, len(s))
	}
	v.text = append(v.text[:0], s...)
	v.tokensDirty = true
	v.tokensChanged = time.Now()
	v.rebuildLineStartsFrom(0)
	v.invalidateChunkHeights()
	v.padChunkHeights()
	v.wrapPlans = v.wrapPlans[:0]
	v.padWrapPlans()
	v.lastTotalH = 0
	v.scrollY = 0
	v.scrollX = 0
	v.maxLineWidth = 0
	v.highlightStart = 0
	v.highlightEnd = 0
	v.searchSpans = nil
	v.selStart = 0
	v.selEnd = 0
	v.dragActive = false
	v.stickBottom = false
	v.anchorByte = 0
	v.anchorFrac = 0
	v.anchorValid = false
	v.cancelReveal()
}

func (v *ResponseViewer) Append(s string) {
	if s == "" {
		return
	}
	startIdx := len(v.text)
	v.text = append(v.text, s...)
	v.tokensDirty = true
	v.tokensChanged = time.Now()
	if last := len(v.chunkHeights) - 1; last >= 0 {
		v.chunkHeights[last] = 0
	}
	v.appendLineStartsFrom(startIdx)
	v.padChunkHeights()
	v.padWrapPlans()
	v.lastTotalH = 0
}

func (v *ResponseViewer) Insert(s string) { v.Append(s) }

func (v *ResponseViewer) SetCaret(start, end int) {
	if start < 0 {
		start = 0
	}
	if end < 0 {
		end = 0
	}
	if start > len(v.text) {
		start = len(v.text)
	}
	if end > len(v.text) {
		end = len(v.text)
	}
	v.highlightStart = start
	v.highlightEnd = end
	v.selStart = start
	v.selEnd = end
	v.requestReveal(start, end)
}

const (
	longLineThresholdBytes = 8192
	subLinesPerWrapChunk   = 8
	wrapShapeWindowBytes   = 32 * 1024
)

type wrapPlan struct {
	width    int
	lineH    int
	starts   []int
	subLines []int
	covered  int
	subTotal int
	scanned  int
	height   int
	valid    bool
	mono     bool
}

type ResponseViewerStyle struct {
	Viewer         *ResponseViewer
	Shaper         *text.Shaper
	Font           font.Font
	TextSize       unit.Sp
	Color          color.NRGBA
	Background     color.NRGBA
	SelectionColor color.NRGBA
	Wrap           bool
	Padding        unit.Dp

	Lang syntax.Lang

	Syntax       theme.SyntaxPalette
	BracketCycle bool
}

func (s ResponseViewerStyle) Layout(gtx layout.Context) layout.Dimensions {
	v := s.Viewer

	size := gtx.Constraints.Max
	if size.X <= 0 || size.Y <= 0 {
		event.Op(gtx.Ops, v)
		return layout.Dimensions{Size: size}
	}

	v.collectTokenJob(s.Lang)
	if s.Lang != syntax.LangPlain && len(v.text) > settings.SyntaxHighlightMaxMB*1024*1024 {
		if v.tokens != nil {
			v.tokens = nil
			v.tokensLang = syntax.LangPlain
			v.tokensTxt = 0
			v.tokensDirty = false
		}
	} else if s.Lang != syntax.LangPlain && len(v.text) > asyncTokenizeMinBytes {
		if s.Lang != v.tokensLang || v.tokensGen != v.textGen {
			v.tokens = nil
			v.tokensLang = s.Lang
			v.tokensTxt = 0
			v.tokensGen = v.textGen
		}
		switch {
		case v.tokPending:
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(tokenPollInterval)})
		case v.tokens == nil:
			v.startTokenJob(s.Lang)
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(tokenPollInterval)})
		case v.tokensDirty || len(v.text) != v.tokensTxt:
			if !v.tokensDirty {
				v.tokensDirty = true
				v.tokensChanged = time.Now()
			}
			if wait := tokenizeDebounce - time.Since(v.tokensChanged); wait > 0 {
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(wait)})
			} else {
				v.startTokenJob(s.Lang)
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(tokenPollInterval)})
			}
		}
	} else if s.Lang != syntax.LangPlain {
		langChanged := s.Lang != v.tokensLang
		sizeChanged := len(v.text) != v.tokensTxt
		if langChanged || v.tokens == nil || v.tokensGen != v.textGen {
			v.tokens = syntax.Tokenize(s.Lang, v.text)
			v.tokensLang = s.Lang
			v.tokensTxt = len(v.text)
			v.tokensGen = v.textGen
			v.tokensDirty = false
		} else if v.tokensDirty || sizeChanged {
			if !v.tokensDirty {
				v.tokensDirty = true
				v.tokensChanged = time.Now()
			}
			if time.Since(v.tokensChanged) >= tokenizeDebounce {
				v.tokens = syntax.Tokenize(s.Lang, v.text)
				v.tokensTxt = len(v.text)
				v.tokensDirty = false
			} else {
				gtx.Execute(op.InvalidateCmd{At: v.tokensChanged.Add(tokenizeDebounce)})
			}
		}
	} else if v.tokens != nil {
		v.tokens = nil
		v.tokensLang = syntax.LangPlain
		v.tokensTxt = 0
	}

	pad := 0
	if s.Padding > 0 {
		pad = gtx.Dp(s.Padding)
	}
	if pad*2 >= size.X || pad*2 >= size.Y {
		pad = 0
	}
	innerW := size.X - 2*pad
	innerH := size.Y - 2*pad

	v.layoutShaper = s.Shaper
	v.layoutFont = s.Font
	v.layoutSize = s.TextSize
	v.layoutInnerW = innerW

	lineHeight := gtx.Sp(s.TextSize) * 7 / 5
	if lineHeight <= 0 {
		lineHeight = 14
	}
	v.lastLineHeight = lineHeight
	v.lastViewportH = innerH

	textColorMacro := op.Record(gtx.Ops)
	paint.ColorOp{Color: s.Color}.Add(gtx.Ops)
	textColor := textColorMacro.Stop()

	charAdv := measureCharAdvance(s.Shaper, s.Font, s.TextSize, gtx)
	v.lastCharAdv = charAdv
	exactLineH := measureLineHeight(s.Shaper, s.Font, s.TextSize, textColor, gtx)
	if exactLineH <= 0 {
		exactLineH = lineHeight
	}
	v.lastLineHeight = exactLineH
	v.descOvershoot = measureDescentOvershoot(s.Shaper, s.Font, s.TextSize, gtx)
	v.lineBox = measureLineBox(s.Shaper, s.Font, s.TextSize, gtx)
	v.monoAdvance = measureMonoAdvance(s.Shaper, s.Font, s.TextSize, gtx)

	if s.Wrap != v.chunkHeightsWrap || (s.Wrap && v.chunkHeightsWidth != innerW) {
		wasAtBottom := v.lastTotalH > 0 && v.scrollY > 0 && v.scrollY >= v.lastTotalH-innerH-exactLineH
		if !v.anchorValid {
			v.anchorByte, v.anchorFrac = v.anchorByteForScroll(exactLineH, charAdv, v.chunkHeightsWidth, v.chunkHeightsWrap)
			v.anchorValid = true
		}
		v.invalidateChunkHeights()
		v.chunkHeightsWrap = s.Wrap
		v.chunkHeightsWidth = innerW
		v.maxLineWidth = 0
		v.scrollX = 0
		v.invalidateAllWrapPlans()
		v.padChunkHeights()
		if wasAtBottom {
			v.padWrapPlans()
			v.measureTailChunks(gtx, exactLineH, lineHeight, innerW, innerH, s.Wrap)
		} else {
			v.scrollY = v.scrollYForByte(v.anchorByte, exactLineH, charAdv, innerW, s.Wrap) + v.anchorFrac
		}
		v.stickBottom = wasAtBottom
		v.geoFrame = true
	}
	v.padChunkHeights()
	v.padWrapPlans()

	totalH := 0
	for i, h := range v.chunkHeights {
		if h <= 0 {
			h = v.estimateChunkHeight(i, exactLineH, charAdv, innerW, s.Wrap)
			v.chunkHeights[i] = h
		}
		totalH += h
	}
	if totalH < innerH {
		totalH = innerH
	}
	v.lastTotalH = totalH
	if v.stickBottom {
		v.scrollY = totalH - innerH
		if v.scrollY < 0 {
			v.scrollY = 0
		}
	}

	maxY := totalH - innerH
	if maxY < 0 {
		maxY = 0
	}
	sdist := v.Scroller.Update(
		gtx.Metric, gtx.Source, gtx.Now, gesture.Vertical,
		pointer.ScrollRange{},
		pointer.ScrollRange{Min: -v.scrollY, Max: maxY - v.scrollY},
	)
	v.scrollY += sdist
	if sdist != 0 {
		v.stickBottom = false
		v.anchorValid = false
	}

	if !s.Wrap {
		maxX := v.maxLineWidth - innerW
		if maxX < 0 {
			maxX = 0
		}
		sxdist := v.ScrollerH.Update(
			gtx.Metric, gtx.Source, gtx.Now, gesture.Horizontal,
			pointer.ScrollRange{Min: -v.scrollX, Max: maxX - v.scrollX},
			pointer.ScrollRange{},
		)
		v.scrollX += sxdist
		if v.scrollX > maxX {
			v.scrollX = maxX
		}
	} else {
		v.scrollX = 0
	}
	v.clampScroll()

	firstLine, accumY := v.firstChunkAtFn(v.scrollY, exactLineH, charAdv, innerW, s.Wrap)

	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()

	pointer.CursorText.Add(gtx.Ops)
	v.Scroller.Add(gtx.Ops)
	if !s.Wrap {
		v.ScrollerH.Add(gtx.Ops)
	}
	v.Click.Add(gtx.Ops)
	event.Op(gtx.Ops, v)
	event.Op(gtx.Ops, &v.ctxTag)

	if pad > 0 {
		padTr := op.Offset(image.Pt(pad, pad)).Push(gtx.Ops)
		defer padTr.Pop()
	}

	hasSel := v.selStart != v.selEnd
	hasHL := v.highlightEnd > v.highlightStart

	for {
		ev, ok := v.Click.Update(gtx.Source)
		if !ok {
			break
		}
		if ev.Kind != gesture.KindPress {
			continue
		}
		off := v.coordToByteOffset(gtx, ev.Position.X-pad, ev.Position.Y-pad, charAdv, exactLineH, innerW, s.Wrap)
		gtx.Execute(key.FocusCmd{Tag: v})
		clicks := v.resolveClickCount(gtx.Now, ev.Time, ev.Position)
		switch {
		case clicks >= 4:
			v.selStart, v.selEnd = 0, v.Len()
			v.dragActive = false
		case clicks == 3:
			v.selStart, v.selEnd = v.sourceLineBoundsAt(off)
			v.dragActive = false
		case clicks == 2:
			if bs, be, ok := v.valueBoundsAt(off, s.Lang == syntax.LangJSON); ok {
				v.selStart, v.selEnd = bs, be
			} else {
				v.selStart, v.selEnd = v.wordBoundsAt(off)
			}
			v.dragActive = false
		case ev.Modifiers&key.ModShift != 0:
			v.selEnd = off
			v.dragActive = true
			v.dragPos = ev.Position
			v.dragPosValid = true
		default:
			v.selStart = off
			v.selEnd = off
			v.dragActive = true
			v.dragPos = ev.Position
			v.dragPosValid = true
		}
		hasSel = v.selStart != v.selEnd
	}

	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &v.ctxTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press || !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		pos := image.Pt(int(pe.Position.X), int(pe.Position.Y))
		off := v.coordToByteOffset(gtx, pos.X-pad, pos.Y-pad, charAdv, exactLineH, innerW, s.Wrap)
		if selS, selE := v.SelectionRange(); off < selS || off > selE || selS == selE {
			if bs, be, ok := v.valueBoundsAt(off, false); ok {
				v.SetSelection(bs, be)
			}
		}
		gtx.Execute(key.FocusCmd{Tag: v})
		v.ctxPending = true
		v.ctxPos = pos
		v.ctxOrigin = menuOrigin{}
		if ws := widgets.GlobalWindowSize; ws.X > 0 && ws.Y > 0 {
			v.ctxOrigin = menuOrigin{
				pt: image.Pt(int(widgets.GlobalPointerPos.X)-pos.X, int(widgets.GlobalPointerPos.Y)-pos.Y),
				ok: true,
			}
		}
		hasSel = v.selStart != v.selEnd
	}

	v.pumpSelectionDrag(gtx, v)
	if v.applyDragScroll(gtx, size, pad, charAdv, exactLineH, innerW, s.Wrap) {
		hasSel = v.selStart != v.selEnd
	}

	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: v},
			key.Filter{Focus: v, Name: "A", Required: key.ModShortcut},
			key.Filter{Focus: v, Name: "C", Required: key.ModShortcut},
			key.Filter{Focus: v, Name: key.NameLeftArrow, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameRightArrow, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameUpArrow, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NameDownArrow, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NameHome, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameEnd, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NamePageUp, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NamePageDown, Optional: key.ModShift},
		)
		if !ok {
			break
		}
		if fe, ok := ev.(key.FocusEvent); ok {
			if !fe.Focus && !gtx.Focused(v) {
				v.collapseSelection()
			}
			continue
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		extend := ke.Modifiers.Contain(key.ModShift)
		wordwise := ke.Modifiers.Contain(key.ModShortcut)
		switch ke.Name {
		case "A":
			v.SelectAll()
		case "C":
			if sel := v.SelectedText(); sel != "" {
				gtx.Execute(clipboard.WriteCmd{
					Type: "application/text",
					Data: io.NopCloser(strings.NewReader(sel)),
				})
			}
		case key.NameLeftArrow:
			pos := v.selEnd
			if wordwise {
				pos = v.wordLeft(pos)
			} else {
				pos = v.charLeft(pos)
			}
			v.moveCaret(pos, extend)
			v.ensureCaretVisible()
		case key.NameRightArrow:
			pos := v.selEnd
			if wordwise {
				pos = v.wordRight(pos)
			} else {
				pos = v.charRight(pos)
			}
			v.moveCaret(pos, extend)
			v.ensureCaretVisible()
		case key.NameUpArrow:
			if s.Wrap {
				prefX := v.visualXAt(v.selEnd, gtx, innerW)
				v.moveCaret(v.wrapLineMoveX(v.selEnd, prefX, -1, gtx, innerW), extend)
			} else {
				col := v.columnAt(v.selEnd)
				v.moveCaret(v.lineUp(v.selEnd, col), extend)
			}
			v.ensureCaretVisible()
		case key.NameDownArrow:
			if s.Wrap {
				prefX := v.visualXAt(v.selEnd, gtx, innerW)
				v.moveCaret(v.wrapLineMoveX(v.selEnd, prefX, +1, gtx, innerW), extend)
			} else {
				col := v.columnAt(v.selEnd)
				v.moveCaret(v.lineDown(v.selEnd, col), extend)
			}
			v.ensureCaretVisible()
		case key.NameHome:
			if wordwise {
				v.moveCaret(0, extend)
			} else {
				lineStart, _ := v.sourceLineBoundsAt(v.selEnd)
				v.moveCaret(lineStart, extend)
			}
			v.ensureCaretVisible()
		case key.NameEnd:
			if wordwise {
				v.moveCaret(len(v.text), extend)
			} else {
				_, lineEnd := v.sourceLineBoundsAt(v.selEnd)
				v.moveCaret(lineEnd, extend)
			}
			v.ensureCaretVisible()
		case key.NamePageUp:
			lines := 1
			if v.lastLineHeight > 0 && v.lastViewportH > 0 {
				lines = v.lastViewportH / v.lastLineHeight
				if lines < 1 {
					lines = 1
				}
			}
			pos := v.selEnd
			if s.Wrap {
				prefX := v.visualXAt(pos, gtx, innerW)
				for i := 0; i < lines; i++ {
					newPos := v.wrapLineMoveX(pos, prefX, -1, gtx, innerW)
					if newPos == pos {
						break
					}
					pos = newPos
				}
			} else {
				col := v.columnAt(pos)
				for i := 0; i < lines; i++ {
					newPos := v.lineUp(pos, col)
					if newPos == pos {
						break
					}
					pos = newPos
				}
			}
			v.moveCaret(pos, extend)
			v.ensureCaretVisible()
		case key.NamePageDown:
			lines := 1
			if v.lastLineHeight > 0 && v.lastViewportH > 0 {
				lines = v.lastViewportH / v.lastLineHeight
				if lines < 1 {
					lines = 1
				}
			}
			pos := v.selEnd
			if s.Wrap {
				prefX := v.visualXAt(pos, gtx, innerW)
				for i := 0; i < lines; i++ {
					newPos := v.wrapLineMoveX(pos, prefX, +1, gtx, innerW)
					if newPos == pos {
						break
					}
					pos = newPos
				}
			} else {
				col := v.columnAt(pos)
				for i := 0; i < lines; i++ {
					newPos := v.lineDown(pos, col)
					if newPos == pos {
						break
					}
					pos = newPos
				}
			}
			v.moveCaret(pos, extend)
			v.ensureCaretVisible()
		}
		hasSel = v.selStart != v.selEnd
	}

	v.applyReveal(gtx, charAdv, exactLineH, innerW, innerH, s.Wrap)

	firstLine, accumY = v.firstChunkAtFn(v.scrollY, exactLineH, charAdv, innerW, s.Wrap)
	yOff := accumY - v.scrollY
	for line := firstLine; line < len(v.lineStarts); line++ {
		if yOff >= innerH {
			break
		}
		start, end := v.lineBounds(line)

		if s.Wrap && end-start >= longLineThresholdBytes {
			plan := v.ensureWrapPlan(line, start, end, s.Shaper, s.Font, s.TextSize, gtx, innerW, exactLineH)
			v.chunkHeights[line] = plan.height
			for subIdx := 0; subIdx < len(plan.starts); subIdx++ {
				subH := plan.subLines[subIdx] * exactLineH
				if yOff+subH > 0 && yOff < innerH {
					subAbsStart := start + plan.starts[subIdx]
					var subAbsEnd int
					if subIdx+1 < len(plan.starts) {
						subAbsEnd = start + plan.starts[subIdx+1]
					} else {
						subAbsEnd = end
					}
					v.paintChunk(gtx, s, subAbsStart, subAbsEnd, subH, yOff, charAdv, innerW, lineHeight, textColor, hasHL, hasSel)
				}
				yOff += subH
			}
			continue
		}

		chunkH := v.chunkHeights[line]
		if chunkH == 0 {
			chunkH = v.estimateChunkHeight(line, exactLineH, charAdv, innerW, s.Wrap)
		}
		if yOff+chunkH <= 0 {
			yOff += chunkH
			continue
		}
		actualH := v.paintChunk(gtx, s, start, end, chunkH, yOff, charAdv, innerW, lineHeight, textColor, hasHL, hasSel)
		v.chunkHeights[line] = actualH
		yOff += actualH
	}

	if v.geoFrame {
		v.geoFrame = false
	} else if !v.anchorValid || v.scrollY != v.prevFrameScrY {
		v.anchorByte, v.anchorFrac = v.anchorByteForScroll(exactLineH, charAdv, innerW, s.Wrap)
		v.anchorValid = true
	}
	v.prevFrameScrY = v.scrollY

	return layout.Dimensions{Size: size}
}

func (v *ResponseViewer) paintChunk(
	gtx layout.Context,
	s ResponseViewerStyle,
	absStart, absEnd int,
	chunkH, yOff int,
	charAdv fixed.Int26_6,
	innerW, lineHeight int,
	textColor op.CallOp,
	hasHL, hasSel bool,
) int {
	var glyphs []widgets.WrapGlyph
	if s.Wrap && absEnd > absStart && v.needsChunkGlyphs(absStart, absEnd, hasHL, hasSel) {
		v.paintScratch = widgets.ShapeChunkForWrapInto(v.paintScratch, s.Shaper, s.Font, s.TextSize, gtx, v.text[absStart:absEnd], innerW)
		glyphs = v.paintScratch
	}

	// The current match must end up under exactly one fill. It is a search
	// span, it is the highlight, and SetCaret also makes it the selection —
	// stacking all three turned the text into unreadable mud.
	if len(v.searchSpans) > 0 {
		i := sort.Search(len(v.searchSpans), func(i int) bool { return v.searchSpans[i].end > absStart })
		for ; i < len(v.searchSpans); i++ {
			m := v.searchSpans[i]
			if m.start >= absEnd {
				break
			}
			if hasHL && m.start == v.highlightStart && m.end == v.highlightEnd {
				continue
			}
			col := theme.SearchFill(v.tokenColorAt(m.start, s.Syntax, s.BracketCycle, s.Color), s.Background, false)
			v.paintHighlight(gtx, absStart, absEnd, chunkH, yOff, charAdv, s.Wrap, innerW, col, m.start, m.end, glyphs)
		}
	}
	if hasHL && v.highlightEnd > absStart && v.highlightStart < absEnd {
		col := theme.SearchFill(v.tokenColorAt(v.highlightStart, s.Syntax, s.BracketCycle, s.Color), s.Background, true)
		v.paintHighlight(gtx, absStart, absEnd, chunkH, yOff, charAdv, s.Wrap, innerW, col, v.highlightStart, v.highlightEnd, glyphs)
	}
	if hasSel {
		selS, selE := v.selStart, v.selEnd
		if selS > selE {
			selS, selE = selE, selS
		}
		isMatch := hasHL && selS == v.highlightStart && selE == v.highlightEnd
		if !isMatch && selE > absStart && selS < absEnd {
			v.paintHighlight(gtx, absStart, absEnd, chunkH, yOff, charAdv, s.Wrap, innerW, s.SelectionColor, selS, selE, glyphs)
		}
	}

	paintStart, paintEnd, xOff, totalCols := absStart, absEnd, 0, 0
	if !s.Wrap {
		paintStart, paintEnd, xOff, totalCols = v.noWrapPaintWindow(absStart, absEnd, innerW, charAdv)
	}

	tr := op.Offset(image.Pt(xOff-v.scrollX, yOff)).Push(gtx.Ops)
	labelGtx := gtx
	labelGtx.Constraints.Min = image.Point{}
	if s.Wrap {
		labelGtx.Constraints.Max.X = innerW
	} else {
		labelGtx.Constraints.Max.X = 1 << 24
	}
	labelGtx.Constraints.Max.Y = 1 << 24
	chunkText := string(v.text[paintStart:paintEnd])
	var spans []widgets.ColoredSpan
	if s.Lang != syntax.LangPlain && len(v.tokens) > 0 {
		spans = v.spansForChunk(paintStart, paintEnd, s.Syntax, s.BracketCycle)
	}
	dims := widgets.PaintColoredText(labelGtx, s.Shaper, s.Font, s.TextSize, chunkText, spans, s.Color, s.Wrap, innerW)
	tr.Pop()

	if !s.Wrap {
		lineW := dims.Size.X + xOff
		if totalCols > 0 {
			lineW = colPx(charAdv, totalCols)
		}
		if lineW > v.maxLineWidth {
			v.maxLineWidth = lineW
		}
	}

	actualH := dims.Size.Y
	if actualH <= 0 {
		actualH = lineHeight
	}
	return actualH
}

func charsPerLineFor(viewportW int, advance fixed.Int26_6) int {
	if advance <= 0 {
		return 1
	}
	n := int(fixed.I(viewportW) / advance)
	if n < 1 {
		n = 1
	}
	return n
}

func measureCharAdvance(shaper *text.Shaper, fnt font.Font, size unit.Sp, gtx layout.Context) fixed.Int26_6 {
	shaper.LayoutString(text.Parameters{
		Font:    fnt,
		PxPerEm: fixed.I(gtx.Sp(size)),
	}, "M")
	g, ok := shaper.NextGlyph()
	if !ok {
		return 0
	}
	return g.Advance
}

func measureLineBox(shaper *text.Shaper, fnt font.Font, size unit.Sp, gtx layout.Context) int {
	shaper.LayoutString(text.Parameters{
		Font:    fnt,
		PxPerEm: fixed.I(gtx.Sp(size)),
	}, "M")
	g, ok := shaper.NextGlyph()
	if !ok {
		return 0
	}
	return g.Ascent.Ceil() + g.Descent.Ceil()
}

func measureDescentOvershoot(shaper *text.Shaper, fnt font.Font, size unit.Sp, gtx layout.Context) int {
	shaper.LayoutString(text.Parameters{
		Font:    fnt,
		PxPerEm: fixed.I(gtx.Sp(size)),
	}, "руфщцgjpqy")
	over := 0
	for {
		g, ok := shaper.NextGlyph()
		if !ok {
			break
		}
		if d := (g.Bounds.Max.Y - g.Descent).Ceil(); d > over {
			over = d
		}
	}
	if over < 0 {
		over = 0
	}
	return over
}

func measureLineHeight(
	shaper *text.Shaper,
	fnt font.Font,
	size unit.Sp,
	textColor op.CallOp,
	gtx layout.Context,
) int {
	measure := func(maxLines int, txt string) int {
		macro := op.Record(gtx.Ops)
		l := widget.Label{MaxLines: maxLines}
		lg := gtx
		lg.Constraints.Min = image.Point{}
		lg.Constraints.Max.X = 1 << 24
		lg.Constraints.Max.Y = 1 << 24
		dims := l.Layout(lg, shaper, fnt, size, txt, textColor)
		macro.Stop()
		return dims.Size.Y
	}
	h1 := measure(1, "M")
	h2 := measure(2, "M\nM")
	if h2 > h1 {
		return h2 - h1
	}
	return h1
}
