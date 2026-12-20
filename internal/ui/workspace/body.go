package workspace

import (
	"image"
	"os"
	"path/filepath"

	"rete/internal/model"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio-x/explorer"
	"github.com/nanorele/gio/app"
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

type rawBodyRenderer func(gtx layout.Context) layout.Dimensions

type formPartFileResult struct {
	part *FormDataPart
	path string
	size int64
}

type binaryFileResult struct {
	path string
	size int64
}

func (t *RequestTab) layoutBody(gtx layout.Context, th *material.Theme, win *app.Window, exp *explorer.Explorer, env map[string]string, drawRaw rawBodyRenderer) layout.Dimensions {
	t.drainBodyChans()
	switch t.BodyType {
	case model.BodyNone:
		return t.layoutNoneBody(gtx, th)
	case model.BodyURLEncoded:
		return t.layoutURLEncodedBody(gtx, th, env)
	case model.BodyFormData:
		return t.layoutFormDataBody(gtx, th, win, exp, env)
	case model.BodyBinary:
		return t.layoutBinaryBody(gtx, th, win, exp)
	default:
		return drawRaw(gtx)
	}
}

func (t *RequestTab) drainBodyChans() {
	if t.formPartFileChan != nil {
		for {
			select {
			case res := <-t.formPartFileChan:
				if res.part != nil {
					for _, p := range t.FormParts {
						if p == res.part {
							p.FilePath = res.path
							p.FileSize = res.size
							t.dirtyCheckNeeded = true
							break
						}
					}
				}
				continue
			default:
			}
			break
		}
	}
	if t.binaryFileChan != nil {
		select {
		case res := <-t.binaryFileChan:
			t.BinaryFilePath = res.path
			t.BinaryFileSize = res.size
			t.UpdateSystemHeaders()
			t.dirtyCheckNeeded = true
		default:
		}
	}
}

func fillBodyBackground(gtx layout.Context) {
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: gtx.Constraints.Max}.Op())
}

func (t *RequestTab) layoutNoneBody(gtx layout.Context, th *material.Theme) layout.Dimensions {
	fillBodyBackground(gtx)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(13), "This request has no body")
				lbl.Color = theme.FgMuted
				lbl.Alignment = text.Middle
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(11), "Pick a body type from the selector above to enable input.")
				lbl.Color = theme.FgDim
				lbl.Alignment = text.Middle
				return lbl.Layout(gtx)
			}),
		)
	})
}

func (t *RequestTab) layoutURLEncodedBody(gtx layout.Context, th *material.Theme, env map[string]string) layout.Dimensions {
	for t.AddUEPartBtn.Clicked(gtx) {
		t.URLEncoded = append(t.URLEncoded, NewURLEncodedPart("", ""))
		t.dirtyCheckNeeded = true
		t.UEList.ScrollTo(len(t.URLEncoded) - 1)
		t.requestFocus(gtx, &t.URLEncoded[len(t.URLEncoded)-1].Key)
	}
	for i := 0; i < len(t.URLEncoded); i++ {
		if t.URLEncoded[i].DelBtn.Clicked(gtx) {
			t.URLEncoded = append(t.URLEncoded[:i], t.URLEncoded[i+1:]...)
			i--
			t.dirtyCheckNeeded = true
		}
	}
	for _, p := range t.URLEncoded {
		for p.EnableBtn.Clicked(gtx) {
			p.Disabled = !p.Disabled
			t.dirtyCheckNeeded = true
		}
		bodyEditorEvents(gtx, &p.Key, &t.dirtyCheckNeeded)
		bodyEditorEvents(gtx, &p.Value, &t.dirtyCheckNeeded)
	}

	return layoutBodyRows(gtx, th, &t.UEList, len(t.URLEncoded), unit.Dp(12), "No fields. Click + Add field to add one.",
		func(gtx layout.Context, i int) layout.Dimensions { return urlEncodedRow(gtx, th, t.URLEncoded[i], env) },
		&t.AddUEPartBtn, "+ Add field")
}

func layoutBodyRows(gtx layout.Context, th *material.Theme, list *widget.List, n int, inset unit.Dp, hint string, row layout.ListElement, add *widget.Clickable, addLabel string) layout.Dimensions {
	fillBodyBackground(gtx)
	return layout.UniformInset(inset).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gap := gtx.Dp(unit.Dp(8))
		agtx := gtx
		agtx.Constraints.Min = image.Point{}
		macro := op.Record(gtx.Ops)
		addDims := addRowButton(th, add, addLabel)(agtx)
		addCall := macro.Stop()

		rgtx := gtx
		rgtx.Constraints.Min.Y = 0
		rgtx.Constraints.Max.Y = max(gtx.Constraints.Max.Y-addDims.Size.Y-gap, 0)
		var rows layout.Dimensions
		if n == 0 {
			rows = emptyHint(rgtx, th, hint)
		} else {
			rows = widgets.VScrollList(rgtx, th, list, n, func(gtx layout.Context, i int) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(1), Left: unit.Dp(1), Right: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return row(gtx, i)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if i >= n-1 {
							return layout.Dimensions{}
						}
						return rowDivider(gtx)
					}),
				)
			})
		}
		st := op.Offset(image.Pt(0, rows.Size.Y+gap)).Push(gtx.Ops)
		addCall.Add(gtx.Ops)
		st.Pop()
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, rows.Size.Y+gap+addDims.Size.Y)}
	})
}

func partToggle(gtx layout.Context, th *material.Theme, clk *widget.Clickable, on bool) layout.Dimensions {
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(gtx.Dp(unit.Dp(20)), widgets.KVRowHeight(gtx, th))
		pointer.CursorPointer.Add(gtx.Ops)
		box := gtx.Dp(unit.Dp(14))
		off := op.Offset(image.Pt((size.X-box)/2, (size.Y-box)/2)).Push(gtx.Ops)
		bg := theme.BgField
		if clk.Hovered() {
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(box, box)}.Op())
		widgets.PaintBorder1px(gtx, image.Pt(box, box), theme.Border)
		if on {
			igtx := gtx
			igtx.Constraints = layout.Exact(image.Pt(box, box))
			widgets.IconCheck.Layout(igtx, th.Fg)
		}
		off.Pop()
		return layout.Dimensions{Size: size}
	})
}

func dimIfDisabled(gtx layout.Context, disabled bool, w layout.Widget) layout.Dimensions {
	if !disabled {
		return w(gtx)
	}
	defer paint.PushOpacity(gtx.Ops, 0.4).Pop()
	return w(gtx)
}

func urlEncodedRow(gtx layout.Context, th *material.Theme, p *URLEncodedPart, env map[string]string) layout.Dimensions {
	fieldH := widgets.KVRowHeight(gtx, th)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return partToggle(gtx, th, &p.EnableBtn, !p.Disabled)
		}),
		layout.Flexed(0.32, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = fieldH
			gtx.Constraints.Max.Y = fieldH
			return dimIfDisabled(gtx, p.Disabled, func(gtx layout.Context) layout.Dimensions {
				return widgets.TextFieldOverlay(gtx, th, &p.Key, "Key", true, env, 0, unit.Sp(11))
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = fieldH
			gtx.Constraints.Max.Y = fieldH
			return dimIfDisabled(gtx, p.Disabled, func(gtx layout.Context) layout.Dimensions {
				return widgets.TextFieldOverlay(gtx, th, &p.Value, "Value", true, env, 0, unit.Sp(11))
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			bw := gtx.Dp(unit.Dp(20))
			gtx.Constraints.Min = image.Point{X: bw, Y: fieldH}
			gtx.Constraints.Max = gtx.Constraints.Min
			return p.DelBtn.Layout(gtx, deleteCell)
		}),
	)
}

func (t *RequestTab) layoutFormDataBody(gtx layout.Context, th *material.Theme, win *app.Window, exp *explorer.Explorer, env map[string]string) layout.Dimensions {
	for t.AddFormPartBtn.Clicked(gtx) {
		t.FormParts = append(t.FormParts, NewFormPart("", "", model.FormPartText, "", 0))
		t.dirtyCheckNeeded = true
		t.FormList.ScrollTo(len(t.FormParts) - 1)
		t.requestFocus(gtx, &t.FormParts[len(t.FormParts)-1].Key)
	}
	for i := 0; i < len(t.FormParts); i++ {
		p := t.FormParts[i]
		if p.DelBtn.Clicked(gtx) {
			t.FormParts = append(t.FormParts[:i], t.FormParts[i+1:]...)
			i--
			t.dirtyCheckNeeded = true
			continue
		}
		for p.KindBtn.Clicked(gtx) {
			if p.Kind == model.FormPartText {
				p.Kind = model.FormPartFile
			} else {
				p.Kind = model.FormPartText
			}
			t.dirtyCheckNeeded = true
		}
		for p.ChooseBtn.Clicked(gtx) {
			if exp != nil {
				go pickFileForFormPart(exp, p, t.formPartFileChan, win)
			}
		}
		for p.EnableBtn.Clicked(gtx) {
			p.Disabled = !p.Disabled
			t.dirtyCheckNeeded = true
		}
		bodyEditorEvents(gtx, &p.Key, &t.dirtyCheckNeeded)
		bodyEditorEvents(gtx, &p.Value, &t.dirtyCheckNeeded)
	}

	return layoutBodyRows(gtx, th, &t.FormList, len(t.FormParts), unit.Dp(4), "No parts. Click + Add part to add a text field or file.",
		func(gtx layout.Context, i int) layout.Dimensions { return formPartRow(gtx, th, t.FormParts[i], env) },
		&t.AddFormPartBtn, "+ Add part")
}

func (t *RequestTab) layoutBinaryBody(gtx layout.Context, th *material.Theme, win *app.Window, exp *explorer.Explorer) layout.Dimensions {
	for t.ChooseBinaryBtn.Clicked(gtx) {
		if exp != nil {
			go pickFileForBinary(exp, t.binaryFileChan, win)
		}
	}
	fillBodyBackground(gtx)
	return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(11), "Sends one file as the request body.")
				lbl.Color = theme.FgMuted
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.Bordered1px(gtx, unit.Dp(4), theme.Border, func(gtx layout.Context) layout.Dimensions {
					return material.Clickable(gtx, &t.ChooseBinaryBtn, func(gtx layout.Context) layout.Dimensions {
						pointer.CursorPointer.Add(gtx.Ops)
						mac := op.Record(gtx.Ops)
						mgtx := gtx
						mgtx.Constraints.Min = image.Point{}
						lineH := material.Label(th, unit.Sp(11), "X").Layout(mgtx).Size.Y
						mac.Stop()
						size := image.Pt(gtx.Constraints.Max.X, lineH+2*gtx.Dp(unit.Dp(6)))
						gtx.Constraints.Min = size
						gtx.Constraints.Max = size
						bg := theme.BgField
						if t.ChooseBinaryBtn.Hovered() {
							bg = theme.BgHover
						}
						paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
						label := "Choose a file..."
						if t.BinaryFilePath != "" {
							label = filepath.Base(t.BinaryFilePath) + "  |  " + formatSize(t.BinaryFileSize)
						}
						lbl := widgets.MonoLabel(th, unit.Sp(11), label)
						if t.BinaryFilePath == "" {
							lbl.Color = theme.FgMuted
						}
						lbl.MaxLines = 1
						lbl.Truncator = "…"
						layout.Inset{Top: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, lbl.Layout)
						return layout.Dimensions{Size: size}
					})
				})
			}),
		)
	})
}

func formPartRow(gtx layout.Context, th *material.Theme, p *FormDataPart, env map[string]string) layout.Dimensions {
	fieldH := widgets.KVRowHeight(gtx, th)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return partToggle(gtx, th, &p.EnableBtn, !p.Disabled)
		}),
		layout.Flexed(0.32, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = fieldH
			gtx.Constraints.Max.Y = fieldH
			return dimIfDisabled(gtx, p.Disabled, func(gtx layout.Context) layout.Dimensions {
				return widgets.TextFieldOverlay(gtx, th, &p.Key, "Key", true, env, 0, unit.Sp(11))
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			label := "Text"
			if p.Kind == model.FormPartFile {
				label = "File"
			}
			gtx.Constraints.Min = image.Pt(gtx.Dp(unit.Dp(56)), fieldH)
			gtx.Constraints.Max = gtx.Constraints.Min
			return material.Clickable(gtx, &p.KindBtn, func(gtx layout.Context) layout.Dimensions {
				pointer.CursorPointer.Add(gtx.Ops)
				bg := theme.BgField
				if p.KindBtn.Hovered() {
					bg = theme.BgHover
				}
				paint.FillShape(gtx.Ops, bg, clip.Rect{Max: gtx.Constraints.Min}.Op())
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := widgets.MonoLabel(th, unit.Sp(10), label)
					lbl.Color = theme.FgMuted
					return lbl.Layout(gtx)
				})
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = fieldH
			gtx.Constraints.Max.Y = fieldH
			return dimIfDisabled(gtx, p.Disabled, func(gtx layout.Context) layout.Dimensions {
				if p.Kind == model.FormPartText {
					return widgets.TextFieldOverlay(gtx, th, &p.Value, "Value", true, env, 0, unit.Sp(11))
				}
				return formFilePicker(gtx, th, p)
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			bw := gtx.Dp(unit.Dp(20))
			bh := fieldH
			gtx.Constraints.Min = image.Point{X: bw, Y: bh}
			gtx.Constraints.Max = gtx.Constraints.Min
			return p.DelBtn.Layout(gtx, deleteCell)
		}),
	)
}

func formFilePicker(gtx layout.Context, th *material.Theme, p *FormDataPart) layout.Dimensions {
	return material.Clickable(gtx, &p.ChooseBtn, func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		size := image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
		gtx.Constraints.Min = size
		gtx.Constraints.Max = size
		bg := theme.BgField
		if p.ChooseBtn.Hovered() {
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
		widgets.PaintBorder1px(gtx, size, theme.Border)
		label := "Choose a file..."
		if p.FilePath != "" {
			label = filepath.Base(p.FilePath) + "  |  " + formatSize(p.FileSize)
		}
		lbl := widgets.MonoLabel(th, unit.Sp(11), label)
		if p.FilePath == "" {
			lbl.Color = theme.FgMuted
		}
		lbl.MaxLines = 1
		lbl.Truncator = "…"
		layout.Inset{Top: unit.Dp(6), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, lbl.Layout)
		return layout.Dimensions{Size: size}
	})
}

func emptyHint(gtx layout.Context, th *material.Theme, msg string) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th, unit.Sp(11), msg)
		lbl.Color = theme.FgMuted
		return lbl.Layout(gtx)
	})
}

func rowDivider(gtx layout.Context) layout.Dimensions {
	h := gtx.Dp(unit.Dp(1))
	size := image.Point{X: gtx.Constraints.Max.X, Y: h}
	paint.FillShape(gtx.Ops, theme.BorderLight, clip.Rect{Max: size}.Op())
	return layout.Dimensions{Size: size}
}

func deleteCell(gtx layout.Context) layout.Dimensions {
	pointer.CursorPointer.Add(gtx.Ops)
	return widgets.DeleteButtonInside(gtx)
}

func addRowButton(th *material.Theme, btn *widget.Clickable, label string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return widgets.Bordered1px(gtx, unit.Dp(4), theme.Border, func(gtx layout.Context) layout.Dimensions {
			b := widgets.FilledButton(th, btn, label, theme.BgField, th.Fg)
			b.TextSize = unit.Sp(11)
			b.CornerRadius = 0
			b.Inset = layout.UniformInset(unit.Dp(6))
			return handCursor(gtx, b.Layout(gtx))
		})
	}
}

func bodyEditorEvents(gtx layout.Context, ed *widget.Editor, dirty *bool) {
	widgets.HandleEditorShortcuts(gtx, ed)
	for {
		ev, ok := ed.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			*dirty = true
		}
	}
}

func pickFileForFormPart(exp *explorer.Explorer, p *FormDataPart, ch chan formPartFileResult, win *app.Window) {
	rc, err := exp.ChooseFile()
	if err != nil || rc == nil {
		return
	}
	var path string
	var size int64
	if f, ok := rc.(*os.File); ok {
		path = f.Name()
		if fi, err := f.Stat(); err == nil {
			size = fi.Size()
		}
	}
	_ = rc.Close()
	if path == "" {
		return
	}
	select {
	case ch <- formPartFileResult{part: p, path: path, size: size}:
	default:
	}
	if win != nil {
		win.Invalidate()
	}
}

func pickFileForBinary(exp *explorer.Explorer, ch chan binaryFileResult, win *app.Window) {
	rc, err := exp.ChooseFile()
	if err != nil || rc == nil {
		return
	}
	var path string
	var size int64
	if f, ok := rc.(*os.File); ok {
		path = f.Name()
		if fi, err := f.Stat(); err == nil {
			size = fi.Size()
		}
	}
	_ = rc.Close()
	if path == "" {
		return
	}
	select {
	case ch <- binaryFileResult{path: path, size: size}:
	default:
	}
	if win != nil {
		win.Invalidate()
	}
}
