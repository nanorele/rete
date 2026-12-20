package workspace

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"rete/internal/ui/settings"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/pkg/jsontable"

	"github.com/nanorele/gio/app"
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
	"github.com/nanorele/gio/widget/material"
)

const (
	tableSyncBuildMax  = 256 << 10
	tableSampleRows    = 300
	tableMinColChars   = 4
	tableMaxColChars   = 48
	tableMaxLabelChars = 40
	tableResizeGrabDp  = 4
	tableMinColPx      = 24
	tableBarDp         = 6
	noSort             = -2
	sortByIndex        = -1
)

type tableLevel struct {
	tbl      *jsontable.Table
	cols     []int
	hidden   []int
	custom   bool
	order    []int
	filter   string
	inherit  string
	inherits bool
	sortCol  int
	sortDesc bool
	colW     []int
	idxW     int
	measured fixedAdv
	scrollX  int
	scrollY  int
	selRow   int
	selAnch  int
	selColT  int
}

type fixedAdv struct {
	adv   int
	sized bool
}

type tableBuildResult struct {
	seq uint64
	tbl *jsontable.Table
	err string
}

type tableView struct {
	gen      uint64
	size     int
	built    bool
	building bool
	err      string
	levels   []*tableLevel
	kept     *tableLevel
	seq      uint64
	results  chan tableBuildResult
	filter   string

	vScroll gesture.Scroll
	hScroll gesture.Scroll
	click   gesture.Click
	vDrag   gesture.Drag
	hDrag   gesture.Drag
	dragY   float32
	dragX   float32

	ctxTag      bool
	hadFocus    bool
	selTag      bool
	selDragging bool
	selDragY    int
	resizeTag   bool
	hdrTag      bool
	hdrPress    bool
	hdrFromX    float32
	hdrCol      int
	colDragging bool
	colDragX    int
	noClick     bool
	resizing    bool
	resizeCol   int
	resizeFromX float32
	resizeFromW int

	adv      int
	rowH     int
	padX     int
	headerH  int
	gridSize image.Point

	MenuOpen    bool
	CopyBtn     widget.Clickable
	CopyRowBtn  widget.Clickable
	CopyPathBtn widget.Clickable
	OpenBtn     widget.Clickable
	PreviewBtn  widget.Clickable
	HideBtn     widget.Clickable
	MoveLBtn    widget.Clickable
	MoveRBtn    widget.Clickable
	ShowAllBtn  widget.Clickable
	ResetBtn    widget.Clickable
	showBtns    []widget.Clickable
	menuTree    widgets.MenuTreeState
	menuHeader  bool
	Preview     imagePreview
	menuPos     image.Point
	menuOrigin  menuOrigin
	menuRow     int
	menuCol     int
	menuSrc     previewSource
	menuFailed  bool
}

func (v *tableView) level() *tableLevel {
	if len(v.levels) == 0 {
		return nil
	}
	return v.levels[len(v.levels)-1]
}

func newTableLevel(tbl *jsontable.Table) *tableLevel {
	return &tableLevel{tbl: tbl, cols: tbl.ColumnsByFrequency(), sortCol: noSort, selRow: -1, selAnch: -1, selColT: -1}
}

func (l *tableLevel) tcol(d int) int {
	if d < 0 || d >= len(l.cols) {
		return -1
	}
	return l.cols[d]
}

func (l *tableLevel) sortKey(d int) int {
	if d < 0 {
		return sortByIndex
	}
	return l.tcol(d)
}

func (l *tableLevel) selRange() (int, int) {
	if l.selRow < 0 {
		return -1, -1
	}
	a := l.selAnch
	if a < 0 || a >= len(l.order) {
		a = l.selRow
	}
	return min(a, l.selRow), max(a, l.selRow)
}

func (l *tableLevel) inSel(row int) bool {
	lo, hi := l.selRange()
	return lo >= 0 && lo <= row && row <= hi
}

func (l *tableLevel) selectRow(row int, extend bool) {
	if !extend || l.selAnch < 0 || l.selRow < 0 {
		l.selAnch = row
	}
	l.selRow = row
	l.selColT = -1
}

func (l *tableLevel) selectCol(tc int) {
	l.selRow, l.selAnch = -1, -1
	l.selColT = -1
	if slices.Contains(l.cols, tc) {
		l.selColT = tc
	}
}

func (l *tableLevel) selectAll() {
	if len(l.order) > 0 {
		l.selAnch, l.selRow = 0, len(l.order)-1
	}
	l.selColT = -1
}

func (l *tableLevel) clearSel() {
	l.selRow, l.selAnch, l.selColT = -1, -1, -1
}

func (l *tableLevel) hideCol(d int) bool {
	tc := l.tcol(d)
	if tc < 0 || len(l.cols) <= 1 {
		return false
	}
	l.cols = append(l.cols[:d:d], l.cols[d+1:]...)
	l.hidden = append(l.hidden, tc)
	if l.selColT == tc {
		l.selColT = -1
	}
	if l.sortCol == tc {
		l.sortCol, l.sortDesc = noSort, false
		l.order = nil
		l.selRow, l.selAnch = -1, -1
	}
	return true
}

func (l *tableLevel) showCol(tc int) bool {
	i := slices.Index(l.hidden, tc)
	if i < 0 {
		return false
	}
	l.hidden = slices.Delete(l.hidden, i, i+1)
	ranks := l.tbl.ColumnsByFrequency()
	rank := slices.Index(ranks, tc)
	at := len(l.cols)
	for d, c := range l.cols {
		if slices.Index(ranks, c) > rank {
			at = d
			break
		}
	}
	l.cols = slices.Insert(l.cols, at, tc)
	return true
}

func (l *tableLevel) showAll() {
	for len(l.hidden) > 0 {
		l.showCol(l.hidden[0])
	}
}

func (l *tableLevel) moveCol(from, to int) bool {
	if from < 0 || from >= len(l.cols) || to < 0 || to >= len(l.cols) || from == to {
		return false
	}
	tc := l.cols[from]
	l.cols = slices.Delete(l.cols, from, from+1)
	l.cols = slices.Insert(l.cols, to, tc)
	l.custom = true
	return true
}

func (l *tableLevel) resetCols() {
	l.cols = l.tbl.ColumnsByFrequency()
	l.hidden = nil
	l.custom = false
}

func (l *tableLevel) dropIndex(contentX int) int {
	pos := 0
	for d, tc := range l.cols {
		w := l.colW[tc]
		if contentX < pos+w/2 {
			return d
		}
		pos += w
	}
	return len(l.cols)
}

func (l *tableLevel) adopt(old *tableLevel) {
	byName := make(map[string]int, len(l.tbl.Columns))
	for i, c := range l.tbl.Columns {
		byName[c.Name] = i
	}
	if old.custom {
		var cols []int
		seen := make(map[int]bool, len(l.cols))
		for _, tc := range old.cols {
			if tc < len(old.tbl.Columns) {
				if i, ok := byName[old.tbl.Columns[tc].Name]; ok && !seen[i] {
					cols = append(cols, i)
					seen[i] = true
				}
			}
		}
		for _, tc := range l.cols {
			if !seen[tc] {
				cols = append(cols, tc)
			}
		}
		l.cols = cols
		l.custom = true
	}
	for _, tc := range old.hidden {
		if tc < len(old.tbl.Columns) {
			if i, ok := byName[old.tbl.Columns[tc].Name]; ok {
				if d := slices.Index(l.cols, i); d >= 0 {
					l.hideCol(d)
				}
			}
		}
	}
	switch {
	case old.sortCol == sortByIndex:
		l.sortCol, l.sortDesc = sortByIndex, old.sortDesc
	case old.sortCol >= 0 && old.sortCol < len(old.tbl.Columns):
		if i, ok := byName[old.tbl.Columns[old.sortCol].Name]; ok && slices.Contains(l.cols, i) {
			l.sortCol, l.sortDesc = i, old.sortDesc
		}
	}
	l.scrollX, l.scrollY = old.scrollX, old.scrollY
}

func tableTruncationNote(tbl *jsontable.Table) string {
	switch {
	case !tbl.Truncated:
		return ""
	case tbl.SourceRows > tbl.Rows():
		return "Showing the first " + strconv.Itoa(tbl.Rows()) + " of " + strconv.Itoa(tbl.SourceRows) + " rows: the table is too large to show in full"
	}
	return "The table is too large to show in full: some columns or values are left out"
}

func (v *tableView) paintNote(gtx layout.Context, th *material.Theme, rect image.Rectangle, note string) {
	defer clip.Rect(rect).Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, theme.BgSecondary, clip.Rect(rect).Op())
	paint.FillShape(gtx.Ops, tableGridColor(), clip.Rect(image.Rect(rect.Min.X, rect.Min.Y, rect.Max.X, rect.Min.Y+1)).Op())
	v.paintText(gtx, th, rect, note, theme.FgMuted, false, false)
}

func (v *tableView) release() {
	if l := v.levels; len(l) > 0 {
		root := l[0]
		names := make([]jsontable.Column, len(root.tbl.Columns))
		for i, c := range root.tbl.Columns {
			names[i] = jsontable.Column{Name: c.Name}
		}
		v.kept = &tableLevel{
			tbl: &jsontable.Table{Columns: names}, cols: root.cols, hidden: root.hidden, custom: root.custom,
			sortCol: root.sortCol, sortDesc: root.sortDesc, scrollX: root.scrollX, scrollY: root.scrollY,
		}
	}
	v.levels = nil
	v.built, v.building = false, false
	v.results = nil
	v.seq++
	v.MenuOpen = false
	if v.Preview.Open {
		v.Preview.Close()
	}
}

func buildTable(src []byte) (*jsontable.Table, string) {
	tbl, err := jsontable.Build(src)
	if err != nil {
		return nil, err.Error()
	}
	return tbl, ""
}

func (v *tableView) sync(src []byte, gen uint64, win *app.Window) {
	v.poll()
	if (v.built || v.building) && v.gen == gen && v.size == len(src) {
		return
	}
	v.gen = gen
	v.size = len(src)
	v.seq++
	v.err = ""
	if len(bytes.TrimSpace(src)) == 0 {
		v.levels = nil
		v.built = true
		v.building = false
		v.err = "empty"
		return
	}
	data := bytes.Clone(src)
	if len(src) <= tableSyncBuildMax {
		tbl, err := buildTable(data)
		v.apply(tbl, err)
		return
	}
	v.building = true
	v.results = make(chan tableBuildResult, 1)
	seq := v.seq
	results := v.results
	go func() {
		tbl, err := buildTable(data)
		results <- tableBuildResult{seq: seq, tbl: tbl, err: err}
		if win != nil {
			win.Invalidate()
		}
	}()
}

func (v *tableView) poll() {
	if v.results == nil {
		return
	}
	for {
		select {
		case res := <-v.results:
			if res.seq != v.seq {
				continue
			}
			v.apply(res.tbl, res.err)
		default:
			return
		}
	}
}

func (v *tableView) apply(tbl *jsontable.Table, err string) {
	v.building = false
	v.built = true
	v.MenuOpen = false
	if v.Preview.Open {
		v.Preview.Close()
	}
	if err != "" {
		v.levels = nil
		v.err = err
		return
	}
	prev := v.levels
	if len(prev) == 0 && v.kept != nil {
		prev = []*tableLevel{v.kept}
	}
	v.kept = nil
	v.levels = []*tableLevel{newTableLevel(tbl)}
	if len(prev) > 0 {
		v.levels[0].adopt(prev[0])
	}
}

func (v *tableView) applyFilter(l *tableLevel) {
	filter := v.filter
	if l.inherits {
		if filter == l.inherit {
			filter = ""
		} else {
			l.inherits = false
		}
	}
	l.refreshOrder(filter)
}

func (l *tableLevel) refreshOrder(filter string) {
	if l.order != nil && l.filter == filter {
		return
	}
	l.filter = filter
	t := l.tbl
	var base []int
	if l.sortCol == noSort {
		base = make([]int, t.Rows())
		for i := range base {
			base[i] = i
		}
	} else {
		base = t.Order(l.sortCol, l.sortDesc)
	}
	if filter != "" {
		kept := base[:0]
		for _, r := range base {
			if t.RowMatches(r, filter) {
				kept = append(kept, r)
			}
		}
		base = kept
	}
	l.order = base
	if l.selRow >= len(l.order) {
		l.selRow = len(l.order) - 1
	}
	if l.selAnch >= len(l.order) {
		l.selAnch = len(l.order) - 1
	}
}

func (l *tableLevel) setSort(col int) {
	switch {
	case l.sortCol != col:
		l.sortCol, l.sortDesc = col, false
	case !l.sortDesc:
		l.sortDesc = true
	default:
		l.sortCol, l.sortDesc = noSort, false
	}
	l.order = nil
	l.clearSel()
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

func (l *tableLevel) measure(adv, padX int) {
	if l.measured.sized && l.measured.adv == adv {
		return
	}
	l.measured = fixedAdv{adv: adv, sized: true}
	t := l.tbl
	sample := min(t.Rows(), tableSampleRows)
	l.colW = make([]int, len(t.Columns))
	for c, col := range t.Columns {
		chars := runeLen(col.Name) + 2
		for r := range sample {
			s, cut := t.Display(t.Cell(r, c), tableMaxColChars)
			n := runeLen(s)
			if cut {
				n = tableMaxColChars
			}
			chars = max(chars, n)
		}
		chars = min(max(chars, tableMinColChars), tableMaxColChars)
		l.colW[c] = chars*adv + 2*padX
	}
	chars := len(strconv.Itoa(max(t.Rows()-1, 0))) + 1
	if t.Keyed() {
		chars = 3
		for r := range min(t.Rows(), tableSampleRows*4) {
			chars = max(chars, min(runeLen(t.RowLabel(r)), tableMaxLabelChars))
		}
	}
	l.idxW = max(chars, 2)*adv + 2*padX
}

func (l *tableLevel) colWidth(d int) int {
	tc := l.tcol(d)
	if tc < 0 || tc >= len(l.colW) {
		return 0
	}
	return l.colW[tc]
}

func (l *tableLevel) contentW() int {
	w := 0
	for d := range l.cols {
		w += l.colWidth(d)
	}
	return w
}

func (l *tableLevel) colAt(x int) (int, int) {
	pos := 0
	for d := range l.cols {
		cw := l.colWidth(d)
		if x < pos+cw {
			return d, pos
		}
		pos += cw
	}
	return -1, pos
}

func (l *tableLevel) colX(col int) int {
	pos := 0
	for d := 0; d < col && d < len(l.cols); d++ {
		pos += l.colWidth(d)
	}
	return pos
}

func (v *tableView) drill(row, col int) bool {
	l := v.level()
	if l == nil {
		return false
	}
	v.applyFilter(l)
	if row < 0 || row >= len(l.order) || col < -1 || col >= len(l.cols) {
		return false
	}
	dataRow := l.order[row]
	cell := l.tbl.RowCell(dataRow)
	if col >= 0 {
		cell = l.tbl.Cell(dataRow, l.cols[col])
	}
	if !cell.Nested() || cell.N == 0 {
		return false
	}
	sub, err := jsontable.BuildCell(l.tbl.Src, cell)
	if err != nil {
		return false
	}
	nl := newTableLevel(sub)
	nl.inherit, nl.inherits = v.filter, v.filter != ""
	v.levels = append(v.levels, nl)
	v.MenuOpen = false
	return true
}

func (v *tableView) up(to int) {
	if to < 0 || to >= len(v.levels)-1 {
		return
	}
	v.levels = v.levels[:to+1]
	v.MenuOpen = false
}

func (v *tableView) cellRect(l *tableLevel, row, col int) image.Rectangle {
	y := v.headerH + row*v.rowH - l.scrollY
	if col < 0 {
		return image.Rect(0, y, l.idxW, y+v.rowH)
	}
	x := l.idxW + l.colX(col) - l.scrollX
	return image.Rect(x, y, x+l.colWidth(col), y+v.rowH)
}

func (v *tableView) hit(l *tableLevel, pos image.Point) (row, col int, header bool) {
	if pos.Y < v.headerH {
		header = true
		row = -1
	} else {
		row = (pos.Y - v.headerH + l.scrollY) / v.rowH
		if row >= len(l.order) {
			row = -2
		}
	}
	if pos.X < l.idxW {
		return row, -1, header
	}
	col, _ = l.colAt(pos.X - l.idxW + l.scrollX)
	if col < 0 {
		col = -2
	}
	return row, col, header
}

func (v *tableView) resizeHandleAt(l *tableLevel, x int) int {
	grab := v.padX
	pos := l.idxW - l.scrollX
	for d := range l.cols {
		pos += l.colWidth(d)
		if pos-grab <= x && x <= pos+grab && pos > l.idxW {
			return d
		}
	}
	return -1
}

func (v *tableView) clampScroll(l *tableLevel) {
	maxY := max(len(l.order)*v.rowH-(v.gridSize.Y-v.headerH), 0)
	maxX := max(l.contentW()-(v.gridSize.X-l.idxW), 0)
	l.scrollY = min(max(l.scrollY, 0), maxY)
	l.scrollX = min(max(l.scrollX, 0), maxX)
}

func (v *tableView) reveal(l *tableLevel, row, col int) {
	if row >= 0 {
		top := row * v.rowH
		viewH := v.gridSize.Y - v.headerH
		if top < l.scrollY {
			l.scrollY = top
		} else if top+v.rowH > l.scrollY+viewH {
			l.scrollY = top + v.rowH - viewH
		}
	}
	if col >= 0 && col < len(l.cols) {
		left := l.colX(col)
		cw := l.colWidth(col)
		viewW := v.gridSize.X - l.idxW
		if left < l.scrollX {
			l.scrollX = left
		} else if left+cw > l.scrollX+viewW {
			l.scrollX = left + cw - viewW
		}
	}
	v.clampScroll(l)
}

func (v *tableView) copyText(l *tableLevel, row, col int) string {
	if row < 0 || row >= len(l.order) {
		return ""
	}
	dataRow := l.order[row]
	if col < 0 {
		return l.tbl.RowLabel(dataRow)
	}
	return l.tbl.CopyText(l.tbl.Cell(dataRow, l.tcol(col)))
}

func writeClipboard(gtx layout.Context, s string) {
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
}

func (v *tableView) events(gtx layout.Context, win *app.Window) {
	l := v.level()
	if l == nil {
		return
	}
	v.resizeEvents(gtx, l, win)
	v.headerEvents(gtx, l, win)
	v.selectEvents(gtx, l, win)
	for {
		ev, ok := v.click.Update(gtx.Source)
		if !ok {
			break
		}
		pos := image.Pt(int(ev.Position.X), int(ev.Position.Y))
		row, col, header := v.hit(l, pos)
		switch ev.Kind {
		case gesture.KindPress:
			v.noClick = false
			gtx.Execute(key.FocusCmd{Tag: v})
		case gesture.KindClick:
			if v.noClick {
				v.noClick = false
				continue
			}
			switch {
			case header && col >= -1 && ev.NumClicks >= 2:
				l.setSort(l.sortKey(col))
			case header && col >= 0:
				l.selectCol(l.cols[col])
			case header && col == -1:
				l.selectAll()
			case !header && row >= 0 && ev.NumClicks >= 2:
				v.drill(row, col)
			}
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &v.ctxTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		pos := image.Pt(int(pe.Position.X), int(pe.Position.Y))
		row, col, header := v.hit(l, pos)
		switch {
		case header && col >= -1:
			gtx.Execute(key.FocusCmd{Tag: v})
			if col >= 0 {
				l.selectCol(l.cols[col])
			}
			v.openMenu(l, -1, col, pos, true)
		case !header && row >= 0:
			gtx.Execute(key.FocusCmd{Tag: v})
			if lo, hi := l.selRange(); lo == hi || !l.inSel(row) {
				l.selectRow(row, false)
			}
			v.openMenu(l, row, max(col, -1), pos, false)
		}
	}
	v.keys(gtx, l)
}

func nextPointer(gtx layout.Context, f pointer.Filter) (pointer.Event, bool) {
	for {
		ev, ok := gtx.Event(f)
		if !ok {
			return pointer.Event{}, false
		}
		if pe, ok := ev.(pointer.Event); ok {
			return pe, true
		}
	}
}

func (v *tableView) resizeEvents(gtx layout.Context, l *tableLevel, win *app.Window) {
	for {
		ev, ok := nextPointer(gtx, pointer.Filter{Target: &v.resizeTag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			if c := v.resizeHandleAt(l, int(ev.Position.X)); c >= 0 {
				v.resizing, v.resizeCol = true, c
				v.resizeFromX, v.resizeFromW = ev.Position.X, l.colWidth(c)
			}
		case pointer.Drag:
			if tc := l.tcol(v.resizeCol); v.resizing && tc >= 0 && tc < len(l.colW) {
				l.colW[tc] = max(v.resizeFromW+int(ev.Position.X-v.resizeFromX), tableMinColPx)
				v.clampScroll(l)
				if win != nil {
					win.Invalidate()
				}
			}
		case pointer.Release, pointer.Cancel:
			v.resizing = false
		}
	}
}

func (v *tableView) rowAtY(l *tableLevel, y int) int {
	if len(l.order) == 0 {
		return -1
	}
	row := (y - v.headerH + l.scrollY) / max(v.rowH, 1)
	if y < v.headerH {
		row = (l.scrollY - 1) / max(v.rowH, 1)
	}
	return min(max(row, 0), len(l.order)-1)
}

func (v *tableView) selectEvents(gtx layout.Context, l *tableLevel, win *app.Window) {
	for {
		ev, ok := nextPointer(gtx, pointer.Filter{Target: &v.selTag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			v.selDragging = false
			if !ev.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			row, _, header := v.hit(l, image.Pt(int(ev.Position.X), int(ev.Position.Y)))
			if header || row < 0 {
				continue
			}
			l.selectRow(row, ev.Modifiers.Contain(key.ModShift))
			v.selDragging = true
			v.selDragY = int(ev.Position.Y)
		case pointer.Drag:
			if v.selDragging {
				v.selDragY = int(ev.Position.Y)
				if win != nil {
					win.Invalidate()
				}
			}
		case pointer.Release, pointer.Cancel:
			v.selDragging = false
		}
	}
}

func (v *tableView) applySelDrag(gtx layout.Context, l *tableLevel) {
	if !v.selDragging || l.selRow < 0 {
		return
	}
	y := v.selDragY
	switch {
	case y < v.headerH && l.scrollY > 0:
		l.scrollY -= v.rowH
	case y >= v.gridSize.Y:
		l.scrollY += v.rowH
	default:
		l.selRow = v.rowAtY(l, y)
		return
	}
	v.clampScroll(l)
	l.selRow = v.rowAtY(l, min(max(y, v.headerH), v.gridSize.Y-1))
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(30 * time.Millisecond)})
}

func (v *tableView) trackFocus(gtx layout.Context, l *tableLevel) {
	focused := gtx.Focused(v)
	if v.hadFocus && !focused && !v.MenuOpen && !v.Preview.Open && !v.selDragging {
		l.clearSel()
	}
	v.hadFocus = focused
}

func (v *tableView) rowsJSON(l *tableLevel, lo, hi int) string {
	var b strings.Builder
	b.WriteByte('[')
	for r := lo; r <= hi && r < len(l.order); r++ {
		if r > lo {
			b.WriteByte(',')
		}
		b.Write(l.tbl.Raw(l.tbl.RowCell(l.order[r])))
	}
	b.WriteByte(']')
	return b.String()
}

func (v *tableView) copyColumn(l *tableLevel, tc int) string {
	var b strings.Builder
	for r, dataRow := range l.order {
		if r > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(l.tbl.CopyText(l.tbl.Cell(dataRow, tc)))
	}
	return b.String()
}

func (v *tableView) copySelection(l *tableLevel, col int) string {
	lo, hi := l.selRange()
	switch {
	case lo < 0:
		return ""
	case col < 0 && lo == hi:
		return string(l.tbl.Raw(l.tbl.RowCell(l.order[lo])))
	case col < 0:
		return v.rowsJSON(l, lo, hi)
	case lo == hi:
		return v.copyText(l, lo, col)
	}
	var b strings.Builder
	for r := lo; r <= hi; r++ {
		if r > lo {
			b.WriteByte('\n')
		}
		b.WriteString(v.copyText(l, r, col))
	}
	return b.String()
}

func (v *tableView) headerEvents(gtx layout.Context, l *tableLevel, win *app.Window) {
	slop := float32(gtx.Dp(unit.Dp(tableResizeGrabDp)))
	for {
		ev, ok := nextPointer(gtx, pointer.Filter{Target: &v.hdrTag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			v.hdrPress, v.colDragging = false, false
			if !ev.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			_, col, header := v.hit(l, image.Pt(int(ev.Position.X), int(ev.Position.Y)))
			if header && col >= 0 {
				v.hdrPress, v.hdrCol, v.hdrFromX = true, col, ev.Position.X
			}
		case pointer.Drag:
			if !v.hdrPress {
				continue
			}
			if !v.colDragging && (ev.Position.X-v.hdrFromX >= slop || v.hdrFromX-ev.Position.X >= slop) {
				v.colDragging = true
			}
			if v.colDragging {
				v.colDragX = int(ev.Position.X)
				if win != nil {
					win.Invalidate()
				}
			}
		case pointer.Release:
			if v.colDragging {
				to := l.dropIndex(v.colDragX - l.idxW + l.scrollX)
				if to > v.hdrCol {
					to--
				}
				l.moveCol(v.hdrCol, to)
				v.noClick = true
			}
			v.hdrPress, v.colDragging = false, false
		case pointer.Cancel:
			v.hdrPress, v.colDragging = false, false
		}
	}
}

func (v *tableView) keys(gtx layout.Context, l *tableLevel) {
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: v},
			key.Filter{Focus: v, Name: key.NameUpArrow, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NameDownArrow, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NameLeftArrow, Optional: key.ModAlt},
			key.Filter{Focus: v, Name: key.NameRightArrow},
			key.Filter{Focus: v, Name: key.NamePageUp, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NamePageDown, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NameHome, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameEnd, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameReturn},
			key.Filter{Focus: v, Name: key.NameEnter},
			key.Filter{Focus: v, Name: key.NameDeleteBackward},
			key.Filter{Focus: v, Name: "C", Required: key.ModShortcut},
			key.Filter{Focus: v, Name: "A", Required: key.ModShortcut},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		rows := len(l.order)
		page := max((v.gridSize.Y-v.headerH)/max(v.rowH, 1)-1, 1)
		row := l.selRow
		if row < 0 && rows > 0 {
			row = 0
		}
		step := max(v.adv*8, 1)
		switch ke.Name {
		case key.NameUpArrow:
			row--
		case key.NameDownArrow:
			row++
		case key.NameLeftArrow:
			if ke.Modifiers.Contain(key.ModAlt) {
				v.up(len(v.levels) - 2)
				return
			}
			l.scrollX -= step
			v.clampScroll(l)
			continue
		case key.NameRightArrow:
			l.scrollX += step
			v.clampScroll(l)
			continue
		case key.NamePageUp:
			row -= page
		case key.NamePageDown:
			row += page
		case key.NameHome:
			if !ke.Modifiers.Contain(key.ModShortcut) {
				l.scrollX = 0
				continue
			}
			row = 0
		case key.NameEnd:
			if !ke.Modifiers.Contain(key.ModShortcut) {
				l.scrollX = 1 << 30
				v.clampScroll(l)
				continue
			}
			row = rows - 1
		case key.NameReturn, key.NameEnter:
			v.drill(l.selRow, -1)
			return
		case key.NameDeleteBackward:
			v.up(len(v.levels) - 2)
			return
		case "C":
			switch {
			case l.selColT >= 0:
				writeClipboard(gtx, v.copyColumn(l, l.selColT))
			case l.selRow >= 0:
				writeClipboard(gtx, v.copySelection(l, -1))
			}
			continue
		case "A":
			l.selectAll()
			continue
		}
		if rows == 0 {
			continue
		}
		l.selectRow(min(max(row, 0), rows-1), ke.Modifiers.Contain(key.ModShift))
		v.reveal(l, l.selRow, -1)
	}
}

func (v *tableView) openMenu(l *tableLevel, row, col int, pos image.Point, header bool) {
	v.MenuOpen = true
	v.menuHeader = header
	v.menuTree.Reset()
	v.menuRow, v.menuCol = row, col
	v.menuPos = pos
	v.menuOrigin = menuOrigin{}
	if ws := widgets.GlobalWindowSize; ws.X > 0 && ws.Y > 0 {
		v.menuOrigin = menuOrigin{pt: image.Pt(int(widgets.GlobalPointerPos.X)-pos.X, int(widgets.GlobalPointerPos.Y)-pos.Y), ok: true}
	}
	v.menuSrc = previewSource{}
	if !header && col >= 0 {
		cell := l.tbl.Cell(l.order[row], l.tcol(col))
		if cell.Kind == jsontable.String {
			v.menuSrc = classifyPreview(l.tbl.Raw(cell))
		}
	}
	_, v.menuFailed = previewFailedReason(v.menuSrc.key)
}

func (v *tableView) menuCell(l *tableLevel) jsontable.Cell {
	if l == nil || v.menuRow < 0 || v.menuRow >= len(l.order) || v.menuCol < 0 {
		return jsontable.Cell{}
	}
	return l.tbl.Cell(l.order[v.menuRow], l.tcol(v.menuCol))
}

const tableMenuHiddenMax = 50

func (v *tableView) columnNodes(l *tableLevel) []widgets.MenuNode {
	col := v.menuCol
	cols := 0
	hidden := 0
	if l != nil {
		cols, hidden = len(l.cols), len(l.hidden)
	}
	show := widgets.MenuNode{Item: widgets.MenuItem{Label: "Show hidden columns", Disabled: hidden == 0}}
	if hidden > 0 {
		n := min(hidden, tableMenuHiddenMax)
		if len(v.showBtns) < n {
			v.showBtns = make([]widget.Clickable, n)
		}
		show.Children = append(show.Children,
			widgets.MenuNode{Item: widgets.MenuItem{Label: "Show all (" + strconv.Itoa(hidden) + ")", Click: &v.ShowAllBtn}},
			widgets.MenuNode{Item: widgets.MenuItem{Separator: true}},
		)
		for i := range n {
			show.Children = append(show.Children, widgets.MenuNode{Item: widgets.MenuItem{Label: l.tbl.Columns[l.hidden[i]].Name, Click: &v.showBtns[i], Mono: true}})
		}
	}
	return []widgets.MenuNode{
		{Item: widgets.MenuItem{Label: "Hide column", Click: &v.HideBtn, Disabled: col < 0 || col >= cols || cols <= 1}},
		{Item: widgets.MenuItem{Label: "Move left", Click: &v.MoveLBtn, Icon: widgets.IconChevronL, Disabled: col <= 0 || col >= cols}},
		{Item: widgets.MenuItem{Label: "Move right", Click: &v.MoveRBtn, Icon: widgets.IconChevronR, Disabled: col < 0 || col >= cols-1}},
		show,
		{Item: widgets.MenuItem{Label: "Reset columns", Click: &v.ResetBtn, Icon: widgets.IconRefresh, Disabled: l == nil || (!l.custom && hidden == 0)}},
	}
}

func (v *tableView) menuRows(l *tableLevel) int {
	if l == nil || v.menuHeader {
		return 0
	}
	if lo, hi := l.selRange(); lo >= 0 && l.inSel(v.menuRow) {
		return hi - lo + 1
	}
	return 1
}

func (v *tableView) menuNodes() []widgets.MenuNode {
	l := v.level()
	if v.menuHeader {
		return v.columnNodes(l)
	}
	cell := v.menuCell(l)
	icon := widgets.IconGallery
	if v.menuFailed && v.menuSrc.kind != previewNone {
		icon = widgets.IconPreviewBad
	}
	n := v.menuRows(l)
	copyValueLabel, copyRowLabel := "Copy value", "Copy row as JSON"
	if n > 1 {
		copyValueLabel = "Copy " + strconv.Itoa(n) + " values"
		copyRowLabel = "Copy " + strconv.Itoa(n) + " rows as JSON"
	}
	canOpen := cell.Nested() && cell.N > 0
	if v.menuCol < 0 && l != nil && v.menuRow >= 0 && v.menuRow < len(l.order) {
		rc := l.tbl.RowCell(l.order[v.menuRow])
		canOpen = rc.Nested() && rc.N > 0
	}
	nodes := []widgets.MenuNode{
		{Item: widgets.MenuItem{Label: copyValueLabel, Click: &v.CopyBtn, Icon: widgets.IconDup, Disabled: n == 1 && v.menuCol >= 0 && cell.Kind == jsontable.Missing}},
		{Item: widgets.MenuItem{Label: copyRowLabel, Click: &v.CopyRowBtn}},
		{Item: widgets.MenuItem{Label: "Copy column name", Click: &v.CopyPathBtn, Disabled: v.menuCol < 0}},
		{Item: widgets.MenuItem{Separator: true}},
		{Item: widgets.MenuItem{Label: "Open", Click: &v.OpenBtn, Icon: widgets.IconChevronR, Disabled: !canOpen}},
		{Item: widgets.MenuItem{Label: "Preview", Click: &v.PreviewBtn, Icon: icon, Disabled: v.menuSrc.kind == previewNone}},
		{Item: widgets.MenuItem{Separator: true}},
	}
	return append(nodes, v.columnNodes(l)...)
}

func (v *tableView) menuItems() []widgets.MenuItem {
	var out []widgets.MenuItem
	for _, n := range v.menuNodes() {
		out = append(out, n.Item)
	}
	return out
}

func (v *tableView) menuActions(gtx layout.Context, win *app.Window) {
	l := v.level()
	done := func() {
		v.MenuOpen = false
		gtx.Execute(key.FocusCmd{Tag: v})
	}
	for v.CopyBtn.Clicked(gtx) {
		done()
		switch {
		case l == nil:
		case v.menuRows(l) > 1:
			writeClipboard(gtx, v.copySelection(l, v.menuCol))
		default:
			writeClipboard(gtx, v.copyText(l, v.menuRow, v.menuCol))
		}
	}
	for v.CopyRowBtn.Clicked(gtx) {
		done()
		switch {
		case l == nil || v.menuRow < 0 || v.menuRow >= len(l.order):
		case v.menuRows(l) > 1:
			lo, hi := l.selRange()
			writeClipboard(gtx, v.rowsJSON(l, lo, hi))
		default:
			writeClipboard(gtx, string(l.tbl.Raw(l.tbl.RowCell(l.order[v.menuRow]))))
		}
	}
	for v.CopyPathBtn.Clicked(gtx) {
		done()
		if l != nil {
			if tc := l.tcol(v.menuCol); tc >= 0 {
				writeClipboard(gtx, l.tbl.Columns[tc].Name)
			}
		}
	}
	for v.OpenBtn.Clicked(gtx) {
		done()
		v.drill(v.menuRow, v.menuCol)
	}
	for v.PreviewBtn.Clicked(gtx) {
		done()
		cell := v.menuCell(l)
		if v.menuSrc.kind != previewNone && cell.Kind == jsontable.String {
			v.Preview.StartSource(l.tbl.Raw(cell), v.menuSrc, v.gen, win)
		}
	}
	for v.HideBtn.Clicked(gtx) {
		done()
		if l != nil {
			l.hideCol(v.menuCol)
		}
	}
	for v.MoveLBtn.Clicked(gtx) {
		done()
		if l != nil {
			l.moveCol(v.menuCol, v.menuCol-1)
		}
	}
	for v.MoveRBtn.Clicked(gtx) {
		done()
		if l != nil {
			l.moveCol(v.menuCol, v.menuCol+1)
		}
	}
	for v.ShowAllBtn.Clicked(gtx) {
		done()
		if l != nil {
			l.showAll()
		}
	}
	for v.ResetBtn.Clicked(gtx) {
		done()
		if l != nil {
			l.resetCols()
		}
	}
	for i := range v.showBtns {
		for v.showBtns[i].Clicked(gtx) {
			done()
			if l != nil && i < len(l.hidden) {
				l.showCol(l.hidden[i])
			}
		}
	}
}

func (v *tableView) updatePreview(gtx layout.Context) {
	p := &v.Preview
	p.poll()
	if p.Open && p.gen != v.gen {
		p.Close()
	}
	if !p.Open {
		return
	}
	closeNow, refocus := p.events(gtx, v)
	for p.CloseBtn.Clicked(gtx) {
		closeNow = true
	}
	if closeNow || p.CloseBtn.Pressed() {
		refocus = true
	}
	if refocus && !gtx.Focused(v) {
		gtx.Execute(key.FocusCmd{Tag: v})
	}
	if closeNow {
		p.Close()
	}
}

type tableStyle struct {
	View     *tableView
	Src      []byte
	Gen      uint64
	Filter   string
	Window   *app.Window
	Shaper   *text.Shaper
	TextSize unit.Sp
}

func (s tableStyle) Layout(gtx layout.Context, th *material.Theme) layout.Dimensions {
	v := s.View
	v.sync(s.Src, s.Gen, s.Window)
	v.updatePreview(gtx)
	v.menuActions(gtx, s.Window)
	size := gtx.Constraints.Max
	if size.X <= 0 || size.Y <= 0 {
		return layout.Dimensions{Size: size}
	}
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, widgets.KVSurface(), clip.Rect{Max: size}.Op())
	event.Op(gtx.Ops, v)

	textSize := s.TextSize
	if textSize <= 0 {
		textSize = settings.BodyTextSize
	}
	adv := measureMonoAdvance(s.Shaper, widgets.MonoFont, textSize, gtx).Ceil()
	if adv <= 0 {
		adv = max(gtx.Sp(textSize)*6/10, 1)
	}
	v.adv = adv
	v.padX = gtx.Dp(unit.Dp(6))
	v.rowH = max(gtx.Sp(textSize)*3/2+gtx.Dp(unit.Dp(4)), gtx.Dp(unit.Dp(18)))
	v.headerH = v.rowH

	if v.building {
		return s.message(gtx, th, "Building table…")
	}
	l := v.level()
	if l == nil {
		return layout.Dimensions{Size: size}
	}
	if v.filter != s.Filter {
		v.filter = s.Filter
	}
	v.applyFilter(l)
	l.measure(adv, v.padX)

	grid := image.Rect(0, 0, size.X, size.Y)
	if note := tableTruncationNote(l.tbl); note != "" && size.Y > 3*v.rowH {
		grid.Max.Y -= v.rowH
		v.paintNote(gtx, th, image.Rect(0, grid.Max.Y, size.X, size.Y), note)
	}
	tr := op.Offset(grid.Min).Push(gtx.Ops)
	ggtx := gtx
	ggtx.Constraints = layout.Exact(grid.Size())
	v.layoutGrid(ggtx, th, l, s.Window)
	tr.Pop()

	if v.MenuOpen {
		v.layoutMenu(gtx, th, grid.Min)
	}
	v.Preview.layout(gtx, th, v)
	return layout.Dimensions{Size: size}
}

func (s tableStyle) message(gtx layout.Context, th *material.Theme, msg string) layout.Dimensions {
	size := gtx.Constraints.Max
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = max(size.X-gtx.Dp(unit.Dp(24)), 0)
		lbl := widgets.MonoLabel(th, unit.Sp(12), msg)
		lbl.Color = theme.FgHint
		lbl.Alignment = text.Middle
		return lbl.Layout(gtx)
	})
}

func capRunesEllipsis(s string, n int) (string, bool) {
	if n <= 0 {
		return "", runeLen(s) > 0
	}
	if runeLen(s) <= n {
		return s, false
	}
	i, count := 0, 0
	for i < len(s) && count < n-1 {
		_, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		count++
	}
	return s[:i] + "…", true
}

func tableSelTint() color.NRGBA {
	return theme.WithAlpha(theme.Accent, 40)
}

func tableGridColor() color.NRGBA {
	return theme.Mix(theme.Border, theme.Fg, 0.22)
}

func (v *tableView) cellColor(cell jsontable.Cell) color.NRGBA {
	c := v.kindColor(cell)
	if c.A == 0 {
		return theme.Fg
	}
	return c
}

func (v *tableView) kindColor(cell jsontable.Cell) color.NRGBA {
	sp := theme.Syntax
	switch cell.Kind {
	case jsontable.String:
		return sp.String
	case jsontable.Number:
		return sp.Number
	case jsontable.Bool:
		return sp.Bool
	case jsontable.Null:
		return sp.Null
	case jsontable.Object, jsontable.Array:
		return theme.AccentText
	case jsontable.Template:
		return sp.Keyword
	}
	return theme.Fg
}

func (v *tableView) layoutGrid(gtx layout.Context, th *material.Theme, l *tableLevel, win *app.Window) {
	size := gtx.Constraints.Max
	v.gridSize = size
	rows := len(l.order)
	totalH := rows * v.rowH
	viewH := size.Y - v.headerH
	viewW := size.X - l.idxW
	totalW := l.contentW()

	dy := v.vScroll.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Vertical,
		pointer.ScrollRange{}, pointer.ScrollRange{Min: -l.scrollY, Max: max(totalH-viewH-l.scrollY, 0)})
	dx := v.hScroll.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Horizontal,
		pointer.ScrollRange{Min: -l.scrollX, Max: max(totalW-viewW-l.scrollX, 0)}, pointer.ScrollRange{})
	l.scrollY += dy
	l.scrollX += dx
	v.clampScroll(l)

	area := clip.Rect{Max: size}.Push(gtx.Ops)
	v.vScroll.Add(gtx.Ops)
	v.hScroll.Add(gtx.Ops)
	v.click.Add(gtx.Ops)
	event.Op(gtx.Ops, &v.ctxTag)
	event.Op(gtx.Ops, &v.selTag)
	key.InputHintOp{Tag: v, Hint: key.HintAny}.Add(gtx.Ops)
	area.Pop()

	v.events(gtx, win)
	l = v.level()
	if l == nil {
		return
	}
	v.applyFilter(l)
	l.measure(v.adv, v.padX)
	rows = len(l.order)
	v.clampScroll(l)
	v.applySelDrag(gtx, l)
	v.trackFocus(gtx, l)

	firstRow := l.scrollY / v.rowH
	lastRow := min((l.scrollY+viewH)/v.rowH, rows-1)
	firstCol, _ := l.colAt(l.scrollX)
	if firstCol < 0 {
		firstCol = len(l.cols)
	}

	stripe := theme.WithAlpha(theme.Fg, 8)
	grid := tableGridColor()
	selLo, selHi := l.selRange()
	selTint := tableSelTint()

	body := clip.Rect{Min: image.Pt(0, v.headerH), Max: size}.Push(gtx.Ops)
	for r := firstRow; r <= lastRow; r++ {
		y := v.headerH + r*v.rowH - l.scrollY
		if r%2 == 1 {
			paint.FillShape(gtx.Ops, stripe, clip.Rect{Min: image.Pt(0, y), Max: image.Pt(size.X, y+v.rowH)}.Op())
		}
		if r >= selLo && r <= selHi {
			paint.FillShape(gtx.Ops, selTint, clip.Rect{Min: image.Pt(0, y), Max: image.Pt(size.X, y+v.rowH)}.Op())
		}
	}
	cells := clip.Rect{Min: image.Pt(l.idxW, v.headerH), Max: size}.Push(gtx.Ops)
	for r := firstRow; r <= lastRow; r++ {
		dataRow := l.order[r]
		for c := firstCol; c < len(l.cols); c++ {
			rect := v.cellRect(l, r, c)
			if rect.Min.X >= size.X {
				break
			}
			tc := l.cols[c]
			cell := l.tbl.Cell(dataRow, tc)
			if tc == l.selColT {
				paint.FillShape(gtx.Ops, selTint, clip.Rect(rect).Op())
			}
			v.paintCellText(gtx, th, l, rect, cell, l.tbl.Columns[tc].Numeric())
		}
	}
	for c := firstCol; c < len(l.cols); c++ {
		x := l.idxW + l.colX(c) + l.colWidth(c) - l.scrollX
		if x >= size.X {
			break
		}
		paint.FillShape(gtx.Ops, grid, clip.Rect{Min: image.Pt(x-1, v.headerH), Max: image.Pt(x, v.headerH+min(totalH-l.scrollY, viewH))}.Op())
	}
	cells.Pop()
	idxBg := theme.WithAlpha(theme.BgSecondary, 200)
	paint.FillShape(gtx.Ops, idxBg, clip.Rect{Min: image.Pt(0, v.headerH), Max: image.Pt(l.idxW, size.Y)}.Op())
	for r := firstRow; r <= lastRow; r++ {
		rect := v.cellRect(l, r, -1)
		if r >= selLo && r <= selHi {
			paint.FillShape(gtx.Ops, selTint, clip.Rect(rect).Op())
		}
		dataRow := l.order[r]
		lbl := l.tbl.RowLabel(dataRow)
		col := theme.FgMuted
		if rc := l.tbl.RowCell(dataRow); !l.tbl.Keyed() && rc.Nested() && rc.N > 0 {
			col = theme.AccentText
		}
		v.paintText(gtx, th, rect, lbl, col, !l.tbl.Keyed(), false)
	}
	body.Pop()
	paint.FillShape(gtx.Ops, grid, clip.Rect{Min: image.Pt(l.idxW-1, 0), Max: image.Pt(l.idxW, size.Y)}.Op())

	v.layoutHeader(gtx, th, l, firstCol)
	v.layoutScrollbars(gtx, l, totalW, totalH, viewW, viewH, win)
	if rows == 0 {
		msg := "No rows"
		if l.filter != "" {
			msg = "No rows match the filter"
		}
		tr := op.Offset(image.Pt(0, v.headerH)).Push(gtx.Ops)
		mg := gtx
		mg.Constraints = layout.Exact(image.Pt(size.X, max(viewH, 0)))
		tableStyle{}.message(mg, th, msg)
		tr.Pop()
	}
}

func (v *tableView) layoutHeader(gtx layout.Context, th *material.Theme, l *tableLevel, firstCol int) {
	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, theme.BgSecondary, clip.Rect{Max: image.Pt(size.X, v.headerH)}.Op())
	paint.FillShape(gtx.Ops, tableGridColor(), clip.Rect{Min: image.Pt(0, v.headerH-1), Max: image.Pt(size.X, v.headerH)}.Op())
	arrow := func(col int) string {
		if l.sortCol != col {
			return ""
		}
		if l.sortDesc {
			return " ▼"
		}
		return " ▲"
	}
	hdr := clip.Rect{Min: image.Pt(l.idxW, 0), Max: image.Pt(size.X, v.headerH)}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &v.hdrTag)
	pass.Pop()
	for c := firstCol; c < len(l.cols); c++ {
		rect := v.cellRect(l, 0, c)
		rect.Min.Y, rect.Max.Y = 0, v.headerH
		if rect.Min.X >= size.X {
			break
		}
		tc := l.cols[c]
		if tc == l.selColT {
			paint.FillShape(gtx.Ops, tableSelTint(), clip.Rect(rect).Op())
		}
		if v.colDragging && c == v.hdrCol {
			paint.FillShape(gtx.Ops, theme.WithAlpha(theme.Accent, 40), clip.Rect(rect).Op())
		}
		v.paintText(gtx, th, rect, l.tbl.Columns[tc].Name+arrow(tc), theme.Fg, false, true)
		paint.FillShape(gtx.Ops, tableGridColor(), clip.Rect{Min: image.Pt(rect.Max.X-1, 0), Max: image.Pt(rect.Max.X, v.headerH)}.Op())
	}
	hdr.Pop()
	if v.colDragging {
		to := l.dropIndex(v.colDragX - l.idxW + l.scrollX)
		x := l.idxW + l.colX(to) - l.scrollX
		w := gtx.Dp(unit.Dp(2))
		lane := clip.Rect{Min: image.Pt(l.idxW, 0), Max: size}.Push(gtx.Ops)
		paint.FillShape(gtx.Ops, theme.Accent, clip.Rect{Min: image.Pt(x-w/2, 0), Max: image.Pt(x-w/2+w, size.Y)}.Op())
		lane.Pop()
	}
	name := "#"
	if l.tbl.Keyed() {
		name = "key"
	}
	v.paintText(gtx, th, image.Rect(0, 0, l.idxW, v.headerH), name+arrow(sortByIndex), theme.FgMuted, false, true)
	paint.FillShape(gtx.Ops, tableGridColor(), clip.Rect{Min: image.Pt(l.idxW-1, 0), Max: image.Pt(l.idxW, v.headerH)}.Op())

	grab := gtx.Dp(unit.Dp(tableResizeGrabDp))
	for c := firstCol; c < len(l.cols); c++ {
		x := l.idxW + l.colX(c) + l.colWidth(c) - l.scrollX
		if x > size.X+grab {
			break
		}
		if x <= l.idxW {
			continue
		}
		h := clip.Rect{Min: image.Pt(x-grab, 0), Max: image.Pt(x+grab, v.headerH)}.Push(gtx.Ops)
		pointer.CursorColResize.Add(gtx.Ops)
		event.Op(gtx.Ops, &v.resizeTag)
		h.Pop()
	}
}

func cellLabel(tbl *jsontable.Table, cell jsontable.Cell, maxChars int) string {
	s, _ := tbl.Display(cell, maxChars+1)
	s, _ = capRunesEllipsis(s, maxChars)
	return s
}

func (v *tableView) paintCellText(gtx layout.Context, th *material.Theme, l *tableLevel, rect image.Rectangle, cell jsontable.Cell, numeric bool) {
	if cell.Kind == jsontable.Missing {
		return
	}
	maxChars := max((rect.Dx()-2*v.padX)/max(v.adv, 1), 1)
	s := cellLabel(l.tbl, cell, maxChars)
	v.paintText(gtx, th, rect, s, v.cellColor(cell), numeric && cell.Kind == jsontable.Number, false)
}

func (v *tableView) paintText(gtx layout.Context, th *material.Theme, rect image.Rectangle, s string, col color.NRGBA, right, bold bool) {
	if s == "" || rect.Dx() <= 2*v.padX {
		return
	}
	maxChars := max((rect.Dx()-2*v.padX)/max(v.adv, 1), 1)
	if runeLen(s) > maxChars {
		s, _ = capRunesEllipsis(s, maxChars)
	}
	cl := clip.Rect(rect).Push(gtx.Ops)
	defer cl.Pop()
	lgtx := gtx
	lgtx.Constraints.Min = image.Point{}
	lgtx.Constraints.Max = image.Pt(rect.Dx()-2*v.padX, rect.Dy())
	m := op.Record(gtx.Ops)
	lbl := widgets.MonoLabel(th, settings.BodyTextSize, s)
	lbl.Color = col
	lbl.MaxLines = 1
	if bold {
		lbl.Font.Weight = 600
	}
	dims := lbl.Layout(lgtx)
	call := m.Stop()
	x := rect.Min.X + v.padX
	if right {
		x = rect.Max.X - v.padX - dims.Size.X
	}
	y := rect.Min.Y + (rect.Dy()-dims.Size.Y)/2
	tr := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	tr.Pop()
}

func (v *tableView) layoutScrollbars(gtx layout.Context, l *tableLevel, totalW, totalH, viewW, viewH int, win *app.Window) {
	size := gtx.Constraints.Max
	bar := gtx.Dp(unit.Dp(tableBarDp))
	minThumb := gtx.Dp(unit.Dp(20))
	thumbCol := theme.ScrollThumb
	if totalH > viewH && viewH > 0 {
		trackTop := v.headerH
		trackH := viewH
		thumbH := min(max(trackH*viewH/max(totalH, 1), minThumb), trackH)
		maxScroll := totalH - viewH
		thumbY := trackTop + (trackH-thumbH)*l.scrollY/max(maxScroll, 1)
		rect := image.Rect(size.X-bar-gtx.Dp(unit.Dp(2)), thumbY, size.X-gtx.Dp(unit.Dp(2)), thumbY+thumbH)
		for {
			e, ok := v.vDrag.Update(gtx.Metric, gtx.Source, gesture.Vertical)
			if !ok {
				break
			}
			switch e.Kind {
			case pointer.Press:
				v.dragY = e.Position.Y
			case pointer.Drag:
				delta := e.Position.Y - v.dragY
				v.dragY = e.Position.Y
				if trackH > thumbH {
					l.scrollY += int(delta * float32(maxScroll) / float32(trackH-thumbH))
					v.clampScroll(l)
					if win != nil {
						win.Invalidate()
					}
				}
			}
		}
		grab := clip.Rect(image.Rect(size.X-bar-gtx.Dp(unit.Dp(4)), thumbY, size.X, thumbY+thumbH)).Push(gtx.Ops)
		pointer.CursorDefault.Add(gtx.Ops)
		v.vDrag.Add(gtx.Ops)
		grab.Pop()
		paint.FillShape(gtx.Ops, thumbCol, clip.UniformRRect(rect, bar/2).Op(gtx.Ops))
	}
	if totalW > viewW && viewW > 0 {
		trackL := l.idxW
		trackW := viewW
		thumbW := min(max(trackW*viewW/max(totalW, 1), minThumb), trackW)
		maxScroll := totalW - viewW
		thumbX := trackL + (trackW-thumbW)*l.scrollX/max(maxScroll, 1)
		rect := image.Rect(thumbX, size.Y-bar-gtx.Dp(unit.Dp(2)), thumbX+thumbW, size.Y-gtx.Dp(unit.Dp(2)))
		for {
			e, ok := v.hDrag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
			if !ok {
				break
			}
			switch e.Kind {
			case pointer.Press:
				v.dragX = e.Position.X
			case pointer.Drag:
				delta := e.Position.X - v.dragX
				v.dragX = e.Position.X
				if trackW > thumbW {
					l.scrollX += int(delta * float32(maxScroll) / float32(trackW-thumbW))
					v.clampScroll(l)
					if win != nil {
						win.Invalidate()
					}
				}
			}
		}
		grab := clip.Rect(image.Rect(thumbX, size.Y-bar-gtx.Dp(unit.Dp(4)), thumbX+thumbW, size.Y)).Push(gtx.Ops)
		pointer.CursorDefault.Add(gtx.Ops)
		v.hDrag.Add(gtx.Ops)
		grab.Pop()
		paint.FillShape(gtx.Ops, thumbCol, clip.UniformRRect(rect, bar/2).Op(gtx.Ops))
	}
}

func (v *tableView) layoutMenu(gtx layout.Context, th *material.Theme, gridOff image.Point) {
	gap := gtx.Dp(unit.Dp(4))
	anchor := v.menuPos.Add(gridOff).Add(image.Pt(gap, gap))
	place := widgets.MenuAnchor{Pt: anchor, Clamp: gtx.Constraints.Max}
	if ws := widgets.GlobalWindowSize; v.menuOrigin.ok && ws.X > 0 && ws.Y > 0 {
		origin := v.menuOrigin.pt.Sub(gridOff)
		gtx.Constraints.Max = ws
		defer op.Offset(image.Pt(-origin.X, -origin.Y)).Push(gtx.Ops).Pop()
		place = widgets.MenuAnchor{Pt: anchor.Add(origin), Clamp: ws}
	}
	widgets.DeferMenuTreeAt(gtx, th, &v.MenuOpen, place, widgets.MenuMinWidthDp, v.menuNodes(), &v.menuTree)
}

func searchFilter(box *SearchBox) string {
	if box == nil || !box.Open {
		return ""
	}
	return box.Editor.Text()
}

func (v *tableView) usable(src []byte, gen uint64, win *app.Window) bool {
	v.sync(src, gen, win)
	return v.building || v.level() != nil
}

func (t *RequestTab) respTableShown(win *app.Window) bool {
	if !t.TableEnabled || t.respBinary || t.isRequesting {
		return false
	}
	return t.RespTable.usable(t.RespEditor.Bytes(), t.RespEditor.TextGen(), win)
}

func (t *RequestTab) reqTableShown(win *app.Window) bool {
	return t.ReqTableEnabled && t.ReqTable.usable(t.ReqEditor.Bytes(), t.ReqEditor.TextGen(), win)
}

func (t *RequestTab) reqTableVisible(gtx layout.Context, win *app.Window) bool {
	usable := t.reqTableShown(win)
	if usable && !t.reqTableLive && gtx.Focused(&t.ReqEditor) {
		return false
	}
	t.reqTableLive = usable
	return usable
}

func (t *RequestTab) layoutRespTable(gtx layout.Context, th *material.Theme, win *app.Window) layout.Dimensions {
	return tableStyle{
		View:   &t.RespTable,
		Src:    t.RespEditor.Bytes(),
		Gen:    t.RespEditor.TextGen(),
		Filter: searchFilter(&t.RespSearch),
		Window: win,
		Shaper: th.Shaper,
	}.Layout(gtx, th)
}

func (t *RequestTab) layoutReqTable(gtx layout.Context, th *material.Theme, win *app.Window) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return tableStyle{
				View:   &t.ReqTable,
				Src:    t.ReqEditor.Bytes(),
				Gen:    t.ReqEditor.TextGen(),
				Filter: searchFilter(&t.ReqSearch),
				Window: win,
				Shaper: th.Shaper,
			}.Layout(gtx, th)
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return t.layoutSearchOverlay(gtx, th, &t.ReqSearch)
		}),
	)
}
