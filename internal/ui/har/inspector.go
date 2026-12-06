package har

import (
	"encoding/base64"
	"image"
	"io"
	"strconv"
	"strings"

	"rete/internal/har"
	"rete/internal/ui/binview"
	"rete/internal/ui/settings"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/internal/ui/workspace"
	"rete/pkg/syntax"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func (s *Section) inspector(gtx layout.Context) layout.Dimensions {
	th := s.host.Theme
	if s.SelReq < 0 || s.SelReq >= len(s.Doc.Entries) {
		return centered(th, gtx, "Select a request to inspect")
	}
	e := &s.Doc.Entries[s.SelReq]
	if key := s.docKey("entry", s.SelReq); s.inspFor != key {
		s.inspFor = key
		s.ReqHdrList.Position = layout.Position{}
		s.RespHdrList.Position = layout.Position{}
	}
	isWS := e.IsWebSocket()
	respLabel := "Response"
	respCount := ""
	if isWS {
		respLabel = "Messages"
		respCount = strconv.Itoa(len(e.WebSocketMessages))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.inspectorHeader(gtx, e) }),
		layout.Rigid(widgets.HLine),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return bgBar(gtx, theme.BgDark, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.tab(gtx, &s.InspTabReq, "Request", "", s.InspTab == 0)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.tab(gtx, &s.InspTabResp, respLabel, respCount, s.InspTab == 1)
					}),
				)
			})
		}),
		layout.Rigid(widgets.HLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if s.InspTab == 1 {
				if isWS {
					identity := s.docKey("ws", s.SelReq)
					body := s.inspectorBody(identity+"|p="+boolStr(s.Pretty), func() []byte {
						return wsText(e, s.Pretty)
					})
					return s.bodyPane(gtx, e.Response.Headers, &s.RespHdrList, body, "websocket/frames", identity)
				}
				identity := s.docKey("resp", s.SelReq)
				body := s.inspectorBody(identity, func() []byte { return respBody(e) })
				return s.bodyPane(gtx, e.Response.Headers, &s.RespHdrList, body, e.ContentType(), identity)
			}
			identity := s.docKey("req", s.SelReq)
			body := s.inspectorBody(identity, func() []byte { return []byte(e.Request.PostData.Text) })
			return s.bodyPane(gtx, e.Request.Headers, &s.ReqHdrList, body, e.Request.PostData.MimeType, identity)
		}),
	)
}

func (s *Section) inspectorHeader(gtx layout.Context, e *har.Entry) layout.Dimensions {
	th := s.host.Theme
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(11), displayMethod(e))
				lbl.Color = readable(theme.MethodColor(e.Request.Method), theme.Bg)
				lbl.Font.Weight = font.Bold
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(12), e.Request.URL)
				lbl.MaxLines = 1
				lbl.Truncator = "…"
				lbl.Font.Typeface = widgets.MonoTypeface
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(11), statusText(e))
				lbl.Color = readable(statusColor(e.Response.Status), theme.Bg)
				lbl.Font.Weight = font.Bold
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return btn(gtx, th, &s.RunBtn, "Run", widgets.IconPlay, theme.BtnPrimary, theme.BtnPrimaryFg, true)
			}),
		)
	})
}

func paneRowPx(gtx layout.Context) int {
	return gtx.Dp(unit.Dp(32))
}

func paneRow(gtx layout.Context, rowH int, content layout.Widget) layout.Dimensions {
	inner := gtx
	inner.Constraints.Min.Y = 0
	inner.Constraints.Max.Y = rowH
	macro := op.Record(gtx.Ops)
	dims := content(inner)
	call := macro.Stop()
	off := (rowH - dims.Size.Y) / 2
	if off < 0 {
		off = 0
	}
	stk := op.Offset(image.Pt(0, off)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	stk.Pop()
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, rowH)}
}

func paneSurface(gtx layout.Context, w layout.Widget) layout.Dimensions {
	bdr := gtx.Dp(unit.Dp(1))
	sz := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, theme.Border, clip.Rect{Max: sz}.Op())
	inner := image.Rect(bdr, 0, sz.X-bdr, sz.Y-bdr)
	paint.FillShape(gtx.Ops, widgets.KVSurface(), clip.Rect(inner).Op())
	gtx.Constraints.Min = image.Pt(inner.Dx(), inner.Dy())
	gtx.Constraints.Max = gtx.Constraints.Min
	defer op.Offset(image.Pt(bdr, 0)).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	w(gtx)
	return layout.Dimensions{Size: sz}
}

func (s *Section) bodyPane(gtx layout.Context, headers []har.Header, hdrList *widget.List, body []byte, mime, identity string) layout.Dimensions {
	th := s.host.Theme

	var hdrMoved bool
	var hdrFinalY float32
	for {
		e, ok := s.HdrSplitDrag.Update(gtx.Metric, gtx.Source, gesture.Vertical)
		if !ok {
			break
		}
		pos := e.Position.Y + float32(s.hdrSliderY)
		switch e.Kind {
		case pointer.Press:
			s.HdrDragY = pos
			s.hdrPx = float32(s.hdrDrawnH)
		case pointer.Drag:
			hdrFinalY = pos
			hdrMoved = true
		}
	}
	if hdrMoved {
		s.hdrPx += hdrFinalY - s.HdrDragY
		s.HdrDragY = hdrFinalY
		s.HdrH = s.hdrPx / gtx.Metric.PxPerDp
		s.host.Window.Invalidate()
	}

	line := gtx.Dp(unit.Dp(1))
	rowH := paneRowPx(gtx)
	sliderH := gtx.Dp(unit.Dp(6))
	h := gtx.Dp(unit.Dp(s.HdrH))
	avail := gtx.Constraints.Max.Y - 2*rowH - 3*line - sliderH - gtx.Dp(unit.Dp(60))
	if h > avail {
		h = avail
	}
	if minH := gtx.Dp(unit.Dp(40)); h < minH {
		h = minH
	}
	s.hdrDrawnH = h
	s.hdrSliderY = rowH + line + h

	headersRow := func(gtx layout.Context) layout.Dimensions {
		return paneRow(gtx, rowH, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(9)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := widgets.MonoLabel(th, unit.Sp(12), "Headers")
				lbl.Font.Weight = font.Bold
				return lbl.Layout(gtx)
			})
		})
	}

	headersContent := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = h
		gtx.Constraints.Max.Y = h
		return paneSurface(gtx, func(gtx layout.Context) layout.Dimensions {
			if len(headers) == 0 {
				return centered(th, gtx, "no headers")
			}
			return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				hdrList.Axis = layout.Vertical
				l := material.List(th, hdrList)
				l.AnchorStrategy = material.Overlay
				gutter := gtx.Dp(l.Width())
				return l.Layout(gtx, len(headers), func(gtx layout.Context, i int) layout.Dimensions {
					gtx.Constraints.Max.X = max(gtx.Constraints.Max.X-gutter, 0)
					return headerRow(th, gtx, headers[i])
				})
			})
		})
	}

	sliderHandle := func(gtx layout.Context) layout.Dimensions {
		size := image.Point{X: gtx.Constraints.Max.X, Y: sliderH}
		lineCol := theme.Border
		if s.HdrSplitDrag.Dragging() {
			lineCol = theme.Accent
		}
		paint.FillShape(gtx.Ops, lineCol, clip.Rect{Min: image.Pt(0, (sliderH-line)/2), Max: image.Pt(size.X, (sliderH-line)/2+line)}.Op())
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		pointer.CursorRowResize.Add(gtx.Ops)
		s.HdrSplitDrag.Add(gtx.Ops)
		for {
			_, ok := gtx.Event(pointer.Filter{Target: &s.HdrSplitDrag, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
			if !ok {
				break
			}
		}
		return layout.Dimensions{Size: size}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(headersRow),
		layout.Rigid(widgets.HLine),
		layout.Rigid(headersContent),
		layout.Rigid(sliderHandle),
		layout.Rigid(widgets.HLine),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			has := len(body) > 0
			return s.bodyHeader(gtx, rowH, "Body", mime, len(body), &s.PrettyBtn, s.Pretty, &s.ReqCopyBtn, has && !binview.IsBinary(body, mime), has)
		}),
		layout.Rigid(widgets.HLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return paneSurface(gtx, func(gtx layout.Context) layout.Dimensions {
				return s.bodyViewer(gtx, s.ReqViewer, &s.ReqViewerKey, &s.BodySearch, &s.BodyBin, &s.ReqScrollDrag, &s.ReqScrollDragY, identity, body, mime, s.Pretty)
			})
		}),
	)
}

func (s *Section) bodyHeader(gtx layout.Context, rowH int, label, mime string, size int, prettyBtn *widget.Clickable, pretty bool, copyBtn *widget.Clickable, prettyEnabled, enabled bool) layout.Dimensions {
	th := s.host.Theme
	return paneRow(gtx, rowH, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(9), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					txt := label
					if mime != "" {
						txt = label + " — " + mime
					}
					if size > 0 {
						txt += "  (" + humanSize(int64(size)) + ")"
					}
					lbl := widgets.MonoLabel(th, unit.Sp(12), txt)
					lbl.Font.Weight = font.Bold
					lbl.MaxLines = 1
					lbl.Truncator = "…"
					return lbl.Layout(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.toggleBtn(gtx, prettyBtn, "Pretty", pretty && prettyEnabled, prettyEnabled)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return btn(gtx, th, copyBtn, "Copy", widgets.IconDup, theme.Border, th.Fg, enabled)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
		)
	})
}

func (s *Section) toggleBtn(gtx layout.Context, clk *widget.Clickable, label string, active, enabled bool) layout.Dimensions {
	th := s.host.Theme
	bg := theme.Border
	fg := th.Fg
	if active {
		bg = theme.BtnPrimary
		fg = theme.BtnPrimaryFg
	}
	return btn(gtx, th, clk, label, nil, bg, fg, enabled)
}

func (s *Section) bodyViewer(gtx layout.Context, viewer *workspace.ResponseViewer, key *string, search *workspace.SearchBox, bin *binview.Picker, scrollDrag *gesture.Drag, scrollDragY *float32, identity string, body []byte, mime string, pretty bool) layout.Dimensions {
	th := s.host.Theme
	search.SetDocument(identity, viewer)
	if len(body) == 0 {
		search.Close(viewer)
		return centered(th, gtx, "no body")
	}
	isBin := binview.IsBinary(body, mime)
	lang := syntax.LangPlain
	var k string
	if isBin {
		bin.Update(gtx)
		k = identity + "|bin=" + strconv.Itoa(int(bin.Mode))
	} else {
		lang = syntax.Detect(mime, body)
		k = identity + "|pretty=" + boolStr(pretty)
	}
	if *key != k {
		*key = k
		text := body
		if isBin {
			text = []byte(binview.Format(body, bin.Mode))
		} else if pretty {
			if p, ok := har.PrettyCode(body, mime); ok {
				text = p
			}
		}
		viewer.SetText(string(text))
		search.Invalidate()
	}
	search.Process(gtx, viewer)
	vs := workspace.ResponseViewerStyle{
		Viewer:         viewer,
		Shaper:         th.Shaper,
		Font:           widgets.MonoFont,
		TextSize:       settings.BodyTextSize,
		Color:          theme.Fg,
		Background:     widgets.KVSurface(),
		SelectionColor: theme.Selection,
		Wrap:           !isBin,
		Padding:        unit.Dp(8),
		Lang:           lang,
		Syntax:         theme.Syntax,
		BracketCycle:   settings.BracketColorization,
	}
	stack := func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions { return vs.Layout(gtx) }),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return s.bodyScrollbar(gtx, viewer, scrollDrag, scrollDragY)
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return workspace.SearchOverlay(gtx, th, search)
			}),
		)
	}
	if !isBin {
		return stack(gtx)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return binview.Bar(gtx, th, bin, humanSize(int64(len(body))))
		}),
		layout.Rigid(widgets.HLine),
		layout.Flexed(1, stack),
	)
}

func (s *Section) bodyScrollbar(gtx layout.Context, viewer *workspace.ResponseViewer, scrollDrag *gesture.Drag, scrollDragY *float32) layout.Dimensions {
	dims, moved := widgets.ViewerScrollbar(gtx, viewer, scrollDrag, scrollDragY)
	if moved && s.host.Window != nil {
		s.host.Window.Invalidate()
	}
	return dims
}

func headerRow(th *material.Theme, gtx layout.Context, h har.Header) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Dp(unit.Dp(170))
			gtx.Constraints.Max.X = gtx.Constraints.Min.X
			lbl := material.Label(th, unit.Sp(11), h.Name)
			lbl.Color = onPane(theme.FgMuted)
			lbl.Font.Typeface = widgets.MonoTypeface
			lbl.MaxLines = 1
			lbl.Truncator = "…"
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(th, unit.Sp(11), h.Value)
			lbl.Color = onPane(theme.Fg)
			lbl.Font.Typeface = widgets.MonoTypeface
			return lbl.Layout(gtx)
		}),
	)
}

func (s *Section) copySelectedFile(gtx layout.Context) {
	if s.SelFile < 0 || s.SelFile >= len(s.Resources) {
		return
	}
	if sel := s.FileViewer.SelectedText(); sel != "" {
		clipboardWrite(gtx, []byte(sel))
		return
	}
	clipboardWrite(gtx, s.Resources[s.SelFile].Bytes())
}

func (s *Section) copySelectedReqBody(gtx layout.Context) {
	if s.Doc == nil || s.SelReq < 0 || s.SelReq >= len(s.Doc.Entries) {
		return
	}
	if sel := s.ReqViewer.SelectedText(); sel != "" {
		clipboardWrite(gtx, []byte(sel))
		return
	}
	e := &s.Doc.Entries[s.SelReq]
	var body []byte
	if s.InspTab == 1 {
		if e.IsWebSocket() {
			body = wsText(e, s.Pretty)
		} else {
			body = respBody(e)
		}
	} else {
		body = []byte(e.Request.PostData.Text)
	}
	clipboardWrite(gtx, body)
}

func clipboardWrite(gtx layout.Context, body []byte) {
	gtx.Execute(clipboard.WriteCmd{
		Type: "application/text",
		Data: io.NopCloser(strings.NewReader(string(body))),
	})
}

func (s *Section) runSelected() {
	if s.Doc == nil || s.SelReq < 0 || s.SelReq >= len(s.Doc.Entries) {
		return
	}
	if s.host.RunEntry != nil {
		s.host.RunEntry(&s.Doc.Entries[s.SelReq])
	}
}

func wsText(e *har.Entry, pretty bool) []byte {
	if len(e.WebSocketMessages) == 0 {
		return []byte("No WebSocket frames captured in this archive.")
	}
	var b strings.Builder
	for i, m := range e.WebSocketMessages {
		dir := "← receive"
		if m.Sent() {
			dir = "→ send"
		}
		kind := "text"
		if m.Binary() {
			kind = "binary"
		}
		b.WriteString(dir)
		b.WriteString("  [")
		b.WriteString(kind)
		b.WriteString("]\n")
		if m.Binary() {
			dump := m.Data
			if raw, err := base64.StdEncoding.DecodeString(m.Data); err == nil {
				dump = binview.Format(raw, binview.ModeHexDump)
			}
			b.WriteString(dump)
			if !strings.HasSuffix(dump, "\n") {
				b.WriteString("\n")
			}
		} else {
			data := m.Data
			if pretty {
				if p, ok := har.Pretty([]byte(data), ""); ok {
					data = string(p)
				}
			}
			b.WriteString(data)
			b.WriteString("\n")
		}
		if i != len(e.WebSocketMessages)-1 {
			b.WriteString("\n")
		}
	}
	return []byte(b.String())
}

func displayMethod(e *har.Entry) string {
	if e.IsWebSocket() {
		return "WS"
	}
	return e.Request.Method
}

func respBody(e *har.Entry) []byte {
	body, _, err := e.DecodeBody()
	if err != nil {
		return []byte(e.Response.Content.Text)
	}
	return body
}

func statusText(e *har.Entry) string {
	if e.Response.Status <= 0 {
		return "(no response)"
	}
	s := strconv.Itoa(e.Response.Status)
	if e.Response.StatusText != "" {
		s += " " + e.Response.StatusText
	}
	return s
}
