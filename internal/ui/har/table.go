package har

import (
	"image"
	"image/color"
	"net/url"
	"strconv"
	"strings"

	"rete/internal/har"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/semantic"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func (s *Section) requestsView(gtx layout.Context) layout.Dimensions {
	leftW, handleW, rightW := s.split(gtx)
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = leftW
			gtx.Constraints.Max.X = leftW
			d := s.requestTable(gtx)
			d.Size.X = leftW
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.splitHandle(gtx, handleW) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = rightW
			gtx.Constraints.Max.X = rightW
			return s.inspector(gtx)
		}),
	)
}

func (s *Section) split(gtx layout.Context) (leftW, handleW, rightW int) {
	totalW := gtx.Constraints.Max.X
	handleW = gtx.Dp(unit.Dp(6))

	minLeft, minRight := gtx.Dp(unit.Dp(240)), gtx.Dp(unit.Dp(280))
	clampLeft := func(w int) int {
		if w < minLeft {
			w = minLeft
		}
		if w > totalW-handleW-minRight {
			w = totalW - handleW - minRight
		}
		if w < 0 {
			w = 0
		}
		return w
	}
	leftFromRatio := func() int {
		return clampLeft(int(float32(totalW)*s.SplitRatio) - handleW/2)
	}

	var moved bool
	var finalX float32
	for {
		e, ok := s.SplitDrag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		pos := e.Position.X + float32(s.leftDrawn)
		switch e.Kind {
		case pointer.Press:
			s.SplitDragX = pos
			s.splitPx = float32(leftFromRatio())
		case pointer.Drag:
			finalX = pos
			moved = true
		}
	}
	if moved && totalW > 0 {
		s.splitPx += finalX - s.SplitDragX
		s.SplitDragX = finalX
		left := clampLeft(int(s.splitPx + 0.5))
		s.SplitRatio = (float32(left) + float32(handleW)/2) / float32(totalW)
		s.host.Window.Invalidate()
	}

	if handleW > totalW {
		handleW = totalW
	}
	leftW = leftFromRatio()
	s.leftDrawn = leftW
	rightW = totalW - leftW - handleW
	if rightW < 0 {
		rightW = 0
	}
	return leftW, handleW, rightW
}

func (s *Section) splitHandle(gtx layout.Context, handleW int) layout.Dimensions {
	h := gtx.Constraints.Max.Y
	size := image.Pt(handleW, h)
	line := gtx.Dp(unit.Dp(1))
	lineCol := theme.Border
	if s.SplitDrag.Dragging() {
		lineCol = theme.Accent
	}
	paint.FillShape(gtx.Ops, lineCol, clip.Rect{Min: image.Pt((handleW-line)/2, 0), Max: image.Pt((handleW-line)/2+line, h)}.Op())
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	pointer.CursorColResize.Add(gtx.Ops)
	s.SplitDrag.Add(gtx.Ops)
	event.Op(gtx.Ops, &s.SplitDrag)
	return layout.Dimensions{Size: size}
}

const (
	colIndex = iota
	colMethod
	colStatus
	colDomain
	colFile
	colType
	colSize
)

var (
	tableKindsFull  = []int{colIndex, colMethod, colStatus, colDomain, colFile, colType, colSize}
	tableKindsMid   = []int{colIndex, colMethod, colStatus, colDomain, colFile, colSize}
	tableKindsSmall = []int{colIndex, colStatus, colFile, colSize}
	tableKindsTiny  = []int{colStatus, colFile}
)

const tableFlexMin = 48

func tableColumns() []widgets.TableColumn {
	return columnsFor(tableKindsFull)
}

func columnsFor(kinds []int) []widgets.TableColumn {
	all := map[int]widgets.TableColumn{
		colIndex:  {Title: "#", Width: unit.Dp(32), Align: text.Start},
		colMethod: {Title: "Method", Width: unit.Dp(56), Align: text.Start},
		colStatus: {Title: "Status", Width: unit.Dp(48), Align: text.Start},
		colDomain: {Title: "Domain", Width: unit.Dp(150), Min: unit.Dp(60), Align: text.Start},
		colFile:   {Title: "File", Width: 0, Align: text.Start},
		colType:   {Title: "Type", Width: unit.Dp(90), Min: unit.Dp(48), Align: text.Start},
		colSize:   {Title: "Size", Width: unit.Dp(64), Align: text.End},
	}
	out := make([]widgets.TableColumn, len(kinds))
	for i, k := range kinds {
		out[i] = all[k]
	}
	if len(kinds) < len(tableKindsFull) {
		for i, k := range kinds {
			if k == colDomain {
				out[i].Width = unit.Dp(120)
			}
		}
	}
	return out
}

func fixedPx(gtx layout.Context, kinds []int) int {
	sum := 0
	for _, c := range columnsFor(kinds) {
		sum += widgets.TableColPx(gtx, c.Width)
	}
	return sum
}

func (s *Section) tableFor(gtx layout.Context, contentW int) (*widgets.Table, []int) {
	fits := func(kinds []int, flexDp int) bool {
		return contentW >= fixedPx(gtx, kinds)+gtx.Dp(unit.Dp(float32(flexDp)))
	}
	slot, kinds := &s.tableTiny, tableKindsTiny
	switch {
	case fits(tableKindsFull, 120):
		slot, kinds = &s.Table, tableKindsFull
	case fits(tableKindsMid, 120):
		slot, kinds = &s.tableMid, tableKindsMid
	case fits(tableKindsSmall, 80):
		slot, kinds = &s.tableSmall, tableKindsSmall
	}
	if *slot == nil {
		*slot = widgets.NewTable(columnsFor(kinds))
	}
	flexIdx := 0
	for i, k := range kinds {
		if k == colFile {
			flexIdx = i
		}
	}
	if tableFlexWidth(gtx, *slot, contentW, flexIdx) < gtx.Dp(unit.Dp(tableFlexMin)) && contentW >= fixedPx(gtx, kinds)+gtx.Dp(unit.Dp(tableFlexMin)) {
		*slot = widgets.NewTable(columnsFor(kinds))
	}
	return *slot, kinds
}

func tableFlexWidth(gtx layout.Context, t *widgets.Table, contentW, flexIdx int) int {
	w := 0
	gtx.Constraints = layout.Constraints{Max: image.Pt(contentW, gtx.Constraints.Max.Y)}
	macro := op.Record(gtx.Ops)
	t.Row(gtx, func(i int) layout.Widget {
		if i != flexIdx {
			return nil
		}
		return func(gtx layout.Context) layout.Dimensions {
			w = gtx.Constraints.Max.X
			return layout.Dimensions{}
		}
	})
	macro.Stop()
	return w
}

func (s *Section) requestTable(gtx layout.Context) layout.Dimensions {
	th := s.host.Theme
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	entries := s.Doc.Entries
	vis := s.visibleIndices()
	if len(vis) == 0 {
		msg := "No requests in this archive"
		switch {
		case s.filter != "":
			msg = "No requests match the filter"
		case s.SelPageID != "":
			msg = "No requests for this page"
		}
		return centered(th, gtx, msg)
	}
	for i, clk := range s.reqSet.live {
		for clk.Clicked(gtx) {
			if i < len(entries) {
				s.SelReq = i
			}
		}
	}
	fullW := gtx.Constraints.Max.X
	gutter := gtx.Dp(material.Scrollbar(th, &s.ReqList.Scrollbar).Width())
	rowW := max(fullW-gutter, 0)
	tbl, kinds := s.tableFor(gtx, rowW-2*gtx.Dp(unit.Dp(widgets.TableHInset)))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: image.Pt(fullW, gtx.Dp(unit.Dp(24)))}.Op())
			gtx.Constraints.Max.X = rowW
			gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, rowW)
			d := tbl.Header(gtx, th)
			d.Size.X = fullW
			return d
		}),
		layout.Rigid(widgets.HLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(s.rowCache) != len(entries) {
				s.rowCache = buildRowCache(entries)
			}
			s.ReqRows = resetRowSlots(s.ReqRows, len(entries))
			if s.followEnd {
				s.followEnd = false
				s.ReqList.ScrollTo(len(vis) - 1)
			}
			l := material.List(th, &s.ReqList)
			l.AnchorStrategy = material.Overlay
			dims := l.Layout(gtx, len(vis), func(gtx layout.Context, row int) layout.Dimensions {
				i := vis[row]
				clk := s.reqSet.at(i)
				s.ReqRows[i] = clk
				return requestRow(gtx, th, tbl, kinds, &s.rowCache[i], &entries[i], clk, s.SelReq == i, gutter)
			})
			s.reqSet.commit()
			return dims
		}),
	)
}

type rowDisplay struct {
	index, domain, file, typ, size string
}

func rowFor(i int, e *har.Entry) rowDisplay {
	domain, file := SplitURL(e.Request.URL)
	return rowDisplay{
		index:  strconv.Itoa(i + 1),
		domain: domain,
		file:   file,
		typ:    shortType(e.ContentType()),
		size:   humanSize(entrySize(e)),
	}
}

func buildRowCache(entries []har.Entry) []rowDisplay {
	out := make([]rowDisplay, len(entries))
	for i := range entries {
		out[i] = rowFor(i, &entries[i])
	}
	return out
}

const listRowDp = 28

func rowBand(gtx layout.Context, bg color.NRGBA, minH unit.Dp, content layout.Widget) layout.Dimensions {
	fullW := gtx.Constraints.Max.X
	cgtx := gtx
	cgtx.Constraints.Min.Y = 0
	macro := op.Record(gtx.Ops)
	d := content(cgtx)
	call := macro.Stop()
	h := max(gtx.Dp(minH), d.Size.Y)
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(fullW, h)}.Op())
	off := op.Offset(image.Pt(0, (h-d.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: image.Pt(fullW, h)}
}

func requestRow(gtx layout.Context, th *material.Theme, t *widgets.Table, kinds []int, d *rowDisplay, e *har.Entry, clk *widget.Clickable, selected bool, gutter int) layout.Dimensions {
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := theme.Bg
		if selected {
			bg = theme.AccentDim
		} else if clk.Hovered() {
			bg = theme.BgHover
		}
		semantic.SelectedOp(selected).Add(gtx.Ops)
		contentW := max(gtx.Constraints.Max.X-gutter, 0)
		pointer.CursorPointer.Add(gtx.Ops)
		return rowBand(gtx, bg, unit.Dp(listRowDp), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = contentW
			gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, contentW)
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(widgets.TableHInset), Right: unit.Dp(widgets.TableHInset)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return t.Row(gtx, func(i int) layout.Widget {
					switch kinds[i] {
					case colIndex:
						return textCell(th, d.index, text.Start, theme.FgMuted, true)
					case colMethod:
						return methodCellW(th, e.Request.Method)
					case colStatus:
						return statusCellW(th, e.Response.Status)
					case colDomain:
						return textCell(th, d.domain, text.Start, theme.FgMuted, true)
					case colFile:
						return textCell(th, d.file, text.Start, th.Fg, true)
					case colType:
						return textCell(th, d.typ, text.Start, theme.FgMuted, false)
					default:
						return textCell(th, d.size, text.End, theme.FgMuted, true)
					}
				})
			})
		})
	})
}

func textCell(th *material.Theme, s string, al text.Alignment, col color.NRGBA, mono bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th, unit.Sp(11), s)
		lbl.Alignment = al
		lbl.MaxLines = 1
		lbl.Truncator = "…"
		lbl.Color = onRows(col)
		if mono {
			lbl.Font.Typeface = widgets.MonoTypeface
		}
		return lbl.Layout(gtx)
	}
}

func methodCellW(th *material.Theme, method string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th, unit.Sp(11), method)
		lbl.Color = onRows(theme.MethodColor(method))
		lbl.Font.Weight = font.Bold
		lbl.MaxLines = 1
		return lbl.Layout(gtx)
	}
}

func statusCellW(th *material.Theme, code int) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		s := "—"
		if code > 0 {
			s = strconv.Itoa(code)
		}
		lbl := material.Label(th, unit.Sp(11), s)
		lbl.Color = onRows(statusColor(code))
		lbl.MaxLines = 1
		lbl.Font.Typeface = widgets.MonoTypeface
		return lbl.Layout(gtx)
	}
}

func statusColor(code int) color.NRGBA {
	switch {
	case code >= 500:
		return theme.Danger
	case code >= 400:
		return theme.MethodPost
	case code >= 300:
		return theme.Accent
	case code >= 200:
		return theme.MethodGet
	default:
		return theme.FgMuted
	}
}

func SplitURL(rawURL string) (domain, file string) {
	u, err := url.Parse(rawURL)
	if err != nil || u == nil {
		return "", rawURL
	}
	domain = u.Host
	file = u.Path
	if u.RawQuery != "" {
		file += "?" + u.RawQuery
	}
	if file == "" || file == "/" {
		file = "/"
	}
	return domain, file
}

func shortType(mime string) string {
	if mime == "" {
		return ""
	}
	if i := strings.IndexByte(mime, '/'); i >= 0 {
		return mime[i+1:]
	}
	return mime
}

func entrySize(e *har.Entry) int64 {
	if e.Response.Content.Size > 0 {
		return e.Response.Content.Size
	}
	if e.Response.BodySize > 0 {
		return e.Response.BodySize
	}
	return int64(len(e.Response.Content.Text))
}
