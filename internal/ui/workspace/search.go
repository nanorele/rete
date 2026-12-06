package workspace

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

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
	"github.com/nanorele/gio/widget/material"
)

type matchSpan struct {
	start int
	end   int
}

type searchableEditor interface {
	Text() string
	SelectedText() string
	SetCaret(start, end int)
	SetSearchSpans(spans []matchSpan)
	SetRevealInset(px int)
	RevealScreenY() (int, bool)
	ClearSearchCaret()
}

type SearchableEditor = searchableEditor

type SearchBox struct {
	Open          bool
	CaseSensitive bool
	WholeWord     bool

	Editor   widget.Editor
	PrevBtn  widget.Clickable
	NextBtn  widget.Clickable
	CloseBtn widget.Clickable
	CaseBtn  widget.Clickable
	WordBtn  widget.Clickable

	query      string
	spans      []matchSpan
	current    int
	cache      string
	cacheDirty bool
	wantFocus  bool
	panelH     int
	foldStale  bool
	foldLen    int
	foldAlias  bool
	capped     bool
	origin     int
	hasOrigin  bool
	target     searchableEditor
	atBottom   bool
	settle     bool

	docKey string
	docs   map[string]searchDocState
}

// searchDocState is what one document keeps of the box while another is
// shown through the same viewer: whether its panel was open, what it looked
// for and which match it was on. Case/whole-word are preferences, not
// document state, so they stay on the box.
type searchDocState struct {
	open    bool
	query   string
	current int
}

const maxSearchDocs = 256

// SetDocument switches the box to the document identified by key. Hosts that
// show several documents through one viewer call it every frame before
// Process; a repeated key is free. The previous document's state is parked and
// the new one's restored, so leaving a file on its third match and coming back
// lands on that match, while a file never searched starts closed.
func (s *SearchBox) SetDocument(key string, ed SearchableEditor) {
	if key == s.docKey {
		return
	}
	if s.docKey != "" {
		s.parkDoc()
	}
	s.docKey = key
	st, ok := s.docs[key]
	if !ok {
		st = searchDocState{current: -1}
	}
	s.Open = st.open
	s.query = st.query
	if s.Editor.Text() != st.query {
		s.Editor.SetText(st.query)
	}
	s.current = st.current
	s.spans = s.spans[:0]
	s.cacheDirty = true
	s.wantFocus = false
	s.hasOrigin = false
	if !s.Open && ed != nil {
		ed.SetSearchSpans(nil)
		ed.SetRevealInset(0)
		ed.ClearSearchCaret()
	}
}

func (s *SearchBox) parkDoc() {
	st := searchDocState{open: s.Open, query: s.Editor.Text(), current: s.current}
	if !st.open && st.query == "" {
		delete(s.docs, s.docKey)
		return
	}
	if s.docs == nil {
		s.docs = make(map[string]searchDocState)
	}
	if _, exists := s.docs[s.docKey]; !exists && len(s.docs) >= maxSearchDocs {
		for k := range s.docs {
			delete(s.docs, k)
			break
		}
	}
	s.docs[s.docKey] = st
}

func (s *SearchBox) invalidate() { s.cacheDirty = true }

// Position reports the 1-based active match and the match count, as the
// panel's counter shows them (0/0 when nothing matches).
func (s *SearchBox) Position() (current, total int) {
	if len(s.spans) == 0 || s.current < 0 {
		return 0, len(s.spans)
	}
	return s.current + 1, len(s.spans)
}

func (s *SearchBox) Invalidate() { s.invalidate() }

// Close dismisses the panel and clears ed's match highlights. Hosts that stop
// drawing a viewer must call it, otherwise the box stays open on a pane that
// can neither show it nor take the Escape that would dismiss it.
func (s *SearchBox) Close(ed SearchableEditor) {
	if !s.Open {
		return
	}
	s.closeOn(ed)
}

// foldForSearch lowercases s without ever changing its byte length, so match
// offsets found in the folded copy address the original text unchanged. Runes
// whose lowercase form has a different UTF-8 size (İ, K, …) are left as-is.
func foldForSearch(s string) string {
	asciiOnly := true
	hasUpper := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			asciiOnly = false
			break
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
		}
	}
	if asciiOnly {
		if !hasUpper {
			return s
		}
		b := make([]byte, len(s))
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			b[i] = c
		}
		return string(b)
	}
	b := make([]byte, 0, len(s))
	var enc [utf8.UTFMax]byte
	for i := 0; i < len(s); {
		r, sz := utf8.DecodeRuneInString(s[i:])
		if lr := unicode.ToLower(r); lr != r && utf8.RuneLen(lr) == sz {
			n := utf8.EncodeRune(enc[:], lr)
			b = append(b, enc[:n]...)
		} else {
			b = append(b, s[i:i+sz]...)
		}
		i += sz
	}
	return string(b)
}

const maxSearchSpans = 100000

type searchBytes interface{ Bytes() []byte }

type searchOrigin interface{ SearchOrigin() int }

func searchText(ed searchableEditor) string {
	if b, ok := ed.(searchBytes); ok {
		p := b.Bytes()
		if len(p) == 0 {
			return ""
		}
		return unsafe.String(&p[0], len(p))
	}
	return ed.Text()
}

func foldChanges(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x80 || (c >= 'A' && c <= 'Z') {
			return true
		}
	}
	return false
}

func (s *SearchBox) recompute(text string) {
	if s.cacheDirty {
		s.foldStale = true
		s.cacheDirty = false
	}
	s.spans = s.spans[:0]
	s.capped = false
	q := s.Editor.Text()
	s.query = q
	if q == "" {
		s.current = -1
		return
	}
	var hay, needle string
	if s.CaseSensitive {
		hay = text
		needle = q
	} else {
		if s.foldStale || s.foldLen != len(text) {
			s.foldAlias = !foldChanges(text)
			s.cache = ""
			if !s.foldAlias {
				s.cache = foldForSearch(text)
			}
			s.foldStale = false
			s.foldLen = len(text)
		}
		hay = s.cache
		if s.foldAlias {
			hay = text
		}
		needle = foldForSearch(q)
	}
	nLen := len(needle)
	if nLen == 0 {
		s.current = -1
		return
	}
	off := 0
	for off <= len(hay)-nLen {
		idx := strings.Index(hay[off:], needle)
		if idx < 0 {
			break
		}
		pos := off + idx
		if s.WholeWord && !wholeWordAt(hay, pos, pos+nLen) {
			off = pos + 1
			continue
		}
		s.spans = append(s.spans, matchSpan{start: pos, end: pos + nLen})
		off = pos + nLen
		if len(s.spans) >= maxSearchSpans {
			s.capped = true
			break
		}
	}
	s.clampCurrent()
}

// wholeWordAt mirrors VS Code's whole-word test: a match is whole when the
// rune before it (and the rune after it) is a separator or the edge of the
// text, or when the match itself starts (ends) with a separator. The folded
// haystack keeps byte offsets, so checking it instead of the original is safe.
func wholeWordAt(hay string, start, end int) bool {
	if start > 0 {
		prev, _ := utf8.DecodeLastRuneInString(hay[:start])
		first, _ := utf8.DecodeRuneInString(hay[start:])
		if !widgets.IsSeparator(prev) && !widgets.IsSeparator(first) {
			return false
		}
	}
	if end < len(hay) {
		next, _ := utf8.DecodeRuneInString(hay[end:])
		last, _ := utf8.DecodeLastRuneInString(hay[:end])
		if !widgets.IsSeparator(next) && !widgets.IsSeparator(last) {
			return false
		}
	}
	return true
}

func (s *SearchBox) clampCurrent() {
	if len(s.spans) == 0 {
		s.current = -1
		return
	}
	if s.current < 0 {
		s.current = 0
	}
	if s.current >= len(s.spans) {
		s.current = len(s.spans) - 1
	}
}

func (s *SearchBox) apply(ed searchableEditor) {
	s.target = ed
	s.settle = true
	ed.SetSearchSpans(s.spans)
	if s.current < 0 || s.current >= len(s.spans) {
		// typing past the last match that existed must not leave that match
		// highlighted next to a 0/0 counter
		ed.ClearSearchCaret()
		return
	}
	m := s.spans[s.current]
	ed.SetRevealInset(s.panelH)
	ed.SetCaret(m.start, m.end)
}

func (s *SearchBox) refresh(ed searchableEditor, text string, resetToFirst bool) {
	s.recompute(text)
	if resetToFirst {
		s.current = -1
		if len(s.spans) > 0 {
			s.current = 0
			if s.hasOrigin {
				for i, m := range s.spans {
					if m.start >= s.origin {
						s.current = i
						break
					}
				}
			}
		}
	}
	s.apply(ed)
}

func (s *SearchBox) navigate(dir int, ed searchableEditor) {
	if len(s.spans) == 0 {
		return
	}
	s.current += dir
	if s.current >= len(s.spans) {
		s.current = 0
	}
	if s.current < 0 {
		s.current = len(s.spans) - 1
	}
	s.origin, s.hasOrigin = s.spans[s.current].start, true
	s.apply(ed)
}

func (s *SearchBox) closeOn(ed searchableEditor) {
	s.Open = false
	s.spans = s.spans[:0]
	s.current = -1
	s.wantFocus = false
	s.hasOrigin = false
	ed.SetSearchSpans(nil)
	ed.SetRevealInset(0)
	ed.ClearSearchCaret()
}

func (t *RequestTab) respViewerShown() bool {
	if t.Method == MethodWS || t.RunOpen {
		return false
	}
	if !t.PreviewEnabled && !t.isRequesting && t.respSize > 0 {
		return false
	}
	if t.Method != MethodGraphQL && t.prevStacked && t.RespBodyCollapsed {
		return false
	}
	return true
}

func (t *RequestTab) HandleSearchShortcut(gtx layout.Context) {
	if gtx.Focused(&t.ReqEditor) || gtx.Focused(&t.ReqSearch.Editor) {
		t.toggleSearch(gtx, &t.ReqSearch, &t.ReqEditor)
		return
	}
	if !t.respViewerShown() {
		return
	}
	t.toggleSearch(gtx, &t.RespSearch, t.RespEditor)
}

func (t *RequestTab) toggleSearch(gtx layout.Context, box *SearchBox, ed searchableEditor) {
	box.Toggle(gtx, ed)
}

func (s *SearchBox) Toggle(gtx layout.Context, ed SearchableEditor) {
	box := s
	if box.Open && gtx.Focused(&box.Editor) {
		box.closeOn(ed)
		gtx.Execute(key.FocusCmd{Tag: ed})
		return
	}
	seeded := false
	wasOpen := box.Open
	if o, ok := ed.(searchOrigin); ok && !wasOpen {
		box.origin, box.hasOrigin = o.SearchOrigin(), true
	}
	if sel := ed.SelectedText(); sel != "" && !strings.ContainsRune(sel, '\n') {
		box.Editor.SetText(sel)
		seeded = true
	}
	box.Open = true
	box.wantFocus = true
	box.refresh(ed, searchText(ed), seeded || !wasOpen)
}

func (t *RequestTab) updateSearch(gtx layout.Context, box *SearchBox, ed searchableEditor) {
	box.Process(gtx, ed)
}

func (s *SearchBox) Process(gtx layout.Context, ed SearchableEditor) {
	box := s
	if !box.Open {
		return
	}

	refocus := false
	for box.CaseBtn.Clicked(gtx) {
		box.CaseSensitive = !box.CaseSensitive
		box.refresh(ed, searchText(ed), false)
		refocus = true
	}
	for box.WordBtn.Clicked(gtx) {
		box.WholeWord = !box.WholeWord
		box.refresh(ed, searchText(ed), false)
		refocus = true
	}
	for box.NextBtn.Clicked(gtx) {
		box.navigate(1, ed)
		refocus = true
	}
	for box.PrevBtn.Clicked(gtx) {
		box.navigate(-1, ed)
		refocus = true
	}
	for box.CloseBtn.Clicked(gtx) {
		box.closeOn(ed)
		gtx.Execute(key.FocusCmd{Tag: ed})
		return
	}
	if refocus {
		gtx.Execute(key.FocusCmd{Tag: &box.Editor})
	}

	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: ed, Name: key.NameEscape},
			key.Filter{Focus: &box.Editor, Name: key.NameEscape},
			key.Filter{Focus: &box.Editor, Name: key.NameReturn, Required: key.ModShift},
			key.Filter{Focus: &box.Editor, Name: key.NameEnter, Required: key.ModShift},
			key.Filter{Focus: &box.Editor, Name: "C", Required: key.ModAlt},
			key.Filter{Focus: &box.Editor, Name: "W", Required: key.ModAlt},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NameEscape:
			box.closeOn(ed)
			gtx.Execute(key.FocusCmd{Tag: ed})
			return
		case key.NameReturn, key.NameEnter:
			box.navigate(-1, ed)
		case "C":
			box.CaseSensitive = !box.CaseSensitive
			box.refresh(ed, searchText(ed), false)
		case "W":
			box.WholeWord = !box.WholeWord
			box.refresh(ed, searchText(ed), false)
		}
	}

	// A ChangeEvent alone is not a query change: SetDocument's SetText also
	// raises one, and that must resume the restored match, not reset to #1.
	widgets.HandleEditorShortcuts(gtx, &box.Editor)
	for {
		ev, ok := box.Editor.Update(gtx)
		if !ok {
			break
		}
		if _, submit := ev.(widget.SubmitEvent); submit {
			box.navigate(1, ed)
		}
	}
	queryChanged := box.Editor.Text() != box.query

	if queryChanged {
		box.refresh(ed, searchText(ed), true)
	} else if box.cacheDirty {
		box.refresh(ed, searchText(ed), false)
	}
}

func (t *RequestTab) layoutSearchOverlay(gtx layout.Context, th *material.Theme, box *SearchBox) layout.Dimensions {
	if box == &t.RespSearch && t.ImgPreview.Open {
		return layout.Dimensions{}
	}
	return SearchOverlay(gtx, th, box)
}

// SearchOverlay draws the panel in the top-right of the pane. It stays there
// unless the current match sits under it and the document has no room to
// scroll the match clear; only then it drops to the bottom-right corner.
func SearchOverlay(gtx layout.Context, th *material.Theme, box *SearchBox) layout.Dimensions {
	if !box.Open {
		return layout.Dimensions{}
	}
	gtx.Constraints.Min = gtx.Constraints.Max

	cur := 0
	if len(box.spans) > 0 && box.current >= 0 {
		cur = box.current + 1
	}
	counter := strconv.Itoa(cur) + "/" + strconv.Itoa(len(box.spans))
	if box.capped {
		counter += "+"
	}
	btn := gtx.Dp(unit.Dp(26))
	navW := 3 * btn
	togglesW := 2*btn + gtx.Dp(unit.Dp(4))
	counterW := max(gtx.Dp(unit.Dp(46)), widgets.MeasureTextWidthCached(gtx, th, unit.Sp(11), widgets.MonoFont, counter))
	fieldMin := gtx.Dp(unit.Dp(60))
	avail := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(7)) - gtx.Dp(unit.Dp(10))
	used := navW
	showCounter := avail >= used+fieldMin+counterW+gtx.Dp(unit.Dp(10))
	if showCounter {
		used += counterW + gtx.Dp(unit.Dp(10))
	}
	showToggles := showCounter && avail >= used+fieldMin+togglesW
	if showToggles {
		used += togglesW
	}
	fieldW := max(min(avail-used, gtx.Dp(unit.Dp(190))), 0)

	bottom := false
	if box.target != nil && box.current >= 0 && box.panelH > 0 {
		if y, ok := box.target.RevealScreenY(); ok && y < box.panelH {
			matchRight := gtx.Constraints.Max.X
			if rx, ok := box.target.(interface{ RevealScreenX() (int, int) }); ok {
				_, matchRight = rx.RevealScreenX()
			}
			bottom = matchRight > gtx.Constraints.Max.X-gtx.Dp(unit.Dp(17))-fieldW-used
		}
	}
	if bottom != box.atBottom || box.settle {
		box.atBottom = bottom
		box.settle = false
		gtx.Execute(op.InvalidateCmd{})
	}
	corner := layout.NE
	inset := layout.Inset{Top: unit.Dp(6), Right: unit.Dp(7)}
	if bottom {
		corner = layout.SE
		inset = layout.Inset{Bottom: unit.Dp(12), Right: unit.Dp(7)}
	}

	return corner.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			dims := searchPanelBackground(gtx, &box.panelH, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(5), Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					children := make([]layout.FlexChild, 0, 12)
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						h := gtx.Dp(unit.Dp(24))
						gtx.Constraints.Min = image.Pt(fieldW, h)
						gtx.Constraints.Max.X = fieldW
						gtx.Constraints.Max.Y = h
						dims := widgets.TextField(gtx, th, &box.Editor, "Find", true, nil, 0, unit.Sp(12))
						if box.wantFocus {
							box.wantFocus = false
							gtx.Execute(key.FocusCmd{Tag: &box.Editor})
							if n := box.Editor.Len(); n > 0 {
								box.Editor.SetCaret(0, n)
							}
						}
						return dims
					}))
					if showCounter {
						children = append(children,
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = counterW
								gtx.Constraints.Max.X = counterW
								lbl := widgets.MonoLabel(th, unit.Sp(11), counter)
								lbl.Color = theme.FgDim
								lbl.Alignment = text.End
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
						)
					}
					if showToggles {
						children = append(children,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return searchToggleButton(gtx, th, &box.CaseBtn, "Aa", false, box.CaseSensitive)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return searchToggleButton(gtx, th, &box.WordBtn, "ab", true, box.WholeWord)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
						)
					}
					children = append(children,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.SquareBtnSized(gtx, &box.PrevBtn, widgets.IconExpandLess, th, 26, 18)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.SquareBtnSized(gtx, &box.NextBtn, widgets.IconExpandMore, th, 26, 18)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.SquareBtnSized(gtx, &box.CloseBtn, widgets.IconClose, th, 26, 16)
						}),
					)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
				})
			})
			box.panelH = dims.Size.Y + gtx.Dp(unit.Dp(14))
			return dims
		})
	})
}

func swallowPresses(gtx layout.Context, tag event.Tag, size image.Point) {
	st := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, tag)
	pointer.CursorDefault.Add(gtx.Ops)
	st.Pop()
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press}); !ok {
			break
		}
	}
}

func searchPanelBackground(gtx layout.Context, tag event.Tag, w layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	call := macro.Stop()

	radius := gtx.Dp(unit.Dp(4))
	const layers = 5
	for i := layers; i >= 1; i-- {
		spread := gtx.Dp(unit.Dp(float32(i)))
		drop := gtx.Dp(unit.Dp(float32(i) * 0.6))
		rect := image.Rectangle{
			Min: image.Pt(-spread, -spread+drop),
			Max: image.Pt(dims.Size.X+spread, dims.Size.Y+spread+drop),
		}
		alpha := uint8(14 + (layers-i)*8)
		rr := clip.UniformRRect(rect, radius+spread)
		paint.FillShape(gtx.Ops, color.NRGBA{A: alpha}, rr.Op(gtx.Ops))
	}

	paint.FillShape(gtx.Ops, theme.Bg, clip.Rect{Max: dims.Size}.Op())
	widgets.PaintBorder1px(gtx, dims.Size, theme.Border)

	swallowPresses(gtx, tag, dims.Size)
	call.Add(gtx.Ops)
	return dims
}

// searchToggleButton draws the Aa / ab toggles. The whole-word one sits the
// letters on VS Code's bracket underline so it reads as a different option
// from match-case at a glance.
func searchToggleButton(gtx layout.Context, th *material.Theme, clk *widget.Clickable, label string, ticks bool, active bool) layout.Dimensions {
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Dp(unit.Dp(26))
		gtx.Constraints.Min = image.Pt(size, size)
		gtx.Constraints.Max = gtx.Constraints.Min
		rr := clip.Rect{Max: gtx.Constraints.Min}
		pointer.CursorPointer.Add(gtx.Ops)
		if active {
			paint.FillShape(gtx.Ops, theme.BtnPrimary, rr.Op())
		} else if clk.Hovered() {
			paint.FillShape(gtx.Ops, theme.BgHover, rr.Op())
		}
		fg := theme.FgDim
		if active {
			fg = theme.BtnPrimaryFg
		}
		textSize := unit.Sp(11)
		inset := layout.Inset{}
		if ticks {
			textSize = unit.Sp(10)
			inset.Bottom = unit.Dp(4)
		}
		dims := layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := widgets.MonoLabel(th, textSize, label)
				lbl.Color = fg
				return lbl.Layout(gtx)
			})
		})
		if ticks {
			tw := gtx.Dp(unit.Dp(1))
			x0 := gtx.Dp(unit.Dp(5))
			x1 := size - x0
			y1 := size - gtx.Dp(unit.Dp(6))
			y0 := y1 - gtx.Dp(unit.Dp(3))
			paint.FillShape(gtx.Ops, fg, clip.Rect{Min: image.Pt(x0, y1-tw), Max: image.Pt(x1, y1)}.Op())
			paint.FillShape(gtx.Ops, fg, clip.Rect{Min: image.Pt(x0, y0), Max: image.Pt(x0+tw, y1)}.Op())
			paint.FillShape(gtx.Ops, fg, clip.Rect{Min: image.Pt(x1-tw, y0), Max: image.Pt(x1, y1)}.Op())
		}
		return dims
	})
}
