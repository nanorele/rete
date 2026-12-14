package flow

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/semantic"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

var methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "QUERY"}

var ops = []string{">", ">=", "==", "!=", "<=", "<"}

var valueOps = []string{"==", "!=", "contains", ">", ">=", "<", "<="}

type paletteItem struct {
	kind  NodeKind
	icon  *widget.Icon
	title string
	desc  string
}

func (ed *Editor) layoutPanel(gtx layout.Context, th *material.Theme, host *Host) layout.Dimensions {
	paint.FillShape(gtx.Ops, theme.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	ed.panelCompact = gtx.Constraints.Max.X < gtx.Dp(unit.Dp(170))

	for ed.BtnProps.Clicked(gtx) {
		ed.mode = modeProps
	}
	for ed.BtnHistory.Clicked(gtx) {
		ed.mode = modeHistory
	}
	for ed.BtnRun.Clicked(gtx) {
		ed.ToggleRun(host)
	}
	for ed.BtnStep.Clicked(gtx) {
		if ed.Runner.Paused() {
			ed.Runner.Step()
		}
	}
	for ed.BtnStepMode.Clicked(gtx) {
		ed.Runner.SetStepMode(!ed.Runner.StepMode())
	}
	for ed.BtnSave.Clicked(gtx) {
		ed.SaveScenario()
	}
	for ed.BtnNew.Clicked(gtx) {
		if ed.Runner.Running() {
			ed.note = "Stop the run before starting a new scenario"
		} else {
			ed.CreateNew()
		}
	}

	divider := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		h := gtx.Dp(unit.Dp(1))
		paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
	})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			pad := unit.Dp(10)
			if ed.panelCompact {
				pad = unit.Dp(6)
			}
			return layout.UniformInset(pad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return ed.layoutRunBlock(gtx, th)
			})
		}),
		divider,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ed.layoutModeToggle(gtx, th)
		}),
		divider,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			inset := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(14)}
			if ed.panelCompact {
				inset = layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}
			}
			if ed.mode == modeHistory {
				ed.histList.Axis = layout.Vertical
				count, row := ed.historyRows(gtx, th)
				hl := material.List(th, &ed.histList)
				hl.AnchorStrategy = material.Overlay
				return hl.Layout(gtx, count, func(gtx layout.Context, i int) layout.Dimensions {
					in := inset
					if i == count-1 {
						in.Bottom = unit.Dp(12)
					}
					return in.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return row(gtx, i)
					})
				})
			}
			inset.Bottom = unit.Dp(12)
			pl := material.List(th, &ed.panelList)
			pl.AnchorStrategy = material.Overlay
			return pl.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
				return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return ed.layoutProps(gtx, th)
				})
			})
		}),
	)
}

func (ed *Editor) layoutModeToggle(gtx layout.Context, th *material.Theme) layout.Dimensions {
	tab := func(gtx layout.Context, clk *widget.Clickable, title string, ic *widget.Icon, active bool) layout.Dimensions {
		return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			bg := theme.Bg
			if active {
				bg = theme.BgHover
			} else if clk.Hovered() {
				bg = theme.Mix(theme.Bg, theme.BgHover, 0.5)
			}
			sz := image.Pt(gtx.Constraints.Min.X, gtx.Dp(unit.Dp(34)))
			gtx.Constraints.Min = sz
			paint.FillShape(gtx.Ops, bg, clip.Rect{Max: sz}.Op())
			pointer.CursorPointer.Add(gtx.Ops)
			if active {
				ih := gtx.Dp(unit.Dp(2))
				paint.FillShape(gtx.Ops, accentMark(), clip.Rect{Min: image.Pt(0, sz.Y-ih), Max: sz}.Op())
			}
			col := theme.FgMuted
			if active {
				col = theme.Fg
			}
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if ed.panelCompact {
					s := gtx.Dp(unit.Dp(16))
					gtx.Constraints.Min = image.Pt(s, s)
					gtx.Constraints.Max = gtx.Constraints.Min
					return ic.Layout(gtx, col)
				}
				lbl := material.Label(th, unit.Sp(12), title)
				lbl.Color = col
				return lbl.Layout(gtx)
			})
		})
	}
	labels := [2]string{"Properties", "History"}
	if gtx.Constraints.Max.X < gtx.Dp(unit.Dp(210)) {
		labels = [2]string{"Props", "Runs"}
	}
	half := gtx.Constraints.Max.X / 2
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = half
			gtx.Constraints.Max.X = half
			return tab(gtx, &ed.BtnProps, labels[0], widgets.IconTune, ed.mode == modeProps)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return tab(gtx, &ed.BtnHistory, labels[1], widgets.IconHistory, ed.mode == modeHistory)
		}),
	)
}

var statusShortener = strings.NewReplacer(
	"Finished with errors", "errors",
	"Finished", "done",
	"Stopped: step limit reached", "step limit",
	"Stopped", "stopped",
	"Running...", "running",
	"Paused · ", "paused ",
	" ok", "✓",
	" failed", "✗",
	" · ", " ",
)

func (ed *Editor) statusLine(gtx layout.Context, th *material.Theme) layout.Dimensions {
	ed.refreshWarnNote()
	status := ed.Runner.Status()
	note := ed.note
	sp := unit.Sp(11)
	if ed.panelCompact {
		status = statusShortener.Replace(status)
		sp = unit.Sp(10)
	}
	warn := strings.HasPrefix(note, warnNote)
	if warn {
		note = strings.TrimPrefix(note, warnNote)
	}
	m := op.Record(gtx.Ops)
	lineH := material.Label(th, sp, "Ag").Layout(gtx).Size.Y
	m.Stop()
	line := func(txt string, col color.NRGBA, icon bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(gtx.Constraints.Max.X, lineH)
				if txt == "" {
					return layout.Dimensions{Size: size}
				}
				defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
				x := 0
				if icon {
					is := lineH * 3 / 4
					drawWarnIcon(gtx, f32.Pt(0, float32(lineH-is)/2), float32(is), warnMark(theme.Bg), theme.Bg)
					x = is + gtx.Dp(unit.Dp(4))
				}
				defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
				gtx.Constraints = layout.Constraints{Max: image.Pt(size.X-x, lineH)}
				lbl := material.Label(th, sp, txt)
				lbl.Color = col
				lbl.MaxLines = 1
				lbl.Truncator = "…"
				lbl.Layout(gtx)
				return layout.Dimensions{Size: size}
			})
		})
	}
	noteCol := theme.FgMuted
	if warn {
		noteCol = warnText(theme.Bg)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		line(status, theme.FgMuted, false),
		line(note, noteCol, warn),
	)
}

func hand(gtx layout.Context, d layout.Dimensions) layout.Dimensions {
	st := clip.Rect{Max: d.Size}.Push(gtx.Ops)
	pointer.CursorPointer.Add(gtx.Ops)
	st.Pop()
	return d
}

func (ed *Editor) squareIconBtn(gtx layout.Context, clk *widget.Clickable, ic *widget.Icon, s int, bg, fg color.NRGBA) layout.Dimensions {
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if clk.Hovered() {
			bg = hoverFill(bg)
		}
		rect := image.Rectangle{Max: image.Pt(s, s)}
		rr := gtx.Dp(unit.Dp(5))
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, rr).Op(gtx.Ops))
		pointer.CursorPointer.Add(gtx.Ops)
		isz := s * 3 / 5
		off := (s - isz) / 2
		defer op.Offset(image.Pt(off, off)).Push(gtx.Ops).Pop()
		gtx.Constraints.Min = image.Pt(isz, isz)
		gtx.Constraints.Max = gtx.Constraints.Min
		ic.Layout(gtx, fg)
		return layout.Dimensions{Size: rect.Max}
	})
}

func (ed *Editor) layoutRunBlockCompact(gtx layout.Context, th *material.Theme, running bool) layout.Dimensions {
	gap := gtx.Dp(unit.Dp(6))
	avail := gtx.Constraints.Max.X
	count := 4
	if running && ed.Runner.StepMode() {
		count = 5
	}
	s := (avail - gap*(count-1)) / count
	axis := layout.Horizontal
	if s < gtx.Dp(unit.Dp(22)) {
		axis = layout.Vertical
		s = avail
	}
	if max := gtx.Dp(unit.Dp(38)); s > max {
		s = max
	}
	runIc := widgets.IconPlay
	runBg := theme.BtnPrimary
	runFg := theme.BtnPrimaryFg
	if running {
		runIc = widgets.IconStop
		runBg = theme.Danger
		runFg = theme.DangerFg
	}
	stepMode := ed.Runner.StepMode()
	paused := ed.Runner.Paused()
	var btns []layout.FlexChild
	addBtn := func(clk *widget.Clickable, ic *widget.Icon, bg, fg color.NRGBA) {
		if len(btns) > 0 {
			btns = append(btns, layout.Rigid(layout.Spacer{Width: unit.Dp(6), Height: unit.Dp(6)}.Layout))
		}
		btns = append(btns, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ed.squareIconBtn(gtx, clk, ic, s, bg, fg)
		}))
	}
	addBtn(&ed.BtnRun, runIc, runBg, runFg)
	if running && stepMode {
		bg := theme.BgSecondary
		fg := theme.Fg
		if paused {
			bg = theme.BtnPrimary
			fg = theme.BtnPrimaryFg
		}
		addBtn(&ed.BtnStep, widgets.IconNext, bg, fg)
	}
	if stepMode {
		addBtn(&ed.BtnStepMode, widgets.IconPause, theme.BtnPrimary, theme.BtnPrimaryFg)
	} else {
		addBtn(&ed.BtnStepMode, widgets.IconPause, theme.BgSecondary, theme.FgMuted)
	}
	addBtn(&ed.BtnSave, widgets.IconSave, theme.BtnPrimary, theme.BtnPrimaryFg)
	addBtn(&ed.BtnNew, widgets.IconAddReq, theme.BgSecondary, theme.Fg)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: axis}.Layout(gtx, btns...)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ed.statusLine(gtx, th)
		}),
	)
}

func (ed *Editor) layoutRunBlock(gtx layout.Context, th *material.Theme) layout.Dimensions {
	running := ed.Runner.Running()
	if ed.panelCompact {
		return ed.layoutRunBlockCompact(gtx, th, running)
	}
	stepMode := ed.Runner.StepMode()
	paused := ed.Runner.Paused()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(unit.Dp(34))
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					label := "Run scenario"
					bg, fg := theme.BtnPrimary, theme.BtnPrimaryFg
					if running {
						label = "Stop"
						bg, fg = theme.Danger, theme.DangerFg
					}
					btn := widgets.FilledButton(th, &ed.BtnRun, label, bg, fg)
					btn.TextSize = unit.Sp(13)
					btn.Inset = layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8)}
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return hand(gtx, btn.Layout(gtx))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !running || !stepMode {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						bg := theme.BgSecondary
						fg := theme.Fg
						if paused {
							bg = theme.BtnPrimary
							fg = theme.BtnPrimaryFg
						}
						return ed.squareIconBtn(gtx, &ed.BtnStep, widgets.IconNext, s, bg, fg)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						bg := theme.BgSecondary
						fg := theme.FgMuted
						if stepMode {
							bg = theme.BtnPrimary
							fg = theme.BtnPrimaryFg
						}
						return ed.squareIconBtn(gtx, &ed.BtnStepMode, widgets.IconPause, s, bg, fg)
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			saveBtn := func(gtx layout.Context) layout.Dimensions {
				btn := widgets.PrimaryButton(th, &ed.BtnSave, "Save")
				btn.Inset.Top, btn.Inset.Bottom = unit.Dp(7), unit.Dp(7)
				return hand(gtx, btn.Layout(gtx))
			}
			newBtn := func(gtx layout.Context) layout.Dimensions {
				fg := theme.Fg
				if running {
					fg = theme.FgDisabled
				}
				btn := widgets.FilledButton(th, &ed.BtnNew, "New", theme.BgSecondary, fg)
				btn.Inset.Top, btn.Inset.Bottom = unit.Dp(7), unit.Dp(7)
				if running {
					return btn.Layout(gtx)
				}
				return hand(gtx, btn.Layout(gtx))
			}
			if gtx.Constraints.Max.X < gtx.Dp(unit.Dp(230)) {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return ed.borderedEditor(gtx, th, &ed.Scenario.NameEd, "New scenario")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Flexed(1, saveBtn),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Flexed(1, newBtn),
						)
					}),
				)
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return ed.borderedEditor(gtx, th, &ed.Scenario.NameEd, "New scenario")
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(saveBtn),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(newBtn),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ed.statusLine(gtx, th)
		}),
	)
}

func (ed *Editor) paletteItems() []paletteItem {
	return []paletteItem{
		{KindRequest, widgets.IconRequests, "HTTP Request", "send a request"},
		{KindWSRequest, widgets.IconMITM, "WebSocket", "connect, send, collect replies"},
		{KindWSSend, widgets.IconUpload, "WS Message", "send into an open socket"},
		{KindGQLRequest, widgets.IconLab, "GraphQL", "post a query with variables"},
		{KindCondition, widgets.IconSplit, "Condition", "branch by arrow rules"},
		{KindLoop, widgets.IconRefresh, "Loop", "container, repeats its content"},
		{KindDelay, widgets.IconDelay, "Delay", "wait before next step"},
		{KindSetVar, widgets.IconRename, "Set Variable", "store value or response field"},
		{KindNote, widgets.IconBatch, "Note", "annotation, not executed"},
	}
}

func (ed *Editor) handlePaletteItemEvents(gtx layout.Context, i int, it paletteItem) {
	for ed.addBtns[i].Clicked(gtx) {
		if !ed.palDragActive {
			ed.addNode(it.kind)
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &ed.palDragTags[i],
			Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			ed.palDragKind = it.kind
			ed.palDragOn = true
			ed.palDragActive = false
		case pointer.Drag:
			if ed.palDragOn && ed.palDragKind == it.kind {
				if local, over := ed.windowToCanvas(widgets.GlobalPointerPos); over {
					ed.palDragActive = !image.Pt(int(local.X), int(local.Y)).In(ed.paletteBar)
				}
			}
		case pointer.Release:
			if ed.palDragOn && ed.palDragKind == it.kind && ed.palDragActive {
				ed.dropKindAtWindow(it.kind, widgets.GlobalPointerPos)
			}
			ed.palDragOn = false
			ed.palDragActive = false
		case pointer.Cancel:
			ed.palDragOn = false
			ed.palDragActive = false
		}
	}
}

func (ed *Editor) handleBlockItemEvents(gtx layout.Context, i int, b BlockInfo) {
	row := ed.blockRow(b.ID)
	for row.btn.Clicked(gtx) {
		if !ed.blockDragActive {
			ed.addBlock(b.ID)
		}
	}
	for row.del.Clicked(gtx) {
		ed.askDeleteBlock(b)
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &row.drag,
			Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			ed.blockDragIdx = i
			ed.blockDragID = b.ID
			ed.blockDragName = b.Name
			ed.blockDragOn = true
			ed.blockDragActive = false
			ed.blockDragOrigin = f32.Pt(float32(ed.canvasOrig.X), float32(ed.canvasOrig.Y))
			if i < len(ed.customRowOrig) {
				ed.blockDragOrigin = ed.blockDragOrigin.Add(f32.Pt(float32(ed.customRowOrig[i].X), float32(ed.customRowOrig[i].Y)))
			}
			ed.blockDragPress = pe.Position
			ed.blockDragWin = ed.blockDragOrigin.Add(pe.Position)
		case pointer.Drag:
			if ed.blockDragOn && ed.blockDragID == b.ID {
				ed.blockDragWin = ed.blockDragOrigin.Add(pe.Position)
				if !ed.blockDragActive && dist(pe.Position, ed.blockDragPress) <= ed.slop() {
					break
				}
				if local, over := ed.windowToCanvas(ed.blockDragWin); over {
					lp := image.Pt(int(local.X), int(local.Y))
					ed.blockDragActive = !lp.In(ed.paletteBar) && !lp.In(ed.customPopup)
				}
			}
		case pointer.Release:
			if ed.blockDragOn && ed.blockDragID == b.ID && ed.blockDragActive {
				ed.blockDragWin = ed.blockDragOrigin.Add(pe.Position)
				ed.dropBlockAtWindow(b.ID, ed.blockDragWin)
			}
			ed.blockDragOn = false
			ed.blockDragActive = false
		case pointer.Cancel:
			ed.blockDragOn = false
			ed.blockDragActive = false
			ed.customMenuOpen = false
		}
	}
}

func (ed *Editor) askDeleteBlock(b BlockInfo) {
	id := b.ID
	do := func() {
		if err := DeleteBlock(id); err != nil {
			ed.note = "Block delete failed: " + err.Error()
		}
		if ed.win != nil {
			ed.win.Invalidate()
		}
	}
	if ed.ConfirmDelete == nil {
		do()
		return
	}
	name := b.Name
	if name == "" {
		name = "Block"
	}
	ed.customMenuOpen = false
	ed.ConfirmDelete("Delete block \""+name+"\"?", "This cannot be undone.", do)
}

func (ed *Editor) sectionLabel(gtx layout.Context, th *material.Theme, txt string) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th, unit.Sp(11), txt)
		lbl.Color = theme.FgMuted
		return lbl.Layout(gtx)
	})
}

func (ed *Editor) borderedEditor(gtx layout.Context, th *material.Theme, e *widget.Editor, hint string) layout.Dimensions {
	return ed.fieldEditor(gtx, th, e, hint, nil)
}

func (ed *Editor) fieldEditor(gtx layout.Context, th *material.Theme, e *widget.Editor, hint string, onSubmit func()) layout.Dimensions {
	rr := gtx.Dp(unit.Dp(4))
	if e.SingleLine {
		e.Submit = true
	}
	tag := fieldFrame{e}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
			gtx.Execute(key.FocusCmd{Tag: e})
		}
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			border := theme.Border
			if gtx.Focused(e) {
				border = focusBorder()
			}
			paint.FillShape(gtx.Ops, theme.BgField, clip.UniformRRect(rect, rr).Op(gtx.Ops))
			paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
			area := clip.Rect(rect).Push(gtx.Ops)
			event.Op(gtx.Ops, tag)
			pointer.CursorText.Add(gtx.Ops)
			area.Pop()
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(7)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				editorExtraKeys(gtx, e)
				for {
					ev, ok := e.Update(gtx)
					if !ok {
						break
					}
					switch ev.(type) {
					case widget.SubmitEvent:
						gtx.Execute(key.FocusCmd{})
						if onSubmit != nil {
							onSubmit()
						}
					case widget.ChangeEvent:
						ed.touch()
					}
				}
				me := material.Editor(th, e, hint)
				me.TextSize = unit.Sp(12)
				me.HintColor = theme.FgDim
				return me.Layout(gtx)
			})
		},
	)
}

func chipClicks(gtx layout.Context, btns []*widget.Clickable, labels []string, onClick func(string)) {
	for i := range labels {
		for btns[i].Clicked(gtx) {
			onClick(labels[i])
		}
	}
}

func (ed *Editor) chipRow(gtx layout.Context, th *material.Theme, btns []*widget.Clickable, labels []string, selected string) layout.Dimensions {
	avail := gtx.Constraints.Max.X
	chip := func(i int) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return btns[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					active := labels[i] == selected
					semantic.SelectedOp(active).Add(gtx.Ops)
					bg, fg := chipColors(active, btns[i].Hovered())
					return layout.Background{}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							rect := image.Rectangle{Max: gtx.Constraints.Min}
							rr := gtx.Dp(unit.Dp(4))
							if ring := gtx.Dp(unit.Dp(1)); active && ring > 0 {
								paint.FillShape(gtx.Ops, chipStateMark(), clip.UniformRRect(rect, rr).Op(gtx.Ops))
								paint.FillShape(gtx.Ops, theme.Composite(bg, theme.Bg), clip.UniformRRect(rect.Inset(ring), pillRadius(rr-ring, rect.Inset(ring))).Op(gtx.Ops))
							} else {
								paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, rr).Op(gtx.Ops))
							}
							pointer.CursorPointer.Add(gtx.Ops)
							return layout.Dimensions{Size: gtx.Constraints.Min}
						},
						func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(th, unit.Sp(11), labels[i])
								lbl.Color = fg
								return lbl.Layout(gtx)
							})
						},
					)
				})
			})
		})
	}
	var rows []layout.FlexChild
	var cur []layout.FlexChild
	used := 0
	flush := func() {
		if len(cur) == 0 {
			return
		}
		row := cur
		cur = nil
		used = 0
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, row...)
		}))
	}
	for i := range labels {
		i := i
		cw := widgets.MeasureTextWidthCached(gtx, th, unit.Sp(11), font.Font{}, labels[i]) + gtx.Dp(unit.Dp(20))
		if used > 0 && used+cw > avail {
			flush()
		}
		cur = append(cur, chip(i))
		used += cw
	}
	flush()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func (ed *Editor) radioRow(gtx layout.Context, th *material.Theme, clk *widget.Clickable, title string, active bool) layout.Dimensions {
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.SelectedOp(active).Add(gtx.Ops)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		bg := theme.Transparent
		if clk.Hovered() {
			bg = theme.BgHover
		}
		rect := image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(26)))}
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, gtx.Dp(unit.Dp(4))).Op(gtx.Ops))
		pointer.CursorPointer.Add(gtx.Ops)
		gtx.Constraints.Min.Y = rect.Max.Y
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				r := gtx.Dp(unit.Dp(5))
				c := image.Pt(gtx.Dp(unit.Dp(10)), rect.Max.Y/2)
				circ := image.Rect(c.X-r, c.Y-r, c.X+r, c.Y+r)
				col := theme.FgDim
				if active {
					col = accentMark()
					paint.FillShape(gtx.Ops, col, clip.Ellipse(circ).Op(gtx.Ops))
				}
				paint.FillShape(gtx.Ops, col, clip.Stroke{Path: clip.Ellipse(circ).Path(gtx.Ops), Width: 1.5}.Op())
				return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(20)), rect.Max.Y)}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0
				lbl := material.Label(th, unit.Sp(12), title)
				if active {
					lbl.Color = theme.Fg
				} else {
					lbl.Color = theme.FgMuted
				}
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			}),
		)
	})
}

func (ed *Editor) warnBlock(gtx layout.Context, th *material.Theme, n *Node) layout.Dimensions {
	missing := ed.missingVars(n)
	if len(missing) == 0 {
		return layout.Dimensions{}
	}
	return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		is := gtx.Sp(unit.Sp(11))
		drawWarnIcon(gtx, f32.Pt(0, float32(gtx.Dp(unit.Dp(1)))), float32(is), warnMark(theme.Bg), theme.Bg)
		x := is + gtx.Dp(unit.Dp(5))
		defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
		gtx.Constraints.Max.X -= x
		gtx.Constraints.Min.X = 0
		lbl := material.Label(th, unit.Sp(11), "Unknown variables: "+joinComma(missing))
		lbl.Color = warnText(theme.Bg)
		d := lbl.Layout(gtx)
		d.Size.X += x
		return d
	})
}

func joinComma(items []string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += ", "
		}
		out += "{{" + s + "}}"
	}
	return out
}

func (ed *Editor) envDropdown(gtx layout.Context, th *material.Theme, n *Node) []layout.FlexChild {
	opts := ed.envOpts
	if len(ed.envBtns) < len(opts) {
		ed.envBtns = make([]widget.Clickable, len(opts))
	}
	for ed.envDropBtn.Clicked(gtx) {
		ed.envDropOpen = !ed.envDropOpen
		if ed.envDropOpen {
			ed.envDropAtY = widgets.GlobalPointerPos.Y
			if h := ed.envDropBtn.History(); len(h) > 0 {
				ed.envDropAtY -= float32(h[len(h)-1].Position.Y)
			}
		}
	}
	for i, o := range opts {
		i, o := i, o
		for ed.envBtns[i].Clicked(gtx) {
			if n.EnvID != o.ID {
				ed.pushHistory()
				n.EnvID = o.ID
			}
			ed.envDropOpen = false
		}
	}
	optName := func(o EnvOption) string {
		if o.ID == "" {
			return "Active environment"
		}
		return o.Name
	}
	return []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			dims := ed.envDropBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				rr := gtx.Dp(unit.Dp(4))
				bg := theme.BgField
				if ed.envDropBtn.Hovered() {
					bg = theme.BgHover
				}
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions {
						rect := image.Rectangle{Max: gtx.Constraints.Min}
						bcol := theme.Border
						if ed.envDropOpen {
							bcol = theme.Accent
						}
						paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, rr).Op(gtx.Ops))
						paint.FillShape(gtx.Ops, bcol, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
						pointer.CursorPointer.Add(gtx.Ops)
						return layout.Dimensions{Size: gtx.Constraints.Min}
					},
					func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.Y = 0
									name := ed.envName(n.EnvID)
									if n.EnvID == "" {
										name = "Active environment"
									}
									lbl := material.Label(th, unit.Sp(12), name)
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									s := gtx.Dp(unit.Dp(16))
									gtx.Constraints.Min = image.Pt(s, s)
									gtx.Constraints.Max = gtx.Constraints.Min
									ic := widgets.IconExpandMore
									if ed.envDropOpen {
										ic = widgets.IconExpandLess
									}
									return ic.Layout(gtx, theme.FgMuted)
								}),
							)
						})
					},
				)
			})
			ed.envDropMenu = image.Rectangle{}
			if ed.envDropOpen && len(opts) > 0 {
				items := make([]widgets.MenuItem, len(opts))
				for i, o := range opts {
					items[i] = widgets.MenuItem{
						Label:   optName(o),
						Click:   &ed.envBtns[i],
						Checked: n.EnvID == o.ID,
					}
				}
				gap := gtx.Dp(unit.Dp(2))
				fit := menuFit{below: dims.Size.Y + gap, above: -gap, top: -1 << 20, bottom: 1 << 20}
				if ed.winH > 0 {
					btnTop := int(ed.envDropAtY)
					fit.top = ed.canvasOrig.Y - btnTop
					fit.bottom = ed.winH - btnTop
				}
				mg := gtx
				if dropW := dims.Size.X; dropW < gtx.Dp(unit.Dp(widgets.MenuMinWidthDp)) {
					room := gtx.Dp(unit.Dp(260))
					if lim := ed.winW - gtx.Dp(unit.Dp(18)); ed.winW > 0 && room > lim {
						room = lim
					}
					if room > dropW {
						mg.Constraints.Max.X = room
						fit.x = dropW
						fit.alignRight = true
					}
				}
				ed.envDropMenu = ed.fitMenu(mg, th, &ed.envDropOpen, &ed.envDropList, items, fit)
			}
			return dims
		}),
	}
}

type menuFit struct {
	x, below, above int
	top, bottom     int
	clampX          int
	alignRight      bool
}

func listViewport(lp layout.Position, n, view int) (float32, float32) {
	if n <= 0 || lp.Length <= 0 || view >= lp.Length {
		return 0, 1
	}
	total := float32(lp.Length)
	start := (float32(lp.First)*total/float32(n) + float32(lp.Offset)) / total
	end := start + float32(view)/total
	if end > 1 {
		start -= end - 1
		end = 1
	}
	if start < 0 {
		start = 0
	}
	return start, end
}

func scrollList(gtx layout.Context, th *material.Theme, list *widget.List, n int, el layout.ListElement) layout.Dimensions {
	dims := list.List.Layout(gtx, n, el)
	start, end := listViewport(list.Position, n, dims.Size.Y)
	if end-start >= 1 {
		return dims
	}
	barW := gtx.Dp(unit.Dp(6))
	pad := gtx.Dp(unit.Dp(2))
	track := dims.Size.Y - 2*pad
	if track <= 0 {
		return dims
	}
	defer op.Offset(image.Pt(dims.Size.X-barW-pad, 0)).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Exact(image.Pt(barW+pad, dims.Size.Y))
	list.Scrollbar.Update(g, layout.Vertical, start, end)
	length := int((end-start)*float32(track) + 0.5)
	if min := gtx.Dp(unit.Dp(20)); length < min {
		length = min
	}
	if length > track {
		length = track
	}
	top := pad + int(start*float32(track)+0.5)
	if top+length > pad+track {
		top = pad + track - length
	}
	col := th.Palette.Fg
	col.A = 150
	if list.Scrollbar.IndicatorHovered() || list.Scrollbar.Dragging() {
		col.A = 200
	}
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(image.Rect(0, top, barW, top+length), barW/2).Op(gtx.Ops))
	area := clip.Rect(image.Rect(0, top, barW+pad, top+length)).Push(gtx.Ops)
	list.Scrollbar.AddDrag(gtx.Ops)
	list.Scrollbar.AddIndicator(gtx.Ops)
	area.Pop()
	if d := list.Scrollbar.ScrollDistance(); d != 0 {
		list.List.ScrollBy(d * float32(n))
	}
	return dims
}

func (ed *Editor) fitMenu(gtx layout.Context, th *material.Theme, tag event.Tag, list *widget.List, items []widgets.MenuItem, f menuFit) image.Rectangle {
	list.Axis = layout.Vertical
	margin := gtx.Dp(unit.Dp(4))
	minH := gtx.Dp(unit.Dp(36))
	maxH := gtx.Dp(unit.Dp(420))
	limit := func(space int) int {
		if space > maxH {
			space = maxH
		}
		if space < minH {
			space = minH
		}
		return space
	}
	spaceBelow := limit(f.bottom - margin - f.below)
	spaceAbove := limit(f.above - f.top - margin)
	content := func(state *widget.List, limitH int) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			pad := unit.Dp(widgets.MenuListPadDp)
			if theme.CompactMenus {
				pad = 0
			}
			rowMinX := gtx.Constraints.Min.X
			return layout.Inset{Top: pad, Bottom: pad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0
				if h := limitH - 2*gtx.Dp(pad); h < gtx.Constraints.Max.Y {
					gtx.Constraints.Max.Y = h
				}
				return scrollList(gtx, th, state, len(items), func(gtx layout.Context, i int) layout.Dimensions {
					gtx.Constraints.Min.X = rowMinX
					return widgets.MenuRow(gtx, th, items[i])
				})
			})
		}
	}
	var probe widget.List
	probe.Axis = layout.Vertical
	pg := gtx
	pg.Constraints.Min = image.Point{}
	rec := op.Record(gtx.Ops)
	widgets.MenuSurface(pg, nil, widgets.MenuMinWidthDp, content(&probe, spaceBelow))
	rec.Stop()
	fitsBelow := probe.Position.First == 0 && !probe.Position.BeforeEnd
	anchor := widgets.MenuAnchor{Pt: image.Pt(f.x, f.below), AlignRight: f.alignRight}
	limitH := spaceBelow
	if !fitsBelow && spaceAbove > spaceBelow {
		anchor = widgets.MenuAnchor{Pt: image.Pt(f.x, f.above), AlignRight: f.alignRight, AlignBottom: true}
		limitH = spaceAbove
	}
	if f.clampX > 0 {
		anchor.Clamp.X = f.clampX
	}
	dims := widgets.DeferMenuSurfaceAt(gtx, tag, anchor, widgets.MenuMinWidthDp, content(list, limitH))
	origin := anchor.Resolve(dims.Size)
	return image.Rectangle{Min: origin, Max: origin.Add(dims.Size)}
}

func (ed *Editor) deleteClicks(gtx layout.Context) {
	for ed.BtnDelete.Clicked(gtx) {
		if n := ed.selectedNode(); n != nil {
			if n.Kind == KindStart {
				continue
			}
			ed.pushHistory()
			if len(ed.selected) > 1 {
				for id := range ed.selected {
					ed.Scenario.RemoveNode(id)
				}
			} else {
				ed.Scenario.RemoveNode(n.ID)
			}
			ed.clearSelection()
		} else if e := ed.selectedEdge(); e != nil {
			ed.pushHistory()
			ed.Scenario.RemoveEdge(e.ID)
			ed.selEdgeID = ""
		}
	}
}

func (ed *Editor) layoutProps(gtx layout.Context, th *material.Theme) layout.Dimensions {
	ed.deleteClicks(gtx)
	if n := ed.selectedNode(); n != nil {
		return ed.layoutNodeProps(gtx, th, n)
	}
	if e := ed.selectedEdge(); e != nil {
		return ed.layoutEdgeProps(gtx, th, e)
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(12), "Select a node or an arrow on the canvas")
				lbl.Color = theme.FgDim
				return lbl.Layout(gtx)
			})
		}),
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (ed *Editor) layoutNodeProps(gtx layout.Context, th *material.Theme, n *Node) layout.Dimensions {
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				title := n.Kind.Title()
				if len(ed.selected) > 1 {
					title += " · " + strconv.Itoa(len(ed.selected)) + " selected"
				}
				lbl := material.Label(th, unit.Sp(13), title)
				lbl.Color = kindTitle(n.Kind)
				return lbl.Layout(gtx)
			})
		}),
	}

	short := func(full, sh string) string {
		if ed.panelCompact {
			return sh
		}
		return full
	}
	hint := func(txt string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if ed.panelCompact {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(11), txt)
				lbl.Color = theme.FgDim
				return lbl.Layout(gtx)
			})
		})
	}

	if n.Kind != KindStart {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Name") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if ed.focusNameID == n.ID {
					ed.focusNameID = ""
					gtx.Execute(key.FocusCmd{Tag: &n.NameEd})
				}
				return ed.borderedEditor(gtx, th, &n.NameEd, n.Kind.Title())
			}),
		)
	}

	urlSection := func(hint string) []layout.FlexChild {
		return []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "URL") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.URLEd, hint)
			}),
		}
	}
	headersSection := func() []layout.FlexChild {
		return []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Headers (Key: Value per line)", "Headers"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.HeadersEd, "Content-Type: application/json")
			}),
		}
	}
	authTypes := []string{"none", "bearer", "basic"}
	authCookieSections := func() []layout.FlexChild {
		authBtns := make([]*widget.Clickable, len(authTypes))
		for i := range authTypes {
			authBtns[i] = &ed.authKindBtn[i]
		}
		chipClicks(gtx, authBtns, authTypes, func(a string) {
			if a == "none" {
				a = ""
			}
			if n.AuthType == a {
				return
			}
			ed.pushHistory()
			n.AuthType = a
		})
		sel := n.AuthType
		if sel == "" {
			sel = "none"
		}
		out := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Auth") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.chipRow(gtx, th, authBtns, authTypes, sel)
			}),
		}
		switch n.AuthType {
		case "bearer":
			out = append(out,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ed.borderedEditor(gtx, th, &n.AuthTokenEd, "token or {{token}}")
				}),
			)
		case "basic":
			out = append(out,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ed.borderedEditor(gtx, th, &n.AuthUserEd, "username")
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ed.borderedEditor(gtx, th, &n.AuthPassEd, "password")
				}),
			)
		}
		out = append(out,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Cookies (name=value per line)", "Cookies"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.CookiesEd, "session=abc123")
			}),
		)
		return out
	}
	tailSections := func() []layout.FlexChild {
		out := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.warnBlock(gtx, th, n) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Environment") }),
		}
		return append(out, ed.envDropdown(gtx, th, n)...)
	}

	switch n.Kind {
	case KindRequest:
		btns := make([]*widget.Clickable, len(methods))
		for i := range methods {
			btns[i] = &ed.methodBtn[i]
		}
		chipClicks(gtx, btns, methods, func(m string) {
			if n.Method == m {
				return
			}
			ed.pushHistory()
			n.Method = m
		})
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Method") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.chipRow(gtx, th, btns, methods, n.Method)
			}),
		)
		children = append(children, urlSection("https://example.com/api or {{base_url}}/path")...)
		children = append(children, headersSection()...)
		bodyTypes := []string{"raw", "urlencoded", "form", "binary"}
		btBtns := make([]*widget.Clickable, len(bodyTypes))
		for i := range bodyTypes {
			btBtns[i] = &ed.bodyTypeBtn[i]
		}
		chipClicks(gtx, btBtns, bodyTypes, func(b string) {
			if n.BodyType == b || (n.BodyType == "" && b == "raw") {
				return
			}
			ed.pushHistory()
			n.BodyType = b
		})
		bt := n.BodyType
		if bt == "" {
			bt = "raw"
		}
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Body") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.chipRow(gtx, th, btBtns, bodyTypes, bt)
			}),
		)
		switch bt {
		case "binary":
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ed.borderedEditor(gtx, th, &n.BinPathEd, binPathHint)
				}),
			)
		case "urlencoded":
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(90))
					return ed.borderedEditor(gtx, th, &n.BodyEd, "key=value")
				}),
			)
		case "form":
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(90))
					return ed.borderedEditor(gtx, th, &n.BodyEd, formBodyHint)
				}),
			)
		default:
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(90))
					return ed.borderedEditor(gtx, th, &n.BodyEd, "{ }")
				}),
			)
		}
		children = append(children, authCookieSections()...)
		children = append(children, tailSections()...)
	case KindWSRequest:
		children = append(children, urlSection("wss://example.com/socket or {{ws_url}}")...)
		children = append(children, headersSection()...)
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Subprotocols (comma separated)", "Subprotocols"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.SubprotosEd, "graphql-ws, mqtt")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Message to send (optional)", "Message"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(90))
				return ed.borderedEditor(gtx, th, &n.BodyEd, `{"hello":"world"} — BIN opcode expects hex`)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Opcode") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				opTypes := []string{"TEXT", "BIN"}
				opBtns := []*widget.Clickable{&ed.wsOpBtn[0], &ed.wsOpBtn[1]}
				chipClicks(gtx, opBtns, opTypes, func(o string) {
					if n.WSOpcode == o || (n.WSOpcode == "" && o == "TEXT") {
						return
					}
					ed.pushHistory()
					n.WSOpcode = o
				})
				sel := n.WSOpcode
				if sel == "" {
					sel = "TEXT"
				}
				return ed.chipRow(gtx, th, opBtns, opTypes, sel)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Collect replies for, ms", "Wait, ms"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.WaitMsEd, "1000")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbls := []string{"skip TLS verify"}
				btns := []*widget.Clickable{&ed.wsInsecBtn[0]}
				chipClicks(gtx, btns, lbls, func(string) {
					ed.pushHistory()
					n.InsecureTLS = !n.InsecureTLS
				})
				sel := ""
				if n.InsecureTLS {
					sel = lbls[0]
				}
				return ed.chipRow(gtx, th, btns, lbls, sel)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbls := []string{"keep socket open"}
				btns := []*widget.Clickable{&ed.wsKeepBtn}
				chipClicks(gtx, btns, lbls, func(string) {
					ed.pushHistory()
					n.KeepOpen = !n.KeepOpen
				})
				sel := ""
				if n.KeepOpen {
					sel = lbls[0]
				}
				return ed.chipRow(gtx, th, btns, lbls, sel)
			}),
		)
		children = append(children, authCookieSections()...)
		children = append(children,
			hint("The node connects, optionally sends one message and collects replies for the wait window. With 'keep socket open' the connection stays alive so later WS Message nodes can send into it; otherwise it disconnects. Replies become the response body for conditions and Set Variable; several JSON replies are addressed by index: $.0.type, $.1.id."),
		)
		children = append(children, tailSections()...)
	case KindWSSend:
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Message to send", "Message"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(90))
				return ed.borderedEditor(gtx, th, &n.BodyEd, `{"hello":"world"} — BIN opcode expects hex`)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Opcode") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				opTypes := []string{"TEXT", "BIN"}
				opBtns := []*widget.Clickable{&ed.wsOpBtn[0], &ed.wsOpBtn[1]}
				chipClicks(gtx, opBtns, opTypes, func(o string) {
					if n.WSOpcode == o || (n.WSOpcode == "" && o == "TEXT") {
						return
					}
					ed.pushHistory()
					n.WSOpcode = o
				})
				sel := n.WSOpcode
				if sel == "" {
					sel = "TEXT"
				}
				return ed.chipRow(gtx, th, opBtns, opTypes, sel)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Collect replies for, ms", "Wait, ms"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.WaitMsEd, "1000")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbls := []string{"close socket after"}
				btns := []*widget.Clickable{&ed.wsCloseBtn}
				chipClicks(gtx, btns, lbls, func(string) {
					ed.pushHistory()
					n.WSClose = !n.WSClose
				})
				sel := ""
				if n.WSClose {
					sel = lbls[0]
				}
				return ed.chipRow(gtx, th, btns, lbls, sel)
			}),
			hint("Sends the message into the socket opened by the nearest previous WebSocket node with 'keep socket open'. Replies collected during the wait window become the response body for conditions and Set Variable; several JSON replies are addressed by index: $.0.type, $.1.id."),
		)
		children = append(children, tailSections()...)
	case KindGQLRequest:
		children = append(children, urlSection("https://example.com/graphql")...)
		children = append(children, headersSection()...)
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Query") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(90))
				return ed.borderedEditor(gtx, th, &n.BodyEd, "query { me { id } }")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Variables (JSON)", "Variables"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(60))
				return ed.borderedEditor(gtx, th, &n.VarsEd, "{ }")
			}),
		)
		children = append(children, authCookieSections()...)
		children = append(children, tailSections()...)
	case KindLoop:
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Iterations") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.CountEd, "3")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("For each array (overrides iterations)", "For each"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.LoopSrcEd, "$.data.items")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Delay between iterations, ms", "Delay, ms"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.DelayEd, "0")
			}),
			hint("Loop is a container: nodes placed inside run on every iteration. Arrows from the loop itself fire after all iterations."),
			hint("With an array path, the loop walks the last response's array; inside use {{loop.index}}, {{loop.item}} and {{loop.item.field}}."),
		)
	case KindDelay:
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Delay, ms") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.DelayEd, "1000")
			}),
		)
	case KindSetVar:
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Variable name", "Name"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.VarNameEd, "token")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Value ($.path / $header.Name / $status)", "Value"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &n.VarValueEd, "$.data.token, $ (whole body), $header.Set-Cookie, $status or literal")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.warnBlock(gtx, th, n) }),
			hint("Stored variables are available as {{name}} in URLs, headers, bodies and conditions of next nodes. $.path reads the last response body, $header.Name a response header, $status the code."),
		)
	case KindNote:
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Text") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(70))
				return ed.borderedEditor(gtx, th, &n.BodyEd, "Note text")
			}),
		)
	case KindCondition:
		children = append(children,
			hint("Routing rules are configured on outgoing arrows: select an arrow and set its condition."),
		)
	}

	if n.Kind != KindStart {
		saveBlock := func() {
			if ed.saveSelectionAsBlock(ed.blockNameEd.Text()) {
				ed.blockNameEd.SetText("")
			}
		}
		for ed.blockSaveBtn.Clicked(gtx) {
			saveBlock()
		}
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.sectionLabel(gtx, th, short("Save selection as block", "Save block"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if ed.panelCompact {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return ed.fieldEditor(gtx, th, &ed.blockNameEd, "Block name", saveBlock)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							btn := widgets.FilledButton(th, &ed.blockSaveBtn, "Save", theme.BgSecondary, theme.Fg)
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return hand(gtx, btn.Layout(gtx))
						}),
					)
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return ed.fieldEditor(gtx, th, &ed.blockNameEd, "Block name", saveBlock)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := widgets.FilledButton(th, &ed.blockSaveBtn, "Save", theme.BgSecondary, theme.Fg)
						btn.Inset.Top, btn.Inset.Bottom = unit.Dp(7), unit.Dp(7)
						return hand(gtx, btn.Layout(gtx))
					}),
				)
			}),
		)
		label := "Delete node"
		if len(ed.selected) > 1 {
			label = "Delete " + strconv.Itoa(len(ed.selected)) + " nodes"
		}
		if ed.panelCompact {
			label = "Delete"
			if len(ed.selected) > 1 {
				label = "Delete " + strconv.Itoa(len(ed.selected))
			}
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				btn := widgets.DangerButton(th, &ed.BtnDelete, label)
				btn.Inset = layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return hand(gtx, btn.Layout(gtx))
			})
		}))
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (ed *Editor) layoutEdgeProps(gtx layout.Context, th *material.Theme, e *Edge) layout.Dimensions {
	from := ed.Scenario.NodeByID(e.From)
	to := ed.Scenario.NodeByID(e.To)
	title := "Arrow"
	if from != nil && to != nil {
		title = from.DisplayName() + " → " + to.DisplayName()
	}

	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(13), title)
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Condition") }),
	}

	for i, ck := range CondKinds {
		i, ck := i, ck
		for ed.condBtn[i].Clicked(gtx) {
			if e.Cond != ck {
				ed.pushHistory()
				e.setCond(ck)
			}
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ed.radioRow(gtx, th, &ed.condBtn[i], ck.Title(), e.Cond == ck)
		}))
	}

	switch e.Cond {
	case CondStatus:
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Status pattern") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &e.ValueEd, "200, 2xx, 4xx ...")
			}),
		)
	case CondBodyField:
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Field path") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &e.ValueEd, "$.data.items.0.id")
			}),
		)
	case CondArrayCount:
		btns := make([]*widget.Clickable, len(ops))
		for i := range ops {
			btns[i] = &ed.opBtn[i]
		}
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := "Array field path"
				if ed.panelCompact {
					lbl = "Array path"
				}
				return ed.sectionLabel(gtx, th, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &e.ValueEd, "$.data.items")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Comparison") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				chipClicks(gtx, btns, ops, func(o string) {
					if e.Op == o {
						return
					}
					ed.pushHistory()
					e.Op = o
				})
				return ed.chipRow(gtx, th, btns, ops, e.Op)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Count") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &e.CountEd, "0")
			}),
		)
	case CondBodyValue:
		btns := make([]*widget.Clickable, len(valueOps))
		for i := range valueOps {
			btns[i] = &ed.valOpBtn[i]
		}
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Field path") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &e.ValueEd, "$.data.status")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return ed.sectionLabel(gtx, th, "Comparison") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				chipClicks(gtx, btns, valueOps, func(o string) {
					if e.Op == o {
						return
					}
					ed.pushHistory()
					e.Op = o
				})
				return ed.chipRow(gtx, th, btns, valueOps, e.Op)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := "Expected value ({{vars}} allowed)"
				if ed.panelCompact {
					lbl = "Expected"
				}
				return ed.sectionLabel(gtx, th, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ed.borderedEditor(gtx, th, &e.Val2Ed, "ok")
			}),
		)
	}

	delLbl := "Delete arrow"
	if ed.panelCompact {
		delLbl = "Delete"
	}
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			btn := widgets.DangerButton(th, &ed.BtnDelete, delLbl)
			btn.Inset = layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return hand(gtx, btn.Layout(gtx))
		})
	}))

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func fmtDur(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d < time.Second {
		return itoa(int(d.Milliseconds())) + "ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + "s"
}

func (ed *Editor) historyRows(gtx layout.Context, th *material.Theme) (int, func(gtx layout.Context, i int) layout.Dimensions) {
	runs := ed.Runner.Runs()
	if len(runs) == 0 {
		return 1, func(gtx layout.Context, _ int) layout.Dimensions {
			msg := "No runs yet. Press \"Run scenario\"."
			if ed.panelCompact {
				msg = "No runs yet"
			}
			return layout.Inset{Top: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(12), msg)
				lbl.Color = theme.FgDim
				return lbl.Layout(gtx)
			})
		}
	}
	for _, rec := range runs {
		for rec.SelBtn.Clicked(gtx) {
			ed.histRun = rec
		}
	}
	selected := ed.histRun
	found := false
	for _, r := range runs {
		if r == selected {
			found = true
			break
		}
	}
	if !found {
		selected = runs[len(runs)-1]
	}
	entries := ed.Runner.Entries(selected)
	head := len(runs) + 2
	lo := ed.histList.Position.First - 1 - head
	hi := ed.histList.Position.First + ed.histList.Position.Count + 1 - head
	if lo < 0 {
		lo = 0
	}
	if hi > len(entries) {
		hi = len(entries)
	}
	for i := lo; i < hi; i++ {
		ent := entries[i]
		for ent.Click.Clicked(gtx) {
			ent.Expanded = !ent.Expanded
		}
	}
	count := head + len(entries)
	if len(entries) == 0 {
		count++
	}
	return count, func(gtx layout.Context, i int) layout.Dimensions {
		switch {
		case i == 0:
			return ed.sectionLabel(gtx, th, "Runs")
		case i <= len(runs):
			return ed.historyRunRow(gtx, th, runs[len(runs)-i], selected)
		case i == len(runs)+1:
			return ed.sectionLabel(gtx, th, "Requests")
		case len(entries) == 0:
			lbl := material.Label(th, unit.Sp(11), "No requests executed")
			lbl.Color = theme.FgDim
			return lbl.Layout(gtx)
		}
		return ed.historyEntryRow(gtx, th, entries[i-head])
	}
}

func (ed *Editor) historyRunRow(gtx layout.Context, th *material.Theme, rec, selected *RunRecord) layout.Dimensions {
	st := ed.Runner.runState(rec)
	return rec.SelBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		bg := theme.Transparent
		if rec == selected {
			bg = theme.BgHover
		} else if rec.SelBtn.Hovered() {
			bg = theme.Mix(theme.Bg, theme.BgHover, 0.5)
		}
		rect := image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(24)))}
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, gtx.Dp(unit.Dp(4))).Op(gtx.Ops))
		pointer.CursorPointer.Add(gtx.Ops)
		gtx.Constraints.Min.Y = rect.Max.Y
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				r := gtx.Dp(unit.Dp(4))
				c := image.Pt(gtx.Dp(unit.Dp(9)), rect.Max.Y/2)
				circ := image.Rect(c.X-r, c.Y-r, c.X+r, c.Y+r)
				paint.FillShape(gtx.Ops, runDot(st), clip.Ellipse(circ).Op(gtx.Ops))
				return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(18)), rect.Max.Y)}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0
				txt := rec.Label
				if ed.panelCompact {
					clock := rec.Clock
					if len(clock) > 5 {
						clock = clock[:5]
					}
					txt = itoa(rec.Seq) + " · " + clock
				} else if d := fmtDur(st.dur); st.done && d != "" {
					txt += " · " + d
				}
				lbl := material.Label(th, unit.Sp(11), txt)
				if rec == selected {
					lbl.Color = theme.Fg
				} else {
					lbl.Color = theme.FgMuted
				}
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			}),
		)
	})
}

func (ed *Editor) historyEntryRow(gtx layout.Context, th *material.Theme, ent *RunEntry) layout.Dimensions {
	return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ent.Click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					bg := theme.BgField
					if ent.Click.Hovered() {
						bg = theme.BgHover
					}
					rr := gtx.Dp(unit.Dp(4))
					return layout.Background{}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							rect := image.Rectangle{Max: gtx.Constraints.Min}
							paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, rr).Op(gtx.Ops))
							pointer.CursorPointer.Add(gtx.Ops)
							return layout.Dimensions{Size: gtx.Constraints.Min}
						},
						func(gtx layout.Context) layout.Dimensions {
							return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								status := ent.Status
								if ed.panelCompact {
									if ent.Code > 0 {
										status = strconv.Itoa(ent.Code)
									} else {
										status = "ERR"
									}
								}
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(th, unit.Sp(11), status)
												lbl.Color = statusCodeColor(ent.Code, ent.OK)
												lbl.Font.Weight = 600
												lbl.MaxLines = 1
												return lbl.Layout(gtx)
											}),
											layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												gtx.Constraints.Min.Y = 0
												lbl := material.Label(th, unit.Sp(11), ent.Node)
												lbl.MaxLines = 1
												return lbl.Layout(gtx)
											}),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												d := fmtDur(ent.Dur)
												if d == "" {
													return layout.Dimensions{}
												}
												lbl := material.Label(th, unit.Sp(10), d)
												lbl.Color = theme.FgMuted
												return lbl.Layout(gtx)
											}),
										)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if ed.panelCompact {
											return layout.Dimensions{}
										}
										lbl := material.Label(th, unit.Sp(10), ent.Detail)
										lbl.Color = theme.FgMuted
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
								)
							})
						},
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !ent.Expanded {
					return layout.Dimensions{}
				}
				body := ent.Body
				if body == "" {
					body = "(empty body)"
				}
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					rr := gtx.Dp(unit.Dp(4))
					return layout.Background{}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							rect := image.Rectangle{Max: gtx.Constraints.Min}
							paint.FillShape(gtx.Ops, theme.BgDark, clip.UniformRRect(rect, rr).Op(gtx.Ops))
							paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
							return layout.Dimensions{Size: gtx.Constraints.Min}
						},
						func(gtx layout.Context) layout.Dimensions {
							return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Constraints.Max.X
										lbl := widgets.MonoLabel(th, unit.Sp(10), body)
										lbl.Color = theme.FgMuted
										return lbl.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if ent.BodyLen <= maxHistoryBody {
											return layout.Dimensions{}
										}
										txt := "… truncated · " + itoa(ent.BodyLen/1024) + " KB total"
										return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(th, unit.Sp(10), txt)
											lbl.Color = theme.FgDim
											return lbl.Layout(gtx)
										})
									}),
								)
							})
						},
					)
				})
			}),
		)
	})
}
