package mitm

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"rete/internal/ui/binview"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func (s *UIState) interceptView(gtx layout.Context) layout.Dimensions {
	queue := s.Proxy.Manual.Queue()

	// keep the switch in sync with backend state
	s.InterceptSwitch.Value = s.Proxy.Manual.On()

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.interceptBar(gtx, len(queue)) }),
		layout.Rigid(widgets.HLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if !s.Proxy.Manual.On() {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(s.host.Theme, unit.Sp(12), "Interception is off — traffic passes through and is logged to History")
					lbl.Color = theme.FgMuted
					return lbl.Layout(gtx)
				})
			}
			if len(queue) == 0 {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(s.host.Theme, unit.Sp(12), "Waiting for a matching message…")
					lbl.Color = theme.FgMuted
					return lbl.Layout(gtx)
				})
			}
			return s.heldEditorView(gtx, queue[0])
		}),
	)
}

func (s *UIState) interceptBar(gtx layout.Context, queueLen int) layout.Dimensions {
	return bgBar(gtx, theme.BgDark, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return styledSwitch(s.host.Theme, &s.InterceptSwitch, "intercept").LayoutRow(gtx, unit.Dp(6), func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(s.host.Theme, unit.Sp(12), "Intercept")
						lbl.Font.Weight = font.Bold
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(20)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					d := styledSwitch(s.host.Theme, &s.InterceptRespSw, "responses").LayoutRow(gtx, unit.Dp(6), func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(s.host.Theme, unit.Sp(11), "intercept responses")
						lbl.Color = theme.FgMuted
						lbl.MaxLines = 1
						lbl.Truncator = "…"
						return lbl.Layout(gtx)
					})
					return fillWidth(gtx, d)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(s.host.Theme, unit.Sp(11), fmt.Sprintf("queue: %d", queueLen))
					lbl.MaxLines = 1
					col := theme.FgMuted
					if queueLen > 0 {
						col = theme.MethodPost
					}
					lbl.Color = col
					return lbl.Layout(gtx)
				}),
			)
		})
	})
}

const heldEditMax = 256 * 1024

func heldEditable(raw []byte) (text string, tail []byte, note string) {
	_, body := splitRawMessage(raw)
	if len(body) == 0 {
		return string(raw), nil, ""
	}
	binary := !utf8.Valid(body) || binview.IsBinary(body, "")
	if !binary && len(raw) <= heldEditMax {
		return string(raw), nil, ""
	}
	if binary {
		note = "binary body · " + humanSize(int64(len(body))) + " · not shown, forwarded unchanged"
	} else {
		note = "body · " + humanSize(int64(len(body))) + " · too large to edit, forwarded unchanged"
	}
	return string(raw[:len(raw)-len(body)]), body, note
}

func heldEdited(text, loaded string, tail []byte) []byte {
	if text == loaded {
		return nil
	}
	if tail == nil {
		return []byte(text)
	}
	head := strings.TrimRight(text, "\r\n")
	out := make([]byte, 0, len(head)+4+len(tail))
	out = append(out, head...)
	out = append(out, "\r\n\r\n"...)
	return append(out, tail...)
}

func (s *UIState) heldEditorView(gtx layout.Context, head *Held) layout.Dimensions {
	// Load the raw bytes into the editor once per held item.
	if s.HeldEditorFor != head.ID {
		s.HeldEditorFor = head.ID
		s.heldLoaded, s.heldTail, s.heldNote = heldEditable(head.Raw)
		s.HeldEditor.SetText(s.heldLoaded)
		s.HeldEditor.SingleLine = false
	}
	kind := "REQUEST"
	if head.Kind == HeldResponse {
		kind = "RESPONSE"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(s.host.Theme, unit.Sp(11), fmt.Sprintf("%s  ·  %s  %s", kind, head.Method, head.URL))
				lbl.Color = onPane(theme.Accent)
				lbl.Font.Typeface = widgets.MonoTypeface
				lbl.MaxLines = 1
				lbl.Truncator = "…"
				return lbl.Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if s.heldNote == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(s.host.Theme, unit.Sp(10), s.heldNote)
				lbl.Color = theme.FgMuted
				lbl.MaxLines = 1
				lbl.Truncator = "…"
				return lbl.Layout(gtx)
			})
		}),
		layout.Rigid(widgets.HLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return boxed(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						ed := material.Editor(s.host.Theme, &s.HeldEditor, "")
						ed.TextSize = unit.Sp(11)
						ed.Font.Typeface = widgets.MonoTypeface
						widgets.HandleEditorShortcuts(gtx, &s.HeldEditor)
						widgets.HandleEditorTab(gtx, &s.HeldEditor)
						return ed.Layout(gtx)
					})
				})
			})
		}),
		layout.Rigid(widgets.HLine),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return bgBar(gtx, theme.BgDark, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return btn(gtx, s.host.Theme, &s.ForwardBtn, "Forward", widgets.IconNext, theme.BtnPrimary, theme.BtnPrimaryFg, true)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return btn(gtx, s.host.Theme, &s.DropBtn, "Drop", widgets.IconClose, theme.Cancel, theme.DangerFg, true)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								lbl := material.Label(s.host.Theme, unit.Sp(10), "edit the message above, then Forward")
								lbl.Color = theme.FgMuted
								lbl.MaxLines = 1
								lbl.Truncator = "…"
								lbl.Alignment = text.End
								return lbl.Layout(gtx)
							})
						}),
					)
				})
			})
		}),
	)
}
