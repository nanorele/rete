package sidebar

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/colorpicker"
	"rete/internal/ui/environments"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/transfer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func abbrevMethod(m string) string {
	m = strings.ToUpper(strings.TrimSpace(m))
	switch m {
	case "DELETE":
		return "DEL"
	case "OPTIONS":
		return "OPT"
	case "PATCH":
		return "PAT"
	case "QUERY":
		return "QRY"
	case "TRACE":
		return "TRC"
	case "CONNECT":
		return "CONN"
	}
	if len(m) > 4 {
		return m[:4]
	}
	return m
}

func sectionCount(th *material.Theme, n int) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = 0
		lbl := material.Label(th, unit.Sp(11), strconv.Itoa(n))
		lbl.Color = theme.FgHint
		lbl.LineHeightScale = 1.0
		return lbl.Layout(gtx)
	}
}

type methodColumn struct {
	rev   uint64
	ppsp  float32
	th    *material.Theme
	width int
	set   map[string]bool
	stale bool
}

var methodColumns = map[*collections.ParsedCollection]*methodColumn{}

func methodColumnWidths(gtx layout.Context, host *Host, measure func(method string) int) map[*collections.ParsedCollection]*methodColumn {
	next := make(map[*collections.ParsedCollection]*methodColumn, len(*host.Collections))
	for _, cu := range *host.Collections {
		if cu == nil || cu.Data == nil || cu.Data.Root == nil {
			continue
		}
		c := methodColumns[cu.Data]
		if c == nil || c.stale || c.rev != cu.Data.Rev || c.ppsp != gtx.Metric.PxPerSp || c.th != host.Theme {
			c = &methodColumn{rev: cu.Data.Rev, ppsp: gtx.Metric.PxPerSp, th: host.Theme, set: make(map[string]bool, 4)}
			collectionMethodSet(cu.Data.Root, c.set)
			for m := range c.set {
				if mw := measure(m); mw > c.width {
					c.width = mw
				}
			}
		}
		next[cu.Data] = c
	}
	methodColumns = next
	return next
}

func collectionMethodSet(n *collections.CollectionNode, set map[string]bool) {
	if n == nil {
		return
	}
	if !n.IsFolder && n.Request != nil {
		set[abbrevMethod(n.Request.Method)] = true
	}
	for _, c := range n.Children {
		collectionMethodSet(c, set)
	}
}

var DebugSticky func(first int, names []string)

var DebugBand func(reserve, fullBandH int)

var DebugBandSolid func(solidH int)

var DebugBandGeom func(names []string, ys []int, bottom int)

var DebugStickyScroll func(d, minD, maxD int)

var DebugNodeMenu func(name string, anchorY, rowH int)

var DebugOverlay func(kind string, r image.Rectangle)

func debugOverlay(kind string, r image.Rectangle) {
	if DebugOverlay != nil {
		DebugOverlay(kind, r)
	}
}

var requestFrame = func(host *Host) {
	host.Window.Invalidate()
}

func ghostFill() color.NRGBA {
	c := theme.BgDragGhost
	if c.A == 255 {
		return c
	}
	return theme.Composite(c, theme.BgDark)
}

func rowFill(active, hovered, menuOpen bool) (color.NRGBA, bool) {
	switch {
	case active && hovered:
		if theme.AccentDim.A == 255 {
			return theme.Mix(theme.AccentDim, theme.BgHover, 0.35), true
		}
		return theme.Composite(theme.AccentDim, theme.BgHover), true
	case active:
		return theme.AccentDim, true
	case hovered:
		return theme.BgHover, true
	case menuOpen:
		return menuRowBg(theme.BgDark), true
	}
	return color.NRGBA{}, false
}

func scrollTrackColor(sb *widget.Scrollbar, fade float32) color.NRGBA {
	if sb == nil || fade <= 0 {
		return color.NRGBA{}
	}
	if !sb.TrackHovered() && !sb.IndicatorHovered() && !sb.Dragging() {
		return color.NRGBA{}
	}
	return fadeAlpha(rowBtnHover, fade*0.5)
}

type stickyBandGeom struct {
	list  *widget.List
	rowH  int
	rects []image.Rectangle
}

var lastStickyBand stickyBandGeom

func resetStickyBand(list *widget.List) {
	if lastStickyBand.list != list {
		lastStickyBand = stickyBandGeom{list: list}
		return
	}
	lastStickyBand.rects = lastStickyBand.rects[:0]
}

func inStickyBand(list *widget.List, x, y float32) bool {
	if lastStickyBand.list != list {
		return false
	}
	p := image.Pt(int(x), int(y))
	for _, r := range lastStickyBand.rects {
		if p.In(r) {
			return true
		}
	}
	return false
}

func stickyBandRowH(list *widget.List) int {
	if lastStickyBand.list != list {
		return 0
	}
	return lastStickyBand.rowH
}

func stickyMaxRows(gtx layout.Context, host *Host) int {
	maxRows := gtx.Constraints.Max.Y/max(1, gtx.Dp(unit.Dp(24))) - 2
	if host.Settings != nil && host.Settings.StickyMaxLines > 0 {
		if maxRows < 1 || host.Settings.StickyMaxLines < maxRows {
			maxRows = host.Settings.StickyMaxLines
		}
	}
	return maxRows
}

func renameOverLabel(gtx layout.Context, label, field layout.Widget) layout.Dimensions {
	lm := op.Record(gtx.Ops)
	ld := label(gtx)
	lm.Stop()
	fm := op.Record(gtx.Ops)
	fd := field(gtx)
	fc := fm.Stop()
	off := op.Offset(image.Pt(0, (ld.Size.Y-fd.Size.Y)/2)).Push(gtx.Ops)
	fc.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: image.Pt(fd.Size.X, ld.Size.Y)}
}

func sectionHeaderTitle(gtx layout.Context, th *material.Theme, click *widget.Clickable, count int, title string) layout.Dimensions {
	return click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(26))
		pointer.CursorPointer.Add(gtx.Ops)
		m := op.Record(gtx.Ops)
		d := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
			layout.Rigid(sectionCount(th, count)),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0
				lbl := material.Label(th, unit.Sp(12), title)
				lbl.LineHeightScale = 1.0
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			}),
		)
		c := m.Stop()
		if click.Hovered() {
			paint.FillShape(gtx.Ops, theme.BgHover, clip.Rect{Max: d.Size}.Op())
			debugOverlay("header-hover", image.Rectangle{Max: d.Size})
		}
		c.Add(gtx.Ops)
		return d
	})
}

func sectionHeaderRow(gtx layout.Context, th *material.Theme, click *widget.Clickable, count int, title string, add, more *widget.Clickable) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return sectionHeaderTitle(gtx, th, click, count, title)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.SquareBtnSized(gtx, add, widgets.IconAdd, th, 26, 16)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.SquareBtnSized(gtx, more, widgets.IconMore, th, 26, 16)
		}),
	)
}

func sectionGrip(gtx layout.Context, drag *gesture.Drag, y int) {
	vis := gtx.Dp(unit.Dp(1))
	grab := gtx.Dp(unit.Dp(5))
	top := (vis - grab) / 2
	off := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
	hitArea := clip.Rect{Min: image.Pt(0, top), Max: image.Pt(gtx.Constraints.Max.X, top+grab)}.Push(gtx.Ops)
	pointer.CursorRowResize.Add(gtx.Ops)
	drag.Add(gtx.Ops)
	event.Op(gtx.Ops, drag)
	for {
		_, ok := gtx.Event(pointer.Filter{Target: drag, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
		if !ok {
			break
		}
	}
	hitArea.Pop()
	off.Pop()
}

func sectionDividerLine(gtx layout.Context, drag *gesture.Drag) layout.Dimensions {
	vis := gtx.Dp(unit.Dp(1))
	w := gtx.Constraints.Max.X
	lineCol := theme.BorderSubtle
	if drag.Dragging() {
		lineCol = theme.Accent
	}
	paint.FillShape(gtx.Ops, lineCol, clip.Rect{Max: image.Pt(w, vis)}.Op())
	return layout.Dimensions{Size: image.Pt(w, vis)}
}

func recalcDepth(node *collections.CollectionNode, depth int) {
	if node == nil {
		return
	}
	node.Depth = depth
	for _, child := range node.Children {
		recalcDepth(child, depth+1)
	}
}

func nodeMenuItems(node *collections.CollectionNode) []widgets.MenuNode {
	leaf := func(it widgets.MenuItem) widgets.MenuNode { return widgets.MenuNode{Item: it} }
	if node.IsSeparator {
		return []widgets.MenuNode{leaf(widgets.MenuItem{Label: "Delete", Click: &node.DelBtn, Icon: widgets.IconDel, Danger: true})}
	}
	items := make([]widgets.MenuNode, 0, 10)
	if node.IsFolder || node.Depth == 0 {
		items = append(items,
			leaf(widgets.MenuItem{Label: "Add Request", Click: &node.AddReqBtn, Icon: widgets.IconAddReq}),
			leaf(widgets.MenuItem{Label: "Add Folder", Click: &node.AddFldBtn, Icon: widgets.IconAddFld}),
		)
	}
	items = append(items,
		leaf(widgets.MenuItem{Label: "Rename", Click: &node.EditBtn, Icon: widgets.IconRename}),
		leaf(widgets.MenuItem{Label: "Duplicate", Click: &node.DupBtn, Icon: widgets.IconDup}),
	)
	if node.Depth == 0 {
		versions := make([]widgets.MenuNode, 0, len(collections.PostmanVersions))
		for i, v := range collections.PostmanVersions {
			versions = append(versions, leaf(widgets.MenuItem{Label: v, Click: &node.ExportVerBtn[i], Mono: true}))
		}
		items = append(items,
			widgets.MenuNode{
				Item: widgets.MenuItem{Label: "Export", Click: &node.ExportBtn, Icon: widgets.IconUpload},
				Children: []widgets.MenuNode{{
					Item:     widgets.MenuItem{Label: "Postman", Click: &node.ExportFmtBtn},
					Children: versions,
				}},
			},
			leaf(widgets.MenuItem{Separator: true}),
			leaf(widgets.MenuItem{Label: "Add Separator", Click: &node.SepBtn}),
		)
	}
	items = append(items,
		leaf(widgets.MenuItem{Separator: true}),
		leaf(widgets.MenuItem{Label: "Delete", Click: &node.DelBtn, Icon: widgets.IconDel, Danger: true}),
	)
	return items
}

func menuRowBg(base color.NRGBA) color.NRGBA {
	return theme.Mix(base, theme.BgHover, 0.5)
}

var rowBtnHover = color.NRGBA{R: 0x88, G: 0x88, B: 0x88, A: 0x44}

func fadeAlpha(c color.NRGBA, fade float32) color.NRGBA {
	c.A = uint8(float32(c.A) * fade)
	return c
}

func rowIcon(ic *widget.Icon, col color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		isz := gtx.Dp(unit.Dp(14))
		gtx.Constraints.Min = image.Pt(isz, isz)
		gtx.Constraints.Max = gtx.Constraints.Min
		return ic.Layout(gtx, col)
	}
}

func rowIconBtn(gtx layout.Context, btn *widget.Clickable, hovered bool, h int, fade float32, draw layout.Widget) layout.Dimensions {
	body := func(gtx layout.Context) layout.Dimensions {
		w := gtx.Dp(unit.Dp(18))
		if h <= 0 {
			h = gtx.Dp(unit.Dp(16))
		}
		gtx.Constraints.Min = image.Pt(w, h)
		gtx.Constraints.Max = gtx.Constraints.Min
		if hovered {
			paint.FillShape(gtx.Ops, fadeAlpha(rowBtnHover, fade), clip.Rect{Max: gtx.Constraints.Min}.Op())
		}
		return layout.Center.Layout(gtx, draw)
	}
	if btn == nil {
		return body(gtx)
	}
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		return body(gtx)
	})
}

func paintMenuOutline(gtx layout.Context, size image.Point) {
	t := max(1, gtx.Dp(unit.Dp(1)))
	dash := max(2, gtx.Dp(unit.Dp(3)))
	gap := max(1, gtx.Dp(unit.Dp(2)))
	r := image.Rect(t, t, size.X-t, size.Y-t)
	if r.Dx() <= 2*t || r.Dy() <= 2*t {
		return
	}
	col := theme.FgMuted
	col.A = uint8(float32(col.A) * 0.55)
	fill := func(x0, y0, x1, y1 int) {
		paint.FillShape(gtx.Ops, col, clip.Rect{Min: image.Pt(x0, y0), Max: image.Pt(x1, y1)}.Op())
	}
	for x := r.Min.X; x < r.Max.X; x += dash + gap {
		x1 := min(x+dash, r.Max.X)
		fill(x, r.Min.Y, x1, r.Min.Y+t)
		fill(x, r.Max.Y-t, x1, r.Max.Y)
	}
	for y := r.Min.Y + t; y < r.Max.Y-t; y += dash + gap {
		y1 := min(y+dash, r.Max.Y-t)
		fill(r.Min.X, y, r.Min.X+t, y1)
		fill(r.Max.X-t, y, r.Max.X, y1)
	}
}

func layoutRowWithCtx(gtx layout.Context, tag event.Tag, enabled, clickable bool, row layout.Widget) layout.Dimensions {
	m := op.Record(gtx.Ops)
	d := row(gtx)
	c := m.Stop()
	if !enabled {
		c.Add(gtx.Ops)
		return d
	}
	area := clip.Rect{Max: d.Size}.Push(gtx.Ops)
	if clickable {
		pointer.CursorPointer.Add(gtx.Ops)
	}
	event.Op(gtx.Ops, tag)
	c.Add(gtx.Ops)
	area.Pop()
	return d
}

func pollCtxPress(gtx layout.Context, tag event.Tag) (image.Point, bool) {
	var pos image.Point
	hit := false
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press || !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		pos = image.Pt(int(pe.Position.X), int(pe.Position.Y))
		hit = true
	}
	return pos, hit
}

func ctxMenuAnchor(gtx layout.Context, host *Host, pos image.Point, flip bool) widgets.MenuAnchor {
	clampX := gtx.Constraints.Max.X
	if host.WindowSize != nil {
		if w := host.WindowSize.X - gtx.Dp(unit.Dp(36)); w > clampX {
			clampX = w
		}
	}
	return widgets.MenuAnchor{
		Pt:          pos,
		AlignBottom: flip,
		Clamp:       image.Pt(clampX, 0),
	}
}

func cloneRawExtras(src map[string]json.RawMessage, skip ...string) map[string]json.RawMessage {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(src))
	for k, v := range src {
		if slices.Contains(skip, k) {
			continue
		}
		out[k] = append(json.RawMessage(nil), v...)
	}
	return out
}

func menuZoneHovered(gtx layout.Context, px float32, w int) bool {
	right := float32(w - gtx.Dp(unit.Dp(10)))
	return px >= right-float32(gtx.Dp(unit.Dp(18))) && px < right
}

func releasedInside(p f32.Point, w, h int) bool {
	if p.X < 0 || p.Y < 0 {
		return false
	}
	return (w <= 0 || p.X < float32(w)) && (h <= 0 || p.Y < float32(h))
}

func listScrollable(list *widget.List) bool {
	return list != nil && (list.Position.First > 0 || list.Position.OffsetLast < 0)
}

func listGutter(gtx layout.Context, th *material.Theme, list *widget.List) int {
	if !listScrollable(list) {
		return 0
	}
	return gtx.Dp(material.Scrollbar(th, &list.Scrollbar).Track.MinorPadding)
}

func envPopupOpen(host *Host, env *environments.EnvironmentUI) bool {
	if env == nil || env.Data == nil {
		return false
	}
	if host.EditingEnv != nil && *host.EditingEnv == env {
		return true
	}
	return host.EnvColorPicker != nil && host.EnvColorEnvID != nil &&
		host.EnvColorPicker.IsOpen() && *host.EnvColorEnvID == env.Data.ID
}

func rowSurface(size image.Point, cut int) image.Point {
	return image.Pt(max(0, size.X-cut), size.Y)
}

func scrollbarZoneHovered(gtx layout.Context, px float32, w int) bool {
	return px >= float32(w-gtx.Dp(unit.Dp(10)))
}

func scrollBarWheel(gtx layout.Context, sc *gesture.Scroll, list *widget.List) {
	if sc == nil || list == nil {
		return
	}
	const span = 1 << 20
	d := sc.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Vertical,
		pointer.ScrollRange{}, pointer.ScrollRange{Min: -span, Max: span})
	if d != 0 {
		list.Position.Offset += d
	}
}

func addScrollBarStrip(gtx layout.Context, sc *gesture.Scroll, sz image.Point, barW int) {
	if sc == nil || barW <= 0 || sz.X <= 0 || sz.Y <= 0 {
		return
	}
	strip := clip.Rect(image.Rect(sz.X-barW, 0, sz.X, sz.Y)).Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	sc.Add(gtx.Ops)
	pass.Pop()
	strip.Pop()
}

func Layout(gtx layout.Context, host *Host) layout.Dimensions {
	host.ensureScripts()
	if host.DropZones != nil {
		*host.DropZones = (*host.DropZones)[:0]
	}
	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: size}.Op())
	gtx.Constraints.Min = size

	sideClip := clip.Rect{Max: size}.Push(gtx.Ops)
	pointer.CursorDefault.Add(gtx.Ops)

	event.Op(gtx.Ops, transfer.TargetFilter{Target: host.SidebarDropTag, Type: "text/plain"})
	event.Op(gtx.Ops, transfer.TargetFilter{Target: host.SidebarDropTag, Type: "application/json"})
	event.Op(gtx.Ops, host.ColList)
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: host.ColList,
			Kinds:  pointer.Press,
		})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok && *host.RenamingNode != nil {
			gtx.Execute(key.FocusCmd{Tag: nil})
		}
	}

	borderLine := func(gtx layout.Context) layout.Dimensions {
		rect := clip.Rect{Max: image.Point{X: gtx.Constraints.Max.X, Y: gtx.Dp(unit.Dp(1))}}
		paint.FillShape(gtx.Ops, theme.BorderSubtle, rect.Op())
		return layout.Dimensions{Size: rect.Max}
	}

	colsHeader := func(gtx layout.Context) layout.Dimensions {
		if host.ColsHeaderClick.Clicked(gtx) {
			*host.ColsExpanded = !*host.ColsExpanded
			host.Window.Invalidate()
		}
		for host.ImportBtn.Clicked(gtx) {
			*host.ColsMenuOpen = false
			go func() {
				data, err := host.ChooseJSONFile()
				if err != nil || data == nil {
					return
				}
				id := persist.NewRandomID()
				col, err := collections.ParseCollection(bytes.NewReader(data), id)
				if err == nil && col != nil {
					if werr := persist.AtomicWriteFile(filepath.Join(persist.CollectionsDir(), id+".json"), data); werr == nil {
						host.PushColLoaded(&collections.CollectionUI{Data: col})
					}
				}
			}()
		}
		for host.AddColBtn.Clicked(gtx) {
			addNewCollection(host)
		}
		for host.ColsMenuBtn.Clicked(gtx) {
			*host.ColsMenuOpen = !*host.ColsMenuOpen
		}
		for host.ColsExpandAll.Clicked(gtx) {
			*host.ColsMenuOpen = false
			setAllCollectionsExpanded(host, true)
		}
		for host.ColsCollapseAll.Clicked(gtx) {
			*host.ColsMenuOpen = false
			setAllCollectionsExpanded(host, false)
		}
		for host.ColsAddSepBtn.Clicked(gtx) {
			*host.ColsMenuOpen = false
			addCollectionSeparator(host, nil)
		}

		headerDims := sectionHeaderRow(gtx, host.Theme, host.ColsHeaderClick, countCollections(*host.Collections), "Collections", host.AddColBtn, host.ColsMenuBtn)

		if *host.ColsMenuOpen {
			anchor := image.Pt(headerDims.Size.X, headerDims.Size.Y+gtx.Dp(unit.Dp(2)))
			widgets.DeferMenu(gtx, host.Theme, host.ColsMenuOpen, anchor, widgets.MenuMinWidthDp, []widgets.MenuItem{
				{Label: "Import", Click: host.ImportBtn, Icon: widgets.IconDownload},
				{Label: "Expand all", Click: host.ColsExpandAll, Icon: widgets.IconExpandMore},
				{Label: "Collapse all", Click: host.ColsCollapseAll, Icon: widgets.IconExpandLess},
				{Separator: true},
				{Label: "Add separator", Click: host.ColsAddSepBtn},
			})
		}

		return headerDims
	}

	commitRename := func(n *collections.CollectionNode) {
		if n == nil || !n.IsRenaming {
			return
		}
		newName := strings.TrimSpace(n.NameEditor.Text())
		if newName == "" {
			n.NameEditor.SetText(n.Name)
			n.IsRenaming = false
			n.RenamingFocused = false
			if *host.RenamingNode == n {
				*host.RenamingNode = nil
			}
			return
		}
		n.Name = newName
		if n.Request != nil {
			n.Request.Name = n.Name
		}
		if n.Parent == nil && n.Collection != nil {
			n.Collection.Name = n.Name
		}
		n.IsRenaming = false
		n.RenamingFocused = false
		if *host.RenamingNode == n {
			*host.RenamingNode = nil
		}
		host.MarkCollectionDirty(n.Collection)
		if n.OpenAfterRename {
			n.OpenAfterRename = false
			if host.OpenRequestInTab != nil && n.Request != nil {
				host.OpenRequestInTab(n)
			}
		}
	}

	type bandLineGeom struct {
		node *collections.CollectionNode
		y, h int
	}
	var bandLines []bandLineGeom
	var listMenuNode *collections.CollectionNode
	colsCut := listGutter(gtx, host.Theme, host.ColList)
	var listMenuY, listMenuH int

	var pendingMenu struct {
		node    *collections.CollectionNode
		anchor  widgets.MenuAnchor
		flipped widgets.MenuAnchor
	}
	drawNodeMenu := func(gtx layout.Context, node *collections.CollectionNode, anchorY, rowH int) {
		if DebugNodeMenu != nil {
			DebugNodeMenu(node.Name, anchorY, rowH)
		}
		menuOffsetY := anchorY + rowH
		if rowH <= 0 {
			menuOffsetY = anchorY + gtx.Dp(unit.Dp(18))
		}
		anchor := widgets.MenuAnchor{
			Pt:         image.Pt(gtx.Constraints.Max.X, menuOffsetY),
			AlignRight: true,
		}
		flipped := widgets.MenuAnchor{
			Pt:          image.Pt(gtx.Constraints.Max.X, anchorY),
			AlignRight:  true,
			AlignBottom: true,
		}
		if node.CtxMenu.AtPointer {
			anchor = widgets.MenuAnchor{
				Pt: image.Pt(node.CtxMenu.Pos.X, anchorY+node.CtxMenu.Pos.Y),
			}
			flipped = anchor
			flipped.AlignBottom = true
		}
		pendingMenu.node, pendingMenu.anchor, pendingMenu.flipped = node, anchor, flipped
	}

	openNodeMenu := func(node *collections.CollectionNode, all []*collections.CollectionNode, atPointer bool, pos image.Point) {
		if *host.RenamingNode != nil && *host.RenamingNode != node {
			commitRename(*host.RenamingNode)
		}
		for _, n := range all {
			n.MenuOpen = false
		}
		node.MenuOpen = true
		node.SubMenu.Reset()
		node.CtxMenu.AtPointer = atPointer
		node.CtxMenu.Pos = pos
	}

	pollNodeCtxMenu := func(gtx layout.Context, node *collections.CollectionNode, all []*collections.CollectionNode) bool {
		pos, ok := pollCtxPress(gtx, &node.CtxMenu)
		if ok {
			openNodeMenu(node, all, true, pos)
		}
		return ok
	}

	colsBody := func(gtx layout.Context) layout.Dimensions {

		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		pointer.CursorDefault.Add(gtx.Ops)
		host.ColsBodyHover.Add(gtx.Ops)

		anyColMenuOpen := false
		for _, n := range *host.VisibleCols {
			if n.MenuOpen {
				anyColMenuOpen = true
				break
			}
		}
		blockHovered := host.ColsBodyHover.Update(gtx.Source) || anyColMenuOpen ||
			host.ColList.Scrollbar.Dragging() || host.ColList.Scrollbar.IndicatorHovered() || host.ColList.Scrollbar.TrackHovered()
		fade := host.ColsBodyFade.Update(gtx, blockHovered, 100*time.Millisecond)

		if len(*host.Collections) == 0 {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(host.Theme, unit.Sp(12), "No collections loaded")
				lbl.Color = theme.FgMuted
				lbl.Alignment = text.Middle
				return lbl.Layout(gtx)
			})
		}

		var updateCols bool
		flowsMode := host.SidebarSection != nil && *host.SidebarSection == "flows"

		nodeClickFn := func(n *collections.CollectionNode, inTextZone bool) {
			if *host.RenamingNode != nil && *host.RenamingNode != n {
				commitRename(*host.RenamingNode)
			}
			if n.IsRenaming {
				return
			}
			if flowsMode {
				isDouble := !n.LastClickAt.IsZero() && gtx.Now.Sub(n.LastClickAt) < 300*time.Millisecond
				if isDouble {
					n.LastClickAt = time.Time{}
					if host.SwitchSection != nil {
						host.SwitchSection("requests")
					}
					if n.IsFolder {
						if !n.Expanded {
							n.Expanded = true
							updateCols = true
						}
					} else if n.Request != nil {
						host.OpenRequestInTab(n)
					}
					return
				}
				n.LastClickAt = gtx.Now
				if n.IsFolder {
					n.Expanded = !n.Expanded
					updateCols = true
				}
				return
			}
			if inTextZone && !n.LastClickAt.IsZero() && gtx.Now.Sub(n.LastClickAt) < 300*time.Millisecond {
				n.IsRenaming = true
				n.NameEditor.SetText(n.Name)
				*host.RenamingNode = n
				n.LastClickAt = time.Time{}
				return
			}
			if inTextZone {
				n.LastClickAt = gtx.Now
			} else {
				n.LastClickAt = time.Time{}
			}
			if n.IsFolder {
				n.Expanded = !n.Expanded
				updateCols = true
			} else if n.Request != nil && !flowsMode {
				host.OpenRequestInTab(n)
			}
		}

		measureLabelWidth := func(gtx layout.Context, th *material.Theme, s string, bold bool, sz unit.Sp) int {
			if s == "" {
				return 0
			}
			g := gtx
			g.Constraints.Min.X = 0
			g.Constraints.Max.X = 1 << 24
			mm := op.Record(gtx.Ops)
			lbl := material.Label(th, sz, s)
			lbl.Alignment = text.Start
			if bold {
				lbl.Font.Weight = font.Bold
			}
			d := lbl.Layout(g)
			mm.Stop()
			return d.Size.X
		}

		isTextHit := func(n *collections.CollectionNode, x float32) bool {
			if n.NameWidthPx <= 0 {
				return false
			}
			rightPad := float32(gtx.Dp(unit.Dp(6)))
			return x >= float32(n.NameLeftPx) && x <= float32(n.NameLeftPx+n.NameWidthPx)+rightPad
		}

		colMethodW := methodColumnWidths(gtx, host, func(method string) int {
			return measureLabelWidth(gtx, host.Theme, method, false, unit.Sp(10))
		})

		renameFieldSized := func(gtx layout.Context, th *material.Theme, ed *widget.Editor, bold bool, sz unit.Sp) layout.Dimensions {
			txt := ed.Text()
			if txt == "" {
				txt = " "
			}
			measuredW := measureLabelWidth(gtx, th, txt, bold, sz)

			sidePad := gtx.Dp(unit.Dp(4))
			caretRoom := gtx.Dp(unit.Dp(8))
			desiredW := measuredW + 2*sidePad + caretRoom
			minW := gtx.Dp(unit.Dp(80))
			if desiredW < minW {
				desiredW = minW
			}
			if desiredW > gtx.Constraints.Max.X {
				desiredW = gtx.Constraints.Max.X
			}

			inGtx := gtx
			inGtx.Constraints.Min.X = desiredW
			inGtx.Constraints.Max.X = desiredW

			return widgets.InlineRenameFieldPadded(inGtx, th, ed, unit.Dp(2))
		}

		preDragSlop := float32(gtx.Dp(unit.Dp(4)))
		if dragged := *host.DraggedNode; dragged != nil {
			for {
				e, ok := dragged.Drag.Update(gtx.Metric, gtx.Source, gesture.Both)
				if !ok {
					break
				}
				switch e.Kind {
				case pointer.Press:
					*host.DraggedNode = dragged
					*host.DragNodeOriginY = e.Position.Y
					*host.DragNodeCurrentY = e.Position.Y
					*host.DragNodeOriginX = e.Position.X
					*host.DragNodeCurrentX = e.Position.X
					*host.DragNodeActive = false
					if host.DragNodeWinOrig != nil {
						*host.DragNodeWinOrig = widgets.GlobalPointerPos.Sub(e.Position)
						*host.DragNodeWinPos = widgets.GlobalPointerPos
					}
				case pointer.Drag:
					if *host.DraggedNode != dragged {
						continue
					}
					*host.DragNodeCurrentY = e.Position.Y
					*host.DragNodeCurrentX = e.Position.X
					if host.DragNodeWinOrig != nil {
						*host.DragNodeWinPos = host.DragNodeWinOrig.Add(e.Position)
					}
					dy := *host.DragNodeCurrentY - *host.DragNodeOriginY
					if dy < 0 {
						dy = -dy
					}
					dx := *host.DragNodeCurrentX - *host.DragNodeOriginX
					if dx < 0 {
						dx = -dx
					}
					if !*host.DragNodeActive && (dy > preDragSlop || dx > preDragSlop) {
						*host.DragNodeActive = true
						*host.DragNodeOriginY = *host.DragNodeCurrentY
						*host.DragNodeOriginX = *host.DragNodeCurrentX
					}
				case pointer.Release:
					if *host.DraggedNode == dragged {
						if *host.DragNodeActive {
							*host.DragNodeCurrentY = e.Position.Y
							*host.DragNodeCurrentX = e.Position.X
							if host.DragNodeWinOrig != nil {
								*host.DragNodeWinPos = host.DragNodeWinOrig.Add(e.Position)
							}
							if (host.DropNodeExternal == nil || !host.DropNodeExternal(dragged)) && !flowsMode {
								commitNodeDrop(host, dragged, gtx.Metric)
							}
							updateCols = true
						} else {
							nodeClickFn(dragged, isTextHit(dragged, e.Position.X))
						}
						*host.DraggedNode = nil
						*host.DragNodeActive = false
					}
				case pointer.Cancel:
					if *host.DraggedNode == dragged {
						*host.DraggedNode = nil
						*host.DragNodeActive = false
					}
				}
			}
		}

		var draggingNode bool
		draggedNodeVisibleIdx := -1
		if *host.DraggedNode != nil && *host.DragNodeActive {
			for i, n := range *host.VisibleCols {
				if n == *host.DraggedNode {
					draggedNodeVisibleIdx = i
					break
				}
			}
			if draggedNodeVisibleIdx >= 0 {
				draggingNode = true
			}
		}

		colsSnapshot := *host.VisibleCols

		revealRow := func(idx int, node *collections.CollectionNode, y int, laidOut bool) {
			rowH := stickyBandRowH(host.ColList)
			if rowH <= 0 {
				if rowH = *host.ColRowH; rowH <= 0 {
					rowH = gtx.Dp(unit.Dp(24))
				}
			}
			slots := node.Depth
			if maxRows := stickyMaxRows(gtx, host); maxRows >= 1 && slots > maxRows {
				slots = maxRows
			}
			dock := slots * rowH
			viewH := gtx.Constraints.Max.Y
			pos := &host.ColList.Position
			above := idx < pos.First || (laidOut && y < dock)
			below := !above && (!laidOut || y+rowH > viewH)
			switch {
			case above:
				pos.First = idx
				pos.Offset = -dock
				pos.BeforeEnd = true
			case below:
				pos.First = idx
				pos.Offset = -max(dock, viewH-2*rowH)
				pos.BeforeEnd = true
			}
		}
		revealNewNode := false

		pollNodeMenu := func(gtx layout.Context, node *collections.CollectionNode) {
			if !node.MenuOpen {
				return
			}
			for node.AddReqBtn.Clicked(gtx) {
				commitRename(*host.RenamingNode)
				newNode := &collections.CollectionNode{
					Name:            "New Request",
					Request:         &model.ParsedRequest{Method: "GET"},
					Depth:           node.Depth + 1,
					Parent:          node,
					Collection:      node.Collection,
					IsRenaming:      true,
					OpenAfterRename: true,
				}
				newNode.NameEditor.SingleLine = true
				newNode.NameEditor.Submit = true
				newNode.NameEditor.SetText("New Request")
				newNode.NameEditor.SetCaret(0, len([]rune(newNode.Name)))
				node.Children = append(node.Children, newNode)
				node.Expanded = true
				node.MenuOpen = false
				*host.RenamingNode = newNode
				updateCols = true
				revealNewNode = true
				host.MarkCollectionDirty(node.Collection)
			}

			for node.AddFldBtn.Clicked(gtx) {
				commitRename(*host.RenamingNode)
				newNode := &collections.CollectionNode{
					Name:       "New Folder",
					IsFolder:   true,
					Depth:      node.Depth + 1,
					Parent:     node,
					Collection: node.Collection,
					IsRenaming: true,
				}
				newNode.NameEditor.SingleLine = true
				newNode.NameEditor.Submit = true
				newNode.NameEditor.SetText("New Folder")
				newNode.NameEditor.SetCaret(0, len([]rune(newNode.Name)))
				node.Children = append(node.Children, newNode)
				node.Expanded = true
				node.MenuOpen = false
				*host.RenamingNode = newNode
				updateCols = true
				revealNewNode = true
				host.MarkCollectionDirty(node.Collection)
			}

			for node.EditBtn.Clicked(gtx) {
				commitRename(*host.RenamingNode)
				node.IsRenaming = true
				node.NameEditor.SetText(node.Name)
				node.MenuOpen = false
				*host.RenamingNode = node
				if idx := slices.Index(colsSnapshot, node); idx >= 0 {
					y, laidOut := (*host.ColRowYs)[idx]
					if laidOut || idx < host.ColList.Position.First {
						revealRow(idx, node, y, laidOut)
					}
				}
			}

			for node.DupBtn.Clicked(gtx) {
				commitRename(*host.RenamingNode)
				if node.Parent != nil {
					dup := collections.CloneNode(node, node.Parent)
					recalcDepth(dup, node.Depth)
					at := siblingIndex(node) + 1
					if at <= 0 || at > len(node.Parent.Children) {
						at = len(node.Parent.Children)
					}
					sibs := node.Parent.Children
					node.Parent.Children = append(sibs[:at:at], append([]*collections.CollectionNode{dup}, sibs[at:]...)...)
					dup.IsRenaming = true
					dup.NameEditor.SetText(dup.Name)
					dup.NameEditor.SetCaret(0, len([]rune(dup.Name)))
					*host.RenamingNode = dup
					host.MarkCollectionDirty(node.Collection)
				} else {
					newCol := &collections.ParsedCollection{
						ID:         persist.NewRandomID(),
						Name:       node.Name + " Copy",
						InfoExtras: cloneRawExtras(node.Collection.InfoExtras, "_postman_id"),
						TopExtras:  cloneRawExtras(node.Collection.TopExtras),
					}
					dupRoot := collections.CloneNode(node, nil)
					dupRoot.Collection = newCol
					newCol.Root = dupRoot
					collections.AssignParents(dupRoot, nil, newCol)
					recalcDepth(dupRoot, 0)
					at := len(*host.Collections)
					for i, c := range *host.Collections {
						if c != nil && c.Data == node.Collection {
							at = i + 1
							break
						}
					}
					cols := *host.Collections
					*host.Collections = append(cols[:at:at], append([]*collections.CollectionUI{{Data: newCol}}, cols[at:]...)...)
					dupRoot.IsRenaming = true
					dupRoot.NameEditor.SetText(dupRoot.Name)
					dupRoot.NameEditor.SetCaret(0, len([]rune(dupRoot.Name)))
					*host.RenamingNode = dupRoot
					host.MarkCollectionDirty(newCol)
					host.SaveState()
				}
				node.MenuOpen = false
				updateCols = true
				revealNewNode = true
			}

			for i := range node.ExportVerBtn {
				for node.ExportVerBtn[i].Clicked(gtx) {
					exportCollection(host, node.Collection, collections.PostmanVersions[i])
					node.MenuOpen = false
				}
			}

			for node.SepBtn.Clicked(gtx) {
				commitRename(*host.RenamingNode)
				node.MenuOpen = false
				addCollectionSeparator(host, node.Collection)
				updateCols = true
			}

			for node.DelBtn.Clicked(gtx) {
				node.MenuOpen = false
				title, detail, ask := nodeDeletePrompt(node)
				node := node
				do := func() { deleteNode(host, node) }
				if ask {
					confirmDelete(host, title, detail, do)
				} else {
					do()
				}
				updateCols = true
			}
		}
		for _, n := range colsSnapshot {
			pollNodeMenu(gtx, n)
		}

		scrollBarWheel(gtx, host.ColBarScroll, host.ColList)

		for _, n := range colsSnapshot {
			n.RowHovered = false
			n.MenuHovered = false
		}
		if host.ColsBodyHover.Hovered() {
			pos := host.ColsBodyHover.Pos()
			colsScrollable := host.ColList.Position.First > 0 || host.ColList.Position.OffsetLast < 0
			overScrollbar := colsScrollable && scrollbarZoneHovered(gtx, pos.X, gtx.Constraints.Max.X)
			if !overScrollbar && !inStickyBand(host.ColList, pos.X, pos.Y) {
				y := float32(-host.ColList.Position.Offset)
				for idx := host.ColList.Position.First; idx >= 0 && idx < len(colsSnapshot); idx++ {
					h := colsSnapshot[idx].RowHeightPx
					if h <= 0 {
						if h = *host.ColRowH; h <= 0 {
							h = gtx.Dp(unit.Dp(24))
						}
					}
					if pos.Y < y+float32(h) {
						if pos.Y >= y {
							n := colsSnapshot[idx]
							n.RowHovered = true
							n.MenuHovered = menuZoneHovered(gtx, pos.X, gtx.Constraints.Max.X)
						}
						break
					}
					y += float32(h)
				}
			}
		}

		listMenuNode = nil
		listFirst := host.ColList.Position.First
		trackY := -host.ColList.Position.Offset
		// Only laid-out rows write here, so the map is reused rather than
		// sized to the whole tree every frame: a large collection allocated
		// hundreds of kilobytes per redraw for entries it never filled.
		if *host.ColRowYs == nil {
			*host.ColRowYs = make(map[int]int, 64)
		} else {
			clear(*host.ColRowYs)
		}
		*host.ColAfterLastY = trackY

		dim := host.ColList.List.Layout(gtx, len(colsSnapshot), func(gtx layout.Context, i int) layout.Dimensions {
			node := colsSnapshot[i]

			nodeClick := func(x float32) {
				nodeClickFn(node, isTextHit(node, x))
			}

			dragSlop := float32(gtx.Dp(unit.Dp(4)))
			for {
				e, ok := node.Drag.Update(gtx.Metric, gtx.Source, gesture.Both)
				if !ok {
					break
				}
				switch e.Kind {
				case pointer.Press:
					*host.DraggedNode = node
					*host.DragNodeOriginY = e.Position.Y
					*host.DragNodeCurrentY = e.Position.Y
					*host.DragNodeOriginX = e.Position.X
					*host.DragNodeCurrentX = e.Position.X
					*host.DragNodeActive = false
					if host.DragNodeWinOrig != nil {
						*host.DragNodeWinOrig = widgets.GlobalPointerPos.Sub(e.Position)
						*host.DragNodeWinPos = widgets.GlobalPointerPos
					}
				case pointer.Drag:
					if *host.DraggedNode == node {
						*host.DragNodeCurrentY = e.Position.Y
						*host.DragNodeCurrentX = e.Position.X
						if host.DragNodeWinOrig != nil {
							*host.DragNodeWinPos = host.DragNodeWinOrig.Add(e.Position)
						}
						dy := *host.DragNodeCurrentY - *host.DragNodeOriginY
						if dy < 0 {
							dy = -dy
						}
						dx := *host.DragNodeCurrentX - *host.DragNodeOriginX
						if dx < 0 {
							dx = -dx
						}
						if !*host.DragNodeActive && (dy > dragSlop || dx > dragSlop) {
							*host.DragNodeActive = true
							*host.DragNodeOriginY = *host.DragNodeCurrentY
							*host.DragNodeOriginX = *host.DragNodeCurrentX
						}
					}
				case pointer.Release:
					if *host.DraggedNode == node {
						if *host.DragNodeActive {
							if host.DragNodeWinOrig != nil {
								*host.DragNodeWinPos = host.DragNodeWinOrig.Add(e.Position)
							}
							if (host.DropNodeExternal == nil || !host.DropNodeExternal(node)) && !flowsMode {
								commitNodeDrop(host, node, gtx.Metric)
							}
							updateCols = true
						} else {
							nodeClick(e.Position.X)
						}
					}
					*host.DraggedNode = nil
					*host.DragNodeActive = false
				case pointer.Cancel:
					*host.DraggedNode = nil
					*host.DragNodeActive = false
				}
			}

			if node.IsRenaming {
				widgets.HandleEditorShortcuts(gtx, &node.NameEditor)
				for {
					ev, ok := node.NameEditor.Update(gtx)
					if !ok {
						break
					}
					if _, ok := ev.(widget.SubmitEvent); ok {
						commitRename(node)
					}
				}

				for {
					ev, ok := gtx.Event(
						key.Filter{Focus: &node.NameEditor, Name: "S", Required: key.ModShortcut},
						key.Filter{Focus: &node.NameEditor, Name: key.NameEscape},
					)
					if !ok {
						break
					}
					if e, ok := ev.(key.Event); ok && e.State == key.Press {
						if e.Name == key.NameEscape {
							node.IsRenaming = false
							node.RenamingFocused = false
							if *host.RenamingNode == node {
								*host.RenamingNode = nil
							}
						} else {
							commitRename(node)
						}
					}
				}
			}

			if node.IsRenaming {
				*host.RenamingNode = node
				if gtx.Focused(&node.NameEditor) {
					node.RenamingFocused = true
				} else if node.RenamingFocused {
					commitRename(node)
				} else {
					gtx.Execute(key.FocusCmd{Tag: &node.NameEditor})
				}
			}

			for node.MenuBtn.Clicked(gtx) {
				if node.MenuOpen {
					node.MenuOpen = false
				} else {
					openNodeMenu(node, *host.VisibleCols, false, image.Point{})
				}
				updateCols = true
			}
			if pollNodeCtxMenu(gtx, node, *host.VisibleCols) {
				updateCols = true
			}

			isPlaceholder := draggingNode && node == *host.DraggedNode

			rowDim := layoutRowWithCtx(gtx, &node.CtxMenu, !isPlaceholder, !node.IsSeparator && !node.IsRenaming, func(gtx layout.Context) layout.Dimensions {
				isActiveNode := false
				if !flowsMode && len((*host.Tabs)) > 0 && *host.ActiveIdx >= 0 && *host.ActiveIdx < len((*host.Tabs)) {
					isActiveNode = (*host.Tabs)[*host.ActiveIdx].LinkedNode == node
				}

				nodeHovered := node.RowHovered
				return layout.Stack{}.Layout(gtx,
					layout.Expanded(func(gtx layout.Context) layout.Dimensions {
						size := gtx.Constraints.Min
						surf := rowSurface(size, colsCut)
						if isPlaceholder {
							paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: surf}.Op())
						} else {
							if bg, ok := rowFill(isActiveNode, nodeHovered, node.MenuOpen); ok {
								paint.FillShape(gtx.Ops, bg, clip.Rect{Max: surf}.Op())
							}
							if node.Depth > 0 && fade > 0 {
								indent := gtx.Dp(unit.Dp(12))
								guideW := max(1, gtx.Dp(unit.Dp(1)))
								off := gtx.Dp(unit.Dp(7))
								gc := theme.BorderSubtle
								if nodeHovered || isActiveNode {
									gc = theme.FgDisabled
								}
								gc.A = uint8(float32(gc.A) * fade)
								for d := 0; d < node.Depth; d++ {
									x := d*indent + off
									if x+guideW > size.X {
										break
									}
									paint.FillShape(gtx.Ops, gc, clip.Rect{Min: image.Pt(x, 0), Max: image.Pt(x+guideW, size.Y)}.Op())
								}
							}
							if node.MenuOpen {
								paintMenuOutline(gtx, surf)
							}
							defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
							node.Drag.Add(gtx.Ops)
						}
						return layout.Dimensions{Size: size}
					}),
					layout.Stacked(func(gtx layout.Context) layout.Dimensions {
						contentMacro := op.Record(gtx.Ops)
						contentDim := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								leftDp := float32(node.Depth * 12)
								if !node.IsFolder && node.Request != nil {
									leftDp += 8
								}
								if node.IsSeparator {
									leftDp += 8
								}
								contentDimInner := layout.Inset{
									Top: unit.Dp(4), Bottom: unit.Dp(4),
									Left:  unit.Dp(leftDp),
									Right: unit.Dp(4),
								}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									methodColW := 0
									if node.IsFolder {
										node.NameLeftPx = gtx.Dp(unit.Dp(float32(node.Depth*12 + 18)))
										node.NameWidthPx = measureLabelWidth(gtx, host.Theme, node.Name, node.Depth == 0, unit.Sp(12))
									} else if node.Request != nil {
										if col := colMethodW[node.Collection]; col != nil {
											methodColW = col.width
											if !col.set[abbrevMethod(node.Request.Method)] && !col.stale {
												col.stale = true
												host.Window.Invalidate()
											}
										}
										if methodColW <= 0 {
											methodColW = measureLabelWidth(gtx, host.Theme, abbrevMethod(node.Request.Method), false, unit.Sp(10))
										}
										node.NameLeftPx = gtx.Dp(unit.Dp(leftDp)) + methodColW + gtx.Dp(unit.Dp(6))
										node.NameWidthPx = measureLabelWidth(gtx, host.Theme, node.Name, false, unit.Sp(12))
									}
									children := make([]layout.FlexChild, 0, 3)
									if node.IsFolder {
										children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											ic := widgets.IconChevronR
											if node.Expanded {
												ic = widgets.IconChevronD
											}
											size := gtx.Dp(unit.Dp(14))
											gtx.Constraints.Min = image.Pt(size, size)
											gtx.Constraints.Max = gtx.Constraints.Min
											return ic.Layout(gtx, theme.FgMuted)
										}))
										children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
										children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											nameLabel := func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(host.Theme, unit.Sp(12), node.Name)
												lbl.Alignment = text.Start
												lbl.MaxLines = 2
												lbl.Truncator = "…"
												lbl.LineHeightScale = 1.0
												if node.Depth == 0 {
													lbl.Font.Weight = font.Bold
												}
												return layout.W.Layout(gtx, lbl.Layout)
											}
											if node.IsRenaming {
												return renameOverLabel(gtx, nameLabel, func(gtx layout.Context) layout.Dimensions {
													return renameFieldSized(gtx, host.Theme, &node.NameEditor, node.Depth == 0, unit.Sp(12))
												})
											}
											return nameLabel(gtx)
										}))
									} else if node.Request != nil {
										children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(host.Theme, unit.Sp(10), abbrevMethod(node.Request.Method))
											lbl.Color = theme.MethodColor(node.Request.Method)
											lbl.Alignment = text.Start
											lbl.MaxLines = 1
											lbl.LineHeightScale = 1.0
											gtx.Constraints.Min.X = methodColW
											gtx.Constraints.Max.X = methodColW
											return lbl.Layout(gtx)
										}))
										children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
										children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											nameLabel := func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(host.Theme, unit.Sp(12), node.Name)
												lbl.Alignment = text.Start
												lbl.MaxLines = 2
												lbl.Truncator = "…"
												lbl.LineHeightScale = 1.0
												return layout.W.Layout(gtx, lbl.Layout)
											}
											if node.IsRenaming {
												return renameOverLabel(gtx, nameLabel, func(gtx layout.Context) layout.Dimensions {
													return renameFieldSized(gtx, host.Theme, &node.NameEditor, false, unit.Sp(12))
												})
											}
											return nameLabel(gtx)
										}))
									} else if node.IsSeparator {
										children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(host.Theme, unit.Sp(12), "")
											lbl.MaxLines = 1
											lbl.LineHeightScale = 1.0
											return separatorContent(gtx, lbl)
										}))
									}
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
								})
								node.ContentHeightPx = contentDimInner.Size.Y
								return contentDimInner
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								iconCol := theme.FgMuted
								if node.MenuHovered {
									iconCol = host.Theme.Fg
								}
								dims := rowIconBtn(gtx, &node.MenuBtn, node.MenuHovered, node.ContentHeightPx, fade, rowIcon(widgets.IconMore, fadeAlpha(iconCol, fade)))
								node.MenuBtnWidth = dims.Size.X
								return dims
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
						)
						contentCall := contentMacro.Stop()
						if !isPlaceholder {
							contentCall.Add(gtx.Ops)
						}
						return contentDim
					}),
				)
			})
			if i == 0 && rowDim.Size.Y > 0 {
				*host.ColRowH = rowDim.Size.Y
			}
			if rowDim.Size.Y > 0 {
				node.RowHeightPx = rowDim.Size.Y
			}
			if i >= listFirst {
				if node.MenuOpen {
					listMenuNode, listMenuY, listMenuH = node, trackY, rowDim.Size.Y
				}
				(*host.ColRowYs)[i] = trackY
				trackY += rowDim.Size.Y
				*host.ColAfterLastY = trackY
			}
			return rowDim
		})

		rowYAt := func(idx int) int {
			if y, ok := (*host.ColRowYs)[idx]; ok {
				return y
			}
			if idx >= len(colsSnapshot) {
				return *host.ColAfterLastY
			}
			if firstY, ok := (*host.ColRowYs)[listFirst]; ok {
				return firstY + (idx-listFirst)**host.ColRowH
			}
			return idx * *host.ColRowH
		}
		overlayTop := *host.StickyBandH

		if draggingNode && *host.ColRowH > 0 && draggedNodeVisibleIdx >= 0 && *host.DraggedNode != nil {
			rowW := dim.Size.X
			if rowW <= 0 {
				rowW = gtx.Constraints.Max.X
			}
			srcOverlayY := rowYAt(draggedNodeVisibleIdx)
			draggedRowH := *host.ColRowH
			if draggedNodeVisibleIdx+1 < len(colsSnapshot) {
				if nextY, ok := (*host.ColRowYs)[draggedNodeVisibleIdx+1]; ok {
					if h := nextY - srcOverlayY; h > 0 {
						draggedRowH = h
					}
				}
			} else if h := *host.ColAfterLastY - srcOverlayY; h > 0 && draggedNodeVisibleIdx >= listFirst {
				draggedRowH = h
			}
			hitMacro := op.Record(gtx.Ops)
			hitOff := op.Offset(image.Pt(0, srcOverlayY)).Push(gtx.Ops)
			hitClip := clip.Rect{Max: image.Pt(rowW, draggedRowH)}.Push(gtx.Ops)
			(*host.DraggedNode).Drag.Add(gtx.Ops)
			hitClip.Pop()
			hitOff.Pop()
			op.Defer(gtx.Ops, hitMacro.Stop())

			ghostY := srcOverlayY + int(*host.DragNodeCurrentY-*host.DragNodeOriginY)
			if maxGhost := dim.Size.Y - draggedRowH; maxGhost > 0 && ghostY > maxGhost {
				ghostY = maxGhost
			}
			if ghostY < overlayTop {
				ghostY = overlayTop
			}
			ghostMacro := op.Record(gtx.Ops)
			ghostOff := op.Offset(image.Pt(0, ghostY)).Push(gtx.Ops)
			ghostGtx := gtx
			ghostGtx.Constraints.Min = image.Pt(rowW, 0)
			ghostGtx.Constraints.Max = image.Pt(rowW, draggedRowH)
			renderNodeGhost(ghostGtx, host.Theme, *host.DraggedNode)
			ghostOff.Pop()
			op.Defer(gtx.Ops, ghostMacro.Stop())
			debugOverlay("node-ghost", image.Rect(0, ghostY, rowW, ghostY+draggedRowH))

			if drop, ok := dragNodeDrop(host, gtx.Metric); ok && !flowsMode {
				if drop.intoNode != nil {
					targetIdx := -1
					for i, n := range colsSnapshot {
						if n == drop.intoNode {
							targetIdx = i
							break
						}
					}
					if targetIdx >= 0 {
						hY := rowYAt(targetIdx)
						hH := *host.ColRowH
						if targetIdx+1 < len(colsSnapshot) {
							if nextY, ok := (*host.ColRowYs)[targetIdx+1]; ok {
								if h := nextY - hY; h > 0 {
									hH = h
								}
							}
						} else if h := *host.ColAfterLastY - hY; h > 0 {
							hH = h
						}
						if cut := overlayTop - hY; cut > 0 {
							hY += cut
							hH -= cut
						}
						if hH > 0 {
							hMacro := op.Record(gtx.Ops)
							hOff := op.Offset(image.Pt(0, hY)).Push(gtx.Ops)
							paint.FillShape(gtx.Ops, theme.AccentDim, clip.Rect{Max: image.Pt(rowW, hH)}.Op())
							hOff.Pop()
							op.Defer(gtx.Ops, hMacro.Stop())
							debugOverlay("node-drop", image.Rect(0, hY, rowW, hY+hH))
						}
					}
				} else {
					dropY := rowYAt(drop.lineIdx)
					lineH := gtx.Dp(unit.Dp(2))
					if lineH < 1 {
						lineH = 1
					}
					lineTop := dropY - lineH/2
					if maxLine := dim.Size.Y - lineH; maxLine > 0 && lineTop > maxLine {
						lineTop = maxLine
					}
					if lineTop < overlayTop {
						lineTop = overlayTop
					}
					lineLeft := gtx.Dp(unit.Dp(float32(drop.lineDepth * 12)))
					if lineLeft >= rowW {
						lineLeft = 0
					}
					lineMacro := op.Record(gtx.Ops)
					lineOff := op.Offset(image.Pt(lineLeft, lineTop)).Push(gtx.Ops)
					paint.FillShape(gtx.Ops, theme.Accent, clip.Rect{Max: image.Pt(rowW-lineLeft, lineH)}.Op())
					lineOff.Pop()
					op.Defer(gtx.Ops, lineMacro.Stop())
					debugOverlay("node-line", image.Rect(lineLeft, lineTop, rowW, lineTop+lineH))
				}
			}
		}

		if updateCols {
			host.UpdateVisibleCols()
			host.Window.Invalidate()
		}
		if rn := *host.RenamingNode; revealNewNode && rn != nil {
			if idx := slices.Index(*host.VisibleCols, rn); idx > 0 {
				prev := (*host.VisibleCols)[idx-1]
				prevY, laidOut := (*host.ColRowYs)[idx-1]
				if slices.Index(colsSnapshot, prev) != idx-1 {
					laidOut = false
				}
				revealRow(idx, rn, prevY+prev.RowHeightPx, laidOut)
			}
		}

		return dim
	}

	stickySolidH := 0
	stickyHeaders := func(gtx layout.Context) layout.Dimensions {
		host.StickyRows = host.StickyRows[:0]
		bandLines = bandLines[:0]
		*host.StickyBandH = 0
		stickySolidH = 0
		resetStickyBand(host.ColList)

		snap := *host.VisibleCols
		first := host.ColList.Position.First
		if first < 0 || first >= len(snap) {
			return layout.Dimensions{}
		}
		if first == 0 && host.ColList.Position.Offset <= 0 {
			return layout.Dimensions{}
		}
		ancestorsOf := func(n *collections.CollectionNode) []*collections.CollectionNode {
			var a []*collections.CollectionNode
			for p := n.Parent; p != nil; p = p.Parent {
				a = append(a, p)
			}
			for i, j := 0, len(a)-1; i < j; i, j = i+1, j-1 {
				a[i], a[j] = a[j], a[i]
			}
			return a
		}

		w := gtx.Constraints.Max.X
		indent := gtx.Dp(unit.Dp(12))
		guideW := max(1, gtx.Dp(unit.Dp(1)))
		goff := gtx.Dp(unit.Dp(7))
		fade := host.ColsBodyFade.Value()

		renderRow := func(gtx layout.Context, node *collections.CollectionNode, interactive, hovered, menuHovered bool, minH int) layout.Dimensions {
			gtx.Constraints.Min.X = w
			gtx.Constraints.Max.X = w
			body := func(gtx layout.Context) layout.Dimensions {
				return layout.Stack{}.Layout(gtx,
					layout.Expanded(func(gtx layout.Context) layout.Dimensions {
						size := gtx.Constraints.Min
						if size.Y < minH {
							size.Y = minH
						}
						bg := theme.BgDark
						switch {
						case hovered:
							bg = theme.BgHover
						case interactive && node.MenuOpen:
							bg = menuRowBg(theme.BgDark)
						}
						surf := rowSurface(size, colsCut)
						paint.FillShape(gtx.Ops, bg, clip.Rect{Max: surf}.Op())
						if node.Depth > 0 && fade > 0 {
							gc := theme.BorderSubtle
							gc.A = uint8(float32(gc.A) * fade)
							for dd := 0; dd < node.Depth; dd++ {
								x := dd*indent + goff
								if x+guideW > size.X {
									break
								}
								paint.FillShape(gtx.Ops, gc, clip.Rect{Min: image.Pt(x, 0), Max: image.Pt(x+guideW, size.Y)}.Op())
							}
						}
						if interactive && node.MenuOpen {
							paintMenuOutline(gtx, surf)
						}
						if interactive {
							node.StickyClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								pointer.CursorPointer.Add(gtx.Ops)
								return layout.Dimensions{Size: size}
							})
						}
						return layout.Dimensions{Size: size}
					}),
					layout.Stacked(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = w
						leftDp := float32(node.Depth * 12)
						return layout.Inset{Left: unit.Dp(leftDp), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												ic := widgets.IconChevronD
												if !node.Expanded {
													ic = widgets.IconChevronR
												}
												isz := gtx.Dp(unit.Dp(14))
												gtx.Constraints.Min = image.Pt(isz, isz)
												gtx.Constraints.Max = gtx.Constraints.Min
												return ic.Layout(gtx, theme.FgMuted)
											}),
											layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(host.Theme, unit.Sp(12), node.Name)
												lbl.MaxLines = 1
												lbl.Truncator = "…"
												lbl.LineHeightScale = 1.0
												if node.Depth == 0 {
													lbl.Font.Weight = font.Bold
												}
												return lbl.Layout(gtx)
											}),
										)
									})
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									iconCol := theme.FgMuted
									if interactive && menuHovered {
										iconCol = host.Theme.Fg
									} else {
										iconCol = fadeAlpha(iconCol, fade)
									}
									var btn *widget.Clickable
									if interactive {
										btn = &node.StickyMenuBtn
									}
									return rowIconBtn(gtx, btn, interactive && menuHovered, minH, fade, rowIcon(widgets.IconMore, iconCol))
								}),
							)
						})
					}),
				)
			}
			return body(gtx)
		}

		maxRows := stickyMaxRows(gtx, host)

		bandFor := func(i int) []*collections.CollectionNode {
			a := ancestorsOf(snap[i])
			n := snap[i]
			if (n.IsFolder || n.Depth == 0) && n.Expanded &&
				i+1 < len(snap) && snap[i+1].Parent == n {
				a = append(a, n)
			}
			return a
		}
		borderH := max(1, gtx.Dp(unit.Dp(1)))
		mgtx := gtx
		mgtx.Constraints.Min.Y = 0
		mrec := op.Record(gtx.Ops)
		bandRowH := renderRow(mgtx, snap[first], false, false, false, 0).Size.Y
		mrec.Stop()
		if bandRowH <= 0 {
			bandRowH = gtx.Dp(unit.Dp(24))
		}
		lastStickyBand.rowH = bandRowH
		listRowH := func(i int) int {
			if i >= 0 && i < len(snap) {
				if h := snap[i].RowHeightPx; h > 0 {
					return h
				}
			}
			if host.ColRowH != nil && *host.ColRowH > 0 {
				return *host.ColRowH
			}
			return gtx.Dp(unit.Dp(24))
		}
		offset := host.ColList.Position.Offset
		isAncestorOrSelf := func(a, n *collections.CollectionNode) bool {
			for p := n; p != nil; p = p.Parent {
				if p == a {
					return true
				}
			}
			return false
		}

		chain := bandFor(first)
		if len(chain) == 0 {
			return layout.Dimensions{}
		}
		if maxRows >= 1 && len(chain) > maxRows {
			chain = chain[len(chain)-maxRows:]
		}
		m := len(chain)

		screenAt := func(idx int) int {
			y := -offset
			if idx >= first {
				for j := first; j < idx; j++ {
					y += listRowH(j)
				}
			} else {
				for j := idx; j < first; j++ {
					y -= listRowH(j)
				}
			}
			return y
		}
		idxOf := func(n *collections.CollectionNode) int {
			for i := 0; i < len(snap); i++ {
				if snap[i] == n {
					return i
				}
			}
			return -1
		}
		endYAbs := func(c *collections.CollectionNode) (int, bool) {
			i := idxOf(c)
			if i < 0 {
				return 0, false
			}
			for i < len(snap) && isAncestorOrSelf(c, snap[i]) {
				i++
			}
			if i >= len(snap) {
				return screenAt(i), false
			}
			return screenAt(i), true
		}
		place := func(F *collections.CollectionNode, s int) int {
			dock := s * bandRowH
			y := screenAt(idxOf(F))
			if y < dock {
				y = dock
			}
			if e, found := endYAbs(F); found {
				if ceil := e - bandRowH; y > ceil {
					y = ceil
				}
			}
			return y
		}

		host.StickyRows = append(host.StickyRows[:0], chain...)
		if DebugSticky != nil {
			names := make([]string, len(chain))
			for i, a := range chain {
				names[i] = a.Name
			}
			DebugSticky(first, names)
		}

		type bandLine struct {
			node *collections.CollectionNode
			y    int
			h    int
			slot int
		}
		lines := make([]bandLine, 0, m+2)
		for k := 0; k < m; k++ {
			lines = append(lines, bandLine{node: chain[k], y: place(chain[k], k), slot: k})
		}
		inLine := func(n *collections.CollectionNode) bool {
			for _, ln := range lines {
				if ln.node == n {
					return true
				}
			}
			return false
		}
		slotDocked := func(s int) bool {
			for _, ln := range lines {
				if ln.slot == s && ln.y == s*bandRowH {
					return true
				}
			}
			return false
		}
		addIncoming := func(src int) {
			if src <= first || src >= len(snap) {
				return
			}
			next := bandFor(src)
			if maxRows >= 1 && len(next) > maxRows {
				next = next[len(next)-maxRows:]
			}
			for k := 0; k < len(next); k++ {
				if k < m && next[k] == chain[k] {
					continue
				}
				if inLine(next[k]) {
					continue
				}
				rawY := screenAt(idxOf(next[k]))
				if rawY > k*bandRowH+bandRowH {
					continue
				}
				if k > 0 && !slotDocked(k-1) {
					continue
				}
				lines = append(lines, bandLine{node: next[k], y: place(next[k], k), slot: k})
			}
		}
		descendFirstChildChain := func(x int) int {
			for x+1 < len(snap) {
				n := snap[x]
				entered := (n.IsFolder || n.Depth == 0) && n.Expanded
				child := snap[x+1]
				childFolder := (child.IsFolder || child.Depth == 0) && child.Expanded
				if entered && child.Parent == n && childFolder {
					x++
					continue
				}
				break
			}
			return x
		}
		addIncoming(descendFirstChildChain(first + 1))
		for na := first + 1; na < len(snap); na++ {
			if screenAt(na) > (m+1)*bandRowH {
				break
			}
			n := snap[na]
			entered := (n.IsFolder || n.Depth == 0) && n.Expanded &&
				na+1 < len(snap) && snap[na+1].Parent == n
			if !entered {
				continue
			}
			if deep := descendFirstChildChain(na); deep > na {
				addIncoming(deep)
			}
			break
		}
		if m >= 3 {
			deepest := chain[m-1]
			if di := idxOf(deepest); di >= 0 && di != first {
				j := di
				for j < len(snap) && isAncestorOrSelf(deepest, snap[j]) {
					j++
				}
				addIncoming(descendFirstChildChain(j))
			}
		}

		shown := lines[:0]
		for _, ln := range lines {
			if ln.node.IsRenaming {
				if i := idxOf(ln.node); i >= 0 && screenAt(i) >= ln.y {
					continue
				}
			}
			shown = append(shown, ln)
		}
		lines = shown
		if len(lines) == 0 {
			return layout.Dimensions{}
		}

		for k := range lines {
			ln := &lines[k]
			ln.h = bandRowH
			if i := idxOf(ln.node); i >= 0 {
				top := screenAt(i)
				if bottom := top + listRowH(i); top <= ln.y+bandRowH && bottom > ln.y+bandRowH {
					ln.h = bottom - ln.y
				}
			}
		}
		bandBottom := 0
		for _, ln := range lines {
			if b := ln.y + ln.h; b > bandBottom {
				bandBottom = b
			}
		}
		if bandBottom < 0 {
			bandBottom = 0
		}
		solidH := 0
		for s := 0; ; s++ {
			docked := false
			for _, ln := range lines {
				if ln.slot == s && ln.y == s*bandRowH {
					docked = true
					break
				}
			}
			if !docked {
				break
			}
			solidH = (s + 1) * bandRowH
		}
		bandTotalH := bandBottom + borderH

		stickyUpdateCols := false
		collapseSticky := func(n *collections.CollectionNode) {
			n.Expanded = false
			if idx := idxOf(n); idx >= 0 {
				host.ColList.Position.First = idx
				host.ColList.Position.Offset = 0
			}
			n.MenuOpen = false
			stickyUpdateCols = true
		}
		scrollFolderToTop := func(n *collections.CollectionNode, slot int) (int, int) {
			idx := idxOf(n)
			if idx <= 0 {
				return host.ColList.Position.First, host.ColList.Position.Offset
			}
			pinnedH := (slot + 1) * bandRowH
			off := listRowH(idx-1) + listRowH(idx) - pinnedH
			if off < 0 {
				off = 0
			}
			return idx - 1, off
		}
		for _, ln := range lines {
			n := ln.node
			if n.StickyMenuBtn.Clicked(gtx) {
				if n.MenuOpen {
					n.MenuOpen = false
				} else {
					openNodeMenu(n, snap, false, image.Point{})
				}
				host.Window.Invalidate()
			}
			if pollNodeCtxMenu(gtx, n, snap) {
				host.Window.Invalidate()
			}
			if n.StickyClick.Clicked(gtx) {
				chevronZone := false
				if h := n.StickyClick.History(); len(h) > 0 {
					zoneW := gtx.Dp(unit.Dp(float32(n.Depth*12) + 20))
					if int(h[len(h)-1].Position.X) <= zoneW {
						chevronZone = true
					}
				}
				switch {
				case chevronZone || n.Depth == 0:
					collapseSticky(n)
				default:
					tF, tO := scrollFolderToTop(n, ln.slot)
					if host.ColList.Position.First == tF && host.ColList.Position.Offset == tO {
						collapseSticky(n)
					} else {
						host.ColList.Position.First = tF
						host.ColList.Position.Offset = tO
						host.ColList.Position.BeforeEnd = true
						host.Window.Invalidate()
					}
				}
			}
		}

		rg := gtx
		rg.Constraints.Min.Y = 0
		if solidH > 0 {
			paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: image.Pt(w, solidH)}.Op())
		}
		for _, ln := range lines {
			ln.node.StickyHovered = false
		}
		var bandHovNode *collections.CollectionNode
		bandMenuHov := false
		if host.ColsBodyHover.Hovered() {
			bp := host.ColsBodyHover.Pos()
			colsScrollable := host.ColList.Position.First > 0 || host.ColList.Position.OffsetLast < 0
			overScrollbar := colsScrollable && scrollbarZoneHovered(gtx, bp.X, w)
			bestSlot := 1 << 30
			for _, ln := range lines {
				if !overScrollbar && bp.Y >= float32(ln.y) && bp.Y < float32(ln.y+ln.h) && ln.slot < bestSlot {
					bestSlot = ln.slot
					bandHovNode = ln.node
				}
			}
			if bandHovNode != nil {
				bandHovNode.StickyHovered = true
				bandMenuHov = menuZoneHovered(gtx, bp.X, w)
			}
		}
		for s := bandBottom/bandRowH + 1; s >= 0; s-- {
			for _, ln := range lines {
				if ln.slot != s {
					continue
				}
				lineClip := clip.Rect{Min: image.Pt(0, max(0, ln.y)), Max: image.Pt(w, ln.y+ln.h)}.Push(gtx.Ops)
				pointer.CursorPointer.Add(gtx.Ops)
				host.ColsBodyHover.Add(gtx.Ops)
				ro := op.Offset(image.Pt(0, ln.y)).Push(gtx.Ops)
				rowClip := clip.Rect{Max: image.Pt(w, ln.h)}.Push(gtx.Ops)
				if host.StickyScroll != nil {
					host.StickyScroll.Add(gtx.Ops)
				}
				event.Op(gtx.Ops, &ln.node.CtxMenu)
				renderRow(rg, ln.node, true, ln.node == bandHovNode, ln.node == bandHovNode && bandMenuHov, ln.h)
				rowClip.Pop()
				ro.Pop()
				lineClip.Pop()
			}
		}
		for _, ln := range lines {
			bandLines = append(bandLines, bandLineGeom{node: ln.node, y: ln.y, h: ln.h})
			lastStickyBand.rects = append(lastStickyBand.rects, image.Rect(0, max(0, ln.y), w, ln.y+ln.h))
		}
		bo := op.Offset(image.Pt(0, bandBottom)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Max: image.Pt(w, borderH)}.Op())
		bo.Pop()

		if stickyUpdateCols {
			host.UpdateVisibleCols()
			host.Window.Invalidate()
		}

		if host.StickyScroll != nil {
			pos := host.ColList.Position
			const big = 1 << 30
			minD, maxD := -big, big
			if pos.First == 0 {
				if minD = -pos.Offset; minD > 0 {
					minD = 0
				}
			}
			if pos.Count > 0 && pos.First+pos.Count == len(snap) {
				if maxD = -pos.OffsetLast; maxD < 0 {
					maxD = 0
				}
			}
			d := host.StickyScroll.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Vertical,
				pointer.ScrollRange{}, pointer.ScrollRange{Min: minD, Max: maxD})
			if DebugStickyScroll != nil {
				DebugStickyScroll(d, minD, maxD)
			}
			if d != 0 {
				host.ColList.Position.Offset += d
				host.ColList.Position.BeforeEnd = true
				host.Window.Invalidate()
			}
		}

		dims := layout.Dimensions{Size: image.Pt(w, bandTotalH)}
		*host.StickyBandH = bandTotalH
		stickySolidH = solidH
		if DebugBandGeom != nil {
			names := make([]string, len(lines))
			ys := make([]int, len(lines))
			for i, ln := range lines {
				names[i], ys[i] = ln.node.Name, ln.y
			}
			DebugBandGeom(names, ys, bandBottom)
		}

		return dims
	}

	colsArea := func(gtx layout.Context) layout.Dimensions {
		total := gtx.Constraints.Max.Y

		lgtx := gtx
		lgtx.Constraints.Min.Y = 0
		lgtx.Constraints.Max.Y = total
		listMacro := op.Record(gtx.Ops)
		listDim := colsBody(lgtx)
		listCall := listMacro.Stop()

		bgtx := gtx
		bgtx.Constraints.Min.Y = 0
		bandMacro := op.Record(bgtx.Ops)
		bandDim := stickyHeaders(bgtx)
		bandCall := bandMacro.Stop()

		listCall.Add(gtx.Ops)
		bandCall.Add(gtx.Ops)
		layoutSidebarScrollbar(gtx, host, host.ColList, len(*host.VisibleCols), listDim.Size.Y, host.ColsBodyFade.Value(), host.ColBarScroll)

		menuDrawn := false
		for _, bl := range bandLines {
			if bl.node.MenuOpen {
				drawNodeMenu(gtx, bl.node, bl.y, bl.h)
				menuDrawn = true
				break
			}
		}
		if !menuDrawn && listMenuNode != nil && listMenuNode.MenuOpen {
			drawNodeMenu(gtx, listMenuNode, listMenuY, listMenuH)
		}

		if DebugBand != nil {
			DebugBand(0, bandDim.Size.Y)
		}
		if DebugBandSolid != nil {
			DebugBandSolid(stickySolidH)
		}
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, total)}
	}

	envsHeader := func(gtx layout.Context) layout.Dimensions {
		if host.EnvsHeaderClick.Clicked(gtx) {
			*host.EnvsExpanded = !*host.EnvsExpanded
			host.Window.Invalidate()
		}
		for host.ImportEnvBtn.Clicked(gtx) {
			*host.EnvsMenuOpen = false
			go func() {
				data, err := host.ChooseJSONFile()
				if err != nil || data == nil {
					return
				}
				id := persist.NewRandomID()
				env, err := environments.ParseEnvironment(bytes.NewReader(data), id)
				if err == nil && env != nil {
					if werr := persist.AtomicWriteFile(filepath.Join(persist.EnvironmentsDir(), id+".json"), data); werr == nil {
						host.PushEnvLoaded(&environments.EnvironmentUI{Data: env})
					}
				}
			}()
		}
		for host.AddEnvBtn.Clicked(gtx) {
			addNewEnvironment(host)
		}
		for host.EnvsMenuBtn.Clicked(gtx) {
			*host.EnvsMenuOpen = !*host.EnvsMenuOpen
		}
		for host.EnvsAddSepBtn.Clicked(gtx) {
			*host.EnvsMenuOpen = false
			addEnvSeparator(host, nil)
		}

		headerDims := sectionHeaderRow(gtx, host.Theme, host.EnvsHeaderClick, countEnvironments(*host.Environments), "Environments", host.AddEnvBtn, host.EnvsMenuBtn)

		if *host.EnvsMenuOpen {
			headerTop := *host.EnvDividerY + gtx.Dp(unit.Dp(1))
			deferHeaderMenu(gtx, host, host.EnvsMenuOpen, headerDims.Size, headerTop, size.Y, []widgets.MenuItem{
				{Label: "Import", Click: host.ImportEnvBtn, Icon: widgets.IconDownload},
				{Separator: true},
				{Label: "Add separator", Click: host.EnvsAddSepBtn},
			})
		}

		return headerDims
	}

	envsBody := func(gtx layout.Context) layout.Dimensions {

		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		pointer.CursorDefault.Add(gtx.Ops)
		host.EnvsBodyHover.Add(gtx.Ops)

		anyEnvMenuOpen := false
		anyEnvPopupOpen := false
		for _, e := range *host.Environments {
			if e.MenuOpen {
				anyEnvMenuOpen = true
			}
			if envPopupOpen(host, e) {
				anyEnvPopupOpen = true
			}
		}
		if anyEnvMenuOpen {
			*host.PendingEnvClose = nil
		}
		envCut := listGutter(gtx, host.Theme, host.EnvList)
		blockHovered := host.EnvsBodyHover.Update(gtx.Source) || anyEnvMenuOpen || anyEnvPopupOpen ||
			host.EnvList.Scrollbar.Dragging() || host.EnvList.Scrollbar.IndicatorHovered() || host.EnvList.Scrollbar.TrackHovered()
		fade := host.EnvsBodyFade.Update(gtx, blockHovered, 100*time.Millisecond)

		if len((*host.Environments)) == 0 {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(host.Theme, unit.Sp(12), "No environments loaded")
				lbl.Color = theme.FgMuted
				lbl.Alignment = text.Middle
				return lbl.Layout(gtx)
			})
		}

		envClickFn := func(env *environments.EnvironmentUI) {
			if env.IsRenaming || env.IsSeparator {
				return
			}
			if !env.LastClickAt.IsZero() && gtx.Now.Sub(env.LastClickAt) < 300*time.Millisecond {
				env.IsRenaming = true
				env.InlineNameEd.SingleLine = true
				env.InlineNameEd.Submit = true
				env.InlineNameEd.SetText(env.Data.Name)
				env.LastClickAt = time.Time{}
				if *host.ActiveEnvID != env.ActiveBeforeTap {
					*host.ActiveEnvID = env.ActiveBeforeTap
					*host.ActiveEnvDirty = true
					host.SaveState()
				}
				return
			}
			env.LastClickAt = gtx.Now
			env.ActiveBeforeTap = *host.ActiveEnvID
			if *host.ActiveEnvID == env.Data.ID {
				*host.ActiveEnvID = ""
			} else {
				*host.ActiveEnvID = env.Data.ID
			}
			*host.ActiveEnvDirty = true
			host.SaveState()
			host.Window.Invalidate()
		}

		preEnvSlop := float32(gtx.Dp(unit.Dp(4)))
		if dragged := *host.DraggedEnv; dragged != nil {
			for {
				e, ok := dragged.Drag.Update(gtx.Metric, gtx.Source, gesture.Both)
				if !ok {
					break
				}
				switch e.Kind {
				case pointer.Press:
					*host.DraggedEnv = dragged
					*host.DragEnvOriginY = e.Position.Y
					*host.DragEnvCurrentY = e.Position.Y
					*host.DragEnvActive = false
				case pointer.Drag:
					if *host.DraggedEnv != dragged {
						continue
					}
					*host.DragEnvCurrentY = e.Position.Y
					dy := *host.DragEnvCurrentY - *host.DragEnvOriginY
					if dy < 0 {
						dy = -dy
					}
					if !*host.DragEnvActive && dy > preEnvSlop {
						*host.DragEnvActive = true
						*host.DragEnvOriginY = *host.DragEnvCurrentY
					}
				case pointer.Release:
					if *host.DraggedEnv == dragged {
						if *host.DragEnvActive {
							*host.DragEnvCurrentY = e.Position.Y
							commitEnvDrop(host, dragged)
						} else if releasedInside(e.Position, gtx.Constraints.Max.X, *host.EnvRowH) {
							envClickFn(dragged)
						}
						*host.DraggedEnv = nil
						*host.DragEnvActive = false
					}
				case pointer.Cancel:
					if *host.DraggedEnv == dragged {
						*host.DraggedEnv = nil
						*host.DragEnvActive = false
					}
				}
			}
		}

		envSnapshot := (*host.Environments)

		scrollBarWheel(gtx, host.EnvBarScroll, host.EnvList)

		for _, e := range envSnapshot {
			e.RowHovered = false
			e.MenuHovered = false
		}
		if host.EnvsBodyHover.Hovered() {
			rowH := *host.EnvRowH
			if rowH <= 0 {
				rowH = gtx.Dp(unit.Dp(30))
			}
			pos := host.EnvsBodyHover.Pos()
			envsScrollable := host.EnvList.Position.First > 0 || host.EnvList.Position.OffsetLast < 0
			overScrollbar := envsScrollable && scrollbarZoneHovered(gtx, pos.X, gtx.Constraints.Max.X)
			rel := pos.Y + float32(host.EnvList.Position.Offset)
			if !overScrollbar && rel >= 0 {
				if idx := host.EnvList.Position.First + int(rel)/rowH; idx >= 0 && idx < len(envSnapshot) {
					envSnapshot[idx].RowHovered = true
					envSnapshot[idx].MenuHovered = menuZoneHovered(gtx, pos.X, gtx.Constraints.Max.X)
				}
			}
		}

		var draggingEnv bool
		draggedSrcIdx := -1
		if *host.DraggedEnv != nil && *host.DragEnvActive {
			for i, e := range *host.Environments {
				if e == *host.DraggedEnv {
					draggedSrcIdx = i
					break
				}
			}
			if draggedSrcIdx >= 0 {
				draggingEnv = true
			}
		}

		var envToDelete *environments.EnvironmentUI
		dim := host.EnvList.List.Layout(gtx, len(envSnapshot), func(gtx layout.Context, idx int) layout.Dimensions {
			if idx >= len(envSnapshot) {
				return layout.Dimensions{}
			}
			env := envSnapshot[idx]
			isActive := *host.ActiveEnvID == env.Data.ID

			envClick := func() {
				envClickFn(env)
			}

			dragSlop := float32(gtx.Dp(unit.Dp(4)))
			for {
				e, ok := env.Drag.Update(gtx.Metric, gtx.Source, gesture.Both)
				if !ok {
					break
				}
				switch e.Kind {
				case pointer.Press:
					*host.DraggedEnv = env
					*host.DragEnvOriginY = e.Position.Y
					*host.DragEnvCurrentY = e.Position.Y
					*host.DragEnvActive = false
				case pointer.Drag:
					if *host.DraggedEnv == env {
						*host.DragEnvCurrentY = e.Position.Y
						dy := *host.DragEnvCurrentY - *host.DragEnvOriginY
						if dy < 0 {
							dy = -dy
						}
						if !*host.DragEnvActive && dy > dragSlop {
							*host.DragEnvActive = true
							*host.DragEnvOriginY = *host.DragEnvCurrentY
						}
					}
				case pointer.Release:
					if *host.DraggedEnv == env {
						if *host.DragEnvActive {
							commitEnvDrop(host, env)
						} else if releasedInside(e.Position, gtx.Constraints.Max.X, *host.EnvRowH) {
							envClick()
						}
					}
					*host.DraggedEnv = nil
					*host.DragEnvActive = false
				case pointer.Cancel:
					*host.DraggedEnv = nil
					*host.DragEnvActive = false
				}
			}

			isEnvPlaceholder := draggingEnv && env == *host.DraggedEnv

			rowDim := layoutRowWithCtx(gtx, &env.CtxMenu, !isEnvPlaceholder, !env.IsSeparator && !env.IsRenaming, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X

				commitEnvRename := func(e *environments.EnvironmentUI) {
					if !e.IsRenaming {
						return
					}
					name := strings.TrimSpace(e.InlineNameEd.Text())
					if name != "" {
						e.Data.Name = name
						if *host.EditingEnv == e {
							e.NameEditor.SetText(name)
						}
						_ = persist.SaveEnvironment(e.Data)
					}
					e.IsRenaming = false
					e.RenamingFocused = false
				}

				if env.IsRenaming {
					widgets.HandleEditorShortcuts(gtx, &env.InlineNameEd)
					for {
						ev, ok := env.InlineNameEd.Update(gtx)
						if !ok {
							break
						}
						if _, ok := ev.(widget.SubmitEvent); ok {
							commitEnvRename(env)
						}
					}
					for {
						ev, ok := gtx.Event(
							key.Filter{Focus: &env.InlineNameEd, Name: key.NameEscape},
						)
						if !ok {
							break
						}
						if e, ok := ev.(key.Event); ok && e.State == key.Press && e.Name == key.NameEscape {
							env.IsRenaming = false
							env.RenamingFocused = false
						}
					}
					if gtx.Focused(&env.InlineNameEd) {
						env.RenamingFocused = true
					} else if env.RenamingFocused {
						commitEnvRename(env)
					} else {
						gtx.Execute(key.FocusCmd{Tag: &env.InlineNameEd})
					}
				}

				openEnvEditor := func() {
					if *host.EditingEnv != nil && *host.EditingEnv != env {
						host.CommitEditingEnv()
					}
					*host.PendingEnvClose = nil
					*host.EditingEnv = env
					env.InitEditor()
					env.MenuOpen = false
					if host.Settings != nil && host.Settings.SelectEnvOnEdit && *host.ActiveEnvID != env.Data.ID {
						*host.ActiveEnvID = env.Data.ID
						*host.ActiveEnvDirty = true
						host.SaveState()
					}
					host.Window.Invalidate()
				}
				for env.EditBtn.Clicked(gtx) {
					openEnvEditor()
				}
				for env.QuickEditBtn.Clicked(gtx) {
					openEnvEditor()
				}
				for env.DelBtn.Clicked(gtx) {
					envToDelete = env
					env.MenuOpen = false
				}

				envHovered := env.RowHovered
				envPopup := env.MenuOpen || envPopupOpen(host, env)
				bgColor := theme.BgDark
				if isActive {
					bgColor = theme.Bg
				}
				switch {
				case envHovered:
					bgColor = theme.BgHover
				case envPopup:
					bgColor = menuRowBg(bgColor)
				}

				for env.MenuBtn.Clicked(gtx) {
					*host.PendingEnvClose = nil
					if !env.MenuOpen {
						for _, e := range *host.Environments {
							e.MenuOpen = false
						}
					}
					env.MenuOpen = !env.MenuOpen
					env.CtxMenu.AtPointer = false
					if env.MenuOpen {
						env.MenuClickY = widgets.GlobalPointerPos.Y
					}
				}
				if pos, ok := pollCtxPress(gtx, &env.CtxMenu); ok {
					*host.PendingEnvClose = nil
					for _, e := range *host.Environments {
						e.MenuOpen = false
					}
					env.MenuOpen = true
					env.CtxMenu = environments.CtxMenuState{AtPointer: true, Pos: pos}
					env.MenuClickY = widgets.GlobalPointerPos.Y
				}
				if env.MenuOpen {
					for env.RenameBtn.Clicked(gtx) {
						env.IsRenaming = true
						env.InlineNameEd.SingleLine = true
						env.InlineNameEd.Submit = true
						env.InlineNameEd.SetText(env.Data.Name)
						env.MenuOpen = false
					}
					for env.DupBtn.Clicked(gtx) {
						duplicateEnvironment(host, env)
						env.MenuOpen = false
					}
					for env.ExportBtn.Clicked(gtx) {
						exportEnvironment(host, env)
						env.MenuOpen = false
					}
					for env.SepBtn.Clicked(gtx) {
						addEnvSeparator(host, env)
						env.MenuOpen = false
					}
				}

				return layout.Stack{}.Layout(gtx,
					layout.Expanded(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						size := gtx.Constraints.Min
						if isEnvPlaceholder {
							paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: rowSurface(size, envCut)}.Op())
						} else {
							surf := rowSurface(size, envCut)
							paint.FillShape(gtx.Ops, bgColor, clip.Rect{Max: surf}.Op())
							if isActive {
								paint.FillShape(gtx.Ops, environments.HighlightColor(env.Data), clip.Rect{Max: image.Point{X: gtx.Dp(unit.Dp(2)), Y: size.Y}}.Op())
							}
							if envPopup {
								paintMenuOutline(gtx, surf)
							}
							defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
							env.Drag.Add(gtx.Ops)
						}
						return layout.Dimensions{Size: size}
					}),
					layout.Stacked(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						if isEnvPlaceholder {
							rowH := *host.EnvRowH
							if rowH <= 0 {
								rowH = gtx.Dp(unit.Dp(30))
							}
							return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, rowH)}
						}
						menuBtnRow := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							iconCol := theme.FgMuted
							if env.MenuHovered {
								iconCol = host.Theme.Fg
							}
							return rowIconBtn(gtx, &env.MenuBtn, env.MenuHovered, env.ContentHeightPx, fade, rowIcon(widgets.IconMore, fadeAlpha(iconCol, fade)))
						})
						if env.IsSeparator {
							d := layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										cd := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(host.Theme, unit.Sp(12), "")
											lbl.MaxLines = 1
											return separatorContent(gtx, lbl)
										})
										env.ContentHeightPx = cd.Size.Y
										return cd
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
									menuBtnRow,
								)
							})
							return d
						}
						d := layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									cd := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										if env.IsRenaming {
											return widgets.InlineRenameField(gtx, host.Theme, &env.InlineNameEd)
										}
										lbl := material.Label(host.Theme, unit.Sp(12), env.Data.Name)
										lbl.MaxLines = 1
										if isActive {
											lbl.Font.Weight = font.Bold
										}
										return env.NameScroll.Layout(gtx, host.Theme, lbl)
									})
									env.ContentHeightPx = cd.Size.Y
									return cd
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gearHovered := env.QuickEditBtn.Hovered()
									iconCol := theme.FgMuted
									if gearHovered {
										iconCol = host.Theme.Fg
									}
									return rowIconBtn(gtx, &env.QuickEditBtn, gearHovered, env.ContentHeightPx, fade, rowIcon(widgets.IconSettings, fadeAlpha(iconCol, fade)))
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									for env.SelectBtn.Clicked(gtx) {
										*host.PendingEnvClose = nil
										if host.EnvColorPicker.IsOpen() && *host.EnvColorEnvID == env.Data.ID {
											host.EnvColorPicker.Close()
										} else {
											*host.EnvColorEnvID = env.Data.ID
											host.EnvColorPicker.Open(colorpicker.KindEnv, 0, environments.HighlightColor(env.Data), colorpicker.Anchor{X: widgets.GlobalPointerPos.X, Y: widgets.GlobalPointerPos.Y})
										}
									}
									return rowIconBtn(gtx, &env.SelectBtn, env.SelectBtn.Hovered(), env.ContentHeightPx, fade, func(gtx layout.Context) layout.Dimensions {
										size := gtx.Dp(unit.Dp(14))
										gtx.Constraints.Min = image.Pt(size, size)
										gtx.Constraints.Max = gtx.Constraints.Min
										swatch := environments.HighlightColor(env.Data)
										border := max(1, gtx.Dp(unit.Dp(1)))
										paint.FillShape(gtx.Ops, theme.BorderLight, clip.Rect{Max: gtx.Constraints.Min}.Op())
										inner := image.Rect(border, border, size-border, size-border)
										paint.FillShape(gtx.Ops, swatch, clip.Rect(inner).Op())
										return layout.Dimensions{Size: gtx.Constraints.Min}
									})
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								menuBtnRow,
							)
						})
						return d
					}),
					layout.Stacked(func(gtx layout.Context) layout.Dimensions {
						if !env.MenuOpen {
							return layout.Dimensions{}
						}
						items := []widgets.MenuItem{
							{Label: "Edit", Click: &env.EditBtn, Icon: widgets.IconSettings},
							{Label: "Rename", Click: &env.RenameBtn, Icon: widgets.IconRename},
							{Label: "Duplicate", Click: &env.DupBtn, Icon: widgets.IconDup},
							{Label: "Export", Click: &env.ExportBtn, Icon: widgets.IconUpload},
							{Separator: true},
							{Label: "Add Separator", Click: &env.SepBtn},
							{Separator: true},
							{Label: "Delete", Click: &env.DelBtn, Icon: widgets.IconDel, Danger: true},
						}
						if env.IsSeparator {
							items = separatorMenuItems(&env.DelBtn)
						}
						deferRowMenu(gtx, host, &env.MenuOpen, env.CtxMenu.AtPointer, env.CtxMenu.Pos, env.MenuClickY, items)
						return layout.Dimensions{}
					}),
				)
			})
			if idx == 0 && rowDim.Size.Y > 0 {
				*host.EnvRowH = rowDim.Size.Y
			}
			return rowDim
		})
		layoutSidebarScrollbar(gtx, host, host.EnvList, len(envSnapshot), dim.Size.Y, host.EnvsBodyFade.Value(), host.EnvBarScroll)
		if draggingEnv && *host.EnvRowH > 0 && draggedSrcIdx >= 0 && *host.DraggedEnv != nil {
			rowW := dim.Size.X
			if rowW <= 0 {
				rowW = gtx.Constraints.Max.X
			}
			srcOverlayY := (draggedSrcIdx-host.EnvList.Position.First)**host.EnvRowH - host.EnvList.Position.Offset
			hitMacro := op.Record(gtx.Ops)
			hitOff := op.Offset(image.Pt(0, srcOverlayY)).Push(gtx.Ops)
			hitClip := clip.Rect{Max: image.Pt(rowW, *host.EnvRowH)}.Push(gtx.Ops)
			(*host.DraggedEnv).Drag.Add(gtx.Ops)
			hitClip.Pop()
			hitOff.Pop()
			op.Defer(gtx.Ops, hitMacro.Stop())

			ghostY := srcOverlayY + int(*host.DragEnvCurrentY-*host.DragEnvOriginY)
			if ghostY < 0 {
				ghostY = 0
			}
			if maxGhost := dim.Size.Y - *host.EnvRowH; maxGhost > 0 && ghostY > maxGhost {
				ghostY = maxGhost
			}
			ghostMacro := op.Record(gtx.Ops)
			ghostOff := op.Offset(image.Pt(0, ghostY)).Push(gtx.Ops)
			ghostGtx := gtx
			ghostGtx.Constraints.Min = image.Pt(rowW, 0)
			ghostGtx.Constraints.Max = image.Pt(rowW, *host.EnvRowH)
			renderEnvGhostRow(ghostGtx, host.Theme, *host.DraggedEnv, *host.ActiveEnvID == (*host.DraggedEnv).Data.ID)
			ghostOff.Pop()
			op.Defer(gtx.Ops, ghostMacro.Stop())
			debugOverlay("env-ghost", image.Rect(0, ghostY, rowW, ghostY+*host.EnvRowH))

			if target := dragEnvDropTargetIdx(host); target >= 0 {
				var dropY int
				if target <= draggedSrcIdx {
					dropY = target * *host.EnvRowH
				} else {
					dropY = (target + 1) * *host.EnvRowH
				}
				dropY -= host.EnvList.Position.First**host.EnvRowH + host.EnvList.Position.Offset
				lineH := gtx.Dp(unit.Dp(2))
				if lineH < 1 {
					lineH = 1
				}
				lineTop := dropY - lineH/2
				if lineTop < 0 {
					lineTop = 0
				}
				if maxLine := dim.Size.Y - lineH; maxLine > 0 && lineTop > maxLine {
					lineTop = maxLine
				}
				lineMacro := op.Record(gtx.Ops)
				lineOff := op.Offset(image.Pt(0, lineTop)).Push(gtx.Ops)
				paint.FillShape(gtx.Ops, theme.Accent, clip.Rect{Max: image.Pt(rowW, lineH)}.Op())
				lineOff.Pop()
				op.Defer(gtx.Ops, lineMacro.Stop())
				debugOverlay("env-line", image.Rect(0, lineTop, rowW, lineTop+lineH))
			}
		}
		if envToDelete != nil {
			env := envToDelete
			do := func() { deleteEnvironment(host, env) }
			if title, detail, ask := envDeletePrompt(env); ask {
				confirmDelete(host, title, detail, do)
			} else {
				do()
			}
		}

		return dim
	}

	envGrip, scriptsGrip := false, false
	envDivider := func(gtx layout.Context) layout.Dimensions {
		envGrip = true
		return sectionDividerLine(gtx, host.SidebarEnvDrag)
	}

	scriptRowH := *host.ScriptRowH
	if scriptRowH <= 0 {
		scriptRowH = gtx.Dp(unit.Dp(24))
	}
	envRowH := *host.EnvRowH
	if envRowH <= 0 {
		envRowH = gtx.Dp(unit.Dp(30))
	}
	colRowH := *host.ColRowH
	if colRowH <= 0 {
		colRowH = gtx.Dp(unit.Dp(24))
	}

	avail := gtx.Constraints.Max.Y - gtx.Dp(unit.Dp(81))
	if avail < scriptRowH+envRowH {
		avail = scriptRowH + envRowH
	}

	scriptsContent := len(*host.Scripts) * scriptRowH
	if scriptsContent < scriptRowH {
		scriptsContent = scriptRowH
	}
	envContent := len(*host.Environments) * envRowH
	if envContent < envRowH {
		envContent = envRowH
	}

	scriptsMin, envMin := 0, 0
	if *host.ScriptsExpanded {
		scriptsMin = min(scriptRowH, scriptsContent)
	}
	if *host.EnvsExpanded {
		envMin = min(envRowH, envContent)
	}

	colsMin := 0
	if *host.ColsExpanded {
		colsMin = colRowH
	}
	budget := avail - colsMin
	if budget < scriptsMin+envMin {
		budget = min(avail, scriptsMin+envMin)
	}

	scriptsPx := 0
	if *host.ScriptsExpanded {
		scriptsPx = scriptsContent
		if *host.ScriptsHeight > 0 {
			scriptsPx = *host.ScriptsHeight
		}
	}
	envPx := 0
	if *host.EnvsExpanded {
		envPx = envContent
		if *host.SidebarEnvHeight > 0 {
			envPx = *host.SidebarEnvHeight
		}
	}

	fit := func() {
		scriptsPx = max(scriptsPx, scriptsMin)
		envPx = max(envPx, envMin)
		if over := scriptsPx + envPx - budget; over > 0 {
			ds := min(over, scriptsPx-scriptsMin)
			scriptsPx -= ds
			over -= ds
			envPx -= min(over, envPx-envMin)
		}
	}
	fit()

	readDrag := func(d *gesture.Drag, startY *float32, dividerY int) (moved, released bool, finalY float32) {
		for {
			e, ok := d.Update(gtx.Metric, gtx.Source, gesture.Vertical)
			if !ok {
				break
			}
			pos := e.Position.Y + float32(dividerY)
			switch e.Kind {
			case pointer.Press:
				*startY = pos
			case pointer.Drag:
				finalY = pos
				moved = true
			case pointer.Cancel, pointer.Release:
				released = true
			}
		}
		return
	}
	resizeScripts := func(delta int) int {
		if delta > 0 {
			delta = min(delta, (scriptsPx-scriptsMin)+(envPx-envMin))
			ds := min(delta, scriptsPx-scriptsMin)
			scriptsPx -= ds
			envPx -= delta - ds
			return delta
		}
		up := min(-delta, budget-scriptsPx-envPx)
		scriptsPx += up
		return -up
	}

	resizeEnv := func(delta int) int {
		if delta < 0 {
			slack := max(0, scriptsPx-scriptsContent)
			up := min(-delta, slack+(budget-scriptsPx-envPx))
			scriptsPx -= min(up, slack)
			envPx += up
			return -up
		}
		down := min(delta, envPx-envMin)
		envPx -= down
		return down
	}

	resizeScriptsBottom := func(delta int) int {
		lo, hi := scriptsMin, budget-envMin
		want := scriptsPx + delta
		if want < lo {
			want = lo
		}
		if want > hi {
			want = hi
		}
		applied := want - scriptsPx
		scriptsPx = want
		return applied
	}

	storeHeights := func() {
		if *host.ScriptsExpanded {
			*host.ScriptsHeight = scriptsPx
		}
		if *host.EnvsExpanded {
			*host.SidebarEnvHeight = envPx
		}
	}

	if *host.ScriptsExpanded {
		moved, released, finalY := readDrag(host.ScriptsDrag, host.ScriptsDragY, *host.ScriptsDividerY)
		if moved {
			delta := finalY - *host.ScriptsDragY
			applied := resizeScripts(int(delta))
			*host.ScriptsDragY = finalY - (delta - float32(applied))
			storeHeights()
			host.Window.Invalidate()
		}
		if released {
			storeHeights()
			host.SaveState()
		}
	}

	if *host.EnvsExpanded {
		moved, released, finalY := readDrag(host.SidebarEnvDrag, host.SidebarEnvDragY, *host.EnvDividerY)
		if moved {
			delta := finalY - *host.SidebarEnvDragY
			var applied int
			if !*host.ColsExpanded && *host.ScriptsExpanded {
				applied = resizeScriptsBottom(int(delta))
			} else {
				applied = resizeEnv(int(delta))
			}
			*host.SidebarEnvDragY = finalY - (delta - float32(applied))
			storeHeights()
			host.Window.Invalidate()
		}
		if released {
			storeHeights()
			host.SaveState()
		}
	}
	fit()
	scriptsDivider := func(gtx layout.Context) layout.Dimensions {
		scriptsGrip = true
		return sectionDividerLine(gtx, host.ScriptsDrag)
	}
	var vChildH []int
	rg := func(w layout.Widget) layout.FlexChild {
		i := len(vChildH)
		vChildH = append(vChildH, 0)
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d := w(gtx)
			vChildH[i] = d.Size.Y
			return d
		})
	}
	fx := func(weight float32, w layout.Widget) layout.FlexChild {
		i := len(vChildH)
		vChildH = append(vChildH, 0)
		return layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions {
			d := w(gtx)
			vChildH[i] = d.Size.Y
			return d
		})
	}

	scriptsChildren := func() []layout.FlexChild {
		var out []layout.FlexChild
		if *host.ColsExpanded && *host.ScriptsExpanded {
			out = append(out, rg(scriptsDivider))
		} else {
			out = append(out, rg(borderLine))
		}
		out = append(out, rg(func(gtx layout.Context) layout.Dimensions {
			return scriptsHeader(gtx, host, size.Y)
		}))
		if *host.ScriptsExpanded {
			out = append(out, rg(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = scriptsPx
				gtx.Constraints.Max.Y = scriptsPx
				d := scriptsBody(gtx, host)
				d.Size.Y = scriptsPx
				return d
			}))
		}
		return out
	}

	spacerW := func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Min.Y)}
	}
	envBodyW := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = envPx
		gtx.Constraints.Max.Y = envPx
		d := envsBody(gtx)
		d.Size.Y = envPx
		return d
	}

	netlimitMode := host.SidebarSection != nil && *host.SidebarSection == "netlimit"

	children := []layout.FlexChild{
		rg(borderLine),
		rg(colsHeader),
	}

	var scriptsStartIdx, varsStartIdx int
	switch {
	case *host.ColsExpanded && *host.EnvsExpanded:
		children = append(children, fx(1, colsArea))
		scriptsStartIdx = len(vChildH)
		children = append(children, scriptsChildren()...)
		varsStartIdx = len(vChildH)
		children = append(children,
			rg(envDivider),
			rg(envsHeader),
			rg(envBodyW),
		)
	case *host.ColsExpanded:
		children = append(children, fx(1, colsArea))
		scriptsStartIdx = len(vChildH)
		children = append(children, scriptsChildren()...)
		varsStartIdx = len(vChildH)
		children = append(children,
			rg(borderLine),
			rg(envsHeader),
		)
	case *host.EnvsExpanded:
		scriptsStartIdx = len(vChildH)
		children = append(children, scriptsChildren()...)
		varsStartIdx = len(vChildH)
		if *host.ScriptsExpanded {
			children = append(children, rg(envDivider))
		} else {
			children = append(children, rg(borderLine))
		}
		children = append(children,
			rg(envsHeader),
			fx(1, envsBody),
		)
	default:
		scriptsStartIdx = len(vChildH)
		children = append(children, scriptsChildren()...)
		varsStartIdx = len(vChildH)
		children = append(children,
			rg(borderLine),
			rg(envsHeader),
			fx(1, spacerW),
		)
	}

	gutter := func(gtx layout.Context) layout.Dimensions {
		gutterW := gtx.Dp(unit.Dp(36))
		h := gtx.Constraints.Max.Y
		if h == 0 {
			h = gtx.Constraints.Min.Y
		}
		gtx.Constraints.Min = image.Pt(gutterW, h)
		gtx.Constraints.Max = image.Pt(gutterW, h)
		btnH := gtx.Dp(unit.Dp(52))
		secBtnH := gtx.Dp(unit.Dp(40))
		innerW := gutterW
		if !host.HideSidebar() {
			innerW = gutterW - gtx.Dp(unit.Dp(1))
		}
		layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(borderLine),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(innerW, btnH)
				gtx.Constraints.Max = image.Pt(innerW, btnH)
				return host.LayoutToggleBtn(gtx)
			}),
			layout.Rigid(borderLine),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if host.LayoutSectionRequests == nil {
					return layout.Dimensions{}
				}
				gtx.Constraints.Min = image.Pt(innerW, secBtnH)
				gtx.Constraints.Max = image.Pt(innerW, secBtnH)
				return host.LayoutSectionRequests(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if host.LayoutSectionFlows == nil {
					return layout.Dimensions{}
				}
				gtx.Constraints.Min = image.Pt(innerW, secBtnH)
				gtx.Constraints.Max = image.Pt(innerW, secBtnH)
				return host.LayoutSectionFlows(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if host.LayoutSectionMITM == nil {
					return layout.Dimensions{}
				}
				gtx.Constraints.Min = image.Pt(innerW, secBtnH)
				gtx.Constraints.Max = image.Pt(innerW, secBtnH)
				return host.LayoutSectionMITM(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if host.LayoutSectionNetlimit == nil {
					return layout.Dimensions{}
				}
				gtx.Constraints.Min = image.Pt(innerW, secBtnH)
				gtx.Constraints.Max = image.Pt(innerW, secBtnH)
				return host.LayoutSectionNetlimit(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if host.LayoutSectionHAR == nil {
					return layout.Dimensions{}
				}
				gtx.Constraints.Min = image.Pt(innerW, secBtnH)
				gtx.Constraints.Max = image.Pt(innerW, secBtnH)
				return host.LayoutSectionHAR(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if host.LayoutSectionExplorer == nil {
					return layout.Dimensions{}
				}
				gtx.Constraints.Min = image.Pt(innerW, secBtnH)
				gtx.Constraints.Max = image.Pt(innerW, secBtnH)
				return host.LayoutSectionExplorer(gtx)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)}
			}),
		)
		if !host.HideSidebar() {
			line := gtx.Dp(unit.Dp(1))
			paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(gutterW-line, 0), Max: image.Pt(gutterW, h)}.Op())
		}
		return layout.Dimensions{Size: image.Pt(gutterW, h)}
	}

	if host.HideSidebar() || (host.SidebarSection != nil && *host.SidebarSection == "har") {
		d := gutter(gtx)
		sideClip.Pop()
		return d
	}

	if netlimitMode && host.LayoutNetlimitBody != nil {
		children = []layout.FlexChild{
			layout.Rigid(borderLine),
			layout.Flexed(1, host.LayoutNetlimitBody),
		}
	}

	mitmMode := host.SidebarSection != nil && *host.SidebarSection == "mitm"
	if mitmMode && host.LayoutMITMRules != nil {
		children = []layout.FlexChild{
			layout.Rigid(borderLine),
			layout.Flexed(1, host.LayoutMITMRules),
		}
	}

	// The Explorer owns the whole sidebar body too: it lists session
	// profiles instead of collections, scripts and variables.
	explorerMode := host.SidebarSection != nil && *host.SidebarSection == "explorer" && host.LayoutExplorerBody != nil
	if explorerMode {
		children = []layout.FlexChild{
			layout.Rigid(borderLine),
			layout.Flexed(1, host.LayoutExplorerBody),
		}
	}
	customBody := netlimitMode || mitmMode || explorerMode

	prefix := func(n int) int {
		s := 0
		for i := 0; i < n && i < len(vChildH); i++ {
			s += vChildH[i]
		}
		return s
	}
	dims := layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(gutter),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			d := layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			if scriptsGrip {
				sectionGrip(gtx, host.ScriptsDrag, prefix(scriptsStartIdx))
			}
			if envGrip {
				sectionGrip(gtx, host.SidebarEnvDrag, prefix(varsStartIdx))
			}
			return d
		}),
	)
	if !customBody {
		*host.ScriptsDividerY = prefix(scriptsStartIdx)
		*host.EnvDividerY = prefix(varsStartIdx)
	}
	if host.DropZones != nil && !customBody {
		x0, x1 := gtx.Dp(unit.Dp(36)), size.X
		yScripts, yVars, contentH := prefix(scriptsStartIdx), prefix(varsStartIdx), size.Y
		if x1 > x0 && yScripts >= 0 && yScripts <= yVars && yVars <= contentH {
			*host.DropZones = append(*host.DropZones,
				DropZoneRect{ID: "collections", Rect: image.Rect(x0, 0, x1, yScripts)},
				DropZoneRect{ID: "scripts", Rect: image.Rect(x0, yScripts, x1, yVars)},
				DropZoneRect{ID: "variables", Rect: image.Rect(x0, yVars, x1, contentH)},
			)
		}
	}

	if host.ScriptsDrag.Dragging() || host.ScriptsDrag.Pressed() ||
		host.SidebarEnvDrag.Dragging() || host.SidebarEnvDrag.Pressed() {
		ca := clip.Rect{Max: size}.Push(gtx.Ops)
		pointer.CursorRowResize.Add(gtx.Ops)
		ca.Pop()
	}
	sideClip.Pop()
	if node := pendingMenu.node; node != nil && node.MenuOpen && !customBody {
		origin := image.Pt(gtx.Dp(unit.Dp(36)), prefix(2))
		clampX := size.X
		if host.WindowSize != nil && host.WindowSize.X > clampX {
			clampX = host.WindowSize.X
		}
		anchor, flipped := pendingMenu.anchor, pendingMenu.flipped
		anchor.Pt = anchor.Pt.Add(origin)
		flipped.Pt = flipped.Pt.Add(origin)
		anchor.Clamp = image.Pt(clampX, 0)
		flipped.Clamp = anchor.Clamp
		items := nodeMenuItems(node)
		probe := op.Record(gtx.Ops)
		menuSize := widgets.DeferMenuTreeAt(gtx, host.Theme, &node.MenuOpen, anchor, widgets.MenuMinWidthDp, items, &node.SubMenu).Size
		probe.Stop()
		if over := anchor.Resolve(menuSize).Y + menuSize.Y - size.Y; over > 0 {
			if alt := flipped.Resolve(menuSize); -alt.Y < over {
				anchor = flipped
			}
		}
		anchor.Clamp.Y = size.Y
		widgets.DeferMenuTreeAt(gtx, host.Theme, &node.MenuOpen, anchor, widgets.MenuMinWidthDp, items, &node.SubMenu)
	}
	return dims
}

func ghostSurface(gtx layout.Context, size image.Point) {
	paint.FillShape(gtx.Ops, ghostFill(), clip.Rect{Max: size}.Op())
	widgets.PaintBorder1px(gtx, size, theme.Accent)
}

func ghostMoreIcon(gtx layout.Context, h int) layout.Dimensions {
	return rowIconBtn(gtx, nil, false, h, 1, rowIcon(widgets.IconMore, theme.FgMuted))
}

func renderNodeGhost(gtx layout.Context, th *material.Theme, node *collections.CollectionNode) layout.Dimensions {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	rowH := gtx.Constraints.Max.Y
	if rowH <= 0 {
		rowH = gtx.Dp(unit.Dp(18))
	}
	size := image.Pt(gtx.Constraints.Max.X, rowH)
	if size.Y <= 0 {
		size.Y = gtx.Dp(unit.Dp(16))
	}
	ghostSurface(gtx, size)
	gtx.Constraints.Min = size
	gtx.Constraints.Max = size
	leftDp := float32(node.Depth * 12)
	if !node.IsFolder && node.Request != nil {
		leftDp += 8
	}
	if node.IsSeparator {
		leftDp += 8
	}
	content := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = 0
		return layout.Inset{
			Top: unit.Dp(4), Bottom: unit.Dp(4),
			Left:  unit.Dp(leftDp),
			Right: unit.Dp(4),
		}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			children := make([]layout.FlexChild, 0, 3)
			if node.IsSeparator {
				children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th, unit.Sp(12), "")
					lbl.MaxLines = 1
					lbl.LineHeightScale = 1.0
					return separatorContent(gtx, lbl)
				}))
			} else if node.IsFolder {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					ic := widgets.IconChevronR
					if node.Expanded {
						ic = widgets.IconChevronD
					}
					sz := gtx.Dp(unit.Dp(14))
					gtx.Constraints.Min = image.Pt(sz, sz)
					gtx.Constraints.Max = gtx.Constraints.Min
					return ic.Layout(gtx, theme.FgMuted)
				}))
				children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
				children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th, unit.Sp(12), node.Name)
					lbl.Alignment = text.Start
					lbl.MaxLines = 2
					lbl.Truncator = "…"
					lbl.LineHeightScale = 1.0
					if node.Depth == 0 {
						lbl.Font.Weight = font.Bold
					}
					return layout.W.Layout(gtx, lbl.Layout)
				}))
			} else if node.Request != nil {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th, unit.Sp(10), abbrevMethod(node.Request.Method))
					lbl.Color = theme.MethodColor(node.Request.Method)
					lbl.Alignment = text.Start
					lbl.MaxLines = 1
					lbl.LineHeightScale = 1.0
					if col := methodColumns[node.Collection]; col != nil && col.width > 0 {
						gtx.Constraints.Min.X = col.width
						gtx.Constraints.Max.X = col.width
					}
					return lbl.Layout(gtx)
				}))
				children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
				children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th, unit.Sp(12), node.Name)
					lbl.Alignment = text.Start
					lbl.MaxLines = 2
					lbl.Truncator = "…"
					lbl.LineHeightScale = 1.0
					return layout.W.Layout(gtx, lbl.Layout)
				}))
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		})
	}
	layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, content),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ghostMoreIcon(gtx, size.Y)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
	)
	return layout.Dimensions{Size: size}
}

func renderEnvGhost(gtx layout.Context, th *material.Theme, env *environments.EnvironmentUI) layout.Dimensions {
	return renderEnvGhostRow(gtx, th, env, false)
}

func renderEnvGhostRow(gtx layout.Context, th *material.Theme, env *environments.EnvironmentUI, active bool) layout.Dimensions {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	rowH := gtx.Constraints.Max.Y
	if rowH <= 0 {
		rowH = gtx.Dp(unit.Dp(30))
	}
	size := image.Pt(gtx.Constraints.Max.X, rowH)
	ghostSurface(gtx, size)
	if active && !env.IsSeparator {
		paint.FillShape(gtx.Ops, environments.HighlightColor(env.Data), clip.Rect{Max: image.Pt(gtx.Dp(unit.Dp(2)), size.Y)}.Op())
	}
	gtx.Constraints.Min = size
	gtx.Constraints.Max = size
	name := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = 0
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(th, unit.Sp(12), env.Data.Name)
			lbl.MaxLines = 1
			if env.IsSeparator {
				lbl.Text = ""
				return separatorContent(gtx, lbl)
			}
			if active {
				lbl.Font.Weight = font.Bold
			}
			return layout.W.Layout(gtx, lbl.Layout)
		})
	}
	gap := layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout)
	more := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return ghostMoreIcon(gtx, size.Y)
	})
	children := []layout.FlexChild{layout.Flexed(1, name), gap}
	if !env.IsSeparator {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return rowIconBtn(gtx, nil, false, size.Y, 1, rowIcon(widgets.IconSettings, theme.FgMuted))
			}),
			gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return rowIconBtn(gtx, nil, false, size.Y, 1, func(gtx layout.Context) layout.Dimensions {
					sw := gtx.Dp(unit.Dp(14))
					gtx.Constraints.Min = image.Pt(sw, sw)
					gtx.Constraints.Max = gtx.Constraints.Min
					border := max(1, gtx.Dp(unit.Dp(1)))
					paint.FillShape(gtx.Ops, theme.BorderLight, clip.Rect{Max: gtx.Constraints.Min}.Op())
					inner := image.Rect(border, border, sw-border, sw-border)
					paint.FillShape(gtx.Ops, environments.HighlightColor(env.Data), clip.Rect(inner).Op())
					return layout.Dimensions{Size: gtx.Constraints.Min}
				})
			}),
			gap,
		)
	}
	children = append(children, more)
	layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
	return layout.Dimensions{Size: size}
}
