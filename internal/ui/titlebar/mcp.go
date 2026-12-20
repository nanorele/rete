package titlebar

import (
	"image"
	"image/color"
	"io"
	"strings"
	"time"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/system"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

const (
	mcpLabel      = "MCP"
	mcpPopupWDp   = 340
	MCPServerName = "rete"
)

type MCPState struct {
	On       bool
	URL      string
	Err      string
	OnToggle func()

	Btn     widget.Clickable
	CopyBtn widget.Clickable
	CmdBtn  widget.Clickable
	Switch  widget.Bool

	PopupOpen bool
	popupTag  bool
	btnHover  widgets.Hover
	popHover  widgets.Hover
	dismissed bool
	copied    time.Time
}

func MCPCommand(url string) string {
	return "claude mcp add --transport http " + MCPServerName + " " + url
}

func mcpBtnWidth(gtx layout.Context, th *material.Theme) int {
	return widgets.MeasureTextWidthCached(gtx, th, unit.Sp(12), font.Font{}, mcpLabel) + gtx.Dp(unit.Dp(8+6+10+10))
}

func (m *MCPState) statusText() string {
	if m.On {
		return "MCP: on"
	}
	return "MCP: off"
}

func (m *MCPState) instructions() []string {
	if m.Err != "" {
		return []string{"The server could not start: " + m.Err, "Use the switch to retry."}
	}
	if !m.On {
		return []string{
			"Turn the switch on to start a local server for AI agents.",
			"It listens on 127.0.0.1 only and can create, edit and run requests, scenarios, environments and settings.",
		}
	}
	return []string{
		"Endpoint: " + m.URL,
		"Connect Claude Code with:",
	}
}

func (m *MCPState) copyCommand(gtx layout.Context) {
	if m.URL != "" {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(MCPCommand(m.URL)))})
		m.copied = gtx.Now
	}
}

func (m *MCPState) updatePopup(gtx layout.Context, win *app.Window) {
	hovered := m.btnHover.Update(gtx.Source)
	if m.popHover.Update(gtx.Source) && m.PopupOpen {
		hovered = true
	}
	if !hovered {
		m.closePopup()
		m.dismissed = false
		return
	}
	if m.dismissed {
		return
	}
	m.PopupOpen = true
	m.Switch.Value = m.On
	if m.Switch.Update(gtx) {
		if m.OnToggle != nil {
			m.OnToggle()
		}
		if win != nil {
			win.Invalidate()
		}
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameEscape},
			pointer.Filter{Target: &m.popupTag, Kinds: pointer.Press},
		)
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			m.closePopup()
			m.dismissed = true
			return
		}
	}
	for m.CopyBtn.Clicked(gtx) {
		m.copyCommand(gtx)
	}
	for m.CmdBtn.Clicked(gtx) {
		m.copyCommand(gtx)
	}
}

func (m *MCPState) closePopup() {
	m.PopupOpen = false
	m.popHover = widgets.Hover{}
}

func handCursor(gtx layout.Context, size image.Point) {
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	pointer.CursorPointer.Add(gtx.Ops)
}

func mcpDotColor(on bool, err string) color.NRGBA {
	switch {
	case err != "":
		return theme.DangerText
	case on:
		return theme.AccentText
	}
	return theme.FgMuted
}

func (b *Bar) layoutMCPBtn(gtx layout.Context, th *material.Theme, win *app.Window, originX int) layout.Dimensions {
	m := &b.MCP
	btnSize := image.Pt(mcpBtnWidth(gtx, th), gtx.Dp(unit.Dp(30)))
	gtx.Constraints.Min = btnSize
	gtx.Constraints.Max = btnSize

	for m.Btn.Clicked(gtx) {
	}
	m.updatePopup(gtx, win)

	dims := m.Btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		clientArea(gtx, btnSize)
		bg := theme.Bg
		if m.Btn.Hovered() || m.PopupOpen {
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: btnSize}.Op())
		col := theme.FgMuted
		if m.On {
			col = theme.AccentText
		}
		dc := mcpDotColor(m.On, m.Err)
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					d := gtx.Dp(unit.Dp(8))
					sz := image.Pt(d, d)
					paint.FillShape(gtx.Ops, dc, clip.Ellipse{Max: sz}.Op(gtx.Ops))
					return layout.Dimensions{Size: sz}
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th, unit.Sp(12), mcpLabel)
					lbl.MaxLines = 1
					lbl.Color = col
					return lbl.Layout(gtx)
				}),
			)
		})
		area := clip.Rect{Max: btnSize}.Push(gtx.Ops)
		pass := pointer.PassOp{}.Push(gtx.Ops)
		m.btnHover.Add(gtx.Ops)
		pass.Pop()
		area.Pop()
		return layout.Dimensions{Size: btnSize}
	})

	if m.PopupOpen {
		b.deferMCPPopup(gtx, th, btnSize, originX)
	}
	return dims
}

func (b *Bar) deferMCPPopup(gtx layout.Context, th *material.Theme, btnSize image.Point, originX int) {
	m := &b.MCP
	popupW := gtx.Dp(unit.Dp(mcpPopupWDp))
	cGtx := gtx
	cGtx.Constraints.Min = image.Pt(popupW, 0)
	cGtx.Constraints.Max = image.Pt(popupW, 1<<20)
	content := op.Record(gtx.Ops)
	cDims := layout.UniformInset(unit.Dp(12)).Layout(cGtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th, unit.Sp(13), m.statusText())
						lbl.Font.Weight = font.Bold
						lbl.Color = theme.Fg
						if m.On {
							lbl.Color = theme.AccentText
						}
						return lbl.Layout(gtx)
					}),
					layout.Rigid(widgets.Switch(th, &m.Switch, "MCP server").Layout),
				)
			}),
		}
		for _, line := range m.instructions() {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th, unit.Sp(11), line)
					lbl.Color = theme.FgMuted
					if m.Err != "" {
						lbl.Color = theme.DangerText
					}
					return lbl.Layout(gtx)
				}),
			)
		}
		if m.On && m.URL != "" && m.Err == "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return m.CmdBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := widgets.MonoLabel(th, unit.Sp(11), MCPCommand(m.URL))
								lbl.Color = theme.Fg
								if m.CmdBtn.Hovered() {
									lbl.Color = theme.AccentText
								}
								d := lbl.Layout(gtx)
								handCursor(gtx, d.Size)
								return d
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							label := "Copy"
							if !m.copied.IsZero() && gtx.Now.Sub(m.copied) < 1500*time.Millisecond {
								label = "Copied"
								gtx.Execute(op.InvalidateCmd{At: m.copied.Add(1500 * time.Millisecond)})
							}
							btn := widgets.MonoButton(th, &m.CopyBtn, label)
							btn.TextSize = unit.Sp(11)
							btn.Inset = layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)}
							d := btn.Layout(gtx)
							handCursor(gtx, d.Size)
							return d
						}),
					)
				}),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	call := content.Stop()

	popupSize := image.Pt(popupW, cDims.Size.Y)
	px := max(btnSize.X-popupW, -originX)
	py := btnSize.Y
	macro := op.Record(gtx.Ops)
	off := op.Offset(image.Pt(px, py)).Push(gtx.Ops)
	widgets.MenuShadow(gtx, popupSize)
	widgets.PaintPopupSurface(gtx, popupSize, 8, theme.BgMenu, widgets.MenuBorderColor())
	client := clip.Rect{Max: popupSize}.Push(gtx.Ops)
	system.ActionInputOp(system.ActionRaise).Add(gtx.Ops)
	block := clip.Rect{Max: popupSize}.Push(gtx.Ops)
	event.Op(gtx.Ops, &m.popupTag)
	pointer.CursorDefault.Add(gtx.Ops)
	block.Pop()
	call.Add(gtx.Ops)
	hov := clip.Rect{Max: popupSize}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	m.popHover.Add(gtx.Ops)
	pass.Pop()
	hov.Pop()
	client.Pop()
	off.Pop()
	op.Defer(gtx.Ops, macro.Stop())
}
