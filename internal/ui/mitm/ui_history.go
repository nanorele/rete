package mitm

import (
	"fmt"
	"image"
	"image/color"
	"sort"
	"strconv"
	"strings"
	"time"

	"rete/internal/ui/binview"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/event"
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

var histCols = [...]string{"#", "Method", "Host / Path", "Src", "Status", "Size", "Time"}

func histColWidth(i int) unit.Dp {
	switch i {
	case 0:
		return unit.Dp(40)
	case 1:
		return unit.Dp(66)
	case 2:
		return 0 // flex
	case 3:
		return unit.Dp(54)
	case 4:
		return unit.Dp(56)
	case 5:
		return unit.Dp(60)
	default:
		return unit.Dp(60)
	}
}

const (
	histHostCol   = 2
	histMoreDp    = 16
	histMoreBtnDp = 20
	histGapDp     = 6
	histHostMin   = 120
	listRowDp     = 28
	listHeaderDp  = 32
)

var rowBtnHover = color.NRGBA{R: 0x88, G: 0x88, B: 0x88, A: 0x44}

func vCentred(gtx layout.Context, h int, w layout.Widget) layout.Dimensions {
	cgtx := gtx
	cgtx.Constraints.Min.Y = 0
	macro := op.Record(gtx.Ops)
	d := w(cgtx)
	call := macro.Stop()
	h = max(h, d.Size.Y)
	off := op.Offset(image.Pt(0, (h-d.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	d.Size.Y = h
	return d
}

func rowBand(gtx layout.Context, bg color.NRGBA, minH unit.Dp, content layout.Widget) layout.Dimensions {
	fullW := gtx.Constraints.Max.X
	macro := op.Record(gtx.Ops)
	d := vCentred(gtx, gtx.Dp(minH), content)
	call := macro.Stop()
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(fullW, d.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(fullW, d.Size.Y)}
}

var histDropOrder = [...]int{3, 6, 5, 1, 0}

func listGutter(gtx layout.Context, th *material.Theme, list *widget.List) int {
	return gtx.Dp(material.Scrollbar(th, &list.Scrollbar).Width())
}

func overlayList(th *material.Theme, list *widget.List) material.ListStyle {
	l := material.List(th, list)
	l.AnchorStrategy = material.Overlay
	return l
}

func histVisibleCols(gtx layout.Context, avail int) (vis [len(histCols)]bool) {
	for i := range vis {
		vis[i] = true
	}
	need := func() int {
		n := 0
		for i, v := range vis {
			if !v {
				continue
			}
			n += gtx.Dp(unit.Dp(histGapDp))
			if i != histHostCol {
				n += gtx.Dp(histColWidth(i))
			}
		}
		return n
	}
	minHost := gtx.Dp(unit.Dp(histHostMin))
	for _, drop := range histDropOrder {
		if avail-need() >= minHost {
			break
		}
		vis[drop] = false
	}
	return vis
}

func (s *UIState) historyView(gtx layout.Context) layout.Dimensions {
	s.List.Axis = layout.Vertical

	flows := s.filteredFlows()
	rowW := gtx.Constraints.Max.X - listGutter(gtx, s.host.Theme, &s.List)
	s.histVis = histVisibleCols(gtx, rowW-2*gtx.Dp(unit.Dp(widgets.TableHInset))-gtx.Dp(unit.Dp(histMoreDp)))

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.historyHeader(gtx) }),
		layout.Rigid(widgets.HLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(flows) == 0 {
				clear(s.rowLive)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					msg := "No traffic captured yet"
					if s.Store.Len() > 0 {
						msg = "No flows match the filter"
					}
					lbl := material.Label(s.host.Theme, unit.Sp(12), msg)
					lbl.Color = theme.FgMuted
					return lbl.Layout(gtx)
				})
			}
			s.RowClicks = resetRowSlots(s.RowClicks, len(flows))
			s.RowMore = resetRowSlots(s.RowMore, len(flows))
			// Row events are polled in viewRowEvents (outside the List).
			live := false
			dims := overlayList(s.host.Theme, &s.List).Layout(gtx, len(flows), func(gtx layout.Context, i int) layout.Dimensions {
				w := s.flowRowWidgets(flows[i].ID)
				s.RowClicks[i], s.RowMore[i] = &w.Click, &w.More
				if flows[i].Live() && !flows[i].Started.IsZero() {
					live = true
				}
				return s.flowRow(gtx, flows[i], w, s.Selected == flows[i].ID)
			})
			s.rowLive, s.rowNext = s.rowNext, s.rowLive
			clear(s.rowNext)
			if live {
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
			}
			return dims
		}),
	)
}

// historyHeader is a sortable column header row.
func (s *UIState) historyHeader(gtx layout.Context) layout.Dimensions {
	hH := gtx.Dp(unit.Dp(listHeaderDp))
	fullW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: image.Pt(fullW, hH)}.Op())
	gtx.Constraints.Min.Y = hH
	gtx.Constraints.Max.Y = hH
	gtx.Constraints.Max.X = max(fullW-listGutter(gtx, s.host.Theme, &s.List), 0)
	gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, gtx.Constraints.Max.X)
	layout.Inset{Left: unit.Dp(widgets.TableHInset), Right: unit.Dp(widgets.TableHInset)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, 2*len(histCols)+1)
		for i := range histCols {
			i := i
			if !s.histVis[i] {
				continue
			}
			title := histCols[i]
			if s.SortColumn == title {
				if s.SortAsc {
					title += " ▲"
				} else {
					title += " ▼"
				}
			}
			cell := func(gtx layout.Context) layout.Dimensions {
				return s.SortClicks[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					al := text.Start
					if i >= 4 {
						al = text.End
					}
					lbl := material.Label(s.host.Theme, unit.Sp(10), title)
					lbl.Color = theme.FgMuted
					if s.SortClicks[i].Hovered() {
						lbl.Color = s.host.Theme.Fg
					}
					lbl.Font.Weight = font.Bold
					lbl.Alignment = al
					lbl.MaxLines = 1
					pointer.CursorPointer.Add(gtx.Ops)
					return vCentred(gtx, hH, lbl.Layout)
				})
			}
			w := histColWidth(i)
			if w == 0 {
				children = append(children, layout.Flexed(1, cell))
			} else {
				px := gtx.Dp(w)
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = px
					gtx.Constraints.Max.X = px
					return cell(gtx)
				}))
			}
			children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(histGapDp)}.Layout))
		}
		children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(histMoreDp)}.Layout))
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
	return layout.Dimensions{Size: image.Pt(fullW, hH)}
}

func (s *UIState) flowRow(gtx layout.Context, f *Flow, w *rowWidgets, selected bool) layout.Dimensions {
	clk, more := &w.Click, &w.More
	gutter := listGutter(gtx, s.host.Theme, &s.List)
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := theme.Bg
		if hl := highlightColor(f.Highlight); hl != (color.NRGBA{}) {
			bg = hl
		}
		if selected {
			bg = theme.AccentDim
		} else if clk.Hovered() {
			bg = theme.BgHover
		}
		fullW := gtx.Constraints.Max.X
		contentW := max(fullW-gutter, 0)
		pointer.CursorPointer.Add(gtx.Ops)
		event.Op(gtx.Ops, &w.ctx)
		hovered := clk.Hovered()
		dims := rowBand(gtx, bg, unit.Dp(listRowDp), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = contentW
			gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, contentW)
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(widgets.TableHInset), Right: unit.Dp(widgets.TableHInset)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				cells := []func(gtx layout.Context) layout.Dimensions{
					func(gtx layout.Context) layout.Dimensions {
						return textCell(s.host.Theme, fmt.Sprintf("%d", f.ID), text.Start, theme.FgMuted, false)(gtx)
					},
					methodCell(s.host.Theme, f.Method),
					hostCell(s.host.Theme, f),
					srcCell(s.host.Theme, f),
					statusCell(s.host.Theme, f),
					func(gtx layout.Context) layout.Dimensions {
						return textCell(s.host.Theme, humanSize(f.RespSize), text.End, theme.FgMuted, true)(gtx)
					},
					func(gtx layout.Context) layout.Dimensions {
						return textCell(s.host.Theme, humanDuration(f), text.End, theme.FgMuted, true)(gtx)
					},
				}
				children := make([]layout.FlexChild, 0, 2*len(cells)+1)
				for i := range cells {
					if !s.histVis[i] {
						continue
					}
					c := cells[i]
					w := histColWidth(i)
					if w == 0 {
						children = append(children, layout.Flexed(1, c))
					} else {
						px := gtx.Dp(w)
						children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = px
							gtx.Constraints.Max.X = px
							return c(gtx)
						}))
					}
					children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(histGapDp)}.Layout))
				}
				children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(histMoreDp)}.Layout))
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
		})
		bw := gtx.Dp(unit.Dp(histMoreBtnDp))
		centre := contentW - gtx.Dp(unit.Dp(widgets.TableHInset)) - gtx.Dp(unit.Dp(histMoreDp))/2
		st := op.Offset(image.Pt(centre-bw/2, 0)).Push(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints = layout.Exact(image.Pt(bw, dims.Size.Y))
		more.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
			col := theme.Transparent
			if hovered {
				col = theme.FgMuted
			}
			if more.Hovered() {
				col = s.host.Theme.Fg
				paint.FillShape(gtx.Ops, rowBtnHover, clip.Rect{Max: gtx.Constraints.Min}.Op())
			}
			pointer.CursorPointer.Add(gtx.Ops)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Dp(unit.Dp(histMoreDp))
				gtx.Constraints = layout.Exact(image.Pt(sz, sz))
				return widgets.IconMore.Layout(gtx, col)
			})
		})
		st.Pop()
		return dims
	})
}

func textCell(th *material.Theme, s string, al text.Alignment, col color.NRGBA, mono bool) func(layout.Context) layout.Dimensions {
	return func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th, unit.Sp(11), s)
		lbl.Alignment = al
		lbl.MaxLines = 1
		lbl.Color = col
		if mono {
			lbl.Font.Typeface = widgets.MonoTypeface
		}
		return lbl.Layout(gtx)
	}
}

func methodCell(th *material.Theme, method string) func(layout.Context) layout.Dimensions {
	return func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th, unit.Sp(11), method)
		lbl.Color = theme.MethodColor(method)
		lbl.Font.Weight = font.Bold
		lbl.MaxLines = 1
		return lbl.Layout(gtx)
	}
}

func hostCell(th *material.Theme, f *Flow) func(layout.Context) layout.Dimensions {
	return func(gtx layout.Context) layout.Dimensions {
		host := f.Host
		if f.Path != "" {
			host = f.Host + f.Path
		} else if f.Port != "" && f.Port != "80" && f.Port != "443" {
			host = f.Host + ":" + f.Port
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(11), host)
				lbl.MaxLines = 1
				lbl.Truncator = "…"
				lbl.Font.Typeface = widgets.MonoTypeface
				return lbl.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if f.Comment == "" {
					return layout.Dimensions{}
				}
				lbl := material.Label(th, unit.Sp(10), "  💬 "+f.Comment)
				lbl.Color = theme.FgMuted
				lbl.MaxLines = 1
				lbl.Truncator = "…"
				return lbl.Layout(gtx)
			}),
		)
	}
}

func srcCell(th *material.Theme, f *Flow) func(layout.Context) layout.Dimensions {
	return func(gtx layout.Context) layout.Dimensions {
		src := f.Src
		if src == "" {
			src = SrcForward
		}
		col := theme.FgMuted
		if src == SrcReverse {
			col = theme.Accent
		}
		lbl := material.Label(th, unit.Sp(10), src)
		lbl.Color = col
		lbl.MaxLines = 1
		lbl.Font.Typeface = widgets.MonoTypeface
		return lbl.Layout(gtx)
	}
}

func statusCell(th *material.Theme, f *Flow) func(layout.Context) layout.Dimensions {
	return func(gtx layout.Context) layout.Dimensions {
		var s string
		col := theme.FgMuted
		switch {
		case f.Error != "":
			s = "ERR"
			col = theme.Danger
		case f.StatusCode == 0:
			s = "…"
		default:
			s = strconv.Itoa(f.StatusCode)
			switch {
			case f.StatusCode >= 500:
				col = theme.Danger
			case f.StatusCode >= 400:
				col = theme.MethodPost
			case f.StatusCode >= 300:
				col = theme.Accent
			case f.StatusCode >= 200:
				col = theme.MethodGet
			}
		}
		lbl := material.Label(th, unit.Sp(11), s)
		lbl.Color = col
		lbl.Alignment = text.End
		lbl.MaxLines = 1
		lbl.Font.Typeface = widgets.MonoTypeface
		return lbl.Layout(gtx)
	}
}

func (s *UIState) filteredFlows() []*Flow {
	q := strings.TrimSpace(strings.ToLower(s.Filter.Text()))
	hideNoise := s.HideNoiseSw.Value
	key := flowFilterKey{rev: s.Store.Rev(), query: q, hideNoise: hideNoise, col: s.SortColumn, asc: s.SortAsc}
	if s.flowFilterValid && s.flowFilterKey == key {
		return s.flowFilterBuf
	}
	flows := s.Store.SnapshotMeta()

	var srcFilter, statusFilter, mimeFilter string
	var textTokens []string
	if q != "" {
		for _, tok := range strings.Fields(q) {
			switch {
			case strings.HasPrefix(tok, "src:"):
				srcFilter = strings.TrimPrefix(tok, "src:")
			case strings.HasPrefix(tok, "status:"):
				statusFilter = strings.TrimPrefix(tok, "status:")
			case strings.HasPrefix(tok, "mime:"):
				mimeFilter = strings.TrimPrefix(tok, "mime:")
			default:
				textTokens = append(textTokens, tok)
			}
		}
	}

	// SnapshotMeta hands back a cached slice, so filtering and sorting must
	// build into a buffer of our own rather than reordering it in place.
	out := s.flowFilterBuf[:0]
	for _, f := range flows {
		if hideNoise && isNoise(f) {
			continue
		}
		if srcFilter != "" {
			src := f.Src
			if src == "" {
				src = SrcForward
			}
			if !strings.Contains(src, srcFilter) {
				continue
			}
		}
		if statusFilter != "" && !strings.Contains(strconv.Itoa(f.StatusCode), statusFilter) {
			continue
		}
		if mimeFilter != "" {
			// mime not stored in meta snapshot; approximate via path extension
			if !strings.Contains(strings.ToLower(f.Path), mimeFilter) {
				continue
			}
		}
		if len(textTokens) > 0 {
			hay := strings.ToLower(f.Method + " " + f.Host + f.Path + " " + f.URL + " " + f.Comment)
			ok := true
			for _, t := range textTokens {
				if !strings.Contains(hay, t) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		out = append(out, f)
	}
	s.flowFilterBuf = out
	sortFlows(out, s.SortColumn, s.SortAsc)
	s.flowFilterKey = key
	s.flowFilterValid = true
	return out
}

var noiseExts = [...]string{
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico",
	".css", ".js", ".woff", ".woff2", ".ttf",
}

func isNoise(f *Flow) bool {
	p := pathOnly(f.Path)
	for _, ext := range noiseExts {
		if len(p) >= len(ext) && strings.EqualFold(p[len(p)-len(ext):], ext) {
			return true
		}
	}
	mime := f.respMime
	if mime == "" && f.RespHeaders != nil {
		mime = strings.ToLower(contentType(f.RespHeaders))
	}
	return noiseMime(mime)
}

func noiseMime(mime string) bool {
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = mime[:i]
	}
	mime = strings.TrimSpace(mime)
	switch {
	case mime == "":
		return false
	case strings.HasPrefix(mime, "image/"), strings.HasPrefix(mime, "font/"):
		return true
	case mime == "text/css", strings.HasSuffix(mime, "javascript"), strings.HasSuffix(mime, "ecmascript"):
		return true
	case strings.HasPrefix(mime, "application/font"), strings.HasPrefix(mime, "application/x-font"), mime == "application/vnd.ms-fontobject":
		return true
	}
	return false
}

func sortFlows(flows []*Flow, col string, asc bool) {
	less := func(a, b *Flow) bool {
		switch col {
		case "Method":
			return a.Method < b.Method
		case "Host / Path":
			if a.Host != b.Host {
				return a.Host < b.Host
			}
			return a.Path < b.Path
		case "Src":
			return a.Src < b.Src
		case "Status":
			return a.StatusCode < b.StatusCode
		case "Size":
			return a.RespSize < b.RespSize
		case "Time":
			return a.Ended.Sub(a.Started) < b.Ended.Sub(b.Started)
		default:
			return a.ID < b.ID
		}
	}
	sort.SliceStable(flows, func(i, j int) bool {
		if asc {
			return less(flows[i], flows[j])
		}
		return less(flows[j], flows[i])
	})
}

// ---------------------------------------------------------------------------
// annotations / export helpers
// ---------------------------------------------------------------------------

func annotateColorKeys() []string {
	return []string{"", "red", "orange", "yellow", "green", "blue"}
}

func highlightColor(key string) color.NRGBA {
	switch key {
	case "red":
		return color.NRGBA{R: 120, G: 40, B: 40, A: 255}
	case "orange":
		return color.NRGBA{R: 120, G: 80, B: 30, A: 255}
	case "yellow":
		return color.NRGBA{R: 110, G: 110, B: 30, A: 255}
	case "green":
		return color.NRGBA{R: 40, G: 100, B: 50, A: 255}
	case "blue":
		return color.NRGBA{R: 40, G: 70, B: 120, A: 255}
	}
	return color.NRGBA{}
}

func flowAsText(f *Flow, resp bool) string {
	var b strings.Builder
	if resp {
		fmt.Fprintf(&b, "%s\n", f.Status)
		for _, h := range f.RespHeaders {
			fmt.Fprintf(&b, "%s: %s\n", h[0], h[1])
		}
		b.WriteString("\n")
		writeBodyText(&b, f.RespBody, f.RespHeaders)
		return b.String()
	}
	fmt.Fprintf(&b, "%s %s %s\n", f.Method, f.Path, f.Version)
	for _, h := range f.ReqHeaders {
		fmt.Fprintf(&b, "%s: %s\n", h[0], h[1])
	}
	b.WriteString("\n")
	writeBodyText(&b, f.ReqBody, f.ReqHeaders)
	return b.String()
}

func writeBodyText(b *strings.Builder, body []byte, headers [][2]string) {
	if binview.IsBinary(body, contentType(headers)) {
		b.WriteString(binview.Format(body, binview.ModeHexDump))
		return
	}
	b.Write(body)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func asCurl(f *Flow) string {
	var b strings.Builder
	fmt.Fprintf(&b, "curl -X %s %s", f.Method, shellQuote(f.URL))
	for _, h := range f.ReqHeaders {
		if strings.EqualFold(h[0], "host") {
			continue
		}
		fmt.Fprintf(&b, " \\\n  -H %s", shellQuote(h[0]+": "+h[1]))
	}
	if len(f.ReqBody) > 0 {
		fmt.Fprintf(&b, " \\\n  --data-binary %s", shellQuote(string(f.ReqBody)))
	}
	return b.String()
}
