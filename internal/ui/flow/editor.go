package flow

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/pkg/faker"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type panelMode int

const (
	modeProps panelMode = iota
	modeHistory
)

const (
	minZoom      = 0.3
	maxZoom      = 3.0
	zoomStep     = 1.1
	historyLimit = 100
)

type EnvOption struct {
	ID   string
	Name string
}

type Host struct {
	Win        *app.Window
	RootCtx    context.Context
	ActiveEnv  func() map[string]string
	EnvOptions func() []EnvOption
	EnvVars    func(id string) map[string]string
	WinSize    image.Point

	ExternalDrag      bool
	ExternalDragPos   f32.Point
	ExternalDragLabel string
}

type Editor struct {
	Scenario *Scenario
	Runner   *Runner

	pan        f32.Point
	zoom       float32
	canvasSize image.Point
	canvasOrig image.Point
	pendingFit bool
	lastView   ScenarioView
	nodeW      float32
	nodeH      float32
	portHit    float32
	onePx      float32
	spK        float32
	pxDp       float32

	selNodeID string
	selEdgeID string
	selected  map[string]bool
	mode      panelMode
	histRun   *RunRecord

	dragNodeID   string
	dragMembers  []string
	dragOff      f32.Point
	dragMoved    bool
	resizeNodeID string
	bodyPressID  string
	resizeMoved  bool
	resizeEdge   resizeEdge
	resizeOrig   [4]float32
	resizeStart  f32.Point

	ghostKind  NodeKind
	ghostLabel string
	ghostBlock string
	ghostNodes []*Node
	ghostRel   []f32.Point

	customMenuOpen  bool
	customBtn       widget.Clickable
	customRect      image.Rectangle
	customPopup     image.Rectangle
	customRows      []image.Rectangle
	customRowOrig   []image.Point
	customList      widget.List
	warnTipNode     string
	panning         bool
	panStart        f32.Point
	panOrigin       f32.Point
	marquee         bool
	marqueeStart    f32.Point
	marqueeCur      f32.Point
	connectFromID   string
	connectFromSide string
	connectToID     string
	connectToSide   string
	connectPos      f32.Point
	reconnectEdge   *Edge
	grabPending     *Edge
	divHover        bool
	grabFree        bool
	grabStart       f32.Point
	wheelAcc        float32
	pasteCount      int
	wantFocus       bool

	hoverPos    f32.Point
	hoverOn     bool
	hoverNodeID string
	hover       probe
	dropNodeID  string
	dropSide    string
	endHandle   image.Rectangle

	ConfirmDelete func(title, detail string, do func())

	envOpts []EnvOption

	undoStack   []string
	recent      []string
	lastOpenID  string
	runsByID    map[string][]*RunRecord
	redoStack   []string
	pendingSnap string
	clipboard   string

	panelW      int
	panelShown  int
	panelDrag   gesture.Drag
	panelDragX  float32
	panelPx     float32
	canvasDrawn int

	palDragKind   NodeKind
	palDragOn     bool
	palDragActive bool
	extDrag       bool
	extDragPos    f32.Point
	extDragLabel  string

	blockNameEd     widget.Editor
	blockSaveBtn    widget.Clickable
	blockRows       map[string]*blockRow
	blockDragIdx    int
	blockDragName   string
	blockDragID     string
	blockDragOrigin f32.Point
	blockDragPress  f32.Point
	blockDragWin    f32.Point
	blockDragOn     bool
	blockDragActive bool
	blocksCache     []BlockInfo
	blocksSeq       int64
	blocksLoaded    bool

	wsKeepBtn  widget.Clickable
	wsCloseBtn widget.Clickable

	note string

	BtnProps   widget.Clickable
	BtnHistory widget.Clickable
	BtnRun     widget.Clickable
	BtnSave    widget.Clickable
	BtnNew     widget.Clickable
	BtnDelete  widget.Clickable

	BtnStep     widget.Clickable
	BtnStepMode widget.Clickable

	addBtns     [9]widget.Clickable
	palDragTags [9]bool
	methodBtn   [8]widget.Clickable
	bodyTypeBtn [4]widget.Clickable
	authKindBtn [3]widget.Clickable
	wsOpBtn     [2]widget.Clickable
	wsInsecBtn  [1]widget.Clickable
	condBtn     [7]widget.Clickable
	opBtn       [6]widget.Clickable
	valOpBtn    [7]widget.Clickable
	envBtns     []widget.Clickable
	envMenuBtns []widget.Clickable
	envDropBtn  widget.Clickable
	envDropOpen bool
	envDropAtY  float32
	envDropList widget.List
	envMenuList widget.List
	envMenuRect image.Rectangle
	envDropMenu image.Rectangle
	winH        int
	winW        int

	envMenuNodeID string

	panelCompact bool
	fitBadge     image.Rectangle
	zoomBadge    image.Rectangle
	paletteBar   image.Rectangle
	paletteRects [9]image.Rectangle

	lastSaved    string
	nextAutosave time.Time
	win          *app.Window
	saveFailed   atomic.Bool
	retrySave    bool
	diskID       string
	seenSeq      int64

	lastClickAt time.Time
	lastClickID string
	focusNameID string

	frameEnvs   map[string]map[string]string
	setVarNames map[string]bool

	panelList widget.List
	histList  widget.List

	redraw  bool
	saveDue bool
}

type viewSig struct {
	scenario  *Scenario
	node      string
	edge      string
	count     int
	mode      panelMode
	note      string
	envDrop   bool
	focusName string
}

func (ed *Editor) viewSig() viewSig {
	return viewSig{
		scenario:  ed.Scenario,
		node:      ed.selNodeID,
		edge:      ed.selEdgeID,
		count:     len(ed.selected),
		mode:      ed.mode,
		note:      ed.note,
		envDrop:   ed.envDropOpen,
		focusName: ed.focusNameID,
	}
}

func (ed *Editor) touch() {
	ed.redraw = true
	ed.saveDue = true
}

type blockRow struct {
	btn  widget.Clickable
	del  widget.Clickable
	drag bool
}

func (ed *Editor) blockRow(id string) *blockRow {
	if ed.blockRows == nil {
		ed.blockRows = make(map[string]*blockRow)
	}
	r := ed.blockRows[id]
	if r == nil {
		r = &blockRow{}
		ed.blockRows[id] = r
	}
	return r
}

type fieldFrame struct{ e *widget.Editor }

const warnNote = "Warning: "

var openEditor *Editor

func NewEditor() *Editor {
	ed := &Editor{
		Scenario:   loadInitial(),
		Runner:     NewRunner(),
		mode:       modeProps,
		zoom:       1,
		selected:   make(map[string]bool),
		pendingFit: true,
	}
	ed.nodeW, ed.nodeH = defNodeW, defNodeH
	ed.panelList.Axis = layout.Vertical
	ed.histList.Axis = layout.Vertical
	ed.customList.Axis = layout.Vertical
	ed.blockNameEd.SingleLine = true
	ed.lastSaved = ed.encode()
	ed.fileState()
	ed.lastOpenID = ed.Scenario.ID
	ed.applyView()
	openEditor = ed
	return ed
}

func (ed *Editor) blocks() []BlockInfo {
	if seq := BlockSeq(); !ed.blocksLoaded || seq != ed.blocksSeq {
		ed.blocksCache = ListBlocks()
		ed.blocksSeq = seq
		ed.blocksLoaded = true
	}
	return ed.blocksCache
}

func (ed *Editor) saveSelectionAsBlock(name string) bool {
	var dto scenarioDTO
	inBlock := make(map[string]bool)
	for _, n := range ed.Scenario.Nodes {
		if ed.selected[n.ID] && n.Kind != KindStart {
			dto.Nodes = append(dto.Nodes, nodeToDTO(n))
			inBlock[n.ID] = true
		}
	}
	if len(dto.Nodes) == 0 {
		ed.note = "Nothing to save as a block"
		return false
	}
	for _, e := range ed.Scenario.Edges {
		if inBlock[e.From] && inBlock[e.To] {
			dto.Edges = append(dto.Edges, edgeToDTO(e))
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Block"
	}
	dto.Name = name
	if err := SaveBlock(dto); err != nil {
		ed.note = "Block save failed: " + err.Error()
		return false
	}
	ed.note = "Block saved: " + name
	return true
}

func (ed *Editor) insertBlockAt(dto scenarioDTO, at f32.Point) {
	if len(dto.Nodes) == 0 {
		return
	}
	ed.pushHistory()
	minX, minY := dto.Nodes[0].X, dto.Nodes[0].Y
	maxX, maxY := dto.Nodes[0].X, dto.Nodes[0].Y
	for _, nd := range dto.Nodes {
		if nd.X < minX {
			minX = nd.X
		}
		if nd.Y < minY {
			minY = nd.Y
		}
		if nd.X > maxX {
			maxX = nd.X
		}
		if nd.Y > maxY {
			maxY = nd.Y
		}
	}
	offX := at.X - (minX+maxX+ed.nodeW)/2
	offY := at.Y - (minY+maxY+ed.nodeH)/2
	idMap := make(map[string]string, len(dto.Nodes))
	ed.selected = make(map[string]bool)
	ed.selEdgeID = ""
	for _, nd := range dto.Nodes {
		if NodeKind(nd.Kind) == KindStart {
			continue
		}
		n := nodeFromDTO(nd)
		old := n.ID
		n.ID = persist.NewRandomID()
		n.X += offX
		n.Y += offY
		idMap[old] = n.ID
		ed.Scenario.Nodes = append(ed.Scenario.Nodes, n)
		ed.selected[n.ID] = true
		ed.selNodeID = n.ID
	}
	for _, edto := range dto.Edges {
		from, okF := idMap[edto.From]
		to, okT := idMap[edto.To]
		if !okF || !okT {
			continue
		}
		e := edgeFromDTO(edto)
		e.ID = persist.NewRandomID()
		e.From = from
		e.To = to
		ed.Scenario.Edges = append(ed.Scenario.Edges, e)
	}
	ed.mode = modeProps
}

func (ed *Editor) currentView() ScenarioView {
	return ScenarioView{Zoom: ed.zoom, PanX: ed.pan.X, PanY: ed.pan.Y}
}

func (ed *Editor) syncView() {
	if ed.pendingFit || ed.Scenario == nil {
		return
	}
	v := ed.currentView()
	ed.Scenario.View = &v
	ed.lastView = v
}

func (ed *Editor) applyView() {
	if v := ed.Scenario.View; v != nil && v.Zoom > 0 {
		ed.zoom = v.Zoom
		ed.pan = f32.Pt(v.PanX, v.PanY)
		ed.pendingFit = false
		ed.lastView = *v
		return
	}
	ed.pendingFit = true
	ed.lastView = ed.currentView()
}

func (ed *Editor) viewDirty() bool {
	if ed.pendingFit || ed.Scenario == nil {
		return false
	}
	return ed.currentView() != ed.lastView
}

func (ed *Editor) SaveScenario() {
	ed.touch()
	ed.syncView()
	if err := ed.Scenario.Save(); err != nil {
		ed.note = "Save failed: " + err.Error()
	} else {
		ed.note = "Saved"
		ed.markSaved(ed.encode())
	}
}

func (ed *Editor) markSaved(enc string) {
	if enc != "" {
		ed.lastSaved = enc
	}
	ed.retrySave = false
	ed.diskID = ed.Scenario.ID
	ed.rememberOpen()
}

func loadInitial() *Scenario {
	if id := readLastOpen(); id != "" {
		if s, err := LoadScenario(id); err == nil {
			return s
		}
	}
	return LoadLatest()
}

func (ed *Editor) rememberOpen() {
	if ed.Scenario == nil || ed.Scenario.ID == ed.lastOpenID {
		return
	}
	ed.lastOpenID = ed.Scenario.ID
	writeLastOpen(ed.lastOpenID)
}

func (ed *Editor) leaveScenario(next *Scenario, keepRecent bool) {
	prev := ""
	if ed.Scenario != nil {
		prev = ed.Scenario.ID
	}
	if ed.runsByID == nil {
		ed.runsByID = make(map[string][]*RunRecord)
	}
	old := ed.Runner.SwapHistory(ed.runsByID[next.ID])
	delete(ed.runsByID, next.ID)
	if prev != "" && keepRecent {
		if len(old) > 0 {
			ed.runsByID[prev] = old
		}
		kept := ed.recent[:0]
		for _, id := range ed.recent {
			if id != prev && id != next.ID {
				kept = append(kept, id)
			}
		}
		ed.recent = append(kept, prev)
		if len(ed.recent) > 32 {
			ed.recent = ed.recent[len(ed.recent)-32:]
		}
	}
	ed.touch()
	ed.Scenario = next
	ed.undoStack = nil
	ed.redoStack = nil
	ed.pendingSnap = ""
	ed.histRun = nil
}

func (ed *Editor) successorOf(gone string) *Scenario {
	for i := len(ed.recent) - 1; i >= 0; i-- {
		id := ed.recent[i]
		ed.recent = ed.recent[:i]
		if id == gone {
			continue
		}
		if s, err := LoadScenario(id); err == nil {
			return s
		}
	}
	if id := takeNeighbour(gone); id != "" {
		if s, err := LoadScenario(id); err == nil {
			return s
		}
	}
	for _, inf := range ListScenarios() {
		if inf.Separator || inf.ID == gone {
			continue
		}
		if s, err := LoadScenario(inf.ID); err == nil {
			return s
		}
	}
	return NewScenario()
}

func (ed *Editor) fileState() (exists, deleted bool) {
	if ed.Scenario == nil {
		return false, false
	}
	exists, gone := scenarioFileState(ed.Scenario.ID)
	if exists {
		ed.diskID = ed.Scenario.ID
		return true, false
	}
	return false, gone && ed.diskID == ed.Scenario.ID
}

func (ed *Editor) contentDirty(enc string) bool {
	return ed.retrySave || (enc != "" && ed.lastSaved != "" && enc != ed.lastSaved)
}

func (ed *Editor) FlushView() {
	if ed.Scenario == nil {
		return
	}
	saveWG.Wait()
	if ed.saveFailed.Swap(false) {
		ed.retrySave = true
	}
	exists, deleted := ed.fileState()
	if deleted {
		return
	}
	enc := ed.encode()
	if !ed.contentDirty(enc) && !(exists && ed.viewDirty()) {
		return
	}
	ed.syncView()
	if err := ed.Scenario.Save(); err == nil {
		ed.markSaved(enc)
	}
}

func (ed *Editor) syncDisk() {
	seq := ChangeSeq()
	if seq == ed.seenSeq || ed.Runner.Running() {
		return
	}
	ed.seenSeq = seq
	if _, deleted := ed.fileState(); !deleted {
		return
	}
	gone := ed.Scenario.ID
	delete(ed.runsByID, gone)
	ed.leaveScenario(ed.successorOf(gone), false)
	ed.Runner.Reset()
	ed.clearSelection()
	ed.diskID = ""
	ed.retrySave = false
	ed.lastSaved = ed.encode()
	ed.fileState()
	ed.rememberOpen()
	ed.note = "Scenario deleted"
	ed.applyView()
}

func (ed *Editor) OpenScenario(id string) bool {
	if ed.Runner.Running() {
		return false
	}
	if ed.Scenario != nil && ed.Scenario.ID == id {
		return true
	}
	s, err := LoadScenario(id)
	if err != nil {
		return false
	}
	ed.FlushView()
	ed.leaveScenario(s, true)
	ed.Runner.Reset()
	ed.clearSelection()
	name := strings.TrimSpace(s.NameEd.Text())
	if name == "" {
		name = "Untitled"
	}
	ed.note = "Opened: " + name
	ed.markSaved(ed.encode())
	ed.applyView()
	return true
}

func (ed *Editor) CreateNew() {
	if ed.Runner.Running() {
		return
	}
	ed.FlushView()
	ed.leaveScenario(NewScenario(), true)
	ed.Runner.Reset()
	ed.pan = f32.Point{}
	ed.zoom = 1
	ed.pendingFit = true
	ed.clearSelection()
	ed.mode = modeProps
	ed.note = ""
	ed.diskID = ""
	ed.retrySave = false
	ed.lastSaved = ed.encode()
	if err := ed.Scenario.Save(); err == nil {
		ed.diskID = ed.Scenario.ID
		ed.rememberOpen()
	}
}

const autosaveEvery = 5 * time.Second

func (ed *Editor) autosave() {
	now := time.Now()
	if ed.nextAutosave.IsZero() {
		ed.nextAutosave = now.Add(autosaveEvery)
		if ed.lastSaved == "" {
			ed.lastSaved = ed.encode()
		}
		if ed.lastView.Zoom == 0 {
			ed.lastView = ed.currentView()
		}
		return
	}
	if now.Before(ed.nextAutosave) {
		return
	}
	ed.nextAutosave = now.Add(autosaveEvery)
	ed.saveDue = false
	if ed.saveFailed.Swap(false) {
		ed.retrySave = true
	}
	enc := ed.encode()
	if enc == "" {
		return
	}
	exists, deleted := ed.fileState()
	if deleted {
		return
	}
	content := ed.contentDirty(enc)
	if !content && !(exists && ed.viewDirty()) {
		return
	}
	ed.syncView()
	if win := ed.win; win != nil {
		ed.lastSaved = enc
		ed.retrySave = false
		ed.rememberOpen()
		saveScenarioAsync(ed.Scenario.toDTO(), func(err error) {
			if err != nil {
				ed.saveFailed.Store(true)
			}
			win.Invalidate()
		})
	} else if err := ed.Scenario.Save(); err == nil {
		ed.markSaved(enc)
	} else {
		return
	}
	if content && (ed.note == "" || ed.note == "Saved" || ed.note == "Auto-saved") {
		ed.note = "Auto-saved"
	}
}

func (ed *Editor) defSizes() (float32, float32) {
	w, h := ed.nodeW, ed.nodeH
	if w <= 0 {
		w = defNodeW
	}
	if h <= 0 {
		h = defNodeH
	}
	return w, h
}

func (ed *Editor) validateScenario() []string {
	var warns []string
	reach := map[string]bool{}
	var startID string
	for _, n := range ed.Scenario.Nodes {
		if n.Kind == KindStart {
			startID = n.ID
			break
		}
	}
	if startID != "" {
		dw, dh := ed.defSizes()
		queue := []string{startID}
		reach[startID] = true
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			for _, e := range ed.Scenario.Edges {
				if e.From == id && !reach[e.To] {
					reach[e.To] = true
					queue = append(queue, e.To)
				}
			}
			n := ed.Scenario.NodeByID(id)
			if n != nil && n.Kind == KindLoop {
				for _, o := range ed.Scenario.Nodes {
					if o.Kind == KindLoop {
						continue
					}
					if !reach[o.ID] && loopContains(n, o, dw, dh) {
						reach[o.ID] = true
						queue = append(queue, o.ID)
					}
				}
			}
		}
	}
	unreach := 0
	for _, n := range ed.Scenario.Nodes {
		if n.Kind == KindStart || n.Kind == KindNote {
			continue
		}
		if !reach[n.ID] {
			unreach++
		}
		if n.Kind.IsRequest() && n.Kind != KindWSSend && strings.TrimSpace(n.URLEd.Text()) == "" {
			warns = append(warns, "empty URL: "+n.DisplayName())
		}
		if n.Kind.IsRequest() && ed.envGone(n.EnvID) {
			warns = append(warns, "missing environment: "+n.DisplayName())
		}
	}
	hasWSSend, hasKeepOpen := false, false
	for _, n := range ed.Scenario.Nodes {
		if n.Kind == KindWSSend {
			hasWSSend = true
		}
		if n.Kind == KindWSRequest && n.KeepOpen {
			hasKeepOpen = true
		}
	}
	if hasWSSend && !hasKeepOpen {
		warns = append(warns, "WS Message needs a WebSocket node with 'keep socket open'")
	}
	dw, dh := ed.defSizes()
	for _, n := range ed.Scenario.Nodes {
		if n.Kind != KindLoop {
			continue
		}
		if _, valid := loopIterations(n.CountEd.Text()); !valid && strings.TrimSpace(n.LoopSrcEd.Text()) == "" {
			warns = append(warns, "invalid loop count: "+n.DisplayName())
		}
		for _, o := range ed.Scenario.Nodes {
			if o == n || o.Kind != KindLoop {
				continue
			}
			if loopContains(o, n, dw, dh) {
				warns = append(warns, "nested loop never runs: "+n.DisplayName())
				break
			}
		}
	}
	if unreach > 0 {
		warns = append(warns, itoa(unreach)+" unreachable")
	}
	return warns
}

func (ed *Editor) syncFrameEnvs(host *Host) {
	ed.frameEnvs = map[string]map[string]string{}
	if host.ActiveEnv != nil {
		ed.frameEnvs[""] = host.ActiveEnv()
	}
	if host.EnvVars == nil {
		return
	}
	for _, n := range ed.Scenario.Nodes {
		if n.EnvID == "" {
			continue
		}
		if _, ok := ed.frameEnvs[n.EnvID]; !ok {
			ed.frameEnvs[n.EnvID] = host.EnvVars(n.EnvID)
		}
	}
}

func (ed *Editor) envGone(id string) bool {
	if id == "" {
		return false
	}
	m, known := ed.frameEnvs[id]
	return known && m == nil
}

func (ed *Editor) ToggleRun(host *Host) {
	ed.redraw = true
	if ed.Runner.Running() {
		ed.Runner.Stop()
		return
	}
	ed.syncFrameEnvs(host)
	ed.note = ""
	if warns := ed.validateScenario(); len(warns) > 0 {
		ed.note = warnNote + strings.Join(warns, " · ")
	}
	w, h := ed.defSizes()
	var env map[string]string
	if host.ActiveEnv != nil {
		env = host.ActiveEnv()
	}
	ed.Runner.Start(host.RootCtx, host.Win, ed.Scenario, env, host.EnvVars, w, h)
	ed.mode = modeHistory
	ed.histRun = nil
}

func (ed *Editor) refreshWarnNote() {
	if !strings.HasPrefix(ed.note, warnNote) {
		return
	}
	if warns := ed.validateScenario(); len(warns) > 0 {
		ed.note = warnNote + strings.Join(warns, " · ")
	} else {
		ed.note = ""
	}
}

func (ed *Editor) encode() string {
	data, err := encodeScenario(ed.Scenario)
	if err != nil {
		return ""
	}
	return data
}

func (ed *Editor) pushSnapshot(snap string) {
	if snap == "" {
		return
	}
	if len(ed.undoStack) > 0 && ed.undoStack[len(ed.undoStack)-1] == snap {
		return
	}
	ed.undoStack = append(ed.undoStack, snap)
	if len(ed.undoStack) > historyLimit {
		ed.undoStack = ed.undoStack[1:]
	}
	ed.redoStack = ed.redoStack[:0]
}

func (ed *Editor) pushHistory() {
	ed.touch()
	ed.pushSnapshot(ed.encode())
}

func (ed *Editor) commitPending() {
	if ed.pendingSnap != "" {
		ed.touch()
		ed.pushSnapshot(ed.pendingSnap)
		ed.pendingSnap = ""
	}
}

func (ed *Editor) restore(data string) {
	s, err := decodeScenario(data)
	if err != nil {
		return
	}
	ed.touch()
	ed.Scenario = s
	ed.pruneSelection()
	ed.dropGesture()
}

func (ed *Editor) dropGesture() {
	ed.connectFromID = ""
	ed.connectFromSide = ""
	ed.connectToID = ""
	ed.connectToSide = ""
	ed.reconnectEdge = nil
	ed.grabPending = nil
	ed.dragNodeID = ""
	ed.dragMembers = ed.dragMembers[:0]
	ed.dragMoved = false
	ed.resizeNodeID = ""
	ed.resizeMoved = false
	ed.pendingSnap = ""
}

func (ed *Editor) pruneSelection() {
	if ed.selNodeID != "" && ed.Scenario.NodeByID(ed.selNodeID) == nil {
		ed.selNodeID = ""
	}
	if ed.selEdgeID != "" && ed.Scenario.EdgeByID(ed.selEdgeID) == nil {
		ed.selEdgeID = ""
	}
	for id := range ed.selected {
		if ed.Scenario.NodeByID(id) == nil {
			delete(ed.selected, id)
		}
	}
}

func (ed *Editor) PushHistory() {
	ed.pushHistory()
}

func (ed *Editor) Undo() {
	cur := ed.encode()
	for len(ed.undoStack) > 0 {
		top := ed.undoStack[len(ed.undoStack)-1]
		ed.undoStack = ed.undoStack[:len(ed.undoStack)-1]
		if top == cur {
			continue
		}
		if cur != "" {
			ed.redoStack = append(ed.redoStack, cur)
		}
		ed.restore(top)
		return
	}
}

func (ed *Editor) Redo() {
	if len(ed.redoStack) == 0 {
		return
	}
	top := ed.redoStack[len(ed.redoStack)-1]
	ed.redoStack = ed.redoStack[:len(ed.redoStack)-1]
	if cur := ed.encode(); cur != "" {
		ed.undoStack = append(ed.undoStack, cur)
	}
	ed.restore(top)
}

func (ed *Editor) selectionDTO() (scenarioDTO, bool) {
	var dto scenarioDTO
	if len(ed.selected) == 0 {
		return dto, false
	}
	copied := make(map[string]bool)
	for _, n := range ed.Scenario.Nodes {
		if ed.selected[n.ID] && n.Kind != KindStart {
			dto.Nodes = append(dto.Nodes, nodeToDTO(n))
			copied[n.ID] = true
		}
	}
	if len(dto.Nodes) == 0 {
		return dto, false
	}
	for _, e := range ed.Scenario.Edges {
		if copied[e.From] && copied[e.To] {
			dto.Edges = append(dto.Edges, edgeToDTO(e))
		}
	}
	return dto, true
}

func (ed *Editor) copySelection() {
	dto, ok := ed.selectionDTO()
	if !ok {
		return
	}
	data, err := json.Marshal(dto)
	if err != nil {
		return
	}
	ed.clipboard = string(data)
	ed.pasteCount = 0
}

func (ed *Editor) paste() {
	if ed.clipboard == "" {
		return
	}
	var dto scenarioDTO
	if err := json.Unmarshal([]byte(ed.clipboard), &dto); err != nil {
		return
	}
	if len(dto.Nodes) == 0 {
		return
	}
	ed.pasteCount++
	ed.pasteDTO(dto, float32(28*ed.pasteCount))
}

func (ed *Editor) duplicateSelection() {
	if dto, ok := ed.selectionDTO(); ok {
		ed.pasteDTO(dto, 28)
	}
}

func (ed *Editor) pasteDTO(dto scenarioDTO, shift float32) {
	ed.pushHistory()
	idMap := make(map[string]string, len(dto.Nodes))
	ed.selected = make(map[string]bool)
	ed.selEdgeID = ""
	for _, nd := range dto.Nodes {
		n := nodeFromDTO(nd)
		old := n.ID
		n.ID = persist.NewRandomID()
		n.X += shift
		n.Y += shift
		idMap[old] = n.ID
		ed.Scenario.Nodes = append(ed.Scenario.Nodes, n)
		ed.selected[n.ID] = true
		ed.selNodeID = n.ID
	}
	for _, edto := range dto.Edges {
		from, okF := idMap[edto.From]
		to, okT := idMap[edto.To]
		if !okF || !okT {
			continue
		}
		e := edgeFromDTO(edto)
		e.ID = persist.NewRandomID()
		e.From = from
		e.To = to
		ed.Scenario.Edges = append(ed.Scenario.Edges, e)
	}
	ed.mode = modeProps
}

func (ed *Editor) deleteSelection() {
	if len(ed.selected) == 0 && ed.selEdgeID == "" {
		return
	}
	ed.pushHistory()
	for id := range ed.selected {
		ed.Scenario.RemoveNode(id)
	}
	if ed.selEdgeID != "" {
		ed.Scenario.RemoveEdge(ed.selEdgeID)
	}
	ed.clearSelection()
}

func (ed *Editor) cancelInteraction() {
	if ed.reconnectEdge != nil {
		ed.Scenario.Edges = append(ed.Scenario.Edges, ed.reconnectEdge)
		ed.reconnectEdge = nil
	}
	ed.connectFromID = ""
	ed.connectFromSide = ""
	ed.connectToID = ""
	ed.connectToSide = ""
	if ed.envMenuNodeID != "" || ed.envDropOpen || ed.customMenuOpen {
		ed.envMenuNodeID = ""
		ed.envDropOpen = false
		ed.customMenuOpen = false
		return
	}
	ed.clearSelection()
}

func (ed *Editor) EnvDropOpen() bool {
	return ed.envDropOpen || ed.envMenuNodeID != "" || ed.customMenuOpen
}

func (ed *Editor) CloseEnvDrop() {
	ed.envDropOpen = false
	ed.envMenuNodeID = ""
	ed.customMenuOpen = false
}

func (ed *Editor) selectedNode() *Node {
	if ed.selNodeID == "" {
		return nil
	}
	return ed.Scenario.NodeByID(ed.selNodeID)
}

func (ed *Editor) selectedEdge() *Edge {
	if ed.selEdgeID == "" {
		return nil
	}
	return ed.Scenario.EdgeByID(ed.selEdgeID)
}

func (ed *Editor) selectOnly(id string) {
	ed.selected = map[string]bool{id: true}
	ed.selNodeID = id
	ed.selEdgeID = ""
	ed.envDropOpen = false
}

func (ed *Editor) clearSelection() {
	ed.selected = make(map[string]bool)
	ed.selNodeID = ""
	ed.selEdgeID = ""
	ed.envDropOpen = false
}

func (ed *Editor) scale() float32 {
	if ed.pxDp <= 0 {
		return 1
	}
	return ed.pxDp
}

func (ed *Editor) worldPx() float32 {
	return ed.zoom * ed.scale()
}

func (ed *Editor) toScreen(p f32.Point) f32.Point {
	k := ed.scale()
	return f32.Pt((p.X*ed.zoom+ed.pan.X)*k, (p.Y*ed.zoom+ed.pan.Y)*k)
}

func (ed *Editor) toWorld(p f32.Point) f32.Point {
	k := ed.scale()
	return f32.Pt((p.X/k-ed.pan.X)/ed.zoom, (p.Y/k-ed.pan.Y)/ed.zoom)
}

func (ed *Editor) nodeWH(n *Node) (float32, float32) {
	w, h := nodeSizeWorld(n, ed.nodeW, ed.nodeH)
	if span := ed.condSpan(n); h < span {
		h = span
	}
	return w, h
}

func (ed *Editor) dpx(v float32) float32 {
	return v * ed.scale()
}

func (ed *Editor) zdp(v float32) float32 {
	return ed.dpx(v) * ed.zoom
}

func (ed *Editor) csp(v float32) unit.Sp {
	k := ed.spK
	if k <= 0 {
		k = 1
	}
	return unit.Sp(v * ed.zoom * k)
}

const (
	defNodeW    = 176
	defNodeH    = 56
	condPitchDp = 14
	canvasSpMax = 1.15
)

func (ed *Editor) condSpan(n *Node) float32 {
	if n.Kind != KindCondition {
		return 0
	}
	span := float32(ed.outSlots(n)+1) * condPitchDp
	if span < ed.nodeH {
		span = ed.nodeH
	}
	return span
}

func (ed *Editor) condSlotGap(n *Node) float32 {
	return ed.condSpan(n) * ed.worldPx() / float32(ed.outSlots(n)+1)
}

func (ed *Editor) portDotR() float32 {
	r := float32(int(ed.zdp(5)))
	if r < 2 {
		r = 2
	}
	return r + ed.dpx(1)
}

func (ed *Editor) condDotR(n *Node) float32 {
	r := ed.portDotR()
	if ed.outSlots(n) > 1 {
		if lim := ed.condSlotGap(n)/2 - 0.5; r > lim {
			r = lim
		}
	}
	return r
}

func (ed *Editor) Layout(gtx layout.Context, th *material.Theme, host *Host) layout.Dimensions {
	ed.win = host.Win
	ed.pxDp = gtx.Metric.PxPerDp
	ed.syncDisk()
	ed.autosave()
	ed.winH = host.WinSize.Y
	ed.winW = host.WinSize.X
	ed.canvasOrig = image.Pt(host.WinSize.X-gtx.Constraints.Max.X, host.WinSize.Y-gtx.Constraints.Max.Y)
	ed.extDrag = host.ExternalDrag
	ed.extDragPos = host.ExternalDragPos
	ed.extDragLabel = host.ExternalDragLabel
	if host.EnvOptions != nil {
		ed.envOpts = host.EnvOptions()
	} else {
		ed.envOpts = nil
	}

	ed.syncFrameEnvs(host)
	ed.setVarNames = map[string]bool{}
	for _, n := range ed.Scenario.Nodes {
		if n.Kind == KindSetVar {
			if name := n.VarNameEd.Text(); name != "" {
				ed.setVarNames[name] = true
			}
		}
	}

	minPanel := gtx.Dp(unit.Dp(56))
	maxPanel := gtx.Constraints.Max.X / 2
	if ed.panelW <= 0 {
		ed.panelW = gtx.Dp(unit.Dp(300))
	}
	if ed.panelW < minPanel {
		ed.panelW = minPanel
	}
	clampPanel := func(w int) int {
		if w < minPanel {
			w = minPanel
		}
		if w > maxPanel && maxPanel > minPanel {
			w = maxPanel
		}
		return w
	}
	ed.panelShown = clampPanel(ed.panelW)

	var moved bool
	var finalX float32
	for {
		e, ok := ed.panelDrag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		pos := e.Position.X + float32(ed.canvasDrawn)
		switch e.Kind {
		case pointer.Press:
			ed.panelDragX = pos
			ed.panelPx = float32(ed.panelShown)
		case pointer.Drag:
			finalX = pos
			moved = true
		}
	}
	if moved {
		ed.panelPx -= finalX - ed.panelDragX
		ed.panelDragX = finalX
		ed.panelW = clampPanel(int(ed.panelPx + 0.5))
		ed.panelShown = ed.panelW
	}

	shown := ed.viewSig()
	dims := layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			d := ed.layoutCanvas(gtx, th, host)
			ed.canvasDrawn = d.Size.X
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			hit := gtx.Dp(unit.Dp(4))
			h := gtx.Constraints.Max.Y
			size := image.Point{X: hit, Y: h}
			for {
				ev, ok := gtx.Event(pointer.Filter{Target: &ed.panelDrag, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
				if !ok {
					break
				}
				if pe, ok := ev.(pointer.Event); ok {
					switch pe.Kind {
					case pointer.Enter, pointer.Move:
						ed.divHover = true
					case pointer.Leave:
						ed.divHover = false
					}
				}
			}
			lineCol := theme.BorderSubtle
			if ed.panelDrag.Dragging() || ed.divHover {
				lineCol = theme.Accent
			}
			paint.FillShape(gtx.Ops, lineCol, clip.Rect{Max: image.Pt(1, h)}.Op())
			defer clip.Rect{Min: image.Pt(-gtx.Dp(unit.Dp(3)), 0), Max: size}.Push(gtx.Ops).Pop()
			pointer.CursorColResize.Add(gtx.Ops)
			ed.panelDrag.Add(gtx.Ops)
			event.Op(gtx.Ops, &ed.panelDrag)
			return layout.Dimensions{Size: size}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = ed.panelShown
			gtx.Constraints.Max.X = ed.panelShown
			return ed.layoutPanel(gtx, th, host)
		}),
	)
	if ed.redraw || ed.viewSig() != shown {
		ed.redraw = false
		gtx.Execute(op.InvalidateCmd{})
	}
	if ed.saveDue || ed.saveFailed.Load() {
		gtx.Execute(op.InvalidateCmd{At: ed.nextAutosave})
	}
	return dims
}

func kindColor(k NodeKind) color.NRGBA {
	switch k {
	case KindStart:
		return color.NRGBA{R: 70, G: 190, B: 100, A: 255}
	case KindRequest:
		return theme.Accent
	case KindWSRequest:
		return color.NRGBA{R: 255, G: 145, B: 80, A: 255}
	case KindWSSend:
		return color.NRGBA{R: 255, G: 190, B: 130, A: 255}
	case KindGQLRequest:
		return color.NRGBA{R: 225, G: 70, B: 155, A: 255}
	case KindCondition:
		return color.NRGBA{R: 186, G: 85, B: 211, A: 255}
	case KindLoop:
		return color.NRGBA{R: 255, G: 180, B: 0, A: 255}
	case KindDelay:
		return color.NRGBA{R: 13, G: 184, B: 214, A: 255}
	case KindSetVar:
		return color.NRGBA{R: 90, G: 200, B: 170, A: 255}
	case KindNote:
		return color.NRGBA{R: 200, G: 190, B: 120, A: 255}
	}
	return theme.FgMuted
}

func (ed *Editor) portPos(n *Node, side string) f32.Point {
	w, h := ed.nodeWH(n)
	switch side {
	case SideLeft:
		return f32.Pt(n.X, n.Y+ed.nodeH/2)
	case SideTop:
		return f32.Pt(n.X+w/2, n.Y)
	case SideBottom:
		return f32.Pt(n.X+w/2, n.Y+h)
	}
	return f32.Pt(n.X+w, n.Y+ed.nodeH/2)
}

func (ed *Editor) inPort(n *Node) f32.Point {
	return ed.portPos(n, SideLeft)
}

func (ed *Editor) inPortSide(n *Node, side string) f32.Point {
	return ed.portPos(n, normToSide(side))
}

func (ed *Editor) outPortBottom(n *Node) f32.Point {
	return ed.portPos(n, SideBottom)
}

func (ed *Editor) outPortSide(n *Node, side string) f32.Point {
	if n.Kind == KindCondition {
		return ed.outPort(n)
	}
	return ed.portPos(n, normFromSide(side))
}

func (ed *Editor) edgeGeom(e *Edge, from, to *Node) (p0, p1, o0, o1 f32.Point) {
	if from.Kind == KindCondition {
		p0 = ed.edgeOutPos(e, from)
		o0 = f32.Pt(1, 0)
	} else {
		side := normFromSide(e.FromSide)
		p0 = ed.portPos(from, side)
		o0 = sideNormal(side)
	}
	toSide := normToSide(e.ToSide)
	p1 = ed.portPos(to, toSide)
	o1 = sideNormal(toSide)
	return
}

func (ed *Editor) edgesAtPort(n *Node, side string) []*Edge {
	var out []*Edge
	for _, e := range ed.Scenario.Edges {
		switch {
		case e.From == n.ID && n.Kind != KindCondition && normFromSide(e.FromSide) == side:
			out = append(out, e)
		case e.To == n.ID && normToSide(e.ToSide) == side:
			out = append(out, e)
		}
	}
	return out
}

func (ed *Editor) nearestSide(n *Node, pt f32.Point) (string, float32) {
	best := ""
	bestD := float32(math.MaxFloat32)
	for _, side := range allSides {
		if n.Kind == KindCondition && side == SideRight {
			continue
		}
		if d := dist(pt, ed.toScreen(ed.portPos(n, side))); d < bestD {
			best, bestD = side, d
		}
	}
	return best, bestD
}

func (ed *Editor) hitR() float32 {
	r := ed.portHit
	switch {
	case ed.zoom < 1:
		r *= ed.zoom
		if min := ed.portHit * 0.5; r < min {
			r = min
		}
	case ed.zoom > 1:
		if drawn := ed.portHit*5/12*ed.zoom + ed.portHit*0.25; drawn > r {
			r = drawn
		}
	}
	return r
}

func (ed *Editor) slop() float32 {
	if s := ed.portHit / 3; s > 2 {
		return s
	}
	return 2
}

func (ed *Editor) portAt(n *Node, pt f32.Point) (string, bool) {
	side, d := ed.nearestSide(n, pt)
	if side == "" {
		return "", false
	}
	limit := ed.hitR()
	sp, nw, nh := ed.nodeScreenRect(n)
	if pt.X > sp.X && pt.X < sp.X+nw && pt.Y > sp.Y && pt.Y < sp.Y+nh {
		if in := ed.portHit*5/12*ed.zoom + ed.portHit/4; in < limit {
			limit = in
		}
	}
	return side, d <= limit
}

func (ed *Editor) armGrab(e *Edge, free bool, pt f32.Point) {
	ed.grabPending = e
	ed.grabFree = free
	ed.grabStart = pt
	ed.selEdgeID = e.ID
	ed.selNodeID = ""
	ed.selected = make(map[string]bool)
	ed.mode = modeProps
}

func (ed *Editor) outEdges(n *Node) []*Edge {
	var out []*Edge
	for _, e := range ed.Scenario.Edges {
		if e.From == n.ID {
			out = append(out, e)
		}
	}
	return out
}

func (ed *Editor) outSlots(n *Node) int {
	if n.Kind != KindCondition {
		return 1
	}
	return len(ed.outEdges(n)) + 1
}

func (ed *Editor) outPortAt(n *Node, slot int) f32.Point {
	w, _ := ed.nodeWH(n)
	total := ed.outSlots(n)
	if total <= 1 {
		return f32.Pt(n.X+w, n.Y+ed.nodeH/2)
	}
	frac := float32(slot+1) / float32(total+1)
	return f32.Pt(n.X+w, n.Y+ed.condSpan(n)*frac)
}

func (ed *Editor) outPort(n *Node) f32.Point {
	return ed.outPortAt(n, ed.outSlots(n)-1)
}

func (ed *Editor) edgeOutPos(e *Edge, from *Node) f32.Point {
	if from.Kind != KindCondition {
		return ed.outPortAt(from, 0)
	}
	for i, oe := range ed.outEdges(from) {
		if oe.ID == e.ID {
			return ed.outPortAt(from, i)
		}
	}
	return ed.outPort(from)
}

func collectPlaceholders(s string, out map[string]bool) {
	for i := 0; ; {
		start, end, ok := widgets.FindVar(s, i)
		if !ok {
			return
		}
		name := strings.TrimSpace(s[start+2 : end-2])
		if name != "" && !faker.IsDynamic(name) {
			out[name] = true
		}
		i = end
	}
}

func (ed *Editor) missingVars(n *Node) []string {
	used := n.placeholders()
	if len(used) == 0 {
		return nil
	}
	env, known := ed.frameEnvs[n.EnvID]
	if !known {
		env = ed.frameEnvs[""]
	}
	var missing []string
	for _, name := range used {
		if ed.setVarNames[name] || strings.HasPrefix(name, "loop.") {
			continue
		}
		if _, ok := env[name]; ok {
			continue
		}
		missing = append(missing, name)
	}
	return missing
}

func dist(a, b f32.Point) float32 {
	dx := a.X - b.X
	dy := a.Y - b.Y
	return float32(math.Hypot(float64(dx), float64(dy)))
}

func bezierAt(p0, c0, c1, p1 f32.Point, t float32) f32.Point {
	u := 1 - t
	a := u * u * u
	b := 3 * u * u * t
	c := 3 * u * t * t
	d := t * t * t
	return f32.Pt(
		a*p0.X+b*c0.X+c*c1.X+d*p1.X,
		a*p0.Y+b*c0.Y+c*c1.Y+d*p1.Y,
	)
}

func (ed *Editor) edgeControls(p0, p1 f32.Point) (f32.Point, f32.Point) {
	dx := float32(math.Abs(float64(p1.X-p0.X))) / 2
	if min := ed.zdp(48); dx < min {
		dx = min
	}
	return f32.Pt(p0.X+dx, p0.Y), f32.Pt(p1.X-dx, p1.Y)
}

func (ed *Editor) edgeControlsDir(p0, p1, o0, o1 f32.Point) (f32.Point, f32.Point) {
	min := ed.zdp(48)
	k := func(o f32.Point) float32 {
		var d float32
		if o.X != 0 {
			d = float32(math.Abs(float64(p1.X-p0.X))) / 2
		} else {
			d = float32(math.Abs(float64(p1.Y-p0.Y))) / 2
		}
		if d < min {
			d = min
		}
		return d
	}
	k0, k1 := k(o0), k(o1)
	return f32.Pt(p0.X+o0.X*k0, p0.Y+o0.Y*k0), f32.Pt(p1.X+o1.X*k1, p1.Y+o1.Y*k1)
}

func (ed *Editor) syncBodyEditors() {
	for _, n := range ed.Scenario.Nodes {
		if n.HasBodyBox() {
			n.canvasBodyEditor()
		}
	}
}

func (ed *Editor) layoutCanvas(gtx layout.Context, th *material.Theme, host *Host) layout.Dimensions {
	size := gtx.Constraints.Max
	ed.canvasSize = size
	ed.syncBodyEditors()
	ed.handleToolbarEvents(gtx)
	ed.pxDp = gtx.Metric.PxPerDp
	ed.nodeW, ed.nodeH = defNodeW, defNodeH
	ed.portHit = float32(gtx.Dp(unit.Dp(12)))
	ed.onePx = float32(gtx.Dp(unit.Dp(1)))
	ed.spK = 1
	if m := gtx.Metric; m.PxPerDp > 0 && m.PxPerSp > m.PxPerDp*canvasSpMax {
		ed.spK = m.PxPerDp * canvasSpMax / m.PxPerSp
	}

	ed.maybeFitOnShow()

	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: ed},
			key.Filter{Focus: ed, Name: key.NameDeleteForward},
			key.Filter{Focus: ed, Name: key.NameDeleteBackward},
			key.Filter{Focus: ed, Name: key.NameEscape},
			key.Filter{Focus: ed, Name: "A", Required: key.ModShortcut},
			key.Filter{Focus: ed, Name: "C", Required: key.ModShortcut},
			key.Filter{Focus: ed, Name: "V", Required: key.ModShortcut},
			key.Filter{Focus: ed, Name: "D", Required: key.ModShortcut},
			key.Filter{Focus: ed, Name: "Z", Required: key.ModShortcut, Optional: key.ModShift},
			key.Filter{Focus: ed, Name: "Y", Required: key.ModShortcut},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case "Z":
			if e.Modifiers.Contain(key.ModShift) {
				ed.Redo()
			} else {
				ed.Undo()
			}
		case "Y":
			ed.Redo()
		case key.NameDeleteForward, key.NameDeleteBackward:
			ed.deleteSelection()
		case key.NameEscape:
			ed.cancelInteraction()
		case "A":
			ed.selected = make(map[string]bool)
			for _, n := range ed.Scenario.Nodes {
				ed.selected[n.ID] = true
				ed.selNodeID = n.ID
			}
			ed.selEdgeID = ""
		case "C":
			ed.copySelection()
		case "V":
			ed.paste()
		case "D":
			ed.duplicateSelection()
		}
	}

	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  ed,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll | pointer.Move | pointer.Enter | pointer.Leave,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
		})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Move, pointer.Enter:
			ed.setHover(e.Position)
		case pointer.Leave:
			ed.hoverOn = false
		case pointer.Press:
			ed.onPress(e)
		case pointer.Drag:
			ed.onDrag(e.Position)
		case pointer.Release:
			ed.onRelease(e.Position)
		case pointer.Cancel:
			ed.onCancel()
		case pointer.Scroll:
			if p := ed.probeAt(e.Position); p.kind == probeBodyText {
				if b := p.node.canvasEd.GetScrollBounds(); b.Max.Y > b.Min.Y {
					break
				}
			}
			notches := ed.wheelNotches(e.Scroll.Y)
			if notches != 0 {
				if e.Modifiers.Contain(key.ModCtrl) || e.Modifiers.Contain(key.ModShortcut) {
					notches *= 3
				}
				ed.zoomByNotches(e.Position, notches)
			}
		}
	}

	if ed.wantFocus {
		ed.wantFocus = false
		gtx.Execute(key.FocusCmd{Tag: ed})
	}

	ed.refreshHoverNode()

	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: size}.Op())
	ed.drawGrid(gtx, size)
	event.Op(gtx.Ops, ed)
	cur, hasCur := ed.canvasCursor()
	if hasCur {
		cur.Add(gtx.Ops)
	}

	for _, n := range ed.Scenario.Nodes {
		if n.Kind == KindLoop {
			ed.drawNode(gtx, th, n)
		}
	}
	for _, e := range ed.Scenario.Edges {
		ed.drawEdge(gtx, th, e)
	}
	for _, n := range ed.Scenario.Nodes {
		if n.Kind != KindLoop {
			ed.drawNode(gtx, th, n)
		}
	}
	ed.drawEdgeHandle(gtx)
	ed.drawConnectPreview(gtx)
	ed.bodyPressID = ""
	ed.drawMarquee(gtx)
	ed.drawDropGhost(gtx, th)
	ed.drawEnvMenu(gtx, th)
	ed.drawViewBadges(gtx, th, size)
	ed.layoutCanvasPalette(gtx, th, size)
	ed.drawWarnTooltip(gtx, th, size)
	if hasCur {
		ed.cursorArea(gtx, cur, size)
	}

	return layout.Dimensions{Size: size}
}

type cursorTag struct {
	ed *Editor
	c  pointer.Cursor
}

func (ed *Editor) canvasCursor() (pointer.Cursor, bool) {
	switch {
	case ed.resizeNodeID != "":
		return ed.resizeEdge.cursor(), true
	case ed.panning || (ed.dragNodeID != "" && ed.dragMoved) || ed.grabPending != nil || ed.reconnectEdge != nil:
		return pointer.CursorGrabbing, true
	case ed.connecting():
		return pointer.CursorCrosshair, true
	case ed.hoverOn && !ed.interacting():
		return ed.hover.cursor()
	}
	return pointer.CursorDefault, false
}

func (ed *Editor) cursorArea(gtx layout.Context, c pointer.Cursor, size image.Point) {
	tag := cursorTag{ed, c}
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Enter | pointer.Leave}); !ok {
			break
		}
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
}

func (ed *Editor) handleToolbarEvents(gtx layout.Context) {
	for i, it := range ed.paletteItems() {
		ed.handlePaletteItemEvents(gtx, i, it)
	}
	for ed.customBtn.Clicked(gtx) {
		ed.customMenuOpen = !ed.customMenuOpen
	}
	blocks := ed.blocks()
	live := make(map[string]bool, len(blocks))
	for i, b := range blocks {
		live[b.ID] = true
		ed.handleBlockItemEvents(gtx, i, b)
	}
	for id := range ed.blockRows {
		if !live[id] {
			delete(ed.blockRows, id)
		}
	}
}

func (ed *Editor) layoutCanvasPalette(gtx layout.Context, th *material.Theme, size image.Point) {
	items := ed.paletteItems()
	pad := gtx.Dp(unit.Dp(6))
	gap := gtx.Dp(unit.Dp(4))
	lblSp := unit.Sp(10)
	btnH := textRowH(gtx, 26, lblSp)
	padX := gtx.Dp(unit.Dp(8))
	isz := gtx.Dp(unit.Dp(14))
	maxW := size.X - pad*2
	if maxW <= 0 {
		return
	}
	const customLabel = "Custom"
	widths := make([]int, len(items)+1)
	for i, it := range items {
		widths[i] = padX + isz + gap + widgets.MeasureTextWidthCached(gtx, th, lblSp, font.Font{}, it.title) + padX
	}
	widths[len(items)] = padX + isz + gap + widgets.MeasureTextWidthCached(gtx, th, lblSp, font.Font{}, customLabel) + padX
	var rows [][]int
	var cur []int
	used := 0
	for i, w := range widths {
		if len(cur) > 0 && used+gap+w > maxW {
			rows = append(rows, cur)
			cur, used = nil, 0
		}
		if len(cur) > 0 {
			used += gap
		}
		cur = append(cur, i)
		used += w
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	y := size.Y - pad - btnH
	ed.paletteBar = image.Rectangle{}
	button := func(rect image.Rectangle, clk *widget.Clickable, dragTag *bool, ic *widget.Icon, col color.NRGBA, title string, active bool) {
		defer op.Offset(rect.Min).Push(gtx.Ops).Pop()
		g := gtx
		g.Constraints = layout.Exact(rect.Size())
		clk.Layout(g, func(g layout.Context) layout.Dimensions {
			bg := theme.BgPopup
			fg := theme.FgMuted
			if clk.Hovered() || active {
				bg = theme.BgHover
				fg = theme.Fg
			}
			box := image.Rectangle{Max: rect.Size()}
			rr := g.Dp(unit.Dp(4))
			paint.FillShape(g.Ops, bg, clip.UniformRRect(box, rr).Op(g.Ops))
			paint.FillShape(g.Ops, theme.BorderSubtle, clip.Stroke{Path: clip.UniformRRect(box, rr).Path(g.Ops), Width: 1}.Op())
			defer clip.Rect(box).Push(g.Ops).Pop()
			if dragTag != nil {
				event.Op(g.Ops, dragTag)
			}
			pointer.CursorPointer.Add(g.Ops)
			func() {
				defer op.Offset(image.Pt(padX, (btnH-isz)/2)).Push(g.Ops).Pop()
				ig := g
				ig.Constraints.Min = image.Pt(isz, isz)
				ig.Constraints.Max = ig.Constraints.Min
				ic.Layout(ig, col)
			}()
			ed.drawText(g, th, image.Pt(padX+isz+gap, (btnH-g.Sp(lblSp))/2-1), rect.Dx(), lblSp, title, fg)
			return layout.Dimensions{Size: rect.Size()}
		})
	}
	for r := len(rows) - 1; r >= 0; r-- {
		x := pad
		for _, i := range rows[r] {
			w := widths[i]
			rect := image.Rect(x, y, x+w, y+btnH)
			ed.paletteBar = ed.paletteBar.Union(rect)
			if i == len(items) {
				ed.customRect = rect
				button(rect, &ed.customBtn, nil, widgets.IconFlow, accentMark(), customLabel, ed.customMenuOpen)
			} else {
				it := items[i]
				ed.paletteRects[i] = rect
				button(rect, &ed.addBtns[i], &ed.palDragTags[i], it.icon, kindIcon(it.kind), it.title, false)
			}
			x += w + gap
		}
		y -= btnH + gap
	}
	ed.customPopup = image.Rectangle{}
	if ed.customMenuOpen {
		ed.layoutCustomMenu(gtx, th, size)
	}
}

func (ed *Editor) layoutCustomMenu(gtx layout.Context, th *material.Theme, size image.Point) {
	blocks := ed.blocks()
	rowH := textRowH(gtx, 28, unit.Sp(12))
	pad := gtx.Dp(unit.Dp(4))
	gap := gtx.Dp(unit.Dp(4))
	maxH := ed.customRect.Min.Y - gap - pad
	if min := rowH + 2*pad; maxH < min {
		maxH = min
	}
	ed.customList.Axis = layout.Vertical
	listSize := image.Point{}
	row := func(gtx layout.Context, i int) layout.Dimensions {
		b := blocks[i]
		row := ed.blockRow(b.ID)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		rect := image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, rowH)}
		if row.btn.Hovered() || row.del.Hovered() {
			paint.FillShape(gtx.Ops, theme.BgHover, clip.Rect(rect).Op())
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return row.btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, rowH)
					box := image.Rectangle{Max: gtx.Constraints.Min}
					defer clip.Rect(box).Push(gtx.Ops).Pop()
					event.Op(gtx.Ops, &row.drag)
					pointer.CursorPointer.Add(gtx.Ops)
					stripe := image.Rect(0, pad, gtx.Dp(unit.Dp(3)), rowH-pad)
					paint.FillShape(gtx.Ops, theme.Accent, clip.Rect(stripe).Op())
					name := b.Name
					if name == "" {
						name = "Block"
					}
					ed.drawText(gtx, th, image.Pt(gtx.Dp(unit.Dp(12)), (rowH-gtx.Sp(unit.Sp(12)))/2-1), box.Dx()-gtx.Dp(unit.Dp(16)), unit.Sp(12), name, theme.Fg)
					return layout.Dimensions{Size: box.Max}
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return row.del.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						box := gtx.Dp(unit.Dp(22))
						s := gtx.Dp(unit.Dp(14))
						col := theme.FgDim
						if row.del.Hovered() {
							col = blockDeleteIcon()
							paint.FillShape(gtx.Ops, blockDeleteFill(), clip.UniformRRect(image.Rectangle{Max: image.Pt(box, box)}, gtx.Dp(unit.Dp(4))).Op(gtx.Ops))
						}
						pointer.CursorPointer.Add(gtx.Ops)
						off := op.Offset(image.Pt((box-s)/2, (box-s)/2)).Push(gtx.Ops)
						gtx.Constraints.Min = image.Pt(s, s)
						gtx.Constraints.Max = gtx.Constraints.Min
						widgets.IconClose.Layout(gtx, col)
						off.Pop()
						return layout.Dimensions{Size: image.Pt(box, box)}
					})
				})
			}),
		)
	}
	content := func(gtx layout.Context) layout.Dimensions {
		if len(blocks) == 0 {
			return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(11), "No custom widgets yet. Select nodes and save them as a block.")
				lbl.Color = theme.FgDim
				return lbl.Layout(gtx)
			})
		}
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			if h := maxH - 2*pad; h < gtx.Constraints.Max.Y {
				gtx.Constraints.Max.Y = h
			}
			d := scrollList(gtx, th, &ed.customList, len(blocks), row)
			listSize = d.Size
			return d
		})
	}
	anchor := widgets.MenuAnchor{Pt: image.Pt(ed.customRect.Min.X, ed.customRect.Min.Y-gap), AlignBottom: true, Clamp: size}
	mg := gtx
	if maxW := gtx.Dp(unit.Dp(260)); mg.Constraints.Max.X > maxW {
		mg.Constraints.Max.X = maxW
	}
	dims := widgets.DeferMenuSurfaceAt(mg, &ed.customMenuOpen, anchor, widgets.MenuMinWidthDp, content)
	origin := anchor.Resolve(dims.Size)
	ed.customPopup = image.Rectangle{Min: origin, Max: origin.Add(dims.Size)}
	ed.customRows = append(ed.customRows[:0], make([]image.Rectangle, len(blocks))...)
	ed.customRowOrig = append(ed.customRowOrig[:0], make([]image.Point, len(blocks))...)
	view := image.Rectangle{Min: origin.Add(image.Pt(0, pad)), Max: origin.Add(image.Pt(listSize.X, pad+listSize.Y))}
	pos := ed.customList.Position
	for k := 0; k < pos.Count; k++ {
		i := pos.First + k
		if i >= len(blocks) {
			break
		}
		y := view.Min.Y + k*rowH - pos.Offset
		ed.customRowOrig[i] = image.Pt(view.Min.X, y)
		ed.customRows[i] = image.Rect(view.Min.X, y, view.Max.X, y+rowH).Intersect(view)
	}
}

func (ed *Editor) drawConnectPreview(gtx layout.Context) {
	var p0, p1, o0, o1 f32.Point
	if from := ed.connectingNode(); from != nil {
		if from.Kind == KindCondition {
			p0 = ed.toScreen(ed.outPort(from))
			o0 = f32.Pt(1, 0)
		} else {
			p0 = ed.toScreen(ed.portPos(from, ed.connectFromSide))
			o0 = sideNormal(ed.connectFromSide)
		}
		p1 = ed.toScreen(ed.connectPos)
		o1 = f32.Pt(-o0.X, -o0.Y)
	} else if to := ed.Scenario.NodeByID(ed.connectToID); to != nil {
		p1 = ed.toScreen(ed.portPos(to, ed.connectToSide))
		o1 = sideNormal(ed.connectToSide)
		p0 = ed.toScreen(ed.connectPos)
		o0 = f32.Pt(-o1.X, -o1.Y)
	} else {
		return
	}
	c0, c1 := ed.edgeControlsDir(p0, p1, o0, o1)
	end := p1
	if ed.connectToID != "" {
		end = ed.arrowBase(gtx, p1, o1)
	}
	ed.strokeBezier(gtx, p0, c0, c1, end, accentMark(), float32(gtx.Dp(unit.Dp(2)))*ed.zoom)
	if ed.connectToID != "" {
		ed.drawArrowHead(gtx, p1, o1, accentMark())
	}
}

func (ed *Editor) drawEnvMenu(gtx layout.Context, th *material.Theme) {
	ed.envMenuRect = image.Rectangle{}
	if ed.envMenuNodeID == "" || len(ed.envOpts) == 0 {
		return
	}
	n := ed.Scenario.NodeByID(ed.envMenuNodeID)
	if n == nil {
		ed.envMenuNodeID = ""
		return
	}

	if len(ed.envMenuBtns) < len(ed.envOpts) {
		ed.envMenuBtns = make([]widget.Clickable, len(ed.envOpts))
	}
	picked := false
	for i, o := range ed.envOpts {
		i, o := i, o
		for ed.envMenuBtns[i].Clicked(gtx) {
			if n.EnvID != o.ID {
				ed.pushHistory()
				n.EnvID = o.ID
			}
			picked = true
		}
	}
	if picked {
		ed.envMenuNodeID = ""
		return
	}

	items := make([]widgets.MenuItem, len(ed.envOpts))
	for i, o := range ed.envOpts {
		name := o.Name
		if o.ID == "" {
			name = "Active environment"
		}
		items[i] = widgets.MenuItem{
			Label:   name,
			Click:   &ed.envMenuBtns[i],
			Checked: n.EnvID == o.ID,
		}
	}

	c0, c1 := ed.envChipRect(n)
	gap := gtx.Dp(unit.Dp(2))
	ed.envMenuRect = ed.fitMenu(gtx, th, &ed.envMenuNodeID, &ed.envMenuList, items, menuFit{
		x:      int(c0.X),
		below:  int(c1.Y) + gap,
		above:  int(c0.Y) - gap,
		top:    0,
		bottom: ed.canvasSize.Y,
		clampX: ed.canvasSize.X,
	})
}

func (ed *Editor) drawDropGhost(gtx layout.Context, th *material.Theme) {
	var pos f32.Point
	switch {
	case ed.palDragActive:
		gp := widgets.GlobalPointerPos
		pos = f32.Pt(gp.X-float32(ed.canvasOrig.X), gp.Y-float32(ed.canvasOrig.Y))
		ed.ensureKindGhost(ed.palDragKind, "")
	case ed.blockDragActive:
		gp := ed.blockDragWin
		pos = f32.Pt(gp.X-float32(ed.canvasOrig.X), gp.Y-float32(ed.canvasOrig.Y))
		ed.ensureBlockGhost(ed.blockDragID, ed.blockDragName)
	case ed.extDrag:
		pos = f32.Pt(ed.extDragPos.X-float32(ed.canvasOrig.X), ed.extDragPos.Y-float32(ed.canvasOrig.Y))
		ed.ensureKindGhost(KindRequest, ed.extDragLabel)
	default:
		ed.clearGhost()
		return
	}
	if pos.X < 0 || pos.Y < 0 || pos.X > float32(ed.canvasSize.X) || pos.Y > float32(ed.canvasSize.Y) {
		return
	}
	at := ed.toWorld(pos)
	for i, n := range ed.ghostNodes {
		n.X = at.X + ed.ghostRel[i].X
		n.Y = at.Y + ed.ghostRel[i].Y
		ed.drawNode(gtx, th, n)
	}
}

func (ed *Editor) clearGhost() {
	ed.ghostNodes = nil
	ed.ghostRel = nil
	ed.ghostKind = 0
	ed.ghostLabel = ""
	ed.ghostBlock = ""
}

func (ed *Editor) ensureKindGhost(kind NodeKind, label string) {
	if ed.ghostBlock == "" && ed.ghostKind == kind && ed.ghostLabel == label && len(ed.ghostNodes) == 1 {
		return
	}
	ed.clearGhost()
	n := ed.newNodeAt(kind, 0, 0)
	n.ID = "ghost"
	if label != "" {
		n.NameEd.SetText(label)
	}
	ed.ghostKind = kind
	ed.ghostLabel = label
	ed.ghostNodes = []*Node{n}
	ed.ghostRel = []f32.Point{f32.Pt(-ed.nodeW/2, -ed.nodeH/2)}
}

func (ed *Editor) ensureBlockGhost(id, name string) {
	if ed.ghostBlock == id && len(ed.ghostNodes) > 0 {
		return
	}
	ed.clearGhost()
	dto, err := LoadBlock(id)
	if err != nil || len(dto.Nodes) == 0 {
		ed.ensureKindGhost(KindNote, name)
		ed.ghostBlock = id
		return
	}
	minX, minY := dto.Nodes[0].X, dto.Nodes[0].Y
	maxX, maxY := dto.Nodes[0].X, dto.Nodes[0].Y
	for _, nd := range dto.Nodes {
		if nd.X < minX {
			minX = nd.X
		}
		if nd.Y < minY {
			minY = nd.Y
		}
		if nd.X > maxX {
			maxX = nd.X
		}
		if nd.Y > maxY {
			maxY = nd.Y
		}
	}
	offX := -(minX + maxX + ed.nodeW) / 2
	offY := -(minY + maxY + ed.nodeH) / 2
	for i, nd := range dto.Nodes {
		if NodeKind(nd.Kind) == KindStart {
			continue
		}
		n := nodeFromDTO(nd)
		n.ID = "ghost:" + itoa(i)
		ed.ghostNodes = append(ed.ghostNodes, n)
		ed.ghostRel = append(ed.ghostRel, f32.Pt(nd.X+offX, nd.Y+offY))
	}
	ed.ghostBlock = id
}

func zoomLevelBounds() (int, int) {
	lo := int(math.Ceil(math.Log(minZoom) / math.Log(zoomStep)))
	hi := int(math.Floor(math.Log(maxZoom) / math.Log(zoomStep)))
	return lo, hi
}

func (ed *Editor) zoomByNotches(pt f32.Point, notches int) {
	if notches == 0 {
		return
	}
	lo, hi := zoomLevelBounds()
	level := int(math.Round(math.Log(float64(ed.zoom)) / math.Log(zoomStep)))
	level += notches
	if level < lo {
		level = lo
	}
	if level > hi {
		level = hi
	}
	nz := float32(math.Pow(zoomStep, float64(level)))
	if nz == ed.zoom {
		return
	}
	ratio := nz / ed.zoom
	k := ed.scale()
	at := f32.Pt(pt.X/k, pt.Y/k)
	np := f32.Pt(at.X-(at.X-ed.pan.X)*ratio, at.Y-(at.Y-ed.pan.Y)*ratio)
	if ed.panning {
		ed.panOrigin = ed.panOrigin.Add(np.Sub(ed.pan))
	}
	ed.pan = np
	ed.setZoom(nz)
}

const wheelNotch = 120

func (ed *Editor) wheelNotches(dy float32) int {
	if dy == 0 {
		return 0
	}
	if (dy > 0) != (ed.wheelAcc > 0) {
		ed.wheelAcc = 0
	}
	ed.wheelAcc += dy
	n := int(ed.wheelAcc / wheelNotch)
	ed.wheelAcc -= float32(n) * wheelNotch
	return -n
}

func (ed *Editor) setZoom(z float32) {
	if z == ed.zoom || ed.zoom <= 0 {
		ed.zoom = z
		return
	}
	ed.zoom = z
	for _, n := range ed.Scenario.Nodes {
		if !n.HasBodyBox() {
			continue
		}
		n.bodyScrollPending = true
	}
}

func (ed *Editor) setHover(pt f32.Point) {
	ed.hoverPos = pt
	ed.hoverOn = true
}

func (ed *Editor) nodeHoverHit(n *Node, pt f32.Point) bool {
	sp, nw, nh := ed.nodeScreenRect(n)
	if n.Kind == KindLoop {
		nh = ed.nodeH * ed.worldPx()
	}
	m := ed.portHit
	if r := ed.hitR(); r > m {
		m = r
	}
	if pt.X >= sp.X-m && pt.X <= sp.X+nw+m && pt.Y >= sp.Y-m && pt.Y <= sp.Y+nh+m {
		return true
	}
	if n.Kind == KindLoop {
		return dist(pt, ed.toScreen(ed.outPortBottom(n))) <= m
	}
	return false
}

func (ed *Editor) chromeAt(pp image.Point) bool {
	if pp.In(ed.fitBadge) || pp.In(ed.zoomBadge) || ed.overPalette(pp) {
		return true
	}
	if ed.customMenuOpen && pp.In(ed.customPopup) {
		return true
	}
	return ed.envMenuNodeID != "" && pp.In(ed.envMenuRect)
}

func (ed *Editor) nodeRectHit(n *Node, pt f32.Point) bool {
	sp, nw, nh := ed.nodeScreenRect(n)
	return pt.X >= sp.X && pt.X <= sp.X+nw && pt.Y >= sp.Y && pt.Y <= sp.Y+nh
}

type probeKind int

const (
	probeNone probeKind = iota
	probeChrome
	probeChip
	probeBodyText
	probePortStart
	probePortGrab
	probeResize
	probeNode
	probeEdge
	probeEdgeEnd
)

type probe struct {
	kind   probeKind
	node   *Node
	edge   *Edge
	toEnd  bool
	resize resizeEdge
}

func (p probe) cursor() (pointer.Cursor, bool) {
	switch p.kind {
	case probeChip, probeEdge:
		return pointer.CursorPointer, true
	case probePortStart:
		return pointer.CursorCrosshair, true
	case probePortGrab, probeEdgeEnd:
		return pointer.CursorGrab, true
	case probeResize:
		return p.resize.cursor(), true
	}
	return pointer.CursorDefault, false
}

func (ed *Editor) probePorts(n *Node, pt f32.Point) probeKind {
	if !n.HasPorts() {
		return probeNone
	}
	if n.Kind == KindCondition {
		outs := ed.outEdges(n)
		hit := ed.condSlotHit(n)
		if dist(pt, ed.toScreen(ed.outPortAt(n, len(outs)))) <= hit {
			return probePortStart
		}
		for i := range outs {
			if dist(pt, ed.toScreen(ed.outPortAt(n, i))) <= hit {
				return probePortGrab
			}
		}
	}
	side, ok := ed.portAt(n, pt)
	if !ok {
		return probeNone
	}
	if len(ed.edgesAtPort(n, side)) > 0 {
		return probePortGrab
	}
	if ed.canStartOut(n) {
		return probePortStart
	}
	return probeNone
}

func (ed *Editor) probeNodeAt(n *Node, pt f32.Point) (probe, bool) {
	pp := image.Pt(int(pt.X), int(pt.Y))
	loop := n.Kind == KindLoop
	if !loop {
		if ed.chipHit(n, pt) {
			return probe{kind: probeChip, node: n}, true
		}
		if ed.inBodyText(n, pp) {
			return probe{kind: probeBodyText, node: n}, true
		}
	}
	if k := ed.probePorts(n, pt); k != probeNone {
		return probe{kind: k, node: n}, true
	}
	if _, onPort := ed.portAt(n, pt); onPort {
		return probe{kind: probeNode, node: n}, true
	}
	if e, ok := ed.resizeEdgeHit(n, pt); ok {
		return probe{kind: probeResize, node: n, resize: e}, true
	}
	sp, nw, nh := ed.nodeScreenRect(n)
	if loop {
		nh = ed.nodeH * ed.worldPx()
	}
	if pt.X >= sp.X && pt.X <= sp.X+nw && pt.Y >= sp.Y && pt.Y <= sp.Y+nh {
		return probe{kind: probeNode, node: n}, true
	}
	return probe{}, false
}

func (ed *Editor) probeAt(pt f32.Point) probe {
	if ed.chromeAt(image.Pt(int(pt.X), int(pt.Y))) {
		return probe{kind: probeChrome}
	}
	nodes := ed.Scenario.Nodes
	for i := len(nodes) - 1; i >= 0; i-- {
		if n := nodes[i]; n.Kind != KindLoop {
			if p, ok := ed.probeNodeAt(n, pt); ok {
				return p
			}
		}
	}
	if e, t := ed.edgeHit(pt); e != nil {
		switch {
		case t >= 0.8:
			return probe{kind: probeEdgeEnd, edge: e, toEnd: true}
		case t <= 0.2:
			return probe{kind: probeEdgeEnd, edge: e}
		}
		return probe{kind: probeEdge, edge: e}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		if n := nodes[i]; n.Kind == KindLoop {
			if p, ok := ed.probeNodeAt(n, pt); ok {
				return p
			}
		}
	}
	return probe{}
}

func (ed *Editor) hoverNodeAt(pt f32.Point) string {
	if ed.chromeAt(image.Pt(int(pt.X), int(pt.Y))) {
		return ""
	}
	nodes := ed.Scenario.Nodes
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.Kind == KindLoop {
			continue
		}
		if !n.HasPorts() {
			if ed.nodeRectHit(n, pt) {
				return ""
			}
			continue
		}
		if ed.nodeHoverHit(n, pt) {
			return n.ID
		}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.Kind != KindLoop {
			continue
		}
		if ed.nodeHoverHit(n, pt) {
			return n.ID
		}
	}
	return ""
}

func (ed *Editor) refreshHoverNode() {
	ed.hover = probe{}
	ed.dropNodeID, ed.dropSide = "", ""
	if !ed.hoverOn {
		ed.hoverNodeID = ""
		return
	}
	ed.hoverNodeID = ed.hoverNodeAt(ed.hoverPos)
	switch {
	case ed.connecting():
		ed.dropNodeID, ed.dropSide = ed.dropPreview(ed.hoverPos)
	case !ed.interacting() && ed.resizeNodeID == "" && ed.grabPending == nil:
		ed.hover = ed.probeAt(ed.hoverPos)
	}
}

func (ed *Editor) dropPreview(pt f32.Point) (string, string) {
	e := ed.reconnectEdge
	if from := ed.connectingNode(); from != nil {
		n, side := ed.dropTargetAt(pt, from.ID, false)
		if n == nil {
			return "", ""
		}
		capped := e == nil && from.Kind != KindCondition && ed.firstOutEdge(from) != nil
		if capped || ed.Scenario.HasEdge(from.ID, n.ID) {
			return "", ""
		}
		return n.ID, side
	}
	to := ed.Scenario.NodeByID(ed.connectToID)
	if to == nil || e == nil {
		return "", ""
	}
	n, side := ed.dropTargetAt(pt, to.ID, true)
	if n == nil {
		return "", ""
	}
	if (n.Kind != KindCondition && ed.firstOutEdge(n) != nil) || ed.Scenario.HasEdge(n.ID, to.ID) {
		return "", ""
	}
	if n.Kind == KindCondition {
		side = SideRight
	}
	return n.ID, side
}

func (ed *Editor) handleEdge() (*Edge, bool) {
	if e := ed.grabPending; e != nil {
		return e, ed.grabFree
	}
	if ed.hoverOn && ed.hover.kind == probeEdgeEnd {
		return ed.hover.edge, ed.hover.toEnd
	}
	return nil, false
}

func (ed *Editor) drawEdgeHandle(gtx layout.Context) {
	ed.endHandle = image.Rectangle{}
	e, toEnd := ed.handleEdge()
	if e == nil {
		return
	}
	from := ed.Scenario.NodeByID(e.From)
	to := ed.Scenario.NodeByID(e.To)
	if from == nil || to == nil || ed.Scenario.EdgeByID(e.ID) == nil {
		return
	}
	w0, w1, _, _ := ed.edgeGeom(e, from, to)
	p := ed.toScreen(w0)
	if toEnd {
		p = ed.toScreen(w1)
	}
	r := int(ed.zdp(5))
	if min := gtx.Dp(unit.Dp(4)); r < min {
		r = min
	}
	drawPort(gtx, p, r, accentMark(), true)
	ed.endHandle = image.Rect(int(p.X)-r, int(p.Y)-r, int(p.X)+r, int(p.Y)+r)
}

func (ed *Editor) connecting() bool {
	return ed.connectFromID != "" || ed.connectToID != ""
}

func (ed *Editor) anchoredNodeID() string {
	if ed.connectFromID != "" {
		return ed.connectFromID
	}
	return ed.connectToID
}

func (ed *Editor) showPorts(n *Node) bool {
	if !n.HasPorts() {
		return false
	}
	return ed.hoverNodeID == n.ID || ed.anchoredNodeID() == n.ID || ed.dropNodeID == n.ID
}

func (ed *Editor) canStartOut(n *Node) bool {
	return n.HasPorts() && n.Kind != KindCondition && ed.firstOutEdge(n) == nil
}

func (ed *Editor) firstOutEdge(n *Node) *Edge {
	for _, e := range ed.Scenario.Edges {
		if e.From == n.ID {
			return e
		}
	}
	return nil
}

func (ed *Editor) connectingNode() *Node {
	if ed.connectFromID == "" {
		return nil
	}
	return ed.Scenario.NodeByID(ed.connectFromID)
}

func (ed *Editor) nodeScreenRect(n *Node) (f32.Point, float32, float32) {
	sp := ed.toScreen(f32.Pt(n.X, n.Y))
	w, h := ed.nodeWH(n)
	return sp, w * ed.worldPx(), h * ed.worldPx()
}

func (ed *Editor) envChipRect(n *Node) (f32.Point, f32.Point) {
	sp, w, _ := ed.nodeScreenRect(n)
	gap := ed.zdp(4)
	chipH := ed.zdp(16)
	if h := float32(n.chipH); h > chipH {
		chipH = h
	}
	return f32.Pt(sp.X, sp.Y-gap-chipH), f32.Pt(sp.X+w, sp.Y-gap)
}

func (ed *Editor) bodyBoxRect(n *Node) (image.Rectangle, bool) {
	if !n.HasBodyBox() {
		return image.Rectangle{}, false
	}
	sp, w, h := ed.nodeScreenRect(n)
	top := sp.Y + ed.nodeH*ed.worldPx()
	return image.Rect(int(sp.X), int(top), int(sp.X+w), int(sp.Y+h)), true
}

func (ed *Editor) edgePx() int {
	px := ed.onePx
	if px <= 0 {
		px = 1
	}
	edge := int(px*ed.zoom + 0.5)
	if edge < 1 {
		edge = 1
	}
	return edge
}

func (ed *Editor) bodyFieldRect(n *Node) (field, inner image.Rectangle, ok bool) {
	box, ok := ed.bodyBoxRect(n)
	if !ok {
		return field, inner, false
	}
	edge := ed.edgePx()
	field = image.Rect(box.Min.X+edge, box.Min.Y, box.Max.X-edge, box.Max.Y-edge)
	if field.Dx() <= 0 || field.Dy() <= 0 {
		return field, inner, false
	}
	pad := int(ed.zdp(4))
	if pad < 1 {
		pad = 1
	}
	inner = field.Inset(pad)
	return field, inner, inner.Dx() > 0 && inner.Dy() > 0
}

func (ed *Editor) inBodyText(n *Node, pp image.Point) bool {
	_, inner, ok := ed.bodyFieldRect(n)
	return ok && pp.In(inner)
}

func (ed *Editor) pressBody(n *Node) {
	ed.wantFocus = false
	ed.bodyPressID = n.ID
	if !ed.selected[n.ID] {
		ed.selectOnly(n.ID)
	} else {
		ed.selNodeID = n.ID
		ed.selEdgeID = ""
	}
	ed.mode = modeProps
}

func (ed *Editor) chipHit(n *Node, pt f32.Point) bool {
	if !n.Kind.IsRequest() || n.EnvID == "" || n.chipOff {
		return false
	}
	c0, c1 := ed.envChipRect(n)
	right := c1.X
	if n.chipW > 0 {
		right = c0.X + float32(n.chipW)
	}
	return pt.X >= c0.X && pt.X <= right && pt.Y >= c0.Y && pt.Y <= c1.Y
}

func (ed *Editor) envName(id string) string {
	if id == "" {
		return "active env"
	}
	for _, o := range ed.envOpts {
		if o.ID == id {
			return o.Name
		}
	}
	return "missing env"
}

func (ed *Editor) trySelectNode(n *Node, e pointer.Event, w f32.Point, zIdx int) bool {
	if e.Modifiers.Contain(key.ModShift) {
		if ed.selected[n.ID] {
			delete(ed.selected, n.ID)
			if ed.selNodeID == n.ID {
				ed.selNodeID = ""
				for i := len(ed.Scenario.Nodes) - 1; i >= 0; i-- {
					if id := ed.Scenario.Nodes[i].ID; ed.selected[id] {
						ed.selNodeID = id
						break
					}
				}
			}
		} else {
			ed.selected[n.ID] = true
			ed.selNodeID = n.ID
			ed.selEdgeID = ""
		}
		ed.mode = modeProps
		return true
	}
	if !ed.selected[n.ID] {
		ed.selectOnly(n.ID)
	} else {
		ed.selNodeID = n.ID
		ed.selEdgeID = ""
	}
	ed.mode = modeProps
	now := time.Now()
	if n.ID == ed.lastClickID && now.Sub(ed.lastClickAt) < 400*time.Millisecond && n.Kind != KindStart {
		ed.focusNameID = n.ID
	}
	ed.lastClickAt = now
	ed.lastClickID = n.ID
	ed.pendingSnap = ed.encode()
	ed.dragNodeID = n.ID
	ed.dragMoved = false
	ed.dragOff = w.Sub(f32.Pt(n.X, n.Y))
	ed.dragMembers = ed.dragMembers[:0]
	if n.Kind == KindLoop {
		for _, o := range ed.Scenario.Nodes {
			if o.Kind == KindLoop || ed.selected[o.ID] {
				continue
			}
			if loopContains(n, o, ed.nodeW, ed.nodeH) {
				ed.dragMembers = append(ed.dragMembers, o.ID)
			}
		}
	}
	if zIdx >= 0 && n.Kind != KindLoop {
		nodes := ed.Scenario.Nodes
		ed.Scenario.Nodes = append(append(nodes[:zIdx:zIdx], nodes[zIdx+1:]...), n)
	}
	return true
}

func (ed *Editor) condSlotHit(n *Node) float32 {
	hit := ed.hitR()
	if max := ed.condSlotGap(n) * 0.5; hit > max {
		hit = max
	}
	if r := ed.condDotR(n); hit < r {
		hit = r
	}
	return hit
}

func (ed *Editor) grabEdge(e *Edge, freeTarget bool, w f32.Point) {
	ed.pushHistory()
	ed.Scenario.RemoveEdge(e.ID)
	ed.reconnectEdge = e
	ed.connectPos = w
	ed.connectFromID, ed.connectFromSide = "", ""
	ed.connectToID, ed.connectToSide = "", ""
	if freeTarget {
		ed.connectFromID = e.From
		ed.connectFromSide = normFromSide(e.FromSide)
	} else {
		ed.connectToID = e.To
		ed.connectToSide = normToSide(e.ToSide)
	}
	if ed.selEdgeID == e.ID {
		ed.selEdgeID = ""
	}
}

func (ed *Editor) pressCondSlots(n *Node, pt f32.Point, w f32.Point) bool {
	outs := ed.outEdges(n)
	hit := ed.condSlotHit(n)
	if dist(pt, ed.toScreen(ed.outPortAt(n, len(outs)))) <= hit {
		ed.connectFromID = n.ID
		ed.connectFromSide = SideRight
		ed.connectPos = w
		ed.reconnectEdge = nil
		return true
	}
	for i, oe := range outs {
		if dist(pt, ed.toScreen(ed.outPortAt(n, i))) <= hit {
			ed.armGrab(oe, true, pt)
			return true
		}
	}
	return false
}

func (ed *Editor) pressPorts(n *Node, pt f32.Point, w f32.Point) bool {
	if !n.HasPorts() {
		return false
	}
	if n.Kind == KindCondition && ed.pressCondSlots(n, pt, w) {
		return true
	}
	side, ok := ed.portAt(n, pt)
	if !ok {
		return false
	}
	cands := ed.edgesAtPort(n, side)
	if len(cands) == 0 {
		if !ed.canStartOut(n) {
			return false
		}
		ed.connectFromID = n.ID
		ed.connectFromSide = side
		ed.connectPos = w
		ed.reconnectEdge = nil
		return true
	}
	pick := cands[len(cands)-1]
	for _, e := range cands {
		if e.ID == ed.selEdgeID {
			pick = e
			break
		}
	}
	ed.armGrab(pick, pick.To == n.ID, pt)
	return true
}

func (ed *Editor) onPress(e pointer.Event) {
	pt := e.Position
	w := ed.toWorld(pt)
	ed.setHover(pt)
	ed.wantFocus = true

	if e.Buttons.Contain(pointer.ButtonSecondary) || e.Buttons.Contain(pointer.ButtonTertiary) {
		ed.panning = true
		ed.panStart = pt
		ed.panOrigin = ed.pan
		return
	}

	pp := image.Pt(int(pt.X), int(pt.Y))
	if ed.customMenuOpen && pp.In(ed.customPopup) {
		return
	}
	if ed.overPalette(pp) {
		if !pp.In(ed.customRect) {
			ed.customMenuOpen = false
		}
		return
	}
	ed.customMenuOpen = false
	if pp.In(ed.fitBadge) {
		ed.fitView()
		return
	}
	if pp.In(ed.zoomBadge) {
		ed.resetZoom()
		return
	}

	nodes := ed.Scenario.Nodes
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.Kind == KindLoop {
			continue
		}
		if ed.chipHit(n, pt) {
			ed.envMenuNodeID = n.ID
			return
		}
		if ed.inBodyText(n, pp) {
			ed.pressBody(n)
			return
		}
		if ed.pressPorts(n, pt, w) {
			return
		}
		if _, onPort := ed.portAt(n, pt); onPort {
			ed.trySelectNode(n, e, w, i)
			return
		}
		if ed.pressResize(n, pt) {
			return
		}
		if box, ok := ed.bodyBoxRect(n); ok && pp.In(box) {
			ed.pressBody(n)
			return
		}
		sp, nw, nh := ed.nodeScreenRect(n)
		if pt.X >= sp.X && pt.X <= sp.X+nw && pt.Y >= sp.Y && pt.Y <= sp.Y+nh {
			ed.trySelectNode(n, e, w, i)
			return
		}
	}

	if e2, t := ed.edgeHit(pt); e2 != nil {
		ed.armGrab(e2, t >= 0.8, pt)
		if t < 0.8 && t > 0.2 {
			ed.grabPending = nil
		}
		return
	}

	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.Kind != KindLoop {
			continue
		}
		if ed.pressPorts(n, pt, w) {
			return
		}
		if _, onPort := ed.portAt(n, pt); onPort {
			ed.trySelectNode(n, e, w, -1)
			return
		}
		if ed.pressResize(n, pt) {
			return
		}
		sp, nw, _ := ed.nodeScreenRect(n)
		headerH := ed.nodeH * ed.worldPx()
		if pt.X >= sp.X && pt.X <= sp.X+nw && pt.Y >= sp.Y && pt.Y <= sp.Y+headerH {
			ed.trySelectNode(n, e, w, -1)
			return
		}
	}

	ed.marquee = true
	ed.marqueeStart = pt
	ed.marqueeCur = pt
}

func (ed *Editor) overPalette(pp image.Point) bool {
	if pp.In(ed.customRect) {
		return true
	}
	for _, r := range ed.paletteRects {
		if pp.In(r) {
			return true
		}
	}
	return false
}

func (ed *Editor) interacting() bool {
	return ed.connecting() || ed.dragNodeID != "" || ed.panning || ed.marquee
}

type resizeEdge struct{ l, r, t, b bool }

func (e resizeEdge) any() bool { return e.l || e.r || e.t || e.b }

func (e resizeEdge) cursor() pointer.Cursor {
	switch {
	case e.l && e.t:
		return pointer.CursorNorthWestResize
	case e.r && e.b:
		return pointer.CursorSouthEastResize
	case e.r && e.t:
		return pointer.CursorNorthEastResize
	case e.l && e.b:
		return pointer.CursorSouthWestResize
	case e.l || e.r:
		return pointer.CursorEastWestResize
	default:
		return pointer.CursorNorthSouthResize
	}
}

func (ed *Editor) resizeEdgeHit(n *Node, pt f32.Point) (resizeEdge, bool) {
	sp, nw, nh := ed.nodeScreenRect(n)
	var e resizeEdge
	if dist(pt, f32.Pt(sp.X+nw, sp.Y+nh)) <= ed.hitR()*1.2 {
		e.r, e.b = true, true
		return e, true
	}
	m := ed.hitR() * 0.5
	if min := ed.dpx(3); m < min {
		m = min
	}
	if pt.X < sp.X-m || pt.X > sp.X+nw+m || pt.Y < sp.Y-m || pt.Y > sp.Y+nh+m {
		return e, false
	}
	e.l = pt.X <= sp.X+m
	e.r = pt.X >= sp.X+nw-m
	e.t = pt.Y <= sp.Y+m
	e.b = pt.Y >= sp.Y+nh-m
	return e, e.any()
}

func (ed *Editor) resizeEdgeAt(pt f32.Point) (*Node, resizeEdge) {
	if p := ed.probeAt(pt); p.kind == probeResize {
		return p.node, p.resize
	}
	return nil, resizeEdge{}
}

func (ed *Editor) pressResize(n *Node, pt f32.Point) bool {
	e, ok := ed.resizeEdgeHit(n, pt)
	if !ok {
		return false
	}
	w, h := ed.nodeWH(n)
	ed.pendingSnap = ed.encode()
	ed.resizeNodeID = n.ID
	ed.resizeEdge = e
	ed.resizeOrig = [4]float32{n.X, n.Y, w, h}
	ed.resizeStart = ed.toWorld(pt)
	ed.resizeMoved = false
	ed.selectOnly(n.ID)
	ed.mode = modeProps
	return true
}

func (ed *Editor) lastEdgeTo(nodeID string) *Edge {
	for i := len(ed.Scenario.Edges) - 1; i >= 0; i-- {
		if ed.Scenario.Edges[i].To == nodeID {
			return ed.Scenario.Edges[i]
		}
	}
	return nil
}

func (ed *Editor) onDrag(pt f32.Point) {
	ed.setHover(pt)
	if e := ed.grabPending; e != nil {
		if dist(pt, ed.grabStart) <= ed.slop() {
			return
		}
		ed.grabPending = nil
		if ed.Scenario.EdgeByID(e.ID) != nil {
			ed.grabEdge(e, ed.grabFree, ed.toWorld(pt))
		}
	}
	switch {
	case ed.connecting():
		ed.connectPos = ed.toWorld(pt)
	case ed.resizeNodeID != "":
		if n := ed.Scenario.NodeByID(ed.resizeNodeID); n != nil {
			w := ed.toWorld(pt)
			minW, minH := nodeMinSize(n, ed.nodeW, ed.nodeH)
			if span := ed.condSpan(n); minH < span {
				minH = span
			}
			e := ed.resizeEdge
			if !e.any() {
				e.r, e.b = true, true
			}
			ox, oy, ow, oh := ed.resizeOrig[0], ed.resizeOrig[1], ed.resizeOrig[2], ed.resizeOrig[3]
			if ow <= 0 || oh <= 0 {
				ox, oy = n.X, n.Y
				ow, oh = ed.nodeWH(n)
			}
			dx := w.X - ed.resizeStart.X
			dy := w.Y - ed.resizeStart.Y
			nx, ny, nw, nh := ox, oy, ow, oh
			if e.r {
				nw = ow + dx
			}
			if e.l {
				nx = ox + dx
				nw = ow - dx
			}
			if e.b {
				nh = oh + dy
			}
			if e.t {
				ny = oy + dy
				nh = oh - dy
			}
			if nw < minW {
				if e.l {
					nx = ox + ow - minW
				}
				nw = minW
			}
			if nh < minH {
				if e.t {
					ny = oy + oh - minH
				}
				nh = minH
			}
			if nx != n.X || ny != n.Y || nw != n.W || nh != n.H {
				if !ed.resizeMoved {
					ed.commitPending()
				}
				ed.resizeMoved = true
			}
			n.X, n.Y, n.W, n.H = nx, ny, nw, nh
		}
	case ed.dragNodeID != "":
		if n := ed.Scenario.NodeByID(ed.dragNodeID); n != nil {
			w := ed.toWorld(pt).Sub(ed.dragOff)
			dx := w.X - n.X
			dy := w.Y - n.Y
			if dx != 0 || dy != 0 {
				if !ed.dragMoved {
					ed.commitPending()
				}
				ed.dragMoved = true
			}
			n.X = w.X
			n.Y = w.Y
			if ed.selected[n.ID] {
				for _, o := range ed.Scenario.Nodes {
					if o.ID != n.ID && ed.selected[o.ID] {
						o.X += dx
						o.Y += dy
					}
				}
			}
			for _, id := range ed.dragMembers {
				if o := ed.Scenario.NodeByID(id); o != nil {
					o.X += dx
					o.Y += dy
				}
			}
		}
	case ed.panning:
		ed.pan = ed.panOrigin.Add(pt.Sub(ed.panStart).Div(ed.scale()))
	case ed.marquee:
		ed.marqueeCur = pt
		ed.applyMarquee(pt)
	}
}

func (ed *Editor) dropTargetAt(pt f32.Point, exclude string, allowStart bool) (*Node, string) {
	check := func(n *Node) (string, bool) {
		if n.ID == exclude || !n.HasPorts() || (n.Kind == KindStart && !allowStart) {
			return "", false
		}
		sp, nw, nh := ed.nodeScreenRect(n)
		if n.Kind == KindLoop {
			nh = ed.nodeH * ed.worldPx()
		}
		side, d := ed.nearestSide(n, pt)
		rectHit := pt.X >= sp.X && pt.X <= sp.X+nw && pt.Y >= sp.Y && pt.Y <= sp.Y+nh
		if side != "" && (d <= ed.hitR()*1.5 || rectHit) {
			return side, true
		}
		return "", false
	}
	nodes := ed.Scenario.Nodes
	for i := len(nodes) - 1; i >= 0; i-- {
		if n := nodes[i]; n.Kind != KindLoop {
			if side, ok := check(n); ok {
				return n, side
			}
		}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		if n := nodes[i]; n.Kind == KindLoop {
			if side, ok := check(n); ok {
				return n, side
			}
		}
	}
	return nil, ""
}

func (ed *Editor) finishConnect(pt f32.Point) {
	e := ed.reconnectEdge
	restore := func() {
		if e != nil {
			ed.Scenario.Edges = append(ed.Scenario.Edges, e)
		}
	}
	attach := func(e *Edge) {
		ed.Scenario.Edges = append(ed.Scenario.Edges, e)
		ed.selEdgeID = e.ID
		ed.selNodeID = ""
		ed.selected = make(map[string]bool)
		ed.mode = modeProps
	}
	if from := ed.connectingNode(); from != nil {
		n, side := ed.dropTargetAt(pt, from.ID, false)
		if n == nil {
			return
		}
		capped := e == nil && from.Kind != KindCondition && ed.firstOutEdge(from) != nil
		if capped || ed.Scenario.HasEdge(from.ID, n.ID) {
			restore()
			return
		}
		if e == nil {
			ed.pushHistory()
			e = NewEdge(from.ID, n.ID)
		} else {
			e.To = n.ID
		}
		e.FromSide = ed.connectFromSide
		if from.Kind == KindCondition {
			e.FromSide = SideRight
		}
		e.ToSide = side
		attach(e)
		return
	}
	to := ed.Scenario.NodeByID(ed.connectToID)
	if to == nil || e == nil {
		return
	}
	n, side := ed.dropTargetAt(pt, to.ID, true)
	if n == nil {
		return
	}
	if (n.Kind != KindCondition && ed.firstOutEdge(n) != nil) || ed.Scenario.HasEdge(n.ID, to.ID) {
		restore()
		return
	}
	e.From = n.ID
	e.FromSide = side
	if n.Kind == KindCondition {
		e.FromSide = SideRight
	}
	e.ToSide = ed.connectToSide
	attach(e)
}

func (ed *Editor) onRelease(pt f32.Point) {
	if e := ed.grabPending; e != nil && dist(pt, ed.grabStart) > ed.slop() {
		ed.grabPending = nil
		if ed.Scenario.EdgeByID(e.ID) != nil {
			ed.grabEdge(e, ed.grabFree, ed.toWorld(pt))
		}
	}
	if ed.connecting() {
		ed.finishConnect(pt)
	}
	if ed.marquee {
		ed.applyMarquee(pt)
	}
	ed.endInteraction()
}

func (ed *Editor) onCancel() {
	if ed.reconnectEdge != nil {
		ed.Scenario.Edges = append(ed.Scenario.Edges, ed.reconnectEdge)
	}
	ed.endInteraction()
}

func (ed *Editor) endInteraction() {
	ed.connectFromID = ""
	ed.connectFromSide = ""
	ed.connectToID = ""
	ed.connectToSide = ""
	ed.reconnectEdge = nil
	ed.grabPending = nil
	ed.dragNodeID = ""
	ed.dragMembers = ed.dragMembers[:0]
	ed.dragMoved = false
	ed.resizeNodeID = ""
	ed.resizeMoved = false
	ed.panning = false
	ed.marquee = false
	ed.pendingSnap = ""
}

func (ed *Editor) applyMarquee(pt f32.Point) {
	x0, x1 := ed.marqueeStart.X, pt.X
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	y0, y1 := ed.marqueeStart.Y, pt.Y
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if click := ed.dpx(4); x1-x0 < click && y1-y0 < click {
		ed.clearSelection()
		return
	}
	ed.selected = make(map[string]bool)
	ed.selNodeID = ""
	ed.selEdgeID = ""
	for _, n := range ed.Scenario.Nodes {
		sp, nw, nh := ed.nodeScreenRect(n)
		if n.Kind == KindLoop {
			nh = ed.nodeH * ed.worldPx()
		}
		if sp.X <= x1 && sp.X+nw >= x0 && sp.Y <= y1 && sp.Y+nh >= y0 {
			ed.selected[n.ID] = true
			ed.selNodeID = n.ID
		}
	}
	if len(ed.selected) > 0 {
		ed.mode = modeProps
	}
}

func (ed *Editor) edgeAt(pt f32.Point) *Edge {
	e, _ := ed.edgeHit(pt)
	return e
}

func (ed *Editor) edgeTol(selected bool) float32 {
	stroke := ed.zdp(2)
	if selected {
		stroke = ed.zdp(3)
	}
	if stroke < 1 {
		stroke = 1
	}
	k := ed.zoom
	if k > 1 {
		k = 1
	} else if k < 0.6 {
		k = 0.6
	}
	tol := ed.portHit * 0.7 * k
	if min := stroke/2 + ed.dpx(4); tol < min {
		tol = min
	}
	return tol
}

func (ed *Editor) arrowTip(p1, o1 f32.Point) (base f32.Point, half float32) {
	ah := ed.zdp(14)
	return f32.Pt(p1.X+o1.X*ah, p1.Y+o1.Y*ah), ah * 0.6
}

func (ed *Editor) edgeHit(pt f32.Point) (*Edge, float32) {
	pp := image.Pt(int(pt.X), int(pt.Y))
	for i := len(ed.Scenario.Edges) - 1; i >= 0; i-- {
		e := ed.Scenario.Edges[i]
		from := ed.Scenario.NodeByID(e.From)
		to := ed.Scenario.NodeByID(e.To)
		if from == nil || to == nil {
			continue
		}
		if e.Cond != CondAlways && pp.In(e.pill) {
			return e, 0.5
		}
		w0, w1, o0, o1 := ed.edgeGeom(e, from, to)
		p0 := ed.toScreen(w0)
		p1 := ed.toScreen(w1)
		c0, c1 := ed.edgeControlsDir(p0, p1, o0, o1)
		base, half := ed.arrowTip(p1, o1)
		hit := ed.edgeTol(e.ID == ed.selEdgeID)
		samples := 28
		if ed.portHit > 0 {
			if n := int((dist(p0, c0) + dist(c0, c1) + dist(c1, base)) / (2 * ed.portHit)); n > samples {
				samples = n
			}
			if samples > 160 {
				samples = 160
			}
		}
		bestT := float32(-1)
		bestD := hit
		prev := p0
		for k := 1; k <= samples; k++ {
			cur := bezierAt(p0, c0, c1, base, float32(k)/float32(samples))
			if d, u := segDist(pt, prev, cur); d <= bestD {
				bestD = d
				bestT = (float32(k-1) + u) / float32(samples)
			}
			prev = cur
		}
		if bestT >= 0 {
			return e, bestT
		}
		perp := f32.Pt(-o1.Y, o1.X)
		along := (pt.X-p1.X)*o1.X + (pt.Y-p1.Y)*o1.Y
		across := (pt.X-p1.X)*perp.X + (pt.Y-p1.Y)*perp.Y
		if across < 0 {
			across = -across
		}
		if ah := dist(p1, base); ah > 0 && along >= 0 && along <= ah && across <= half*along/ah+hit/2 {
			return e, 1
		}
	}
	return nil, 0
}

func segDist(p, a, b f32.Point) (float32, float32) {
	ab := b.Sub(a)
	l2 := ab.X*ab.X + ab.Y*ab.Y
	if l2 == 0 {
		return dist(p, a), 0
	}
	u := ((p.X-a.X)*ab.X + (p.Y-a.Y)*ab.Y) / l2
	if u < 0 {
		u = 0
	} else if u > 1 {
		u = 1
	}
	return dist(p, f32.Pt(a.X+ab.X*u, a.Y+ab.Y*u)), u
}

func (ed *Editor) drawGrid(gtx layout.Context, size image.Point) {
	step := int(float32(gtx.Dp(unit.Dp(28))) * ed.zoom)
	if step <= 4 {
		return
	}
	col := theme.Mix(theme.BgDark, theme.Fg, 0.06)
	offX := int(ed.pan.X*ed.scale()) % step
	if offX < 0 {
		offX += step
	}
	offY := int(ed.pan.Y*ed.scale()) % step
	if offY < 0 {
		offY += step
	}
	for x := offX; x < size.X; x += step {
		paint.FillShape(gtx.Ops, col, clip.Rect{Min: image.Pt(x, 0), Max: image.Pt(x+1, size.Y)}.Op())
	}
	for y := offY; y < size.Y; y += step {
		paint.FillShape(gtx.Ops, col, clip.Rect{Min: image.Pt(0, y), Max: image.Pt(size.X, y+1)}.Op())
	}
}

func (ed *Editor) drawMarquee(gtx layout.Context) {
	if !ed.marquee {
		return
	}
	x0, x1 := int(ed.marqueeStart.X), int(ed.marqueeCur.X)
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	y0, y1 := int(ed.marqueeStart.Y), int(ed.marqueeCur.Y)
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	rect := image.Rect(x0, y0, x1, y1)
	fill := theme.Accent
	fill.A = 30
	paint.FillShape(gtx.Ops, fill, clip.Rect(rect).Op())
	paint.FillShape(gtx.Ops, accentMark(), clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
}

func (ed *Editor) drawViewBadges(gtx layout.Context, th *material.Theme, size image.Point) {
	pad := gtx.Dp(unit.Dp(6))
	bh := gtx.Sp(unit.Sp(10)) + pad
	x := pad
	badge := func(txt string, tag event.Tag) image.Rectangle {
		tw := widgets.MeasureTextWidthCached(gtx, th, unit.Sp(10), font.Font{}, txt)
		rect := image.Rect(x, pad, x+tw+pad*2, pad*2+bh)
		rr := gtx.Dp(unit.Dp(4))
		for {
			if _, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release | pointer.Cancel}); !ok {
				break
			}
		}
		area := clip.Rect(rect).Push(gtx.Ops)
		event.Op(gtx.Ops, tag)
		pointer.CursorPointer.Add(gtx.Ops)
		area.Pop()
		paint.FillShape(gtx.Ops, theme.BgPopup, clip.UniformRRect(rect, rr).Op(gtx.Ops))
		paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
		ed.drawText(gtx, th, image.Pt(rect.Min.X+pad, rect.Min.Y+pad/2+1), tw+pad, unit.Sp(10), txt, theme.FgMuted)
		x = rect.Max.X + pad
		return rect
	}
	ed.fitBadge = badge("fit view", &ed.fitBadge)
	ed.zoomBadge = image.Rectangle{}
	if ed.zoom < 0.999 || ed.zoom > 1.001 {
		ed.zoomBadge = badge("zoom "+itoa(int(ed.zoom*100+0.5))+"% · reset", &ed.zoomBadge)
	}
}

func (ed *Editor) maybeFitOnShow() {
	if ed.pendingFit && ed.canvasSize.X > 0 && ed.canvasSize.Y > 0 {
		ed.pendingFit = false
		ed.fitView()
	}
}

func (ed *Editor) fitView() {
	if len(ed.Scenario.Nodes) == 0 || ed.canvasSize.X <= 0 || ed.canvasSize.Y <= 0 {
		return
	}
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for _, n := range ed.Scenario.Nodes {
		w, h := ed.nodeWH(n)
		if n.X < minX {
			minX = n.X
		}
		if n.Y < minY {
			minY = n.Y
		}
		if n.X+w > maxX {
			maxX = n.X + w
		}
		if n.Y+h > maxY {
			maxY = n.Y + h
		}
	}
	const margin = 48
	minX -= margin
	minY -= margin
	maxX += margin
	maxY += margin
	view := f32.Pt(float32(ed.canvasSize.X), float32(ed.canvasSize.Y)).Div(ed.scale())
	z := view.X / (maxX - minX)
	if zh := view.Y / (maxY - minY); zh < z {
		z = zh
	}
	if z > 1 {
		z = 1
	}
	if z < minZoom {
		z = minZoom
	}
	ed.setZoom(z)
	cx := (minX + maxX) / 2
	cy := (minY + maxY) / 2
	ed.pan = f32.Pt(view.X/2-cx*z, view.Y/2-cy*z)
}

func (ed *Editor) resetZoom() {
	c := f32.Pt(float32(ed.canvasSize.X)/2, float32(ed.canvasSize.Y)/2).Div(ed.scale())
	ratio := 1 / ed.zoom
	ed.pan = f32.Pt(c.X-(c.X-ed.pan.X)*ratio, c.Y-(c.Y-ed.pan.Y)*ratio)
	ed.setZoom(1)
}

func itoa(v int) string {
	return strconv.Itoa(v)
}

func (ed *Editor) strokeBezier(gtx layout.Context, p0, c0, c1, p1 f32.Point, col color.NRGBA, width float32) {
	if width < 1 {
		width = 1
	}
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(p0)
	p.CubeTo(c0, c1, p1)
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: width}.Op())
}

func (ed *Editor) drawEdge(gtx layout.Context, th *material.Theme, e *Edge) {
	e.pill, e.pillTxt = image.Rectangle{}, image.Rectangle{}
	from := ed.Scenario.NodeByID(e.From)
	to := ed.Scenario.NodeByID(e.To)
	if from == nil || to == nil {
		return
	}
	w0, w1, o0, o1 := ed.edgeGeom(e, from, to)
	p0 := ed.toScreen(w0)
	p1 := ed.toScreen(w1)
	c0, c1 := ed.edgeControlsDir(p0, p1, o0, o1)

	st := ed.Runner.EdgeState(e.ID)
	col := edgeStroke(st, e.ID == ed.selEdgeID)
	width := float32(gtx.Dp(unit.Dp(2))) * ed.zoom
	if e.ID == ed.selEdgeID {
		width = float32(gtx.Dp(unit.Dp(3))) * ed.zoom
		if st != StIdle {
			glow := theme.Accent
			glow.A = 110
			ed.strokeBezier(gtx, p0, c0, c1, ed.arrowBase(gtx, p1, o1), glow, width+float32(gtx.Dp(unit.Dp(3)))*ed.zoom)
		}
	}
	ed.strokeBezier(gtx, p0, c0, c1, ed.arrowBase(gtx, p1, o1), col, width)
	ed.drawArrowHead(gtx, p1, o1, col)

	if e.Cond == CondAlways {
		return
	}
	mid := bezierAt(p0, c0, c1, ed.arrowBase(gtx, p1, o1), 0.5)
	txt, td := ed.recordText(gtx, th, ed.csp(10), e.Summary(), theme.Fg)
	padX := int(ed.zdp(6))
	padY := int(ed.zdp(3))
	bw := td.X + padX*2
	bh := td.Y + padY*2
	x0 := int(mid.X) - bw/2
	y0 := int(mid.Y) - bh/2
	rect := image.Rect(x0, y0, x0+bw, y0+bh)
	rr := pillRadius(gtx.Dp(unit.Dp(4)), rect)
	paint.FillShape(gtx.Ops, theme.BgPopup, clip.UniformRRect(rect, rr).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
	at := image.Pt(rect.Min.X+padX, rect.Min.Y+padY)
	ts := op.Offset(at).Push(gtx.Ops)
	txt.Add(gtx.Ops)
	ts.Pop()
	e.pill = rect
	e.pillTxt = image.Rectangle{Min: at, Max: at.Add(td)}
}

func textRowH(gtx layout.Context, minDp unit.Dp, size unit.Sp) int {
	h := gtx.Dp(minDp)
	if need := gtx.Sp(size)*3/2 + gtx.Dp(unit.Dp(6)); h < need {
		h = need
	}
	return h
}

func pillRadius(want int, rect image.Rectangle) int {
	if max := rect.Dy() / 2; want > max {
		want = max
	}
	if max := rect.Dx() / 2; want > max {
		want = max
	}
	if want < 0 {
		want = 0
	}
	return want
}

func loopHeaderShape(hdr image.Rectangle, r int) clip.RRect {
	r = pillRadius(r, hdr)
	return clip.RRect{Rect: hdr, NW: r, NE: r}
}

func (ed *Editor) recordText(gtx layout.Context, th *material.Theme, size unit.Sp, txt string, col color.NRGBA) (op.CallOp, image.Point) {
	g := gtx
	g.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	lbl := material.Label(th, size, txt)
	lbl.Color = col
	lbl.MaxLines = 1
	d := lbl.Layout(g)
	return macro.Stop(), d.Size
}

func (ed *Editor) arrowLen(gtx layout.Context) float32 {
	return float32(gtx.Dp(unit.Dp(14))) * ed.zoom
}

func (ed *Editor) arrowBase(gtx layout.Context, p1, o1 f32.Point) f32.Point {
	ah := ed.arrowLen(gtx)
	return f32.Pt(p1.X+o1.X*ah, p1.Y+o1.Y*ah)
}

func (ed *Editor) drawArrowHead(gtx layout.Context, p1, o1 f32.Point, col color.NRGBA) {
	ah := ed.arrowLen(gtx)
	base := ed.arrowBase(gtx, p1, o1)
	perp := f32.Pt(-o1.Y, o1.X)
	var arr clip.Path
	arr.Begin(gtx.Ops)
	arr.MoveTo(p1)
	arr.LineTo(f32.Pt(base.X+perp.X*ah*0.6, base.Y+perp.Y*ah*0.6))
	arr.LineTo(f32.Pt(base.X-perp.X*ah*0.6, base.Y-perp.Y*ah*0.6))
	arr.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: arr.End()}.Op())
}

func (ed *Editor) drawBodyBox(gtx layout.Context, th *material.Theme, n *Node, box image.Rectangle, edge int) {
	if edge < 1 {
		edge = 1
	}
	field, inner, innerOK := ed.bodyFieldRect(n)
	if field.Dx() <= 0 || field.Dy() <= 0 {
		return
	}
	paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: field.Min, Max: image.Pt(field.Max.X, field.Min.Y+1)}.Op())
	e, hint := n.canvasBodyEditor()
	r := int(float32(gtx.Dp(unit.Dp(6))) * ed.zoom)
	if r > edge {
		r -= edge
	}
	rr := clip.RRect{Rect: field, SW: r, SE: r}
	paint.FillShape(gtx.Ops, theme.BgField, rr.Op(gtx.Ops))
	if !innerOK {
		return
	}
	defer op.Offset(inner.Min).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: inner.Size()}.Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Exact(inner.Size())
	editorExtraKeys(g, e)
	for {
		ev, ok := e.Update(g)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.SubmitEvent:
			gtx.Execute(key.FocusCmd{Tag: ed})
		case widget.ChangeEvent:
			ed.touch()
		}
	}
	if ed.bodyPressID == n.ID {
		e.SetScrollCaret(false)
	}
	me := material.Editor(th, e, hint)
	me.TextSize = ed.csp(10)
	me.Font.Typeface = widgets.MonoTypeface
	me.HintColor = theme.FgDim
	viewH := inner.Dy()
	if !n.bodyScrollPending {
		me.Layout(g)
		n.trackBodyScroll(e, viewH)
		return
	}
	n.bodyScrollPending = false
	probe := g
	probe.Ops = new(op.Ops)
	me.Layout(probe)
	contentH := e.GetScrollBounds().Max.Y + viewH
	e.SetScrollY(int(n.bodyTopFrac*float32(contentH) + 0.5))
	me.Layout(g)
	n.bodyAnchorSy = e.GetScrollY()
	n.bodyContentH = contentH
}

func editorExtraKeys(gtx layout.Context, e *widget.Editor) {
	widgets.HandleEditorShortcuts(gtx, e)
	if e.SingleLine {
		return
	}
	for {
		ev, ok := gtx.Event(key.Filter{Focus: e, Name: key.NameTab, Optional: key.ModShift})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			e.Insert("\t")
		}
	}
}

func (ed *Editor) drawText(gtx layout.Context, th *material.Theme, off image.Point, maxW int, size unit.Sp, txt string, col color.NRGBA) {
	defer op.Offset(off).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints.Min = image.Point{}
	g.Constraints.Max = image.Pt(maxW, gtx.Constraints.Max.Y)
	lbl := material.Label(th, size, txt)
	lbl.Color = col
	lbl.MaxLines = 1
	lbl.Layout(g)
}

func (ed *Editor) nodeHitArea(gtx layout.Context, n *Node, rect image.Rectangle) {
	for {
		if _, ok := gtx.Event(pointer.Filter{
			Target: &n.hitTag,
			Kinds:  pointer.Press | pointer.Release | pointer.Drag | pointer.Cancel,
		}); !ok {
			break
		}
	}
	cl := clip.Rect(rect).Push(gtx.Ops)
	event.Op(gtx.Ops, &n.hitTag)
	cl.Pop()
}

func (ed *Editor) drawNode(gtx layout.Context, th *material.Theme, n *Node) {
	sp, nwF, nhF := ed.nodeScreenRect(n)
	w := int(nwF)
	h := int(nhF)
	n.warnRect = image.Rectangle{}
	above := float32(0)
	if n.Kind.IsRequest() {
		above = ed.zdp(36)
		if h := float32(n.chipH) + ed.zdp(20); h > above {
			above = h
		}
	}
	n.chipOff = false
	if sp.X > float32(ed.canvasSize.X) || sp.Y-above > float32(ed.canvasSize.Y) ||
		sp.X+float32(w) < 0 || sp.Y+float32(h) < 0 {
		n.chipOff = true
		return
	}
	x := int(sp.X)
	y := int(sp.Y)
	rect := image.Rect(x, y, x+w, y+h)
	r := int(float32(gtx.Dp(unit.Dp(6))) * ed.zoom)
	headerH := int(ed.nodeH * ed.worldPx())

	isLoop := n.Kind == KindLoop
	if isLoop {
		body := theme.BgPopup
		body.A = 130
		paint.FillShape(gtx.Ops, body, clip.UniformRRect(rect, r).Op(gtx.Ops))
		hdr := image.Rect(x, y, x+w, y+headerH)
		paint.FillShape(gtx.Ops, theme.BgPopup, loopHeaderShape(hdr, r).Op(gtx.Ops))
		paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect{Min: image.Pt(x, y+headerH-1), Max: image.Pt(x+w, y+headerH)}.Op())
	} else {
		paint.FillShape(gtx.Ops, theme.BgPopup, clip.UniformRRect(rect, r).Op(gtx.Ops))
	}

	stripeW := int(float32(gtx.Dp(unit.Dp(3))) * ed.zoom)
	if stripeW < 1 {
		stripeW = 1
	}
	stripeClip := clip.UniformRRect(rect, r).Push(gtx.Ops)
	paint.FillShape(gtx.Ops, kindStripe(n.Kind), clip.Rect(image.Rect(x, y, x+stripeW, y+headerH)).Op())
	stripeClip.Pop()
	ed.nodeHitArea(gtx, n, rect)

	st := ed.Runner.NodeState(n.ID)
	bw := float32(gtx.Dp(unit.Dp(1))) * ed.zoom
	if st != StIdle {
		bw = float32(gtx.Dp(unit.Dp(2))) * ed.zoom
	}
	sel := ed.selected[n.ID] || n.ID == ed.selNodeID
	border := nodeOutline(st, sel)
	if sel {
		bw = float32(gtx.Dp(unit.Dp(2))) * ed.zoom
	}
	if bw < 1 {
		bw = 1
	}
	edge := int(float32(gtx.Dp(unit.Dp(1)))*ed.zoom + 0.5)
	if edge < 1 {
		edge = 1
	}

	padX := int(float32(gtx.Dp(unit.Dp(10))) * ed.zoom)
	titleW := w - padX*2
	if missing := ed.missingVars(n); len(missing) > 0 {
		ws := float32(gtx.Dp(unit.Dp(12))) * ed.zoom
		wx := float32(x+w-edge) - ed.zdp(5) - ws
		wy := float32(y+edge) + ed.zdp(5)
		drawWarnIcon(gtx, f32.Pt(wx, wy), ws, warnMark(cardFill()), cardFill())
		wm := gtx.Dp(unit.Dp(2))
		n.warnRect = image.Rect(int(wx)-wm, int(wy)-wm, int(wx+ws)+wm, int(wy+ws)+wm).Intersect(rect)
		titleW = int(wx-ed.zdp(4)) - (x + padX)
		if titleW < 1 {
			titleW = 1
		}
	}
	ed.drawText(gtx, th, image.Pt(x+padX, y+int(float32(gtx.Dp(unit.Dp(8)))*ed.zoom)), titleW, ed.csp(12), n.DisplayName(), theme.Fg)
	ed.drawText(gtx, th, image.Pt(x+padX, y+int(float32(gtx.Dp(unit.Dp(28)))*ed.zoom)), w-padX*2, ed.csp(10), n.Summary(), theme.FgMuted)

	if isLoop {
		endLbl := "iteration end · ×"
		if src := strings.TrimSpace(n.LoopSrcEd.Text()); src != "" {
			endLbl = "iteration end · each " + src
		} else {
			cnt, _ := loopIterations(n.CountEd.Text())
			endLbl += strconv.Itoa(cnt)
		}
		loopCol := loopText()
		lblSp := ed.csp(10)
		_, lblD := ed.recordText(gtx, th, lblSp, "iteration start", loopCol)
		footH := lblD.Y + int(ed.zdp(4))
		footTop := y + h - footH
		if footTop > y+headerH+footH {
			cl := clip.UniformRRect(rect, r).Push(gtx.Ops)
			footBg := kindColor(KindLoop)
			footBg.A = 22
			paint.FillShape(gtx.Ops, footBg, clip.Rect(image.Rect(x, footTop, x+w, y+h)).Op())
			paint.FillShape(gtx.Ops, theme.BorderSubtle, clip.Rect(image.Rect(x+edge, footTop, x+w-edge, footTop+1)).Op())
			cl.Pop()
			ed.drawText(gtx, th, image.Pt(x+padX, y+headerH+int(ed.zdp(2))), w-padX*2, lblSp, "iteration start", loopCol)
			ed.drawText(gtx, th, image.Pt(x+padX, footTop+int(ed.zdp(2))), w-padX*2, lblSp, endLbl, loopCol)

			ax := float32(x) + float32(stripeW)*2.5
			topY := float32(y+headerH+footH) + ed.zdp(4)
			botY := float32(footTop) - ed.zdp(4)
			if botY > topY+ed.zdp(12) {
				lcol := loopCol
				lcol.A = 110
				lw := float32(gtx.Dp(unit.Dp(1)))
				if lw < 1 {
					lw = 1
				}
				var lp clip.Path
				lp.Begin(gtx.Ops)
				lp.MoveTo(f32.Pt(ax, botY))
				lp.LineTo(f32.Pt(ax, topY))
				paint.FillShape(gtx.Ops, lcol, clip.Stroke{Path: lp.End(), Width: lw}.Op())
				ah := ed.zdp(4)
				if min := ed.dpx(3); ah < min {
					ah = min
				}
				var ap clip.Path
				ap.Begin(gtx.Ops)
				ap.MoveTo(f32.Pt(ax, topY))
				ap.LineTo(f32.Pt(ax-ah*0.6, topY+ah))
				ap.LineTo(f32.Pt(ax+ah*0.6, topY+ah))
				ap.Close()
				paint.FillShape(gtx.Ops, lcol, clip.Outline{Path: ap.End()}.Op())
			}
		}
	}

	chipRight := x
	n.chipH = 0
	n.chipTxt = image.Rectangle{}
	if n.Kind.IsRequest() && n.EnvID != "" {
		c0, c1 := ed.envChipRect(n)
		txt, td := ed.recordText(gtx, th, ed.csp(10), "env: "+ed.envName(n.EnvID), theme.FgMuted)
		chipPad := int(ed.zdp(4))
		padY := int(ed.zdp(1))
		chipH := int(c1.Y) - int(c0.Y)
		if need := td.Y + 2*padY; chipH < need {
			chipH = need
		}
		chip := image.Rect(int(c0.X), int(c1.Y)-chipH, int(c0.X)+td.X+chipPad*2, int(c1.Y))
		rr := pillRadius(int(ed.zdp(4)), chip)
		paint.FillShape(gtx.Ops, theme.BgPopup, clip.UniformRRect(chip, rr).Op(gtx.Ops))
		paint.FillShape(gtx.Ops, theme.Accent, clip.Stroke{Path: clip.UniformRRect(chip, rr).Path(gtx.Ops), Width: 1}.Op())
		at := image.Pt(chip.Min.X+chipPad, chip.Min.Y+(chipH-td.Y)/2)
		ts := op.Offset(at).Push(gtx.Ops)
		txt.Add(gtx.Ops)
		ts.Pop()
		chipRight = chip.Max.X
		n.chipW = chip.Dx()
		n.chipH = chip.Dy()
		n.chipTxt = image.Rectangle{Min: at, Max: at.Add(td)}
	}

	if info := ed.Runner.NodeInfo(n.ID); info != "" {
		infoCol := infoText(st)
		infoSp := ed.csp(10)
		_, infoD := ed.recordText(gtx, th, infoSp, info, infoCol)
		infoY := y - infoD.Y - int(ed.zdp(4))
		infoX := x
		maxW := w
		if chipRight > x {
			tw := infoD.X
			minX := chipRight + int(ed.zdp(6))
			infoX = x + w - tw
			if infoX < minX {
				infoX = minX
			}
			maxW = x + w - infoX
			if maxW < 1 {
				maxW = 1
			}
		}
		ed.drawText(gtx, th, image.Pt(infoX, infoY), maxW, infoSp, info, infoCol)
	}

	if box, ok := ed.bodyBoxRect(n); ok {
		ed.drawBodyBox(gtx, th, n, box, edge)
	}
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.UniformRRect(rect, r).Path(gtx.Ops), Width: bw}.Op())

	hl := int(float32(gtx.Dp(unit.Dp(10))) * ed.zoom)
	cornerCol := theme.FgMuted
	if n.ID == ed.resizeNodeID || n.ID == ed.selNodeID {
		cornerCol = accentMark()
	}
	for i := 0; i < 2; i++ {
		off := i * hl / 2
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(float32(x+w-hl+off), float32(y+h)))
		p.LineTo(f32.Pt(float32(x+w), float32(y+h-hl+off)))
		paint.FillShape(gtx.Ops, cornerCol, clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(unit.Dp(1)))}.Op())
	}

	if ed.showPorts(n) {
		portR := int(float32(gtx.Dp(unit.Dp(5))) * ed.zoom)
		if portR < 2 {
			portR = 2
		}
		anchorSide := ""
		switch n.ID {
		case ed.connectFromID:
			anchorSide = ed.connectFromSide
		case ed.connectToID:
			anchorSide = ed.connectToSide
		}
		for _, side := range allSides {
			if n.Kind == KindCondition && side == SideRight {
				continue
			}
			occupied := len(ed.edgesAtPort(n, side)) > 0
			if !occupied && n.Kind == KindStart && !ed.canStartOut(n) {
				continue
			}
			col := theme.FgMuted
			if side == anchorSide {
				col = accentMark()
			}
			pc := ed.toScreen(ed.portPos(n, side))
			if n.ID == ed.dropNodeID && side == ed.dropSide {
				col = accentMark()
				occupied = true
				drawPortHalo(gtx, pc, portR+gtx.Dp(unit.Dp(4)))
			}
			drawPort(gtx, pc, portR, col, occupied)
		}
		if n.Kind == KindCondition {
			total := ed.outSlots(n)
			slotR := portR
			if lim := int(ed.condDotR(n) - float32(gtx.Dp(unit.Dp(1)))); lim < slotR {
				slotR = lim
			}
			slot := func(p f32.Point, col color.NRGBA, filled bool) {
				if slotR < 1 {
					paint.FillShape(gtx.Ops, col, clip.Ellipse(image.Rect(int(p.X)-1, int(p.Y)-1, int(p.X)+1, int(p.Y)+1)).Op(gtx.Ops))
					return
				}
				drawPort(gtx, p, slotR, col, filled)
			}
			for s := 0; s < total; s++ {
				p := ed.toScreen(ed.outPortAt(n, s))
				if s == total-1 {
					col := kindSlot(n.Kind)
					target := n.ID == ed.dropNodeID && ed.dropSide == SideRight
					if ed.connectFromID == n.ID || target {
						col = accentMark()
					}
					if target {
						drawPortHalo(gtx, p, slotR+gtx.Dp(unit.Dp(4)))
					}
					slot(p, col, target)
					if slotR < 2 || target {
						continue
					}
					arm := float32(slotR) * 0.55
					lw := float32(gtx.Dp(unit.Dp(1)))
					if lw < 1 {
						lw = 1
					}
					var ph clip.Path
					ph.Begin(gtx.Ops)
					ph.MoveTo(f32.Pt(p.X-arm, p.Y))
					ph.LineTo(f32.Pt(p.X+arm, p.Y))
					paint.FillShape(gtx.Ops, col, clip.Stroke{Path: ph.End(), Width: lw}.Op())
					var pv clip.Path
					pv.Begin(gtx.Ops)
					pv.MoveTo(f32.Pt(p.X, p.Y-arm))
					pv.LineTo(f32.Pt(p.X, p.Y+arm))
					paint.FillShape(gtx.Ops, col, clip.Stroke{Path: pv.End(), Width: lw}.Op())
				} else {
					slot(p, theme.FgMuted, true)
				}
			}
		}
	}
}

func drawPortHalo(gtx layout.Context, c f32.Point, r int) {
	halo := theme.Accent
	halo.A = 70
	paint.FillShape(gtx.Ops, halo, clip.Ellipse(image.Rect(int(c.X)-r, int(c.Y)-r, int(c.X)+r, int(c.Y)+r)).Op(gtx.Ops))
}

func (ed *Editor) warnNodeAt(pt f32.Point) *Node {
	pp := image.Pt(int(pt.X), int(pt.Y))
	if ed.chromeAt(pp) {
		return nil
	}
	nodes := ed.Scenario.Nodes
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.Kind == KindLoop {
			continue
		}
		if pp.In(n.warnRect) {
			return n
		}
		if ed.nodeRectHit(n, pt) {
			return nil
		}
	}
	return nil
}

func (ed *Editor) drawWarnTooltip(gtx layout.Context, th *material.Theme, size image.Point) {
	ed.warnTipNode = ""
	if !ed.hoverOn || ed.interacting() || ed.resizeNodeID != "" {
		return
	}
	n := ed.warnNodeAt(ed.hoverPos)
	if n == nil {
		return
	}
	missing := ed.missingVars(n)
	if len(missing) == 0 {
		return
	}
	ed.warnTipNode = n.ID
	txt := "Missing variables: " + strings.Join(missing, ", ")
	content := func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(th, unit.Sp(11), txt)
			lbl.Color = warnText(theme.BgMenu)
			return lbl.Layout(gtx)
		})
	}
	mg := gtx
	if maxW := gtx.Dp(unit.Dp(320)); mg.Constraints.Max.X > maxW {
		mg.Constraints.Max.X = maxW
	}
	anchor := widgets.MenuAnchor{Pt: image.Pt(n.warnRect.Max.X+gtx.Dp(unit.Dp(4)), n.warnRect.Min.Y), Clamp: size}
	widgets.DeferMenuSurfaceAt(mg, nil, anchor, 0, content)
}

func drawWarnIcon(gtx layout.Context, tl f32.Point, size float32, col, mark color.NRGBA) {
	if size < 4 {
		size = 4
	}
	var tri clip.Path
	tri.Begin(gtx.Ops)
	tri.MoveTo(f32.Pt(tl.X+size/2, tl.Y))
	tri.LineTo(f32.Pt(tl.X+size, tl.Y+size))
	tri.LineTo(f32.Pt(tl.X, tl.Y+size))
	tri.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: tri.End()}.Op())

	bar := size / 7
	if bar < 1 {
		bar = 1
	}
	cx := tl.X + size/2
	paint.FillShape(gtx.Ops, mark, clip.Rect(image.Rect(
		int(cx-bar/2), int(tl.Y+size*0.35), int(cx+bar/2+0.5), int(tl.Y+size*0.68),
	)).Op())
	paint.FillShape(gtx.Ops, mark, clip.Rect(image.Rect(
		int(cx-bar/2), int(tl.Y+size*0.76), int(cx+bar/2+0.5), int(tl.Y+size*0.9),
	)).Op())
}

func drawPort(gtx layout.Context, c f32.Point, r int, col color.NRGBA, filled bool) {
	rect := image.Rect(int(c.X)-r, int(c.Y)-r, int(c.X)+r, int(c.Y)+r)
	fill := theme.BgDark
	if filled {
		fill = col
	}
	paint.FillShape(gtx.Ops, fill, clip.Ellipse(rect).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: clip.Ellipse(rect).Path(gtx.Ops), Width: float32(gtx.Dp(unit.Dp(2)))}.Op())
}

func (ed *Editor) viewCenterWorld() f32.Point {
	c := f32.Pt(float32(ed.canvasSize.X)/2, float32(ed.canvasSize.Y)/2)
	return ed.toWorld(c)
}

func (ed *Editor) newNodeAt(kind NodeKind, x, y float32) *Node {
	n := NewNode(kind, x, y)
	if kind == KindLoop {
		n.W = ed.nodeW * 2.4
		n.H = ed.nodeH * 4
	}
	return n
}

func (ed *Editor) addNode(kind NodeKind) {
	ed.pushHistory()
	c := ed.viewCenterWorld()
	n := ed.newNodeAt(kind, c.X, c.Y)
	dw, dh := ed.defSizes()
	w, h := nodeSizeWorld(n, dw, dh)
	n.X -= w / 2
	n.Y -= h / 2
	ed.placeFree(n)
	ed.Scenario.Nodes = append(ed.Scenario.Nodes, n)
	ed.selectOnly(n.ID)
	ed.mode = modeProps
}

func (ed *Editor) placeFree(n *Node) {
	dw, dh := ed.defSizes()
	w, h := nodeSizeWorld(n, dw, dh)
	const gap = 24
	free := func(x, y float32) bool {
		for _, o := range ed.Scenario.Nodes {
			if o == n {
				continue
			}
			ow, oh := nodeSizeWorld(o, dw, dh)
			if span := ed.condSpan(o); oh < span {
				oh = span
			}
			if x < o.X+ow+gap && o.X < x+w+gap && y < o.Y+oh+gap && o.Y < y+h+gap {
				return false
			}
		}
		return true
	}
	stepX, stepY := (w+gap)/2, (h+gap)/2
	for r := 0; r <= 60; r++ {
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				if dx != -r && dx != r && dy != -r && dy != r {
					continue
				}
				x, y := n.X+float32(dx)*stepX, n.Y+float32(dy)*stepY
				if free(x, y) {
					n.X, n.Y = x, y
					return
				}
			}
		}
	}
}

func (ed *Editor) windowToCanvas(winPos f32.Point) (f32.Point, bool) {
	local := f32.Pt(winPos.X-float32(ed.canvasOrig.X), winPos.Y-float32(ed.canvasOrig.Y))
	if local.X < 0 || local.Y < 0 || local.X > float32(ed.canvasSize.X) || local.Y > float32(ed.canvasSize.Y) {
		return f32.Point{}, false
	}
	return local, true
}

func (ed *Editor) dropKindAtWindow(kind NodeKind, winPos f32.Point) bool {
	local, ok := ed.windowToCanvas(winPos)
	if !ok {
		return false
	}
	w := ed.toWorld(local)
	ed.pushHistory()
	n := ed.newNodeAt(kind, w.X-ed.nodeW/2, w.Y-ed.nodeH/2)
	ed.Scenario.Nodes = append(ed.Scenario.Nodes, n)
	ed.selectOnly(n.ID)
	ed.mode = modeProps
	return true
}

func (ed *Editor) addBlock(id string) {
	ed.customMenuOpen = false
	dto, err := LoadBlock(id)
	if err != nil {
		ed.note = "Block load failed: " + err.Error()
		return
	}
	ed.insertBlockAt(dto, ed.viewCenterWorld())
}

func (ed *Editor) dropBlockAtWindow(id string, winPos f32.Point) bool {
	local, ok := ed.windowToCanvas(winPos)
	if !ok {
		return false
	}
	ed.customMenuOpen = false
	dto, err := LoadBlock(id)
	if err != nil {
		ed.note = "Block load failed: " + err.Error()
		return false
	}
	ed.insertBlockAt(dto, ed.toWorld(local))
	return true
}

func (ed *Editor) DropCollectionNode(src *collections.CollectionNode, winPos f32.Point) bool {
	if src == nil {
		return false
	}
	local, ok := ed.windowToCanvas(winPos)
	if !ok {
		return false
	}
	w := ed.toWorld(local)

	if !src.IsFolder && src.Request != nil {
		ed.pushHistory()
		n := ed.nodeFromRequest(src.Name, src.Request, w.X-ed.nodeW/2, w.Y-ed.nodeH/2)
		ed.Scenario.Nodes = append(ed.Scenario.Nodes, n)
		ed.selectOnly(n.ID)
		ed.mode = modeProps
		return true
	}

	if src.IsFolder || src.Parent == nil {
		type namedReq struct {
			name string
			req  *model.ParsedRequest
		}
		var reqs []namedReq
		var walk func(n *collections.CollectionNode)
		walk = func(n *collections.CollectionNode) {
			for _, c := range n.Children {
				if c.Request != nil {
					reqs = append(reqs, namedReq{c.Name, c.Request})
				}
				if c.IsFolder {
					walk(c)
				}
			}
		}
		walk(src)
		if len(reqs) == 0 {
			return true
		}
		ed.pushHistory()
		groups := make(map[string][]namedReq)
		for _, r := range reqs {
			groups[r.req.Method] = append(groups[r.req.Method], r)
		}
		var order []string
		for _, m := range methods {
			if _, ok := groups[m]; ok {
				order = append(order, m)
			}
		}
		var rest []string
		for m := range groups {
			known := false
			for _, k := range methods {
				if m == k {
					known = true
					break
				}
			}
			if !known {
				rest = append(rest, m)
			}
		}
		sort.Strings(rest)
		order = append(order, rest...)

		gapX := ed.nodeW + 60
		gapY := ed.nodeH + bodyBoxH(ed.nodeH) + 36
		ed.selected = make(map[string]bool)
		ed.selEdgeID = ""
		for gi, m := range order {
			for ri, r := range groups[m] {
				n := ed.nodeFromRequest(r.name, r.req, w.X+float32(gi)*gapX, w.Y+float32(ri)*gapY)
				ed.Scenario.Nodes = append(ed.Scenario.Nodes, n)
				ed.selected[n.ID] = true
				ed.selNodeID = n.ID
			}
		}
		ed.mode = modeProps
		return true
	}
	return false
}

func (ed *Editor) nodeFromRequest(name string, req *model.ParsedRequest, x, y float32) *Node {
	kind := KindRequest
	switch req.Method {
	case "WS":
		kind = KindWSRequest
	case "GRAPHQL":
		kind = KindGQLRequest
	}
	n := NewNode(kind, x, y)
	if name == "" {
		name = "Request"
	}
	n.NameEd.SetText(name)
	if kind == KindRequest && req.Method != "" {
		n.Method = req.Method
	}
	n.URLEd.SetText(req.URL)
	switch kind {
	case KindGQLRequest:
		n.BodyEd.SetText(req.GQLQuery)
		n.VarsEd.SetText(req.GQLVariables)
	case KindRequest:
		n.BodyEd.SetText(req.Body)
	}
	if len(req.Headers) > 0 {
		keys := make([]string, 0, len(req.Headers))
		for k := range req.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b []byte
		for i, k := range keys {
			if i > 0 {
				b = append(b, '\n')
			}
			b = append(b, k...)
			b = append(b, ':', ' ')
			b = append(b, req.Headers[k]...)
		}
		n.HeadersEd.SetText(string(b))
	}
	if kind == KindRequest {
		n.BodyType = flowBodyType(req.BodyType)
		switch req.BodyType {
		case model.BodyURLEncoded:
			var lines []string
			for _, kv := range req.URLEncoded {
				if kv.Key == "" || kv.Disabled {
					continue
				}
				lines = append(lines, kv.Key+"="+kv.Value)
			}
			n.BodyEd.SetText(strings.Join(lines, "\n"))
		case model.BodyFormData:
			var lines []string
			for _, fp := range req.FormParts {
				if fp.Key == "" || fp.Disabled {
					continue
				}
				if fp.Kind == model.FormPartFile {
					lines = append(lines, fp.Key+"=@"+fp.FilePath)
				} else {
					lines = append(lines, fp.Key+"="+fp.Value)
				}
			}
			n.BodyEd.SetText(strings.Join(lines, "\n"))
		case model.BodyBinary:
			n.BinPathEd.SetText(req.BinaryPath)
		}
	}
	if req.Auth.Type == "bearer" || req.Auth.Type == "basic" {
		n.AuthType = req.Auth.Type
		n.AuthTokenEd.SetText(req.Auth.Token)
		n.AuthUserEd.SetText(req.Auth.Username)
		n.AuthPassEd.SetText(req.Auth.Password)
	}
	if len(req.Cookies) > 0 {
		var lines []string
		for _, c := range req.Cookies {
			if c.Key == "" {
				continue
			}
			lines = append(lines, c.Key+"="+c.Value)
		}
		n.CookiesEd.SetText(strings.Join(lines, "\n"))
	}
	return n
}

func flowBodyType(bt model.BodyType) string {
	switch bt {
	case model.BodyURLEncoded:
		return "urlencoded"
	case model.BodyFormData:
		return "form"
	case model.BodyBinary:
		return "binary"
	default:
		return "raw"
	}
}
