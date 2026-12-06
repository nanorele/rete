package dropzones

import (
	"bytes"
	"image"
	"image/color"
	"path/filepath"
	"sync"

	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
	"rete/internal/ui/flow"
	"rete/internal/ui/sidebar"
	"rete/internal/ui/theme"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

type Host struct {
	Theme  *material.Theme
	Window *app.Window

	Blocked        bool
	SidebarSection string
	SidebarHidden  bool
	SidebarZones   []sidebar.DropZoneRect

	LoadHAR       func(path string)
	ImportData    func(data []byte)
	PushColLoaded func(*collections.CollectionUI)
	PushEnvLoaded func(*environments.EnvironmentUI)
}

type State struct {
	host *Host

	mu     sync.Mutex
	active bool
	pos    f32.Point
	hover  string
	TopY   int
	zones  []dropZone

	dropped chan droppedPayload
}

type dropZone struct {
	id    string
	label string
	rect  image.Rectangle
}

func (s *State) Init() {
	s.dropped = make(chan droppedPayload, 8)
}

// Active reports whether files are being dragged over the window, which is
// when the drop overlay is on screen.
func (s *State) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *State) Dragged(host *Host, pos f32.Point, active bool) {
	s.host = host
	hover := ""
	if active {
		hover = s.zoneAt(pos)
	}
	s.mu.Lock()
	changed := s.active != active || s.hover != hover
	s.active = active
	s.pos = pos
	s.hover = hover
	s.mu.Unlock()
	if changed && host.Window != nil {
		host.Window.Invalidate()
	}
}

const autoZone = "auto"

func (s *State) RebuildZones(gtx layout.Context, host *Host) {
	s.host = host
	s.zones = s.zones[:0]
	winW := gtx.Constraints.Max.X
	winH := gtx.Constraints.Max.Y
	topY := s.TopY
	if topY <= 0 || topY >= winH || winW <= 0 {
		return
	}
	whole := image.Rect(0, topY, winW, winH)

	if host.SidebarSection == "har" {
		s.zones = append(s.zones, dropZone{id: "har", label: "Drop a .har file to import", rect: whole})
		return
	}
	sidebarShown := !host.Blocked && !host.SidebarHidden && host.SidebarSection != "mitm" && host.SidebarSection != "netlimit" && host.SidebarSection != "explorer"
	if sidebarShown {
		for _, z := range host.SidebarZones {
			s.zones = append(s.zones, dropZone{
				id:    z.ID,
				label: dropZoneLabel(z.ID),
				rect:  z.Rect.Add(image.Pt(0, topY)),
			})
		}
	}
	s.zones = append(s.zones, dropZone{id: autoZone, label: "Drop a collection, environment or script to import", rect: whole})
}

func dropZoneLabel(id string) string {
	switch id {
	case "collections":
		return "Collections"
	case "scripts":
		return "Scripts"
	case "variables":
		return "Variables"
	default:
		return id
	}
}

func (s *State) zoneAt(pos f32.Point) string {
	p := image.Pt(int(pos.X), int(pos.Y))
	for _, z := range s.zones {
		if p.In(z.rect) {
			return z.id
		}
	}
	return ""
}

func (s *State) LayoutOverlay(gtx layout.Context, host *Host) {
	s.host = host
	s.mu.Lock()
	active := s.active
	pos := s.pos
	s.mu.Unlock()
	if !active || len(s.zones) == 0 {
		return
	}
	hovered := s.zoneAt(pos)
	border := gtx.Dp(unit.Dp(2))
	macro := op.Record(gtx.Ops)
	for i := len(s.zones) - 1; i >= 0; i-- {
		z := s.zones[i]
		isHover := z.id == hovered
		fill, borderCol, labelCol := zoneColors(isHover, z.id == autoZone)
		labelRect := z.rect
		if z.id == autoZone {
			labelRect = s.freeRect(z.rect)
		}
		paint.FillShape(gtx.Ops, fill, clip.Rect(z.rect).Op())
		strokeRect(gtx, z.rect, borderCol, border)
		s.drawZoneLabel(gtx, labelRect, z.label, labelCol, borderCol)
	}
	op.Defer(gtx.Ops, macro.Stop())
}

func zoneColors(hovered, auto bool) (fill, border, label color.NRGBA) {
	fill = theme.WithAlpha(theme.Accent, 36)
	border = theme.AccentMark
	label = theme.FgMuted
	if hovered {
		fill = theme.WithAlpha(theme.Accent, 110)
		border = theme.AccentHover
		label = theme.Fg
	}
	if auto {
		fill = theme.WithAlpha(theme.Accent, 18)
		if hovered {
			fill = theme.WithAlpha(theme.Accent, 48)
		}
	}
	border = theme.Legible(border, theme.IconContrast,
		theme.Composite(fill, theme.Bg), theme.Composite(fill, theme.BgDark), theme.Composite(fill, theme.BgField), theme.BgPopup)
	return fill, border, label
}

func (s *State) freeRect(whole image.Rectangle) image.Rectangle {
	free := whole
	for _, z := range s.zones {
		if z.id == autoZone {
			continue
		}
		if z.rect.Max.X > free.Min.X && z.rect.Max.X < whole.Max.X {
			free.Min.X = z.rect.Max.X
		}
	}
	return free
}

func strokeRect(gtx layout.Context, r image.Rectangle, col color.NRGBA, w int) {
	if w <= 0 {
		w = 1
	}
	paint.FillShape(gtx.Ops, col, clip.Rect{Min: r.Min, Max: image.Pt(r.Max.X, r.Min.Y+w)}.Op())
	paint.FillShape(gtx.Ops, col, clip.Rect{Min: image.Pt(r.Min.X, r.Max.Y-w), Max: r.Max}.Op())
	paint.FillShape(gtx.Ops, col, clip.Rect{Min: r.Min, Max: image.Pt(r.Min.X+w, r.Max.Y)}.Op())
	paint.FillShape(gtx.Ops, col, clip.Rect{Min: image.Pt(r.Max.X-w, r.Min.Y), Max: r.Max}.Op())
}

var DebugLabelPlate func(zone string, plate image.Rectangle)

func (s *State) drawZoneLabel(gtx layout.Context, rect image.Rectangle, label string, col, ring color.NRGBA) {
	padX, padY := gtx.Dp(unit.Dp(10)), gtx.Dp(unit.Dp(5))
	lgtx := gtx
	lgtx.Constraints.Min = image.Point{}
	lgtx.Constraints.Max = image.Pt(max(rect.Dx()-2*padX-gtx.Dp(unit.Dp(8)), 0), rect.Dy())
	rec := op.Record(gtx.Ops)
	lbl := material.Label(s.host.Theme, unit.Sp(13), label)
	lbl.Color = col
	lbl.Font.Weight = font.Bold
	lbl.Alignment = text.Middle
	lbl.MaxLines = 1
	lbl.Truncator = "…"
	dims := lbl.Layout(lgtx)
	call := rec.Stop()
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		return
	}
	plate := image.Pt(dims.Size.X+2*padX, dims.Size.Y+2*padY)
	origin := image.Pt(rect.Min.X+(rect.Dx()-plate.X)/2, rect.Min.Y+(rect.Dy()-plate.Y)/2)
	if origin.Y < rect.Min.Y {
		origin.Y = rect.Min.Y
	}
	if DebugLabelPlate != nil {
		DebugLabelPlate(label, image.Rectangle{Min: origin, Max: origin.Add(plate)})
	}
	off := op.Offset(origin).Push(gtx.Ops)
	r := gtx.Dp(unit.Dp(4))
	paint.FillShape(gtx.Ops, ring, clip.UniformRRect(image.Rectangle{Max: plate}, r).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, theme.BgPopup, clip.UniformRRect(image.Rectangle{Min: image.Pt(1, 1), Max: plate.Sub(image.Pt(1, 1))}, r).Op(gtx.Ops))
	txt := op.Offset(image.Pt(padX, padY)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	txt.Pop()
	off.Pop()
}

type importKind int

const (
	importKindAuto importKind = iota
	importKindCollection
	importKindEnvironment
	importKindScript
)

func zoneImportKind(zone string) importKind {
	switch zone {
	case "collections":
		return importKindCollection
	case "variables":
		return importKindEnvironment
	case "scripts":
		return importKindScript
	default:
		return importKindAuto
	}
}

func importDataAs(host *Host, data []byte, kind importKind) {
	switch kind {
	case importKindCollection:
		importCollectionData(host, data)
	case importKindEnvironment:
		importEnvironmentData(host, data)
	case importKindScript:
		if _, err := flow.ImportScenario(data); err == nil && host.Window != nil {
			host.Window.Invalidate()
		}
	default:
		host.ImportData(data)
	}
}

func importCollectionData(host *Host, data []byte) {
	go func() {
		id := persist.NewRandomID()
		col, err := collections.ParseCollection(bytes.NewReader(data), id)
		if err != nil || col == nil || col.Name == "" {
			return
		}
		if werr := persist.AtomicWriteFile(filepath.Join(persist.CollectionsDir(), id+".json"), data); werr == nil {
			host.PushColLoaded(&collections.CollectionUI{Data: col})
		}
	}()
}

func importEnvironmentData(host *Host, data []byte) {
	go func() {
		id := persist.NewRandomID()
		env, err := environments.ParseEnvironment(bytes.NewReader(data), id)
		if err != nil || env == nil || env.Name == "" {
			return
		}
		if werr := persist.AtomicWriteFile(filepath.Join(persist.EnvironmentsDir(), id+".json"), data); werr == nil {
			host.PushEnvLoaded(&environments.EnvironmentUI{Data: env})
		}
	}()
}
