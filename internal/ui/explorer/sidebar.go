package explorer

import (
	"context"
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"rete/internal/browser"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
	"rete/pkg/osopen"
)

var schemeLabels = []string{"HTTP", "HTTPS", "SOCKS5"}

// LayoutSidebar draws the session profiles and the settings of the selected
// one.
func (s *Section) LayoutSidebar(gtx layout.Context, host *Host) layout.Dimensions {
	s.ensure(host)
	s.drain()
	th := host.Theme
	size := gtx.Constraints.Max
	panel := theme.BgDark
	paint.FillShape(gtx.Ops, panel, clip.Rect{Max: size}.Op())

	for s.AddProfileBtn.Clicked(gtx) {
		s.addProfile()
	}
	for _, p := range s.Profiles {
		for p.Row.Clicked(gtx) {
			s.SelectedID = p.Data.ID
			s.markDirty()
		}
		for p.OpenBtn.Clicked(gtx) {
			s.SelectedID = p.Data.ID
			s.newTabFor(p.Data.ID, "")
		}
	}
	s.syncForm()
	s.handleForm(gtx)

	// The heading is as tall as a tab, so the line under it continues the
	// bottom edge of the tab strip next to it.
	var header0 layout.Widget
	header := func(gtx layout.Context) layout.Dimensions {
		h := gtx.Dp(unit.Dp(tabHeightDp)) - max(gtx.Dp(unit.Dp(1)), 1)
		width := gtx.Constraints.Max.X
		gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = 0, h
		macro := op.Record(gtx.Ops)
		d := header0(gtx)
		call := macro.Stop()
		off := op.Offset(image.Pt(0, (h-d.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return layout.Dimensions{Size: image.Pt(width, h)}
	}
	header0 = func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					l := label(th, unit.Sp(11), "SESSION PROFILES", mutedOn(panel))
					l.Font.Weight = font.Bold
					return l.Layout(gtx)
				}),
				layout.Rigid(label(th, unit.Sp(11), strconv.Itoa(len(s.Profiles)), mutedOn(panel)).Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return iconBtn(gtx, &s.AddProfileBtn, widgets.IconAdd, true, false, panel)
				}),
			)
		})
	}
	list := func(gtx layout.Context) layout.Dimensions {
		if len(s.Profiles) == 0 {
			return layout.UniformInset(unit.Dp(12)).Layout(gtx, note(th, "No profiles yet. Add one to start browsing.", mutedOn(panel)))
		}
		return widgets.VScrollList(gtx, th, &s.ProfList, len(s.Profiles), func(gtx layout.Context, i int) layout.Dimensions {
			return s.layoutProfileRow(gtx, s.Profiles[i])
		})
	}
	gtx.Constraints.Min = image.Pt(size.X, 0)
	if s.selected() == nil {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(header),
			layout.Rigid(widgets.HLine),
			layout.Flexed(1, list),
		)
	}

	// The profile list keeps a share of the height; the settings of the
	// selected profile take the rest. The divider between them is draggable.
	hdr := header(gtx)
	off := op.Offset(image.Pt(0, hdr.Size.Y)).Push(gtx.Ops)
	line := widgets.HLine(gtx)
	off.Pop()
	top := hdr.Size.Y + line.Size.Y
	avail := max(size.Y-top, 0)
	handleH := gtx.Dp(unit.Dp(9))
	listH := s.sideSplit(gtx, avail)

	off = op.Offset(image.Pt(0, top)).Push(gtx.Ops)
	g := gtx
	g.Constraints = layout.Exact(image.Pt(size.X, listH))
	area := clip.Rect{Max: g.Constraints.Max}.Push(gtx.Ops)
	g.Constraints.Min.Y = 0
	list(g)
	area.Pop()
	off.Pop()

	off = op.Offset(image.Pt(0, top+listH)).Push(gtx.Ops)
	g.Constraints = layout.Exact(image.Pt(size.X, handleH))
	s.layoutSideHandle(g)
	off.Pop()
	s.sideTop = top + listH

	formH := max(avail-listH-handleH, 0)
	off = op.Offset(image.Pt(0, top+listH+handleH)).Push(gtx.Ops)
	g.Constraints = layout.Exact(image.Pt(size.X, formH))
	area = clip.Rect{Max: g.Constraints.Max}.Push(gtx.Ops)
	s.layoutForm(g)
	area.Pop()
	off.Pop()
	return layout.Dimensions{Size: size}
}

// sideSplit is the height of the profile list above the settings of the
// selected profile. Until the divider is dragged the list is as tall as its
// rows, up to a share of the height; once dragged it stays where it was put.
func (s *Section) sideSplit(gtx layout.Context, avail int) int {
	rowH := gtx.Dp(unit.Dp(32))
	minList, minForm := rowH, gtx.Dp(unit.Dp(120))
	clampH := func(h int) int {
		h = min(h, avail-minForm)
		return max(h, min(minList, avail))
	}
	current := func() int {
		if s.SideRatio > 0 {
			return clampH(int(float32(avail)*s.SideRatio + 0.5))
		}
		content := rowH*len(s.Profiles) + gtx.Dp(unit.Dp(4))
		return clampH(min(content, int(float32(avail)*sideAutoShare)))
	}
	moved := false
	var finalY float32
	for {
		e, ok := s.sideDrag.Update(gtx.Metric, gtx.Source, gesture.Vertical)
		if !ok {
			break
		}
		pos := e.Position.Y + float32(s.sideTop)
		switch e.Kind {
		case pointer.Press:
			s.sideDragY = pos
			s.sidePx = float32(current())
		case pointer.Drag:
			finalY = pos
			moved = true
		case pointer.Release, pointer.Cancel:
			s.markDirty()
		}
	}
	if moved && avail > 0 {
		s.sidePx += finalY - s.sideDragY
		s.sideDragY = finalY
		// The pointer may run past either end; the divider follows it back
		// from where the pointer is, not from where it stopped.
		s.SideRatio = max(float32(clampH(int(s.sidePx+0.5)))/float32(avail), 0.01)
		s.host.Window.Invalidate()
	}
	return current()
}

// sideAutoShare is the most of the sidebar a list nobody resized takes.
const sideAutoShare = 0.4

func (s *Section) layoutSideHandle(gtx layout.Context) layout.Dimensions {
	return widgets.ResizeHandle(gtx, &s.sideDrag, gesture.Vertical, color.NRGBA{})
}

func (s *Section) tabCount(id string) int {
	n := 0
	for _, t := range s.Tabs {
		if t.ProfileID == id {
			n++
		}
	}
	return n
}

func (s *Section) profileRunning(id string) bool {
	rt := s.runtimes[id]
	return rt != nil && rt.running()
}

func (s *Section) layoutProfileRow(gtx layout.Context, p *profileRow) layout.Dimensions {
	th := s.host.Theme
	h := gtx.Dp(unit.Dp(32))
	width := gtx.Constraints.Max.X
	selected := p.Data.ID == s.SelectedID
	hovered := p.Row.Hovered() || p.OpenBtn.Hovered()
	// The fill a row ends up with: the selection tint is translucent and
	// lies on the panel.
	bg := theme.BgDark
	switch {
	case selected:
		bg = surface(theme.AccentDim, theme.BgDark)
	case hovered:
		bg = theme.BgHover
	}
	col := markOn(profileColor(p.Data.Color), bg)
	size := image.Pt(width, h)
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
	if selected {
		paint.FillShape(gtx.Ops, col, clip.Rect{Max: image.Pt(gtx.Dp(unit.Dp(tabStripeDp)), h)}.Op())
	}
	gtx.Constraints = layout.Exact(size)
	tabs := s.tabCount(p.Data.ID)
	running := s.profileRunning(p.Data.ID)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return p.Row.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = gtx.Constraints.Max
				if !selected {
					pointer.CursorPointer.Add(gtx.Ops)
				}
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
					return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return dot(gtx, unit.Dp(9), col) }),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								fg := mutedOn(bg)
								if selected || hovered {
									fg = textOn(bg)
								}
								l := label(th, unit.Sp(12), p.Data.Name, fg)
								if selected {
									l.Font.Weight = font.Medium
								}
								return l.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								txt := p.Data.Engine.Label()
								if tabs > 0 {
									txt += " · " + strconv.Itoa(tabs)
								}
								c := mutedOn(bg)
								if running {
									c = goodOn(bg)
								}
								if p.Data.Proxy.Active() {
									txt = "proxy · " + txt
								}
								return label(th, unit.Sp(10), txt, c).Layout(gtx)
							}),
						)
					})
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return iconBtn(gtx, &p.OpenBtn, widgets.IconAdd, true, false, bg)
			})
		}),
	)
}

// syncForm loads the editors from the selected profile whenever the
// selection changes.
func (s *Section) syncForm() {
	p := s.selected()
	if p == nil {
		s.formFor = ""
		return
	}
	if s.formFor == p.Data.ID {
		return
	}
	s.formFor = p.Data.ID
	s.NameEd.SetText(p.Data.Name)
	s.IsolateSwitch.Value = p.Data.Isolated()
	s.BlockerSwitch.Value = p.Data.Blocker()
	s.loadProxyForm(p.Data.Proxy)
	s.proxyNote, s.proxyNoteErr = "", false
	s.check = proxyCheck{}
	s.proxyOpen, s.engineMenu = false, false
	s.FormList.Position = layout.Position{}
}

func (s *Section) loadProxyForm(px browser.Proxy) {
	s.ProxySwitch.Value = px.Enabled
	s.HostEd.SetText(px.Host)
	port := ""
	if px.Port > 0 {
		port = strconv.Itoa(px.Port)
	}
	s.PortEd.SetText(port)
	s.UserEd.SetText(px.User)
	s.PassEd.SetText(px.Pass)
	s.schemeSel = 0
	for i, sc := range browser.ProxySchemes {
		if sc == px.Scheme {
			s.schemeSel = i
		}
	}
}

// formProxy reads the proxy the editors currently describe. A full proxy URL
// pasted into the host field is taken apart into its fields.
func (s *Section) formProxy() (browser.Proxy, error) {
	host := strings.TrimSpace(s.HostEd.Text())
	px := browser.Proxy{
		Enabled: s.ProxySwitch.Value,
		Scheme:  browser.ProxySchemes[s.schemeSel],
		Host:    host,
		User:    s.UserEd.Text(),
		Pass:    s.PassEd.Text(),
	}
	if strings.Contains(host, "://") || strings.ContainsAny(host, ":@") {
		parsed, err := browser.ParseProxyURL(host)
		if err != nil {
			return px, err
		}
		if !strings.Contains(host, "://") {
			parsed.Scheme = px.Scheme
		}
		parsed.Enabled = px.Enabled
		if parsed.User == "" && parsed.Pass == "" {
			parsed.User, parsed.Pass = px.User, px.Pass
		}
		return parsed, nil
	}
	if port := strings.TrimSpace(s.PortEd.Text()); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n <= 0 || n > 65535 {
			return px, errPort
		}
		px.Port = n
	}
	return px, nil
}

type formError string

func (e formError) Error() string { return string(e) }

const errPort = formError("port must be a number between 1 and 65535")

func (s *Section) proxyDirty(p *profileRow) bool {
	px, err := s.formProxy()
	return err != nil || px.Normalized() != p.Data.Proxy.Normalized()
}

func (s *Section) applyProxy(p *profileRow) {
	px, err := s.formProxy()
	if err != nil {
		s.proxyNote, s.proxyNoteErr = capitalize(err.Error())+".", true
		return
	}
	if px.Enabled && !px.Active() {
		s.proxyNote, s.proxyNoteErr = "Enter the proxy host and port.", true
		return
	}
	px = px.Normalized()
	p.Data.Proxy = px
	s.loadProxyForm(px)
	s.markDirty()
	s.proxyNoteErr = false
	if rt := s.runtimes[p.Data.ID]; rt != nil {
		if sess := rt.session(); sess != nil && sess.Alive() {
			sess.SetProxy(px)
			s.proxyNote = "Applied to the running browser: " + px.String() + "."
			return
		}
	}
	s.proxyNote = "Saved: " + px.String() + "."
}

func (s *Section) checkProxy() {
	px, err := s.formProxy()
	if err != nil {
		s.check = proxyCheck{text: capitalize(err.Error()) + ".", failed: true}
		return
	}
	px.Enabled = true
	if !px.Active() {
		s.check = proxyCheck{text: "Enter the proxy host and port.", failed: true}
		return
	}
	if s.check.running {
		return
	}
	s.check = proxyCheck{running: true, text: "Checking " + px.String() + "…"}
	id := s.formFor
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		took, err := browser.CheckProxy(ctx, px, "")
		cancel()
		s.post(func() {
			if s.formFor != id {
				return
			}
			if err != nil {
				s.check = proxyCheck{text: "Proxy check failed: " + err.Error() + ".", failed: true}
				return
			}
			s.check = proxyCheck{text: "Proxy works: tunnel opened in " + took.Round(time.Millisecond).String() + "."}
		})
	}()
}

func (s *Section) handleForm(gtx layout.Context) {
	p := s.selected()
	if p == nil {
		return
	}
	for _, ed := range []*widget.Editor{&s.NameEd, &s.HostEd, &s.PortEd, &s.UserEd, &s.PassEd} {
		widgets.HandleEditorShortcuts(gtx, ed)
	}
	for {
		ev, ok := s.NameEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			if name := strings.TrimSpace(s.NameEd.Text()); name != "" && name != p.Data.Name {
				p.Data.Name = name
				s.markDirty()
			}
		}
	}
	submitted := false
	for _, ed := range []*widget.Editor{&s.HostEd, &s.PortEd, &s.UserEd, &s.PassEd} {
		for {
			ev, ok := ed.Update(gtx)
			if !ok {
				break
			}
			switch ev.(type) {
			case widget.SubmitEvent:
				submitted = true
			case widget.ChangeEvent:
				s.proxyNote, s.proxyNoteErr = "", false
				s.check = proxyCheck{}
			}
		}
	}
	if s.ProxySwitch.Update(gtx) {
		// Turning the proxy off takes effect at once; turning it on waits
		// for Apply so a half-typed address is never used.
		if !s.ProxySwitch.Value && p.Data.Proxy.Enabled {
			s.applyProxy(p)
		} else {
			s.proxyNote, s.proxyNoteErr = "", false
		}
	}
	for i := range s.SchemeBtns {
		for s.SchemeBtns[i].Clicked(gtx) {
			s.schemeSel = i
			s.proxyNote, s.proxyNoteErr = "", false
		}
	}
	for s.ApplyBtn.Clicked(gtx) {
		submitted = true
	}
	if submitted {
		s.applyProxy(p)
	}
	for s.CheckBtn.Clicked(gtx) {
		s.checkProxy()
	}
	for s.ProxyHdr.Clicked(gtx) {
		s.proxyOpen = !s.proxyOpen
	}
	for s.ColorBtn.Clicked(gtx) {
		if s.host.PickColor == nil {
			continue
		}
		id := p.Data.ID
		s.host.PickColor(profileColor(p.Data.Color), func(c color.NRGBA) {
			if prof := s.profile(id); prof != nil {
				prof.Data.Color = theme.HexFromColor(c)
				s.markDirty()
			}
		})
	}
	for s.EngineSel.Clicked(gtx) {
		s.engineMenu = !s.engineMenu
	}
	for i, kind := range browser.AllEngines {
		for s.EngineBtns[i].Clicked(gtx) {
			s.engineMenu = false
			if kind == p.Data.Engine {
				continue
			}
			if _, ok := browser.Find(kind); !ok {
				continue
			}
			p.Data.Engine = kind
			s.markDirty()
			s.restartProfile(p.Data.ID, nil)
		}
	}
	// Both are settings the browser is started with.
	if s.IsolateSwitch.Update(gtx) && s.IsolateSwitch.Value != p.Data.Isolated() {
		p.Data.Open = !s.IsolateSwitch.Value
		s.markDirty()
		s.restartProfile(p.Data.ID, nil)
	}
	if s.BlockerSwitch.Update(gtx) && s.BlockerSwitch.Value != p.Data.Blocker() {
		p.Data.NoBlocker = !s.BlockerSwitch.Value
		s.markDirty()
		s.restartProfile(p.Data.ID, nil)
	}
	for s.DownloadsBtn.Clicked(gtx) {
		dir := browser.DownloadDir(p.Data.ID)
		go func() { _ = osopen.Folder(dir) }()
	}
	for s.ExtBtn.Clicked(gtx) {
		s.newTabFor(p.Data.ID, p.Data.Engine.ExtensionsURL())
	}
	for s.StoreBtn.Clicked(gtx) {
		s.newTabFor(p.Data.ID, p.Data.Engine.StoreURL())
	}
	for s.RestartBtn.Clicked(gtx) {
		s.restartProfile(p.Data.ID, nil)
	}
	for s.ClearDataBtn.Clicked(gtx) {
		id, name := p.Data.ID, p.Data.Name
		s.confirm("Clear browsing data?", "Cookies, storage, cache and saved logins of “"+name+"” will be deleted for every engine. Recorded requests are kept.", func() {
			s.restartProfile(id, func() { _ = browser.ClearBrowsingData(id) })
		})
	}
	for s.DeleteBtn.Clicked(gtx) {
		id, name := p.Data.ID, p.Data.Name
		s.confirm("Delete profile?", "“"+name+"”, its tabs, browsing data and recorded requests will be deleted. This cannot be undone.", func() {
			s.deleteProfile(id)
		})
	}
}

func (s *Section) confirm(title, detail string, do func()) {
	if s.host.Confirm == nil {
		do()
		return
	}
	s.host.Confirm(title, detail, do)
}

func (s *Section) layoutForm(gtx layout.Context) layout.Dimensions {
	th := s.host.Theme
	p := s.selected()
	if p == nil {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	panel := theme.BgDark
	space := func(dp int) layout.Widget { return layout.Spacer{Height: unit.Dp(float32(dp))}.Layout }
	title := func(txt string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			l := label(th, unit.Sp(11), txt, mutedOn(panel))
			l.Font.Weight = font.Bold
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(6)}.Layout(gtx, l.Layout)
		}
	}
	_, engineOK := browser.Find(p.Data.Engine)
	running := s.profileRunning(p.Data.ID)
	dirty := s.proxyDirty(p)
	// The proxy settings are folded away until asked for; what they are set
	// to shows in their heading.
	proxyState, proxyCol := "inactive", mutedOn(panel)
	if p.Data.Proxy.Active() {
		proxyState, proxyCol = "active", goodOn(panel)
	}
	swatchW := gtx.Dp(unit.Dp(44))

	rows := []layout.Widget{
		title("PROFILE"),
		fieldCaption(th, "Name", panel),
		field(th, &s.NameEd, "Profile name"),
		space(10),
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X, gtx.Constraints.Max.X = swatchW, swatchW
					return fieldCaption(th, "Color", panel)(gtx)
				}),
				layout.Flexed(1, fieldCaption(th, "Engine", panel)),
			)
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					d := widgets.ColorSwatch(gtx, &s.ColorBtn, s.host.PickingColor, profileColor(p.Data.Color))
					return layout.Dimensions{Size: image.Pt(swatchW, d.Size.Y)}
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return s.layoutEngineSelect(gtx, p) }),
			)
		},
		func(gtx layout.Context) layout.Dimensions {
			if engineOK {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, note(th, p.Data.Engine.Label()+" is not installed on this computer.", badOn(panel)))
		},
		space(14),
		widgets.HLine,
		space(8),
		title("ISOLATION"),
		func(gtx layout.Context) layout.Dimensions {
			return widgets.Switch(th, &s.IsolateSwitch, "Isolate from this PC").LayoutRow(gtx, unit.Dp(6), label(th, unit.Sp(12), "Isolate from this PC", textOn(panel)).Layout)
		},
		func(gtx layout.Context) layout.Dimensions {
			if !p.Data.Isolated() {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return textBtn(gtx, th, &s.DownloadsBtn, "Open downloads folder", widgets.IconFolderOpen, theme.Border, theme.Fg, true, true)
			})
		},
		space(14),
		widgets.HLine,
		space(8),
		title("EXTENSIONS"),
		func(gtx layout.Context) layout.Dimensions {
			if p.Data.Engine != browser.EngineFirefox {
				return layout.Dimensions{}
			}
			return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return widgets.Switch(th, &s.BlockerSwitch, "uBlock Origin").LayoutRow(gtx, unit.Dp(6), label(th, unit.Sp(12), "uBlock Origin", textOn(panel)).Layout)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return textBtn(gtx, th, &s.ExtBtn, "Manage", nil, theme.Border, theme.Fg, engineOK, true)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return textBtn(gtx, th, &s.StoreBtn, "Get more", nil, theme.Border, theme.Fg, engineOK, true)
				}),
			)
		},
		space(14),
		widgets.HLine,
		space(4),
		func(gtx layout.Context) layout.Dimensions {
			return disclosure(gtx, th, &s.ProxyHdr, s.proxyOpen, "PROXY", proxyState, proxyCol, panel)
		},
	}
	if s.proxyOpen {
		rows = append(rows,
			space(6),
			func(gtx layout.Context) layout.Dimensions {
				return widgets.Switch(th, &s.ProxySwitch, "Use a proxy").LayoutRow(gtx, unit.Dp(6), label(th, unit.Sp(12), "Use a proxy", textOn(panel)).Layout)
			},
			space(8),
			func(gtx layout.Context) layout.Dimensions {
				return segmented(gtx, th, s.SchemeBtns[:], schemeLabels, s.schemeSel, nil)
			},
			space(8),
			func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(fieldCaption(th, "Host", panel)),
							layout.Rigid(field(th, &s.HostEd, "host or proxy URL")),
						)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						w := gtx.Dp(unit.Dp(64))
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(fieldCaption(th, "Port", panel)),
							layout.Rigid(field(th, &s.PortEd, "8080")),
						)
					}),
				)
			},
			space(8),
			fieldCaption(th, "Username", panel),
			field(th, &s.UserEd, "optional"),
			space(8),
			fieldCaption(th, "Password", panel),
			field(th, &s.PassEd, "optional"),
			space(10),
			func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						bg, fg := theme.Border, theme.Fg
						if dirty {
							bg, fg = theme.BtnPrimary, theme.BtnPrimaryFg
						}
						return textBtn(gtx, th, &s.ApplyBtn, "Apply", nil, bg, fg, dirty, true)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return textBtn(gtx, th, &s.CheckBtn, "Check", nil, theme.Border, theme.Fg, !s.check.running, true)
					}),
				)
			},
			func(gtx layout.Context) layout.Dimensions {
				txt, col := s.proxyNote, goodOn(panel)
				if s.proxyNoteErr {
					col = badOn(panel)
				}
				switch {
				case s.check.text != "":
					txt, col = s.check.text, goodOn(panel)
					if s.check.failed {
						col = badOn(panel)
					} else if s.check.running {
						col = mutedOn(panel)
					}
				case txt == "" && dirty:
					txt, col = "Unsaved changes. Apply switches the proxy without restarting the browser.", mutedOn(panel)
				case txt == "":
					txt, col = "Now: "+p.Data.Proxy.String()+".", mutedOn(panel)
				}
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, note(th, txt, col))
			},
		)
	}
	rows = append(rows,
		space(10),
		widgets.HLine,
		space(8),
		title("SESSION"),
		func(gtx layout.Context) layout.Dimensions {
			txt, col := "Browser is not running.", mutedOn(panel)
			if running {
				txt, col = p.Data.Engine.Label()+" is running.", goodOn(panel)
			}
			return note(th, txt, col)(gtx)
		},
		space(8),
		func(gtx layout.Context) layout.Dimensions {
			return textBtn(gtx, th, &s.RestartBtn, "Restart browser", widgets.IconRefresh, theme.Border, theme.Fg, running, true)
		},
		space(6),
		func(gtx layout.Context) layout.Dimensions {
			return textBtn(gtx, th, &s.ClearDataBtn, "Clear browsing data", widgets.IconClear, theme.Border, theme.Fg, true, true)
		},
		space(6),
		func(gtx layout.Context) layout.Dimensions {
			return textBtn(gtx, th, &s.DeleteBtn, "Delete profile", widgets.IconDel, theme.Border, theme.Danger, true, true)
		},
		space(12),
	)
	return material.List(th, &s.FormList).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(12)}.Layout(gtx, rows[i])
	})
}

// layoutEngineSelect is the engine of a profile as a button that opens the
// list of engines.
func (s *Section) layoutEngineSelect(gtx layout.Context, p *profileRow) layout.Dimensions {
	th := s.host.Theme
	dims := dropdown(gtx, th, &s.EngineSel, s.engineMenu, p.Data.Engine.Label(), color.NRGBA{}, true)
	if s.engineMenu {
		items := s.engineItems(p.Data.Engine, func(kind browser.EngineKind) bool {
			_, ok := browser.Find(kind)
			return ok
		})
		mgtx := gtx
		mgtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(unit.Dp(360)), 1<<20)}
		widgets.DeferMenuAt(mgtx, th, &s.engineMenu,
			widgets.MenuAnchor{Pt: image.Pt(0, dims.Size.Y+gtx.Dp(unit.Dp(2)))},
			widgets.MenuMinWidthDp, items)
	}
	return dims
}

func (s *Section) engineItems(current browser.EngineKind, installed func(browser.EngineKind) bool) []widgets.MenuItem {
	items := make([]widgets.MenuItem, 0, len(browser.AllEngines))
	for i, kind := range browser.AllEngines {
		if i >= len(s.EngineBtns) {
			break
		}
		it := widgets.MenuItem{Label: kind.Label(), Click: &s.EngineBtns[i], Checked: kind == current}
		if !installed(kind) {
			it.Shortcut = "not installed"
			it.Disabled = true
		}
		items = append(items, it)
	}
	return items
}
