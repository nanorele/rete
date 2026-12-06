package mitm

import (
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"
	"unicode/utf8"

	"rete/internal/ui/binview"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

var wsColWidths = [...]unit.Dp{60, 60, 0, 60, 80}

var wsDropOrder = [...]int{1, 4, 3, 0}

func wsVisibleCols(gtx layout.Context, avail int) (vis [len(wsColWidths)]bool) {
	for i := range vis {
		vis[i] = true
	}
	need := func() int {
		n := 0
		for i, v := range vis {
			if v {
				n += colPx(gtx, wsColWidths[i])
			}
		}
		return n
	}
	minMsg := gtx.Dp(unit.Dp(histHostMin))
	for _, drop := range wsDropOrder {
		if avail-need() >= minMsg {
			break
		}
		vis[drop] = false
	}
	return vis
}

func (s *UIState) wsView(gtx layout.Context) layout.Dimensions {
	s.WSList.Axis = layout.Vertical
	msgs := s.filteredWS()
	rowW := gtx.Constraints.Max.X - listGutter(gtx, s.host.Theme, &s.WSList)
	s.wsVis = wsVisibleCols(gtx, rowW-2*gtx.Dp(unit.Dp(widgets.TableHInset)))

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.wsHeader(gtx) }),
		layout.Rigid(widgets.HLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(msgs) == 0 {
				clear(s.wsRowLive)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(s.host.Theme, unit.Sp(12), "No WebSocket messages captured (requires HTTPS decryption)")
					lbl.Color = theme.FgMuted
					return lbl.Layout(gtx)
				})
			}
			s.WSRowClk = resetRowSlots(s.WSRowClk, len(msgs))
			// Row events are polled in viewRowEvents (outside the List).
			dims := overlayList(s.host.Theme, &s.WSList).Layout(gtx, len(msgs), func(gtx layout.Context, i int) layout.Dimensions {
				w := s.wsRowWidget(msgs[i].ID)
				s.WSRowClk[i] = &w.Click
				return s.wsRow(gtx, msgs[i], w, s.WSSelected == msgs[i].ID)
			})
			s.wsRowLive, s.wsRowNext = s.wsRowNext, s.wsRowLive
			clear(s.wsRowNext)
			return dims
		}),
		layout.Rigid(widgets.HLine),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.wsDetail(gtx) }),
	)
}

func (s *UIState) wsHeader(gtx layout.Context) layout.Dimensions {
	hH := gtx.Dp(unit.Dp(listHeaderDp))
	fullW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: image.Pt(fullW, hH)}.Op())
	gtx.Constraints.Min.Y = hH
	gtx.Constraints.Max.Y = hH
	gtx.Constraints.Max.X = max(fullW-listGutter(gtx, s.host.Theme, &s.WSList), 0)
	gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, gtx.Constraints.Max.X)
	layout.Inset{Left: unit.Dp(widgets.TableHInset), Right: unit.Dp(widgets.TableHInset)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hdr := func(col int, txt string, al text.Alignment) layout.FlexChild {
			w := wsColWidths[col]
			cell := func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(s.host.Theme, unit.Sp(10), txt)
				lbl.Color = theme.FgMuted
				lbl.Font.Weight = font.Bold
				lbl.Alignment = al
				lbl.MaxLines = 1
				return vCentred(gtx, hH, lbl.Layout)
			}
			if !s.wsVis[col] {
				return layout.Rigid(func(layout.Context) layout.Dimensions { return layout.Dimensions{} })
			}
			if w == 0 {
				return layout.Flexed(1, cell)
			}
			return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				px := colPx(gtx, w)
				gtx.Constraints.Min.X = px
				gtx.Constraints.Max.X = px
				return cell(gtx)
			})
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			hdr(0, "Dir", text.Start),
			hdr(1, "Type", text.Start),
			hdr(2, "URL / message", text.Start),
			hdr(3, "Len", text.End),
			hdr(4, "Time", text.End),
		)
	})
	return layout.Dimensions{Size: image.Pt(fullW, hH)}
}

func (s *UIState) wsRow(gtx layout.Context, m *WSMessage, w *rowWidgets, selected bool) layout.Dimensions {
	clk := &w.Click
	gutter := listGutter(gtx, s.host.Theme, &s.WSList)
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := rowFill("", selected, clk.Hovered())
		contentW := max(gtx.Constraints.Max.X-gutter, 0)
		pointer.CursorPointer.Add(gtx.Ops)
		event.Op(gtx.Ops, &w.ctx)
		dir, dcol := wsDirTone(m.ToServer)
		return rowBand(gtx, bg, unit.Dp(listRowDp), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = contentW
			gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, contentW)
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(widgets.TableHInset), Right: unit.Dp(widgets.TableHInset)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				cell := func(idx int, txt string, al text.Alignment, accent bool) layout.FlexChild {
					w := wsColWidths[idx]
					if !s.wsVis[idx] {
						return layout.Rigid(func(layout.Context) layout.Dimensions { return layout.Dimensions{} })
					}
					c := readable(theme.FgMuted, bg)
					if accent {
						c = readable(dcol, bg)
					}
					w2 := func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(s.host.Theme, unit.Sp(11), txt)
						lbl.Color = c
						lbl.Alignment = al
						lbl.MaxLines = 1
						lbl.Truncator = "…"
						lbl.Font.Typeface = widgets.MonoTypeface
						return lbl.Layout(gtx)
					}
					if w == 0 {
						return layout.Flexed(1, w2)
					}
					return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						px := colPx(gtx, w)
						gtx.Constraints.Min.X = px
						gtx.Constraints.Max.X = px
						return w2(gtx)
					})
				}
				preview := wsPreview(m.Payload)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					cell(0, dir, text.Start, true),
					cell(1, WSOpcodeName(m.Opcode), text.Start, false),
					cell(2, preview, text.Start, false),
					cell(3, strconv.Itoa(len(m.Payload)), text.End, false),
					cell(4, m.Time.Format("15:04:05.000"), text.End, false),
				)
			})
		})
	})
}

func wsDirTone(toServer bool) (string, color.NRGBA) {
	if toServer {
		return "▶ c→s", theme.Accent
	}
	return "◀ s→c", theme.MethodGet
}

func (s *UIState) wsContextMenu(gtx layout.Context) {
	s.overlayCatcher(gtx, false, func() { s.WSCtxOpen = false })
	anchor := image.Pt(s.CtxPos.X, s.CtxPos.Y)
	widgets.DeferMenu(gtx, s.host.Theme, &s.wsCtxMenuTag, anchor, 170, []widgets.MenuItem{
		{Label: "Copy message", Click: &s.WSCtxCopyMsg, Icon: widgets.IconDup},
		{Label: "Copy URL", Click: &s.WSCtxCopyURL},
	})
}

func (s *UIState) wsDetail(gtx layout.Context) layout.Dimensions {
	m := s.Proxy.WS.FindByID(s.WSSelected)
	gtx.Constraints.Max.Y = gtx.Dp(unit.Dp(140))
	gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(140))
	return bgBar(gtx, theme.BgDark, func(gtx layout.Context) layout.Dimensions {
		return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if m == nil {
				return emptyLabel(s.host.Theme, gtx, "select a message")
			}
			if s.wsDetailFor != m.ID {
				s.wsDetailFor = m.ID
				s.BodyList.Position = layout.Position{}
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(s.host.Theme, unit.Sp(10), fmt.Sprintf("%s · %s · %d bytes · %s", WSOpcodeName(m.Opcode), dirName(m.ToServer), len(m.Payload), m.URL))
					lbl.Color = theme.FgMuted
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !s.wsBinary(m) {
						return layout.Dimensions{}
					}
					return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.WSBin.LayoutSized(gtx, s.host.Theme, unit.Sp(10), layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(6), Right: unit.Dp(6)})
					})
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					key := paneTextKey{id: m.ID, kind: paneWS}
					build := func() string { return string(m.Payload) }
					if s.wsBinary(m) {
						key.mode = s.WSBin.Mode
						build = func() string { return binview.Format(m.Payload, s.WSBin.Mode) }
					}
					lines := s.paneLines(key, build)
					return s.scrollLines(gtx, &s.BodyList, lines)
				}),
			)
		})
	})
}

func (s *UIState) wsBinary(m *WSMessage) bool {
	if s.wsBinID != m.ID {
		s.wsBinID = m.ID
		s.wsBin = wsPayloadBinary(m)
	}
	return s.wsBin
}

func wsPayloadBinary(m *WSMessage) bool {
	return m.Opcode == 0x2 || !utf8.Valid(m.Payload)
}

func dirName(toServer bool) string {
	if toServer {
		return "client → server"
	}
	return "server → client"
}

func (s *UIState) filteredWS() []*WSMessage {
	q := strings.TrimSpace(strings.ToLower(s.Filter.Text()))
	rev := s.Proxy.WS.Rev()
	if s.wsFilterValid && s.wsFilterRev == rev && s.wsFilterQuery == q {
		return s.wsFilterBuf
	}
	all := s.Proxy.WS.Snapshot()
	if q == "" {
		s.wsFilterBuf = all
	} else {
		out := s.wsFilterBuf[:0]
		for _, m := range all {
			if wsMatches(m, q) {
				out = append(out, m)
			}
		}
		s.wsFilterBuf = out
	}
	s.wsFilterRev = rev
	s.wsFilterQuery = q
	s.wsFilterValid = true
	return s.wsFilterBuf
}

const wsPreviewRunes = 200

// wsPreview renders the row preview from the head of the payload only. The row
// truncates at 200 characters, so converting a multi-megabyte frame to a
// string first cost a full copy per visible row per frame.
func wsPreview(payload []byte) string {
	b := payload
	if len(b) > wsPreviewRunes*utf8.UTFMax {
		b = b[:wsPreviewRunes*utf8.UTFMax]
	}
	out := make([]rune, 0, wsPreviewRunes)
	for _, r := range string(b) {
		if len(out) == wsPreviewRunes {
			break
		}
		if r == '\n' {
			r = ' '
		}
		out = append(out, r)
	}
	return string(out)
}

// wsMatches searches the same "url payload opcode" haystack the filter has
// always used, but walks it in place. Materialising it cost one copy of every
// captured payload per frame.
func wsMatches(m *WSMessage, q string) bool {
	if !isASCII(q) {
		hay := strings.ToLower(m.URL + " " + string(m.Payload) + " " + WSOpcodeName(m.Opcode))
		return strings.Contains(hay, q)
	}
	h := wsHay{url: m.URL, payload: m.Payload, opcode: WSOpcodeName(m.Opcode)}
	n := h.len()
	for i := 0; i+len(q) <= n; i++ {
		j := 0
		for ; j < len(q); j++ {
			if lowerASCII(h.at(i+j)) != q[j] {
				break
			}
		}
		if j == len(q) {
			return true
		}
	}
	return false
}

type wsHay struct {
	url     string
	payload []byte
	opcode  string
}

func (h wsHay) len() int { return len(h.url) + 1 + len(h.payload) + 1 + len(h.opcode) }

func (h wsHay) at(i int) byte {
	if i < len(h.url) {
		return h.url[i]
	}
	i -= len(h.url)
	if i == 0 {
		return ' '
	}
	i--
	if i < len(h.payload) {
		return h.payload[i]
	}
	i -= len(h.payload)
	if i == 0 {
		return ' '
	}
	return h.opcode[i-1]
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}
