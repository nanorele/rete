package mitm

import (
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
		return 0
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

func colPx(gtx layout.Context, w unit.Dp) int {
	px := gtx.Dp(w)
	if m := gtx.Metric; m.PxPerDp > 0 && m.PxPerSp > m.PxPerDp {
		px = int(float32(px)*m.PxPerSp/m.PxPerDp + 0.5)
	}
	return px
}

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
				n += colPx(gtx, histColWidth(i))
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
				px := colPx(gtx, w)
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
		hovered := clk.Hovered()
		bg := rowFill(f.Highlight, selected, hovered)
		muted := readable(theme.FgMuted, bg)
		fullW := gtx.Constraints.Max.X
		contentW := max(fullW-gutter, 0)
		pointer.CursorPointer.Add(gtx.Ops)
		event.Op(gtx.Ops, &w.ctx)
		dims := rowBand(gtx, bg, unit.Dp(listRowDp), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = contentW
			gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, contentW)
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(widgets.TableHInset), Right: unit.Dp(widgets.TableHInset)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				cells := []func(gtx layout.Context) layout.Dimensions{
					func(gtx layout.Context) layout.Dimensions {
						return textCell(s.host.Theme, strconv.FormatUint(f.ID, 10), text.Start, muted, false)(gtx)
					},
					methodCell(s.host.Theme, f.Method, bg),
					hostCell(s.host.Theme, f, bg),
					srcCell(s.host.Theme, f, bg),
					statusCell(s.host.Theme, f, bg),
					func(gtx layout.Context) layout.Dimensions {
						return textCell(s.host.Theme, humanSize(f.RespSize), text.End, muted, true)(gtx)
					},
					func(gtx layout.Context) layout.Dimensions {
						return textCell(s.host.Theme, humanDuration(f), text.End, muted, true)(gtx)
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
						px := colPx(gtx, w)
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
				col = rowMoreIcon(theme.FgMuted, bg, false)
			}
			if more.Hovered() {
				col = rowMoreIcon(s.host.Theme.Fg, bg, true)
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

func methodCell(th *material.Theme, method string, bg color.NRGBA) func(layout.Context) layout.Dimensions {
	return func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th, unit.Sp(11), method)
		lbl.Color = readable(theme.MethodColor(method), bg)
		lbl.Font.Weight = font.Bold
		lbl.MaxLines = 1
		return lbl.Layout(gtx)
	}
}

func hostCell(th *material.Theme, f *Flow, bg color.NRGBA) func(layout.Context) layout.Dimensions {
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
				lbl.Color = readable(th.Fg, bg)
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
				lbl.Color = readable(theme.FgMuted, bg)
				lbl.MaxLines = 1
				lbl.Truncator = "…"
				return lbl.Layout(gtx)
			}),
		)
	}
}

func srcCell(th *material.Theme, f *Flow, bg color.NRGBA) func(layout.Context) layout.Dimensions {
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
		lbl.Color = readable(col, bg)
		lbl.MaxLines = 1
		lbl.Font.Typeface = widgets.MonoTypeface
		return lbl.Layout(gtx)
	}
}

func statusCell(th *material.Theme, f *Flow, bg color.NRGBA) func(layout.Context) layout.Dimensions {
	return func(gtx layout.Context) layout.Dimensions {
		s, col := statusTone(f)
		if s == "" {
			s = strconv.Itoa(f.StatusCode)
		}
		lbl := material.Label(th, unit.Sp(11), s)
		lbl.Color = readable(col, bg)
		lbl.Alignment = text.End
		lbl.MaxLines = 1
		lbl.Font.Typeface = widgets.MonoTypeface
		return lbl.Layout(gtx)
	}
}

func matchFlows(flows []*Flow, q string, hideNoise bool, out []*Flow) []*Flow {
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
	return out
}

func (s *UIState) filteredFlows() []*Flow {
	q := strings.TrimSpace(strings.ToLower(s.Filter.Text()))
	hideNoise := s.HideNoiseSw.Value
	key := flowFilterKey{rev: s.Store.Rev(), query: q, hideNoise: hideNoise, col: s.SortColumn, asc: s.SortAsc}
	if s.flowFilterValid && s.flowFilterKey == key {
		return s.flowFilterBuf
	}
	flows := s.Store.SnapshotMeta()
	out := matchFlows(flows, q, hideNoise, s.flowFilterBuf[:0])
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
		b.WriteString(f.Status + "\n")
		for _, h := range f.RespHeaders {
			b.WriteString(h[0] + ": " + h[1] + "\n")
		}
		b.WriteString("\n")
		writeBodyText(&b, f.RespBody, f.RespHeaders)
		return b.String()
	}
	b.WriteString(f.Method + " " + f.Path + " " + f.Version + "\n")
	for _, h := range f.ReqHeaders {
		b.WriteString(h[0] + ": " + h[1] + "\n")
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

func curlMethod(m string) string {
	if m == "" {
		return shellQuote(m)
	}
	for i := 0; i < len(m); i++ {
		if m[i] < 'A' || m[i] > 'Z' {
			return shellQuote(m)
		}
	}
	return m
}

func asCurl(f *Flow) string {
	var b strings.Builder
	b.WriteString("curl -X " + curlMethod(f.Method) + " " + shellQuote(f.URL))
	for _, h := range f.ReqHeaders {
		if strings.EqualFold(h[0], "host") {
			continue
		}
		b.WriteString(" \\\n  -H " + shellQuote(h[0]+": "+h[1]))
	}
	captured := int64(len(f.ReqBody))
	switch {
	case f.ReqSize > captured:
		b.WriteString("\n# request body omitted: captured " + strconv.FormatInt(captured, 10) +
			" of " + strconv.FormatInt(f.ReqSize, 10) + " bytes")
	case captured > 0:
		b.WriteString(" \\\n  --data-binary " + shellQuote(string(f.ReqBody)))
	}
	return b.String()
}
