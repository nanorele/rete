package har

import (
	"fmt"
	"image"
	"image/color"
	"io"
	"strconv"

	"rete/internal/har"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/font"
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

type Host struct {
	Theme  *material.Theme
	Window *app.Window

	ChooseHAR  func() (io.ReadCloser, error)
	CreateFile func(name string) (io.WriteCloser, error)
	RunEntry   func(*har.Entry)
}

func (s *Section) Layout(gtx layout.Context, host *Host) layout.Dimensions {
	s.host = host
	s.Ensure()
	s.DrainLoads()

	for s.TabReq.Clicked(gtx) {
		s.TopTab = TabRequests
	}
	for s.TabFiles.Clicked(gtx) {
		s.TopTab = TabFiles
	}
	for s.TabPages.Clicked(gtx) {
		s.TopTab = TabPages
	}
	for s.TabInfo.Clicked(gtx) {
		s.TopTab = TabInfo
	}
	for s.ExportDirBtn.Clicked(gtx) {
		s.exportDir()
	}
	for s.ExportZipBtn.Clicked(gtx) {
		s.exportZip()
	}
	for s.BrowseBtn.Clicked(gtx) {
		s.browse()
	}
	for s.ClearBtn.Clicked(gtx) {
		s.clear()
	}
	for s.InspTabReq.Clicked(gtx) {
		s.InspTab = 0
	}
	for s.InspTabResp.Clicked(gtx) {
		s.InspTab = 1
	}
	for s.PrettyBtn.Clicked(gtx) {
		s.Pretty = !s.Pretty
	}
	for s.CopyBodyBtn.Clicked(gtx) {
		s.copySelectedFile(gtx)
	}
	for s.ReqCopyBtn.Clicked(gtx) {
		s.copySelectedReqBody(gtx)
	}
	for s.RunBtn.Clicked(gtx) {
		s.runSelected()
	}

	paint.FillShape(gtx.Ops, host.Theme.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.toolbar(gtx) }),
		layout.Rigid(hLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if s.Doc == nil {
				return s.emptyState(gtx)
			}
			switch s.TopTab {
			case TabFiles:
				return s.filesView(gtx)
			case TabPages:
				return s.pagesView(gtx)
			case TabInfo:
				return s.infoView(gtx)
			default:
				return s.requestsView(gtx)
			}
		}),
	)
}

func (s *Section) toolbar(gtx layout.Context) layout.Dimensions {
	return bgBar(gtx, theme.BgDark, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if !s.BannerErr || s.Banner == "" {
				return s.toolbarRows(gtx)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(s.toolbarRows),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(s.toolbarError),
			)
		})
	})
}

func (s *Section) toolbarError(gtx layout.Context) layout.Dimensions {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	lbl := material.Label(s.host.Theme, unit.Sp(11), s.Banner)
	lbl.Color = theme.Danger
	lbl.MaxLines = 3
	lbl.Truncator = "…"
	return lbl.Layout(gtx)
}

func (s *Section) toolbarRows(gtx layout.Context) layout.Dimensions {
	th := s.host.Theme
	busy := s.dialogBusy()
	totalW := gtx.Constraints.Max.X
	oneRow := totalW >= gtx.Dp(unit.Dp(900))
	iconOnly := totalW < gtx.Dp(unit.Dp(700))
	tight := totalW < gtx.Dp(unit.Dp(520))

	brand := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Dp(unit.Dp(18))
			gtx.Constraints.Min = image.Pt(sz, sz)
			gtx.Constraints.Max = gtx.Constraints.Min
			return widgets.IconHAR.Layout(gtx, theme.Accent)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if tight {
				return layout.Dimensions{}
			}
			lbl := material.Label(th, unit.Sp(13), "HAR Viewer")
			lbl.Font.Weight = font.Bold
			lbl.MaxLines = 1
			return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, lbl.Layout)
		}),
	}
	tabPad := unit.Dp(12)
	if tight {
		tabPad = unit.Dp(6)
	}
	tabs := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.tabPadded(gtx, &s.TabReq, "Requests", reqLabel(s), s.TopTab == TabRequests, tabPad)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.tabPadded(gtx, &s.TabFiles, "Files", strconv.Itoa(len(s.Resources)), s.TopTab == TabFiles, tabPad)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.tabPadded(gtx, &s.TabPages, "Pages", pagesLabel(s), s.TopTab == TabPages, tabPad)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.tabPadded(gtx, &s.TabInfo, "Info", "", s.TopTab == TabInfo, tabPad)
		}),
	}
	action := func(clk *widget.Clickable, label string, ic *widget.Icon, enabled bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if iconOnly {
				return iconBtn(gtx, th, clk, ic, enabled)
			}
			return btn(gtx, th, clk, label, ic, theme.Border, th.Fg, enabled)
		})
	}
	gap := layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout)
	status := layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		return s.toolbarStatus(gtx)
	})
	actions := []layout.FlexChild{
		layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return btn(gtx, th, &s.BrowseBtn, "Import", widgets.IconFolderOpen, theme.BtnPrimary, theme.BtnPrimaryFg, !busy)
		}),
		gap,
		action(&s.ExportDirBtn, "Export → Folder", widgets.IconFolderOpen, len(s.Resources) > 0 && !busy),
		gap,
		action(&s.ExportZipBtn, "ZIP", widgets.IconDownload, len(s.Resources) > 0 && !busy),
		gap,
		action(&s.ClearBtn, "Clear", widgets.IconClear, s.Doc != nil),
	}
	if oneRow {
		row := append(brand, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
		row = append(row, tabs...)
		row = append(row, status)
		row = append(row, actions...)
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, row...)
	}
	top := append(brand, status)
	top = append(top, actions...)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, top...)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, tabs...)
			if d.Size.X < gtx.Constraints.Max.X {
				d.Size.X = gtx.Constraints.Max.X
			}
			return d
		}),
	)
}

func iconBtn(gtx layout.Context, th *material.Theme, clk *widget.Clickable, ic *widget.Icon, enabled bool) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return clickableIf(gtx, clk, enabled, func(gtx layout.Context) layout.Dimensions {
			macro := op.Record(gtx.Ops)
			dims := layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Dp(unit.Dp(16))
				gtx.Constraints.Min = image.Pt(sz, sz)
				gtx.Constraints.Max = gtx.Constraints.Min
				col := th.Fg
				if !enabled {
					col = theme.FgDim
				}
				return ic.Layout(gtx, col)
			})
			call := macro.Stop()
			bg := btnFillColor(clk, theme.Border, enabled)
			paint.FillShape(gtx.Ops, bg, clip.UniformRRect(image.Rectangle{Max: dims.Size}, gtx.Dp(unit.Dp(3))).Op(gtx.Ops))
			call.Add(gtx.Ops)
			if enabled {
				pointer.CursorPointer.Add(gtx.Ops)
			}
			return dims
		})
	})
}

func (s *Section) toolbarStatus(gtx layout.Context) layout.Dimensions {
	txt := s.Source
	col := theme.FgMuted
	if s.Banner != "" && !s.BannerErr {
		txt = s.Banner
	}
	if txt == "" {
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
	}
	return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(s.host.Theme, unit.Sp(11), txt)
		lbl.Color = col
		lbl.MaxLines = 1
		lbl.Truncator = "…"
		return lbl.Layout(gtx)
	})
}

func reqLabel(st *Section) string {
	if st.Doc == nil {
		return ""
	}
	return strconv.Itoa(len(st.visibleIndices()))
}

func pagesLabel(st *Section) string {
	if st.Doc == nil {
		return ""
	}
	return strconv.Itoa(len(st.Doc.Pages))
}

func (s *Section) tab(gtx layout.Context, clk *widget.Clickable, label, count string, active bool) layout.Dimensions {
	return s.tabPadded(gtx, clk, label, count, active, unit.Dp(12))
}

func (s *Section) tabPadded(gtx layout.Context, clk *widget.Clickable, label, count string, active bool, pad unit.Dp) layout.Dimensions {
	enabled := s.Doc != nil
	return clickableIf(gtx, clk, enabled, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: pad, Right: pad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			txt := label
			if count != "" {
				txt = label + " (" + count + ")"
			}
			lbl := material.Label(s.host.Theme, unit.Sp(12), txt)
			lbl.MaxLines = 1
			switch {
			case !enabled:
				lbl.Color = theme.FgDim
			case active:
				lbl.Color = theme.Accent
				lbl.Font.Weight = font.Bold
			case clk.Hovered():
				lbl.Color = s.host.Theme.Fg
			default:
				lbl.Color = theme.FgMuted
			}
			dims := lbl.Layout(gtx)
			if active && enabled {
				h := gtx.Dp(unit.Dp(2))
				y := dims.Size.Y + gtx.Dp(unit.Dp(4))
				paint.FillShape(gtx.Ops, theme.Accent, clip.Rect{Min: image.Pt(0, y), Max: image.Pt(dims.Size.X, y+h)}.Op())
			}
			if enabled {
				pointer.CursorPointer.Add(gtx.Ops)
			}
			return dims
		})
	})
}

func (s *Section) emptyState(gtx layout.Context) layout.Dimensions {
	th := s.host.Theme
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Dp(unit.Dp(40))
				gtx.Constraints.Min = image.Pt(sz, sz)
				gtx.Constraints.Max = gtx.Constraints.Min
				return widgets.IconHAR.Layout(gtx, theme.FgDim)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(13), "No HAR loaded")
				lbl.Color = theme.FgMuted
				lbl.Alignment = text.Middle
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(11), "Drag a .har file here, or click Import above.")
				lbl.Color = theme.FgDim
				lbl.Alignment = text.Middle
				return lbl.Layout(gtx)
			}),
		)
	})
}

func (s *Section) HandleSearchShortcut(gtx layout.Context) {
	if s.Doc == nil {
		return
	}
	switch s.TopTab {
	case TabFiles:
		if s.SelFile >= 0 && s.SelFile < len(s.Resources) {
			s.FileSearch.Toggle(gtx, s.FileViewer)
		}
	case TabRequests:
		if s.SelReq >= 0 && s.SelReq < len(s.Doc.Entries) {
			s.BodySearch.Toggle(gtx, s.ReqViewer)
		}
	}
}

func hLine(gtx layout.Context) layout.Dimensions {
	rect := clip.Rect{Max: image.Point{X: gtx.Constraints.Max.X, Y: gtx.Dp(unit.Dp(1))}}
	paint.FillShape(gtx.Ops, theme.Border, rect.Op())
	return layout.Dimensions{Size: rect.Max}
}

func bgBar(gtx layout.Context, bg color.NRGBA, content layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := content(gtx)
	call := macro.Stop()
	sz := image.Pt(gtx.Constraints.Max.X, dims.Size.Y)
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: sz}.Op())
	call.Add(gtx.Ops)
	dims.Size = sz
	return dims
}

func btnFillColor(clk *widget.Clickable, bg color.NRGBA, enabled bool) color.NRGBA {
	switch {
	case !enabled:
		return theme.Mix(bg, theme.Bg, 0.6)
	case clk.Pressed():
		return theme.Mix(bg, theme.Bg, 0.2)
	case clk.Hovered():
		return theme.Mix(bg, theme.Fg, 0.12)
	}
	return bg
}

func clickableIf(gtx layout.Context, clk *widget.Clickable, enabled bool, w layout.Widget) layout.Dimensions {
	if !enabled {
		return w(gtx)
	}
	return clk.Layout(gtx, w)
}

func btn(gtx layout.Context, th *material.Theme, clk *widget.Clickable, label string, ic *widget.Icon, bg, fg color.NRGBA, enabled bool) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return clickableIf(gtx, clk, enabled, func(gtx layout.Context) layout.Dimensions {
			macro := op.Record(gtx.Ops)
			bg := btnFillColor(clk, bg, enabled)
			dims := layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				children := []layout.FlexChild{}
				col := fg
				if !enabled {
					col = theme.FgDim
				}
				if ic != nil {
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						s := gtx.Dp(unit.Dp(14))
						gtx.Constraints.Min = image.Pt(s, s)
						gtx.Constraints.Max = gtx.Constraints.Min
						return ic.Layout(gtx, col)
					}))
					children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
				}
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th, unit.Sp(12), label)
					lbl.Color = col
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}))
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
			call := macro.Stop()
			sz := dims.Size
			paint.FillShape(gtx.Ops, bg, clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(3))).Op(gtx.Ops))
			call.Add(gtx.Ops)
			if enabled {
				pointer.CursorPointer.Add(gtx.Ops)
			}
			return dims
		})
	})
}

func humanSize(n int64) string {
	switch {
	case n < 0:
		return "-"
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1fK", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1fM", float64(n)/(1024*1024))
	}
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func centered(th *material.Theme, gtx layout.Context, msg string) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th, unit.Sp(12), msg)
		lbl.Color = theme.FgMuted
		lbl.Alignment = text.Middle
		return lbl.Layout(gtx)
	})
}
