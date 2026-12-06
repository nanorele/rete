package workspace

import (
	"image"
	"io"
	"strings"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/app"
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

func (t *RequestTab) layoutGraphQLBody(gtx layout.Context, th *material.Theme, win *app.Window, activeEnv map[string]string, ratio *float32, stacked, isDragging bool) layout.Dimensions {
	t.EnsureGQL()

	flexAxis := layout.Horizontal
	leftInset := layout.Inset{Right: unit.Dp(1)}
	rightInset := layout.Inset{Left: unit.Dp(1)}
	if stacked {
		flexAxis = layout.Vertical
		leftInset = layout.Inset{Bottom: unit.Dp(1)}
		rightInset = layout.Inset{Top: unit.Dp(1)}
	}

	return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return t.layoutModeBar(gtx, th, &t.LayoutHorizBtn, &t.LayoutVertBtn, stacked)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: flexAxis}.Layout(gtx,
					layout.Flexed(*ratio, func(gtx layout.Context) layout.Dimensions {
						if stacked {
							t.splitPaneRec = gtx.Constraints.Max.Y
						} else {
							t.splitPaneRec = gtx.Constraints.Max.X
						}
						d := leftInset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return t.layoutGraphQLComposerPane(gtx, th, win, activeEnv)
						})
						if stacked {
							t.PaneDrawnH = d.Size.Y
						} else {
							t.PaneDrawnH = d.Size.X
						}
						return d
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						thick := gtx.Dp(unit.Dp(4))
						var size image.Point
						var cursor pointer.Cursor
						if stacked {
							size = image.Point{X: gtx.Constraints.Min.X, Y: thick}
							cursor = pointer.CursorRowResize
						} else {
							size = image.Point{X: thick, Y: gtx.Constraints.Min.Y}
							cursor = pointer.CursorColResize
						}
						rect := clip.Rect{Max: size}
						defer rect.Push(gtx.Ops).Pop()
						cursor.Add(gtx.Ops)
						t.SplitDrag.Add(gtx.Ops)
						for {
							_, ok := gtx.Event(pointer.Filter{Target: &t.SplitDrag, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
							if !ok {
								break
							}
						}
						return layout.Dimensions{Size: size}
					}),
					layout.Flexed(1-*ratio, func(gtx layout.Context) layout.Dimensions {
						if stacked {
							t.splitRespRec = gtx.Constraints.Max.Y
						} else {
							t.splitRespRec = gtx.Constraints.Max.X
						}
						return rightInset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return t.layoutGraphQLResponsePane(gtx, th, win, isDragging)
						})
					}),
				)
			}),
		)
	})
}

func (t *RequestTab) gqlBelowHeadersMinPx(gtx layout.Context) int {
	row := t.headersRowPx(gtx)
	line := gtx.Dp(unit.Dp(1))
	return 2*(row+line) + gtx.Dp(unit.Dp(4)) + 2*gtx.Dp(unit.Dp(36))
}

func (t *RequestTab) layoutGraphQLComposerPane(gtx layout.Context, th *material.Theme, win *app.Window, activeEnv map[string]string) layout.Dimensions {
	g := t.EnsureGQL()

	for g.QueryCopyBtn.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{
			Type: "application/text",
			Data: io.NopCloser(strings.NewReader(g.Query.Text())),
		})
	}
	for g.VarsCopyBtn.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{
			Type: "application/text",
			Data: io.NopCloser(strings.NewReader(g.Variables.Text())),
		})
	}

	t.reqPaneH = gtx.Constraints.Max.Y

	sliderTop := 0
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d := t.layoutGraphQLHeadersHeader(gtx, th)
			sliderTop += d.Size.Y
			return d
		}),
	}
	if t.HeadersExpanded {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d := wsHLine(gtx)
				sliderTop += d.Size.Y
				return d
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if t.HeadersAbsHeight <= 0 {
					t.HeadersAbsHeight = 120
				}
				if t.FitHeaders {
					if fit := t.kvFitDp(len(t.Headers)); fit > t.HeadersAbsHeight {
						t.HeadersAbsHeight = fit
					}
					t.FitHeaders = false
				}
				h := gtx.Dp(unit.Dp(t.HeadersAbsHeight))
				available := t.reqPaneH - t.headersRowPx(gtx) - gtx.Dp(unit.Dp(1)) - t.gqlBelowHeadersMinPx(gtx)
				if available < 0 {
					available = 0
				}
				if h > available {
					h = available
				}
				if h < 0 {
					h = 0
				}
				t.headersRenderH = h
				gtx.Constraints.Min.Y = h
				gtx.Constraints.Max.Y = h
				d := t.layoutGraphQLHeadersList(gtx, th, activeEnv)
				d.Size.Y = h
				sliderTop += d.Size.Y
				return d
			}),
		)
	}
	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			t.hbSliderY = sliderTop
			thick := gtx.Dp(unit.Dp(4))
			size := image.Point{X: gtx.Constraints.Max.X, Y: thick}
			rect := clip.Rect{Max: size}
			if !t.HeadersExpanded {
				size.Y = 0
				rect = clip.Rect{Min: image.Pt(0, -thick/2), Max: image.Pt(size.X, thick/2+1)}
			}
			defer rect.Push(gtx.Ops).Pop()
			pointer.CursorRowResize.Add(gtx.Ops)
			t.HeadersBodyDrag.Add(gtx.Ops)
			for {
				_, ok := gtx.Event(pointer.Filter{Target: &t.HeadersBodyDrag, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
				if !ok {
					break
				}
			}
			return layout.Dimensions{Size: size}
		}),
		layout.Rigid(wsHLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return t.layoutGraphQLQueryVars(gtx, th, win, activeEnv)
		}),
	)

	macro := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	call := macro.Stop()
	paint.FillShape(gtx.Ops, theme.Bg, clip.Rect{Max: dims.Size}.Op())
	call.Add(gtx.Ops)
	widgets.PaintBorder1px(gtx, dims.Size, theme.Border)
	return dims
}

func (t *RequestTab) layoutGraphQLHeadersHeader(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return t.paneHeaderRow(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return paneToggleLabel(gtx, &t.HeadersLabel, &t.ViewGeneratedBtn, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := widgets.MonoLabel(th, unit.Sp(12), "Headers")
						lbl.Font.Weight = font.Bold
						return lbl.Layout(gtx)
					})
				})
			}),
			layout.Flexed(1, layout.Spacer{Width: unit.Dp(1)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.SquareBtn(gtx, &t.AddHeaderBtn, widgets.IconAdd, th)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return linkedChevron(gtx, th, &t.ViewGeneratedBtn, &t.HeadersLabel, !t.HeadersExpanded)
			}),
		)
	})
}

func (t *RequestTab) layoutGraphQLHeadersList(gtx layout.Context, th *material.Theme, env map[string]string) layout.Dimensions {
	bdr := gtx.Dp(unit.Dp(1))
	sz := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, theme.Border, clip.Rect{Max: sz}.Op())
	inner := image.Rect(bdr, 0, sz.X-bdr, sz.Y-bdr)
	paint.FillShape(gtx.Ops, widgets.KVSurface(), clip.Rect(inner).Op())
	gtx.Constraints.Min = image.Pt(inner.Dx(), inner.Dy())
	gtx.Constraints.Max = gtx.Constraints.Min
	op.Offset(image.Pt(bdr, 0)).Add(gtx.Ops)
	if len(t.Headers) == 0 {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := widgets.MonoLabel(th, unit.Sp(11), "No headers")
			lbl.Color = theme.FgMuted
			return lbl.Layout(gtx)
		})
	}
	minKey := widgets.KVKeysMinWidth(gtx, th, &t.KeyWidths, len(t.Headers), func(i int) *widget.Editor { return &t.Headers[i].Key })
	anyDrag := t.kvDragPrepass(gtx, t.Headers, minKey)
	return layout.UniformInset(unit.Dp(4)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return widgets.VScrollList(gtx, th, &t.HeadersList, len(t.Headers), func(gtx layout.Context, i int) layout.Dimensions {
			hd := t.Headers[i]
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(1), Left: unit.Dp(1), Right: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						t.kvRowW = gtx.Constraints.Max.X
						return widgets.KVRow(gtx, th, &hd.Key, &hd.Value, &hd.DelBtn, &t.HeaderKeyW, &hd.SplitDrag, &hd.splitLastX, &t.HeaderKeyBelowMin, minKey, env, &hd.RowHover, &hd.RowFade,
							kvRowLine(gtx, i, len(t.Headers), anyDrag))
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if i >= len(t.Headers)-1 {
						return layout.Dimensions{}
					}
					return rowDivider(gtx)
				}),
			)
		})
	})
}

func (t *RequestTab) layoutGraphQLQueryVars(gtx layout.Context, th *material.Theme, win *app.Window, activeEnv map[string]string) layout.Dimensions {
	g := t.EnsureGQL()

	flexExtent := float32(gtx.Constraints.Max.Y - gtx.Dp(unit.Dp(4)))
	if pool := g.varsPaneRec + g.varsSecRec; pool > 0 {
		flexExtent = float32(pool)
	}
	var moved bool
	var finalPos float32
	var released bool
	for {
		e, ok := g.VarsSplitDrag.Update(gtx.Metric, gtx.Source, gesture.Vertical)
		if !ok {
			break
		}
		pos := e.Position.Y + float32(g.varsDrawn)
		switch e.Kind {
		case pointer.Press:
			g.VarsSplitDragX = pos
			g.varsPanePx = g.VarsSplitRatio * flexExtent
		case pointer.Drag:
			finalPos = pos
			moved = true
		case pointer.Cancel, pointer.Release:
			released = true
		}
	}
	minR, maxR := float32(0.15), float32(0.85)
	if flexExtent > 0 {
		paneMin := float32(t.headersRowPx(gtx) + gtx.Dp(unit.Dp(1)) + gtx.Dp(unit.Dp(20)))
		if r := paneMin / flexExtent; r > minR {
			minR, maxR = r, 1-r
		}
		if minR > maxR {
			minR, maxR = 0.5, 0.5
		}
	}
	if g.VarsSplitRatio < minR {
		g.VarsSplitRatio = minR
	}
	if g.VarsSplitRatio > maxR {
		g.VarsSplitRatio = maxR
	}
	if moved && flexExtent > 0 {
		g.varsPanePx += finalPos - g.VarsSplitDragX
		g.VarsSplitDragX = finalPos
		pane := g.varsPanePx
		if pane < minR*flexExtent {
			pane = minR * flexExtent
		} else if pane > maxR*flexExtent {
			pane = maxR * flexExtent
		}
		g.VarsSplitRatio = pane / flexExtent
		t.layoutSaveNeeded = true
		win.Invalidate()
	}
	if released {
		t.layoutSaveNeeded = true
		win.Invalidate()
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(g.VarsSplitRatio, func(gtx layout.Context) layout.Dimensions {
			g.varsPaneRec = gtx.Constraints.Max.Y
			d := t.gqlEditorPanel(gtx, th, "Query", &g.Query, &g.QueryBox, &g.QueryCopyBtn, "query { ... }")
			g.varsDrawn = d.Size.Y
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			thick := gtx.Dp(unit.Dp(4))
			size := image.Point{X: gtx.Constraints.Max.X, Y: thick}
			rect := clip.Rect{Max: size}
			defer rect.Push(gtx.Ops).Pop()
			pointer.CursorRowResize.Add(gtx.Ops)
			g.VarsSplitDrag.Add(gtx.Ops)
			for {
				_, ok := gtx.Event(pointer.Filter{Target: &g.VarsSplitDrag, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
				if !ok {
					break
				}
			}
			return layout.Dimensions{Size: size}
		}),
		layout.Flexed(1-g.VarsSplitRatio, func(gtx layout.Context) layout.Dimensions {
			g.varsSecRec = gtx.Constraints.Max.Y
			return t.gqlEditorPanel(gtx, th, "Variables (JSON)", &g.Variables, &g.VarsBox, &g.VarsCopyBtn, "{ }")
		}),
	)
}

func (t *RequestTab) gqlEditorPanel(gtx layout.Context, th *material.Theme, title string, ed *widget.Editor, box *editorBox, copyBtn *widget.Clickable, hint string) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return t.paneHeaderRow(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := widgets.MonoLabel(th, unit.Sp(12), title)
							lbl.Font.Weight = font.Bold
							return lbl.Layout(gtx)
						})
					}),
					layout.Flexed(1, layout.Spacer{Width: unit.Dp(1)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.SquareBtn(gtx, copyBtn, iconCopy, th)
					}),
				)
			})
		}),
		layout.Rigid(wsHLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			bdr := gtx.Dp(unit.Dp(1))
			sz := gtx.Constraints.Max
			paint.FillShape(gtx.Ops, theme.Border, clip.Rect{Max: sz}.Op())
			inner := image.Rect(bdr, 0, sz.X-bdr, sz.Y-bdr)
			paint.FillShape(gtx.Ops, theme.BgField, clip.Rect(inner).Op())
			gtx.Constraints.Min = image.Pt(inner.Dx(), inner.Dy())
			gtx.Constraints.Max = gtx.Constraints.Min
			op.Offset(image.Pt(bdr, 0)).Add(gtx.Ops)
			return box.layout(gtx, ed, unit.Dp(6), func(gtx layout.Context) layout.Dimensions {
				e := material.Editor(th, ed, hint)
				e.TextSize = unit.Sp(12)
				e.HintColor = theme.FgMuted
				e.Font.Typeface = widgets.MonoTypeface
				widgets.HandleEditorShortcuts(gtx, ed)
				widgets.HandleEditorTab(gtx, ed)
				return e.Layout(gtx)
			})
		}),
	)
}

func (t *RequestTab) layoutGraphQLResponsePane(gtx layout.Context, th *material.Theme, win *app.Window, isDragging bool) layout.Dimensions {
	body := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d := t.paneHeaderRow(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.Y = 0
							return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								statusText := t.Status
								if t.RunOpen {
									statusText = t.runnerStatusText()
								} else if t.isRequesting {
									if dl := t.downloadedBytes.Load(); dl > 0 {
										statusText = "Downloading... " + formatSize(dl)
									}
								}
								lbl := widgets.MonoLabel(th, unit.Sp(12), statusText)
								lbl.Font.Weight = font.Bold
								lbl.MaxLines = 1
								lbl.Truncator = "…"
								return lbl.Layout(gtx)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if t.RunOpen {
								return layout.Dimensions{}
							}
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if !isErrorStatus(t.Status) {
										return layout.Dimensions{}
									}
									return toggleSquareBtn(gtx, &t.ErrDetailsBtn, errDetailsIcon(t.ErrDetailsOpen), th, t.ErrDetailsOpen)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return toggleSquareBtn(gtx, &t.SearchBtn, widgets.IconSearch, th, t.RespSearch.Open)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return toggleSquareBtn(gtx, &t.WrapBtn, iconWrap, th, t.WrapEnabled)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return widgets.SquareBtn(gtx, &t.CopyBtn, iconCopy, th)
								}),
							)
						}),
					)
				})
				t.respHeaderH = d.Size.Y
				return d
			}),
			layout.Rigid(wsHLine),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return t.layoutErrorDetails(gtx, th)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Stack{}.Layout(gtx,
					layout.Expanded(func(gtx layout.Context) layout.Dimensions {
						return t.layoutResponseBody(gtx, th, win, isDragging)
					}),
					layout.Stacked(func(gtx layout.Context) layout.Dimensions {
						return t.layoutSearchOverlay(gtx, th, &t.RespSearch)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return t.layoutLoadMore(gtx, th)
			}),
		)
	}
	macro := op.Record(gtx.Ops)
	dims := body(gtx)
	call := macro.Stop()
	paint.FillShape(gtx.Ops, theme.Bg, clip.Rect{Max: dims.Size}.Op())
	call.Add(gtx.Ops)
	widgets.PaintBorder1px(gtx, dims.Size, theme.Border)
	return dims
}
