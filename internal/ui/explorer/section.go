package explorer

import (
	"image"
	"strconv"
	"strings"
	"time"

	"rete/internal/browser"
	"rete/internal/har"
	harui "rete/internal/ui/har"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
)

// Layout draws the content area of the section: tab strip, address bar, the
// page and the network panel.
func (s *Section) Layout(gtx layout.Context, host *Host) layout.Dimensions {
	s.ensure(host)
	s.drain()
	s.laidOut = true
	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, theme.Bg, clip.Rect{Max: size}.Op())
	s.handleTabMenu(gtx)

	y := 0
	stack := func(w layout.Widget) {
		off := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Constraints{Min: image.Pt(size.X, 0), Max: image.Pt(size.X, max(size.Y-y, 0))}
		y += w(g).Size.Y
		off.Pop()
	}
	stack(s.layoutTabs)
	stack(s.layoutToolbar)
	stack(widgets.HLine)

	bodyH := max(size.Y-y, 0)
	netH, handleH := 0, 0
	if s.NetOpen {
		handleH = gtx.Dp(unit.Dp(5))
		netH = s.netHeight(gtx, bodyH)
	}
	web := image.Rect(0, y, size.X, y+max(bodyH-netH-handleH, 0))
	{
		off := op.Offset(web.Min).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(web.Size())
		area := clip.Rect{Max: web.Size()}.Push(gtx.Ops)
		s.layoutWeb(g)
		area.Pop()
		off.Pop()
	}
	s.viewRect = web.Add(host.Origin)
	s.netTop = web.Max.Y
	if s.NetOpen {
		off := op.Offset(image.Pt(0, web.Max.Y)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(size.X, handleH))
		s.layoutNetHandle(g)
		off.Pop()
		off = op.Offset(image.Pt(0, web.Max.Y+handleH)).Push(gtx.Ops)
		g.Constraints = layout.Exact(image.Pt(size.X, netH))
		area := clip.Rect{Max: g.Constraints.Max}.Push(gtx.Ops)
		s.layoutNet(g)
		area.Pop()
		off.Pop()
	} else {
		s.netShown.Store(nil)
	}

	s.layoutTabMenu(gtx)
	s.flushSave(false)
	return layout.Dimensions{Size: size}
}

func (s *Section) handleTabMenu(gtx layout.Context) {
	run := func(clk *widget.Clickable, fn func(i int)) {
		for clk.Clicked(gtx) {
			i := s.ctxIdx
			s.ctxOpen = false
			if i >= 0 && i < len(s.Tabs) {
				fn(i)
			}
		}
	}
	run(&s.CtxReload, func(i int) { s.reload(s.Tabs[i]) })
	run(&s.CtxDup, func(i int) {
		t := s.Tabs[i]
		s.newTabFor(t.ProfileID, t.URL)
	})
	run(&s.CtxClose, s.closeTab)
	run(&s.CtxOthers, func(i int) {
		keep := s.Tabs[i]
		for j := len(s.Tabs) - 1; j >= 0; j-- {
			if s.Tabs[j] != keep {
				s.closeTab(j)
			}
		}
	})
	run(&s.CtxAll, func(int) {
		for j := len(s.Tabs) - 1; j >= 0; j-- {
			s.closeTab(j)
		}
	})
}

func (s *Section) layoutTabMenu(gtx layout.Context) {
	if !s.ctxOpen {
		return
	}
	widgets.DeferMenu(gtx, s.host.Theme, &s.ctxOpen, s.ctxPos, widgets.MenuMinWidthDp, []widgets.MenuItem{
		{Label: "Reload", Click: &s.CtxReload, Icon: widgets.IconRefresh},
		{Label: "Duplicate", Click: &s.CtxDup, Icon: widgets.IconDup},
		{Separator: true},
		{Label: "Close", Click: &s.CtxClose, Icon: widgets.IconClose},
		{Label: "Close others", Click: &s.CtxOthers},
		{Label: "Close all", Click: &s.CtxAll, Icon: widgets.IconClear},
	})
}

func (s *Section) navigate(t *Tab, input string) {
	target := browser.NormalizeURL(input)
	if t == nil {
		if s.selected() != nil {
			s.newTabFor(s.SelectedID, target).typed = true
		}
		return
	}
	t.URL = target
	t.typed = true
	t.errText = ""
	s.urlShown = ""
	s.markDirty()
	if t.page == nil || t.sess == nil {
		s.openTab(t)
		return
	}
	sess, page := t.sess, t.page
	go func() { _ = sess.Navigate(page, target) }()
	s.viewOf(t).Focus()
	s.focusPage = true
}

func (s *Section) reload(t *Tab) {
	if t == nil {
		return
	}
	if t.page == nil || t.sess == nil {
		t.errText = ""
		s.openTab(t)
		return
	}
	sess, page := t.sess, t.page
	go func() { _ = sess.Reload(page) }()
}

// Reload reloads the page of the active tab.
func (s *Section) Reload() { s.reload(s.activeTab()) }

// FocusAddress moves the keyboard to the address bar.
func (s *Section) FocusAddress() { s.urlFocused = true }

func (s *Section) layoutToolbar(gtx layout.Context) layout.Dimensions {
	th := s.host.Theme
	t := s.activeTab()

	widgets.HandleEditorShortcuts(gtx, &s.URL)
	revert := false
	for !s.MenuOpen() {
		ev, ok := gtx.Event(key.Filter{Focus: &s.URL, Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			revert = true
		}
	}
	for {
		ev, ok := s.URL.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			s.urlEdited = true
		case widget.SubmitEvent:
			s.urlEdited = false
			gtx.Execute(key.FocusCmd{})
			s.navigate(t, s.URL.Text())
			t = s.activeTab()
		}
	}
	shown := ""
	if t != nil && !browser.IsBlank(t.URL) {
		shown = browser.DisplayURL(t.URL)
	}
	typing := gtx.Focused(&s.URL) && s.urlEdited
	if revert || t != s.urlTab || (!typing && shown != s.urlShown) {
		s.URL.SetText(shown)
		if gtx.Focused(&s.URL) {
			s.URL.SetCaret(s.URL.Len(), s.URL.Len())
		}
		s.urlTab, s.urlShown = t, shown
		s.urlEdited = false
	}
	if s.urlFocused {
		s.urlFocused = false
		gtx.Execute(key.FocusCmd{Tag: &s.URL})
		s.URL.SetCaret(s.URL.Len(), 0)
	}

	live := t != nil && t.page != nil && t.sess != nil
	loading := live && t.info.Loading
	for s.BackBtn.Clicked(gtx) {
		if live {
			sess, page := t.sess, t.page
			go func() { _ = sess.Back(page) }()
		}
	}
	for s.FwdBtn.Clicked(gtx) {
		if live {
			sess, page := t.sess, t.page
			go func() { _ = sess.Forward(page) }()
		}
	}
	for s.ReloadBtn.Clicked(gtx) {
		if loading {
			sess, page := t.sess, t.page
			go func() { _ = sess.StopLoading(page) }()
		} else {
			s.reload(t)
		}
	}
	for s.NetBtn.Clicked(gtx) {
		s.NetOpen = !s.NetOpen
		s.markDirty()
	}
	for s.ProfileBtn.Clicked(gtx) {
		s.profileMenu = !s.profileMenu && len(s.Profiles) > 0
	}
	for _, p := range s.Profiles {
		for p.Pick.Clicked(gtx) {
			s.profileMenu = false
			s.switchProfile(t, p.Data.ID)
		}
	}

	reloadIcon := widgets.IconRefresh
	if loading {
		reloadIcon = widgets.IconClose
	}
	gap := layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout)
	bar := theme.BgDark
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return iconBtn(gtx, &s.BackBtn, widgets.IconBack, live && t.info.CanBack, false, bar)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return iconBtn(gtx, &s.FwdBtn, widgets.IconForward, live && t.info.CanForward, false, bar)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return iconBtn(gtx, &s.ReloadBtn, reloadIcon, t != nil, false, bar)
			}),
			gap,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return widgets.TextField(gtx, fieldTheme(th, theme.BgField), &s.URL, "Search or enter address", true, nil, 0, unit.Sp(12))
			}),
			gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.layoutProfileChip(gtx, t) }),
			gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return iconBtn(gtx, &s.NetBtn, widgets.IconNetLog, true, s.NetOpen, bar)
			}),
		)
	})
	call := macro.Stop()
	paint.FillShape(gtx.Ops, bar, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}
}

// switchProfile moves a tab to another profile: the page is closed in the old
// browser and reopened, at the same address, in the browser of the new one.
func (s *Section) switchProfile(t *Tab, id string) {
	if s.profile(id) == nil {
		return
	}
	if t == nil {
		s.SelectedID = id
		s.markDirty()
		return
	}
	if t.ProfileID == id {
		return
	}
	old := t.ProfileID
	sess, page := t.sess, t.page
	s.unbind(t)
	t.ProfileID = id
	s.SelectedID = id
	s.dropPage(old, sess, page)
	s.markDirty()
}

func (s *Section) layoutProfileChip(gtx layout.Context, t *Tab) layout.Dimensions {
	th := s.host.Theme
	id := s.SelectedID
	if t != nil {
		id = t.ProfileID
	}
	prof := s.profile(id)
	name, col := "No profile", theme.FgDisabled
	if prof != nil {
		name, col = prof.Data.Name, profileColor(prof.Data.Color)
	}
	dims := dropdown(gtx, th, &s.ProfileBtn, s.profileMenu, name, col, false)
	if s.profileMenu {
		items := make([]widgets.MenuItem, 0, len(s.Profiles))
		for _, p := range s.Profiles {
			items = append(items, widgets.MenuItem{
				Label:    p.Data.Name,
				Shortcut: p.Data.Engine.Label(),
				Click:    &p.Pick,
				Checked:  p.Data.ID == id,
				// The name is tinted with the profile color, readable on the
				// menu both at rest and under the pointer.
				LabelCol: labelOn(labelOn(profileColor(p.Data.Color), theme.BgMenu), theme.BgHover),
			})
		}
		mgtx := gtx
		mgtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(unit.Dp(360)), 1<<20)}
		widgets.DeferMenuAt(mgtx, th, &s.profileMenu,
			widgets.MenuAnchor{Pt: image.Pt(dims.Size.X, dims.Size.Y+gtx.Dp(unit.Dp(2))), AlignRight: true},
			widgets.MenuMinWidthDp, items)
	}
	return dims
}

// layoutWeb draws what lies under the embedded page: the state of a tab that
// has no page yet, or the last frame of the page while it is hidden.
func (s *Section) layoutWeb(gtx layout.Context) layout.Dimensions {
	th := s.host.Theme
	size := gtx.Constraints.Max
	t := s.activeTab()
	for s.EmptyNewBtn.Clicked(gtx) {
		s.NewTab("")
		t = s.activeTab()
	}
	for s.RetryBtn.Clicked(gtx) {
		if t != nil {
			t.errText = ""
		}
	}
	if t == nil {
		if s.selected() == nil {
			return centeredMessage(gtx, th, widgets.IconWeb, "No session profiles", "Create a profile in the sidebar to start browsing.", nil, theme.Bg)
		}
		return centeredMessage(gtx, th, widgets.IconWeb, "No tabs open", "Tabs open in the profile selected in the sidebar.", func(gtx layout.Context) layout.Dimensions {
			return textBtn(gtx, th, &s.EmptyNewBtn, "New tab", widgets.IconAdd, theme.BtnPrimary, theme.BtnPrimaryFg, true, false)
		}, theme.Bg)
	}
	s.openTab(t)
	engine := "the browser"
	if p := s.profile(t.ProfileID); p != nil {
		engine = p.Data.Engine.Label()
	}
	switch {
	case t.errText != "":
		return centeredMessage(gtx, th, widgets.IconWeb, t.errText, "", func(gtx layout.Context) layout.Dimensions {
			return textBtn(gtx, th, &s.RetryBtn, "Try again", widgets.IconRefresh, theme.BtnPrimary, theme.BtnPrimaryFg, true, false)
		}, theme.Bg)
	case t.page == nil:
		return centeredMessage(gtx, th, widgets.IconWeb, "Starting "+engine+"…", "", nil, theme.Bg)
	case t.detached:
		return centeredMessage(gtx, th, widgets.IconWeb, "This page is open in a separate "+engine+" window",
			"Embedding browser windows is not available on this system. Navigation and request recording work from here.", nil, theme.Bg)
	}
	if s.layoutNested(gtx, s.viewOf(t), size) {
		return layout.Dimensions{Size: size}
	}
	if s.blockStep > 0 && s.hasSnap && s.snapFor == t && s.snapSize.X > 0 && s.snapSize.Y > 0 {
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		s.snap.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		area.Pop()
	}
	return layout.Dimensions{Size: size}
}

func (s *Section) netHeight(gtx layout.Context, bodyH int) int {
	minNet, minWeb := gtx.Dp(unit.Dp(120)), gtx.Dp(unit.Dp(80))
	clampH := func(h int) int {
		h = min(h, bodyH-minWeb)
		return max(h, min(minNet, bodyH))
	}
	fromRatio := func() int { return clampH(int(float32(bodyH) * s.NetRatio)) }
	moved := false
	var finalY float32
	for {
		e, ok := s.netDrag.Update(gtx.Metric, gtx.Source, gesture.Vertical)
		if !ok {
			break
		}
		// Positions arrive relative to the handle, which moves with the
		// panel: anchor them to the section before taking deltas.
		pos := e.Position.Y + float32(s.netTop)
		switch e.Kind {
		case pointer.Press:
			s.netDragY = pos
			s.netPx = float32(fromRatio())
		case pointer.Drag:
			finalY = pos
			moved = true
		case pointer.Release, pointer.Cancel:
			s.markDirty()
		}
	}
	if moved && bodyH > 0 {
		s.netPx -= finalY - s.netDragY
		s.netDragY = finalY
		s.NetRatio = float32(clampH(int(s.netPx+0.5))) / float32(bodyH)
		s.host.Window.Invalidate()
	}
	return fromRatio()
}

func (s *Section) layoutNetHandle(gtx layout.Context) layout.Dimensions {
	return widgets.ResizeHandle(gtx, &s.netDrag, gesture.Vertical, theme.BgDark)
}

// netRuntime is the profile whose journal the network panel shows: the one
// of the active tab, or the selected profile when no tab is open.
func (s *Section) netRuntime() *runtime {
	id := s.SelectedID
	if t := s.activeTab(); t != nil {
		id = t.ProfileID
	}
	if s.profile(id) == nil {
		return nil
	}
	return s.runtime(id)
}

func (s *Section) layoutNet(gtx layout.Context) layout.Dimensions {
	th := s.host.Theme
	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, theme.Bg, clip.Rect{Max: size}.Op())
	rt := s.netRuntime()
	if rt == nil {
		s.netShown.Store(nil)
		return centeredMessage(gtx, th, nil, "No profile selected", "", nil, theme.Bg)
	}
	if shown := s.netShown.Load(); shown == nil || *shown != rt.id {
		id := rt.id
		s.netShown.Store(&id)
	}
	if rt.log.Sync(&rt.view) || rt.net.Doc != rt.view.Doc {
		rt.net.SyncLive(rt.view.Doc, rt.view.Reset, rt.view.Shift, rt.view.Changed)
	}
	widgets.HandleEditorShortcuts(gtx, &s.Filter)
	for {
		ev, ok := s.Filter.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			s.setNetNote("", false)
		}
	}
	if s.netNote != "" && !s.netNoteErr {
		if s.netNoteUntil.IsZero() {
			s.netNoteUntil = gtx.Now.Add(netNoteLife)
		}
		if gtx.Now.Before(s.netNoteUntil) {
			gtx.Execute(op.InvalidateCmd{At: s.netNoteUntil})
		} else {
			s.setNetNote("", false)
		}
	}
	rt.net.SetFilter(s.Filter.Text())
	for s.RecordBtn.Clicked(gtx) {
		rt.log.SetRecording(!rt.log.Recording())
	}
	for s.ClearBtn.Clicked(gtx) {
		s.confirmClear(rt)
	}
	for s.ExportBtn.Clicked(gtx) {
		s.exportHAR(rt)
	}
	for s.NetHideBtn.Clicked(gtx) {
		s.NetOpen = false
		s.markDirty()
	}
	host := &harui.Host{Theme: th, Window: s.host.Window, CreateFile: s.host.CreateFile, RunEntry: s.host.RunEntry}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.layoutNetBar(gtx, rt) }),
		layout.Rigid(widgets.HLine),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			empty := "No requests recorded for this profile yet"
			if !rt.log.Recording() {
				empty = "Recording is paused"
			}
			return rt.net.LayoutLive(gtx, host, empty)
		}),
	)
}

func (s *Section) layoutNetBar(gtx layout.Context, rt *runtime) layout.Dimensions {
	th := s.host.Theme
	prof := s.profile(rt.id)
	bar := theme.BgDark
	name, col := "", theme.FgDisabled
	if prof != nil {
		name, col = prof.Data.Name, profileColor(prof.Data.Color)
	}
	col = markOn(col, bar)
	total := len(rt.view.Doc.Entries)
	count := strconv.Itoa(total)
	if rt.net.Filter() != "" {
		count = strconv.Itoa(rt.net.VisibleCount()) + " of " + count
	}
	recording := rt.log.Recording()
	recCol := markOn(theme.Danger, bar)
	if !recording {
		recCol = disabledOn(bar)
	}
	gap := layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return dot(gtx, unit.Dp(8), col) }),
			gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(220)))
				gtx.Constraints.Min.X = 0
				l := label(th, unit.Sp(12), "Network · "+name, textOn(bar))
				l.Font.Weight = font.Bold
				return l.Layout(gtx)
			}),
			gap,
			layout.Rigid(label(th, unit.Sp(11), count+" requests", mutedOn(bar)).Layout),
			layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				fieldW := min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(320)))
				if s.netNote != "" {
					fieldW = min(fieldW, gtx.Constraints.Max.X/2)
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = fieldW, fieldW
						return widgets.TextField(gtx, fieldTheme(th, theme.BgField), &s.Filter, "Filter by URL, method, status or type", true, nil, 0, unit.Sp(11))
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if s.netNote == "" {
							return layout.Dimensions{}
						}
						col := mutedOn(bar)
						if s.netNoteErr {
							col = badOn(bar)
						}
						gtx.Constraints.Min.X = 0
						return label(th, unit.Sp(11), s.netNote, col).Layout(gtx)
					}),
				)
			}),
			gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.RecordBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					pointer.CursorPointer.Add(gtx.Ops)
					txt := "Recording"
					if !recording {
						txt = "Paused"
					}
					return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return dot(gtx, unit.Dp(8), recCol) }),
							layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout),
							layout.Rigid(label(th, unit.Sp(11), txt, mutedOn(bar)).Layout),
						)
					})
				})
			}),
			gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return textBtn(gtx, th, &s.ExportBtn, "Export HAR", widgets.IconDownload, theme.Border, theme.Fg, total > 0 && !s.exporting.Load(), false)
			}),
			gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return textBtn(gtx, th, &s.ClearBtn, "Clear", widgets.IconClear, theme.Border, theme.Fg, total > 0, false)
			}),
			gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return iconBtn(gtx, &s.NetHideBtn, widgets.IconClose, true, false, bar)
			}),
		)
	})
	call := macro.Stop()
	paint.FillShape(gtx.Ops, bar, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}
}

func (s *Section) confirmClear(rt *runtime) {
	do := func() {
		rt.log.Clear()
		s.invalidate()
	}
	name := "this profile"
	if p := s.profile(rt.id); p != nil {
		name = "“" + p.Data.Name + "”"
	}
	if s.host.Confirm == nil {
		do()
		return
	}
	s.host.Confirm("Clear recorded requests?", "All "+strconv.Itoa(rt.log.Len())+" requests recorded for "+name+" will be removed. This cannot be undone.", do)
}

func (s *Section) exportHAR(rt *runtime) {
	if s.host.CreateFile == nil || !s.exporting.CompareAndSwap(false, true) {
		return
	}
	name := "requests"
	if p := s.profile(rt.id); p != nil && strings.TrimSpace(p.Data.Name) != "" {
		name = strings.TrimSpace(p.Data.Name)
	}
	create := s.host.CreateFile
	go func() {
		defer s.exporting.Store(false)
		note, failed := "", false
		defer func() {
			s.post(func() { s.setNetNote(note, failed) })
		}()
		w, err := create(safeName(name) + ".har")
		if err != nil || w == nil {
			return
		}
		doc := rt.log.Snapshot()
		data, err := har.Marshal(doc)
		if err == nil {
			_, err = w.Write(data)
		}
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			note, failed = "Export failed: "+err.Error(), true
			return
		}
		note = "Exported " + strconv.Itoa(len(doc.Entries)) + " requests"
	}()
}

const netNoteLife = 6 * time.Second

func (s *Section) setNetNote(note string, failed bool) {
	s.netNote, s.netNoteErr, s.netNoteUntil = note, failed, time.Time{}
}

func safeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			b.WriteByte('_')
		default:
			if r >= 0x20 {
				b.WriteRune(r)
			}
		}
	}
	if out := strings.TrimSpace(b.String()); out != "" {
		return out
	}
	return "requests"
}

// RecordedRequests is the number of requests the network panel currently
// lists for the profile it shows.
func (s *Section) RecordedRequests() int {
	if !s.loaded {
		return 0
	}
	rt := s.netRuntime()
	if rt == nil || rt.view.Doc == nil {
		return 0
	}
	return len(rt.view.Doc.Entries)
}

// HandleSearchShortcut routes Ctrl+F to the body viewer of the network panel.
func (s *Section) HandleSearchShortcut(gtx layout.Context) {
	if !s.loaded || !s.NetOpen {
		return
	}
	if rt := s.netRuntime(); rt != nil {
		rt.net.HandleLiveSearchShortcut(gtx)
	}
}

// bringToFront asks the browser of a profile to show the tab of t. The
// browser has one window per profile, so switching between tabs of a profile
// is a tab switch inside that window.
func (s *Section) bringToFront(rt *runtime, t *Tab) {
	if rt.activating == t.page || time.Now().Before(rt.retryAt) {
		return
	}
	sess, page := t.sess, t.page
	rt.activating = page
	go func() {
		err := sess.Activate(page)
		s.post(func() {
			if rt.activating == page {
				rt.activating = nil
			}
			if err != nil {
				rt.retryAt = time.Now().Add(500 * time.Millisecond)
				time.AfterFunc(500*time.Millisecond, s.invalidate)
				return
			}
			if rt.session() == sess {
				rt.front = page
			}
		})
	}()
}

// EndFrame places the embedded page for the frame that was just laid out. It
// must run after the whole window is laid out: blocked tells that something
// drawn by the application (a menu, a dialog) overlaps the content area.
// A native window always paints above the application's own drawing, so the
// page is swapped for a snapshot of itself while it is blocked.
func (s *Section) EndFrame(blocked bool) {
	if !s.loaded {
		return
	}
	s.syncScheme()
	visible := s.laidOut
	s.laidOut = false
	if !visible {
		s.drain()
		s.flushSave(false)
	}
	var want *browser.View
	t := s.activeTab()
	if v := s.viewOf(t); visible && v.Alive() {
		if rt := s.runtimes[t.ProfileID]; rt != nil {
			if rt.front != t.page {
				s.bringToFront(rt, t)
			}
			// A window already on screen stays there while the browser
			// switches tabs, as in any browser. A window that was hidden
			// waits until it shows the right tab, so the tab it showed last
			// is never flashed.
			if rt.front == t.page || s.shown == v {
				want = v
			}
		}
	} else if visible && t != nil && t.detached && t.sess != nil && t.page != nil {
		if rt := s.runtimes[t.ProfileID]; rt != nil && rt.front != t.page {
			s.bringToFront(rt, t)
		}
	}
	if s.shown != nil && s.shown != want {
		// Something else takes its place for a while: another section, the
		// page of another profile. The browser is told it is off screen.
		s.shown.Rest()
		s.shown = nil
		s.blockStep = 0
	}
	if want == nil {
		s.blockStep = 0
		return
	}
	want.SetBounds(s.viewRect)
	want.SetBackground(theme.Bg)
	if drawnView(want) {
		blocked = false
	}
	if !want.Ready() {
		// The page area inside the browser frame is still being measured:
		// the view shows itself once it is known, given frames to do so.
		s.invalidate()
	}
	if !blocked {
		if browser.RevealAfterFrame && s.blockStep > 0 && s.hasSnap && s.shown != want && !s.revealing {
			s.revealing = true
			s.invalidate()
			return
		}
		s.revealing = false
		s.blockStep = 0
		s.hasSnap = false
		want.SetVisible(true)
		s.shown = want
		return
	}
	s.revealing = false
	switch s.blockStep {
	case 0:
		s.hasSnap = false
		if s.shown == want {
			if img := want.Snapshot(); img != nil {
				s.snap = paint.NewImageOp(img)
				s.snapSize = img.Bounds().Size()
				s.snapFor = t
				s.hasSnap = true
			}
		}
		s.blockStep = 1
		s.invalidate()
	case 1:
		// The frame being submitted now is the first one that paints the
		// snapshot; the page is hidden once it is on screen.
		s.blockStep = 2
		s.invalidate()
	default:
		want.SetVisible(false)
		s.shown = nil
	}
}
