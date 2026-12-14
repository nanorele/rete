package flow

import (
	"encoding/json"
	"errors"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"rete/internal/persist"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/widget"
)

var errEmptyScenario = errors.New("flow: scenario has no nodes")

type NodeKind int

const (
	KindStart NodeKind = iota
	KindRequest
	KindCondition
	KindLoop
	KindDelay
	KindSetVar
	KindNote
	KindWSRequest
	KindGQLRequest
	KindWSSend
)

func (k NodeKind) Title() string {
	switch k {
	case KindStart:
		return "Start"
	case KindRequest:
		return "HTTP Request"
	case KindWSRequest:
		return "WebSocket"
	case KindGQLRequest:
		return "GraphQL"
	case KindWSSend:
		return "WS Message"
	case KindCondition:
		return "Condition"
	case KindLoop:
		return "Loop"
	case KindDelay:
		return "Delay"
	case KindSetVar:
		return "Set Variable"
	case KindNote:
		return "Note"
	}
	return "Node"
}

func (k NodeKind) IsRequest() bool {
	return k == KindRequest || k == KindWSRequest || k == KindGQLRequest || k == KindWSSend
}

type CondKind int

const (
	CondAlways CondKind = iota
	CondStatus
	CondHasResponse
	CondNoResponse
	CondBodyField
	CondArrayCount
	CondBodyValue
)

var CondKinds = []CondKind{CondAlways, CondStatus, CondHasResponse, CondNoResponse, CondBodyField, CondArrayCount, CondBodyValue}

func (c CondKind) Title() string {
	switch c {
	case CondAlways:
		return "Always"
	case CondStatus:
		return "HTTP status"
	case CondHasResponse:
		return "Has response"
	case CondNoResponse:
		return "No response"
	case CondBodyField:
		return "Body has field"
	case CondArrayCount:
		return "Array count"
	case CondBodyValue:
		return "Field value"
	}
	return "Always"
}

type Node struct {
	ID    string
	Kind  NodeKind
	X, Y  float32
	W, H  float32
	EnvID string

	NameEd       widget.Editor
	Method       string
	URLEd        widget.Editor
	HeadersEd    widget.Editor
	BodyEd       widget.Editor
	canvasEd     widget.Editor
	canvasSrc    *widget.Editor
	canvasSrcRev uint64
	canvasEdRev  uint64

	bodyTopFrac       float32
	bodyAnchorSy      int
	bodyContentH      int
	bodyScrollPending bool
	hitTag            bool
	warnRect          image.Rectangle
	chipW             int
	chipH             int
	chipTxt           image.Rectangle
	chipOff           bool
	usedKey           uint64
	usedOK            bool
	used              []string
	nameRev           uint64
	nameOK            bool
	nameKind          NodeKind
	nameTxt           string
	sumKey            uint64
	sumOK             bool
	sumKind           NodeKind
	sumMethod         string
	sumTxt            string
	CountEd           widget.Editor
	DelayEd           widget.Editor
	VarNameEd         widget.Editor
	VarValueEd        widget.Editor
	LoopSrcEd         widget.Editor

	BodyType    string
	AuthType    string
	WSOpcode    string
	InsecureTLS bool
	KeepOpen    bool
	WSClose     bool
	CookiesEd   widget.Editor
	AuthTokenEd widget.Editor
	AuthUserEd  widget.Editor
	AuthPassEd  widget.Editor
	VarsEd      widget.Editor
	SubprotosEd widget.Editor
	WaitMsEd    widget.Editor
	BinPathEd   widget.Editor
}

func NewNode(kind NodeKind, x, y float32) *Node {
	n := &Node{
		ID:   persist.NewRandomID(),
		Kind: kind,
		X:    x,
		Y:    y,
	}
	n.NameEd.SingleLine = true
	n.URLEd.SingleLine = true
	n.CountEd.SingleLine = true
	n.DelayEd.SingleLine = true
	n.VarNameEd.SingleLine = true
	n.VarValueEd.SingleLine = true
	n.LoopSrcEd.SingleLine = true
	n.AuthTokenEd.SingleLine = true
	n.AuthUserEd.SingleLine = true
	n.AuthPassEd.SingleLine = true
	n.SubprotosEd.SingleLine = true
	n.WaitMsEd.SingleLine = true
	n.BinPathEd.SingleLine = true
	n.NameEd.SetText(kind.Title())
	switch kind {
	case KindRequest:
		n.Method = "GET"
		n.BodyType = "raw"
	case KindWSRequest:
		n.WSOpcode = "TEXT"
		n.WaitMsEd.SetText("1000")
	case KindWSSend:
		n.WSOpcode = "TEXT"
		n.WaitMsEd.SetText("1000")
	case KindGQLRequest:
	case KindLoop:
		n.CountEd.SetText("3")
		n.DelayEd.SetText("0")
	case KindDelay:
		n.DelayEd.SetText("1000")
	case KindNote:
		n.NameEd.SetText("Note")
	}
	return n
}

func (n *Node) DisplayName() string {
	if rev := n.NameEd.Revision(); !n.nameOK || rev != n.nameRev || n.nameKind != n.Kind {
		name := strings.TrimSpace(n.NameEd.Text())
		if name == "" {
			name = n.Kind.Title()
		}
		n.nameTxt, n.nameRev, n.nameKind, n.nameOK = name, rev, n.Kind, true
	}
	return n.nameTxt
}

func (n *Node) placeholders() []string {
	var eds [8]*widget.Editor
	var list []*widget.Editor
	switch n.Kind {
	case KindRequest, KindWSRequest, KindGQLRequest, KindWSSend:
		eds = [8]*widget.Editor{&n.URLEd, &n.HeadersEd, &n.BodyEd, &n.CookiesEd, &n.AuthTokenEd, &n.AuthUserEd, &n.AuthPassEd, &n.VarsEd}
		list = eds[:]
	case KindSetVar:
		eds[0] = &n.VarValueEd
		list = eds[:1]
	default:
		return nil
	}
	key := uint64(n.Kind)
	for _, e := range list {
		key += e.Revision() << 8
	}
	if n.usedOK && n.usedKey == key {
		return n.used
	}
	found := map[string]bool{}
	for _, e := range list {
		collectPlaceholders(e.Text(), found)
	}
	n.used = n.used[:0]
	for name := range found {
		n.used = append(n.used, name)
	}
	sort.Strings(n.used)
	n.usedKey, n.usedOK = key, true
	return n.used
}

func (n *Node) Summary() string {
	key := n.URLEd.Revision() + n.BodyEd.Revision() + n.LoopSrcEd.Revision() + n.CountEd.Revision() +
		n.DelayEd.Revision() + n.VarNameEd.Revision() + n.VarValueEd.Revision()
	if !n.sumOK || key != n.sumKey || n.sumKind != n.Kind || n.sumMethod != n.Method {
		n.sumTxt = n.summaryText()
		n.sumKey, n.sumKind, n.sumMethod, n.sumOK = key, n.Kind, n.Method, true
	}
	return n.sumTxt
}

func (n *Node) summaryText() string {
	switch n.Kind {
	case KindStart:
		return "entry point"
	case KindRequest:
		u := strings.TrimSpace(n.URLEd.Text())
		if u == "" {
			u = "no url"
		}
		return n.Method + " " + u
	case KindWSRequest:
		u := strings.TrimSpace(n.URLEd.Text())
		if u == "" {
			u = "no url"
		}
		return "WS " + u
	case KindGQLRequest:
		u := strings.TrimSpace(n.URLEd.Text())
		if u == "" {
			u = "no url"
		}
		return "GraphQL " + u
	case KindWSSend:
		line := strings.TrimSpace(n.BodyEd.Text())
		if i := strings.IndexByte(line, '\n'); i >= 0 {
			line = line[:i]
		}
		if line == "" {
			return "send into open socket"
		}
		return "→ " + line
	case KindCondition:
		return "routes by arrow rules"
	case KindLoop:
		var s string
		if src := strings.TrimSpace(n.LoopSrcEd.Text()); src != "" {
			s = "for each " + src
		} else {
			c, _ := loopIterations(n.CountEd.Text())
			s = "repeat " + strconv.Itoa(c) + "×"
		}
		if d := strings.TrimSpace(n.DelayEd.Text()); d != "" && d != "0" {
			s += " · " + d + " ms"
		}
		return s
	case KindDelay:
		d := strings.TrimSpace(n.DelayEd.Text())
		if d == "" {
			d = "0"
		}
		return d + " ms"
	case KindSetVar:
		name := strings.TrimSpace(n.VarNameEd.Text())
		if name == "" {
			name = "var"
		}
		val := strings.TrimSpace(n.VarValueEd.Text())
		return name + " = " + val
	case KindNote:
		line := strings.TrimSpace(n.BodyEd.Text())
		if i := strings.IndexByte(line, '\n'); i >= 0 {
			line = line[:i]
		}
		return line
	}
	return ""
}

func (n *Node) HasPorts() bool {
	return n.Kind != KindNote
}

const bodyBoxRatio = 0.42

func bodyBoxH(defH float32) float32 {
	return defH * bodyBoxRatio
}

func (n *Node) HasBodyBox() bool {
	return n.Kind.IsRequest()
}

func (n *Node) CanvasBodyEditor() *widget.Editor {
	e, _ := n.canvasBodyEditor()
	return e
}

func (n *Node) canvasBodyEditor() (*widget.Editor, string) {
	src, hint := n.bodySource()
	n.canvasEd.SingleLine = src.SingleLine
	n.canvasEd.Submit = src.SingleLine
	n.syncCanvasEditor(src)
	return &n.canvasEd, hint
}

func (n *Node) syncCanvasEditor(src *widget.Editor) {
	if n.canvasSrc != src {
		n.canvasSrc = src
		n.canvasEd.SetText(src.Text())
	} else if n.canvasEd.Revision() != n.canvasEdRev {
		if !src.TextEqual(n.canvasEd.Text()) {
			src.SetText(n.canvasEd.Text())
		}
	} else if src.Revision() != n.canvasSrcRev {
		if !n.canvasEd.TextEqual(src.Text()) {
			n.canvasEd.SetText(src.Text())
		}
	}
	n.canvasSrcRev = src.Revision()
	n.canvasEdRev = n.canvasEd.Revision()
}

func (n *Node) trackBodyScroll(e *widget.Editor, viewH int) {
	contentH := e.GetScrollBounds().Max.Y + viewH
	sy := e.GetScrollY()
	if contentH <= 0 {
		return
	}
	if sy != n.bodyAnchorSy || contentH != n.bodyContentH {
		n.bodyTopFrac = float32(sy) / float32(contentH)
		n.bodyAnchorSy = sy
		n.bodyContentH = contentH
	}
}

func (n *Node) bodySource() (*widget.Editor, string) {
	switch n.Kind {
	case KindRequest:
		switch n.BodyType {
		case "binary":
			return &n.BinPathEd, "path to file"
		case "urlencoded":
			return &n.BodyEd, "key=value per line"
		case "form":
			return &n.BodyEd, "field=value · file=@path"
		}
		return &n.BodyEd, "request body"
	case KindGQLRequest:
		return &n.BodyEd, "query { ... }"
	}
	return &n.BodyEd, "message to send"
}

func nodeSizeWorld(n *Node, defW, defH float32) (float32, float32) {
	if n.Kind == KindLoop {
		w, h := n.W, n.H
		if w <= 0 {
			w = defW * 2.4
		}
		if h <= 0 {
			h = defH * 4
		}
		return w, h
	}
	w, h := n.W, n.H
	if w <= 0 {
		w = defW
	}
	if h <= 0 {
		h = defH
		if n.HasBodyBox() {
			h += bodyBoxH(defH)
		}
	}
	return w, h
}

func nodeMinSize(n *Node, defW, defH float32) (float32, float32) {
	if n.Kind == KindLoop {
		return defW * 1.2, defH * 2
	}
	if n.HasBodyBox() {
		return defW * 0.5, defH + bodyBoxH(defH)
	}
	return defW * 0.5, defH
}

func loopContains(loop, n *Node, defW, defH float32) bool {
	if loop.Kind != KindLoop || n == loop {
		return false
	}
	lw, lh := nodeSizeWorld(loop, defW, defH)
	nw, nh := nodeSizeWorld(n, defW, defH)
	cx := n.X + nw/2
	cy := n.Y + nh/2
	return cx >= loop.X && cx <= loop.X+lw && cy >= loop.Y+defH && cy <= loop.Y+lh
}

const (
	SideLeft   = "l"
	SideTop    = "t"
	SideRight  = "r"
	SideBottom = "b"
)

var allSides = [4]string{SideLeft, SideTop, SideRight, SideBottom}

func normFromSide(side string) string {
	switch side {
	case SideLeft, SideTop, SideBottom:
		return side
	}
	return SideRight
}

func normToSide(side string) string {
	switch side {
	case SideTop, SideRight, SideBottom:
		return side
	}
	return SideLeft
}

func sideNormal(side string) f32.Point {
	switch side {
	case SideLeft:
		return f32.Pt(-1, 0)
	case SideTop:
		return f32.Pt(0, -1)
	case SideBottom:
		return f32.Pt(0, 1)
	}
	return f32.Pt(1, 0)
}

type Edge struct {
	ID   string
	From string
	To   string

	FromSide string
	ToSide   string

	Cond    CondKind
	ValueEd widget.Editor
	Op      string
	CountEd widget.Editor
	Val2Ed  widget.Editor

	pill    image.Rectangle
	pillTxt image.Rectangle
}

func loopIterations(text string) (int, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 1, true
	}
	c, err := strconv.Atoi(text)
	if err != nil || c < 0 {
		return 1, false
	}
	return c, true
}

func opAllowed(set []string, op string) bool {
	for _, o := range set {
		if o == op {
			return true
		}
	}
	return false
}

func (e *Edge) setCond(ck CondKind) {
	e.Cond = ck
	switch ck {
	case CondArrayCount:
		if !opAllowed(ops, e.Op) {
			e.Op = ">"
		}
	case CondBodyValue:
		if !opAllowed(valueOps, e.Op) {
			e.Op = "=="
		}
	}
}

func NewEdge(from, to string) *Edge {
	e := &Edge{
		ID:       persist.NewRandomID(),
		From:     from,
		To:       to,
		FromSide: SideRight,
		ToSide:   SideLeft,
		Cond:     CondAlways,
		Op:       ">",
	}
	e.ValueEd.SingleLine = true
	e.CountEd.SingleLine = true
	e.Val2Ed.SingleLine = true
	e.CountEd.SetText("0")
	return e
}

func (e *Edge) Summary() string {
	val := strings.TrimSpace(e.ValueEd.Text())
	switch e.Cond {
	case CondAlways:
		return "Always"
	case CondStatus:
		if val == "" {
			val = "2xx"
		}
		return "HTTP " + val
	case CondHasResponse:
		return "Has response"
	case CondNoResponse:
		return "No response"
	case CondBodyField:
		if val == "" {
			val = "field"
		}
		return "Has " + val
	case CondArrayCount:
		if val == "" {
			val = "field"
		}
		cnt := strings.TrimSpace(e.CountEd.Text())
		if cnt == "" {
			cnt = "0"
		}
		return "len(" + val + ") " + e.Op + " " + cnt
	case CondBodyValue:
		if val == "" {
			val = "field"
		}
		op := e.Op
		if op == "" {
			op = "=="
		}
		return val + " " + op + " " + strings.TrimSpace(e.Val2Ed.Text())
	}
	return "Always"
}

type ScenarioView struct {
	Zoom float32 `json:"zoom"`
	PanX float32 `json:"x"`
	PanY float32 `json:"y"`
}

type Scenario struct {
	ID     string
	NameEd widget.Editor
	Nodes  []*Node
	Edges  []*Edge
	View   *ScenarioView
}

func NewScenario() *Scenario {
	s := &Scenario{ID: persist.NewRandomID()}
	s.NameEd.SingleLine = true
	s.Nodes = append(s.Nodes, NewNode(KindStart, 80, 200))
	return s
}

func (s *Scenario) NodeByID(id string) *Node {
	for _, n := range s.Nodes {
		if n.ID == id {
			return n
		}
	}
	return nil
}

func (s *Scenario) EdgeByID(id string) *Edge {
	for _, e := range s.Edges {
		if e.ID == id {
			return e
		}
	}
	return nil
}

func (s *Scenario) HasEdge(from, to string) bool {
	for _, e := range s.Edges {
		if e.From == from && e.To == to {
			return true
		}
	}
	return false
}

func (s *Scenario) RemoveNode(id string) {
	for i, n := range s.Nodes {
		if n.ID == id {
			if n.Kind == KindStart {
				return
			}
			s.Nodes = append(s.Nodes[:i], s.Nodes[i+1:]...)
			break
		}
	}
	kept := s.Edges[:0]
	for _, e := range s.Edges {
		if e.From != id && e.To != id {
			kept = append(kept, e)
		}
	}
	s.Edges = kept
}

func (s *Scenario) RemoveEdge(id string) {
	for i, e := range s.Edges {
		if e.ID == id {
			s.Edges = append(s.Edges[:i], s.Edges[i+1:]...)
			return
		}
	}
}

type nodeDTO struct {
	ID       string  `json:"id"`
	Kind     int     `json:"kind"`
	X        float32 `json:"x"`
	Y        float32 `json:"y"`
	W        float32 `json:"w,omitempty"`
	H        float32 `json:"h,omitempty"`
	EnvID    string  `json:"env_id,omitempty"`
	Name     string  `json:"name,omitempty"`
	Method   string  `json:"method,omitempty"`
	URL      string  `json:"url,omitempty"`
	Headers  string  `json:"headers,omitempty"`
	Body     string  `json:"body,omitempty"`
	Count    string  `json:"count,omitempty"`
	DelayMs  string  `json:"delay_ms,omitempty"`
	VarName  string  `json:"var_name,omitempty"`
	VarValue string  `json:"var_value,omitempty"`
	LoopSrc  string  `json:"loop_src,omitempty"`

	BodyType    string `json:"body_type,omitempty"`
	AuthType    string `json:"auth_type,omitempty"`
	AuthToken   string `json:"auth_token,omitempty"`
	AuthUser    string `json:"auth_user,omitempty"`
	AuthPass    string `json:"auth_pass,omitempty"`
	Cookies     string `json:"cookies,omitempty"`
	Vars        string `json:"vars,omitempty"`
	Subprotos   string `json:"subprotos,omitempty"`
	WSOpcode    string `json:"ws_opcode,omitempty"`
	WaitMs      string `json:"wait_ms,omitempty"`
	BinPath     string `json:"bin_path,omitempty"`
	InsecureTLS bool   `json:"insecure_tls,omitempty"`
	KeepOpen    bool   `json:"ws_keep_open,omitempty"`
	WSClose     bool   `json:"ws_close,omitempty"`
}

type edgeDTO struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	To       string `json:"to"`
	FromSide string `json:"from_side,omitempty"`
	ToSide   string `json:"to_side,omitempty"`
	Cond     int    `json:"cond"`
	Value    string `json:"value,omitempty"`
	Op       string `json:"op,omitempty"`
	Count    string `json:"count,omitempty"`
	Value2   string `json:"value2,omitempty"`
}

type scenarioDTO struct {
	ID    string        `json:"id"`
	Name  string        `json:"name"`
	Nodes []nodeDTO     `json:"nodes"`
	Edges []edgeDTO     `json:"edges"`
	View  *ScenarioView `json:"view,omitempty"`
}

func nodeToDTO(n *Node) nodeDTO {
	return nodeDTO{
		ID:       n.ID,
		Kind:     int(n.Kind),
		X:        n.X,
		Y:        n.Y,
		W:        n.W,
		H:        n.H,
		EnvID:    n.EnvID,
		Name:     n.NameEd.Text(),
		Method:   n.Method,
		URL:      n.URLEd.Text(),
		Headers:  n.HeadersEd.Text(),
		Body:     n.BodyEd.Text(),
		Count:    n.CountEd.Text(),
		DelayMs:  n.DelayEd.Text(),
		VarName:  n.VarNameEd.Text(),
		VarValue: n.VarValueEd.Text(),
		LoopSrc:  n.LoopSrcEd.Text(),

		BodyType:    n.BodyType,
		AuthType:    n.AuthType,
		AuthToken:   n.AuthTokenEd.Text(),
		AuthUser:    n.AuthUserEd.Text(),
		AuthPass:    n.AuthPassEd.Text(),
		Cookies:     n.CookiesEd.Text(),
		Vars:        n.VarsEd.Text(),
		Subprotos:   n.SubprotosEd.Text(),
		WSOpcode:    n.WSOpcode,
		WaitMs:      n.WaitMsEd.Text(),
		BinPath:     n.BinPathEd.Text(),
		InsecureTLS: n.InsecureTLS,
		KeepOpen:    n.KeepOpen,
		WSClose:     n.WSClose,
	}
}

func nodeFromDTO(nd nodeDTO) *Node {
	n := NewNode(NodeKind(nd.Kind), nd.X, nd.Y)
	if nd.ID != "" {
		n.ID = nd.ID
	}
	n.W = nd.W
	n.H = nd.H
	n.EnvID = nd.EnvID
	n.NameEd.SetText(nd.Name)
	if nd.Method != "" {
		n.Method = nd.Method
	}
	n.URLEd.SetText(nd.URL)
	n.HeadersEd.SetText(nd.Headers)
	n.BodyEd.SetText(nd.Body)
	n.CountEd.SetText(nd.Count)
	n.DelayEd.SetText(nd.DelayMs)
	n.VarNameEd.SetText(nd.VarName)
	n.VarValueEd.SetText(nd.VarValue)
	n.LoopSrcEd.SetText(nd.LoopSrc)
	if nd.BodyType != "" {
		n.BodyType = nd.BodyType
	}
	n.AuthType = nd.AuthType
	n.AuthTokenEd.SetText(nd.AuthToken)
	n.AuthUserEd.SetText(nd.AuthUser)
	n.AuthPassEd.SetText(nd.AuthPass)
	n.CookiesEd.SetText(nd.Cookies)
	n.VarsEd.SetText(nd.Vars)
	n.SubprotosEd.SetText(nd.Subprotos)
	if nd.WSOpcode != "" {
		n.WSOpcode = nd.WSOpcode
	}
	if nd.WaitMs != "" {
		n.WaitMsEd.SetText(nd.WaitMs)
	}
	n.BinPathEd.SetText(nd.BinPath)
	n.InsecureTLS = nd.InsecureTLS
	n.KeepOpen = nd.KeepOpen
	n.WSClose = nd.WSClose
	return n
}

func edgeToDTO(e *Edge) edgeDTO {
	return edgeDTO{
		ID:       e.ID,
		From:     e.From,
		To:       e.To,
		FromSide: e.FromSide,
		ToSide:   e.ToSide,
		Cond:     int(e.Cond),
		Value:    e.ValueEd.Text(),
		Op:       e.Op,
		Count:    e.CountEd.Text(),
		Value2:   e.Val2Ed.Text(),
	}
}

func edgeFromDTO(ed edgeDTO) *Edge {
	e := NewEdge(ed.From, ed.To)
	if ed.ID != "" {
		e.ID = ed.ID
	}
	e.FromSide = normFromSide(ed.FromSide)
	e.ToSide = normToSide(ed.ToSide)
	e.Cond = CondKind(ed.Cond)
	e.ValueEd.SetText(ed.Value)
	if ed.Op != "" {
		e.Op = ed.Op
	}
	if (e.Cond == CondArrayCount && !opAllowed(ops, e.Op)) || (e.Cond == CondBodyValue && !opAllowed(valueOps, e.Op)) {
		e.Op = "=="
	}
	if ed.Count != "" {
		e.CountEd.SetText(ed.Count)
	}
	e.Val2Ed.SetText(ed.Value2)
	return e
}

func (s *Scenario) toDTO() scenarioDTO {
	dto := scenarioDTO{ID: s.ID, Name: strings.TrimSpace(s.NameEd.Text())}
	for _, n := range s.Nodes {
		dto.Nodes = append(dto.Nodes, nodeToDTO(n))
	}
	for _, e := range s.Edges {
		dto.Edges = append(dto.Edges, edgeToDTO(e))
	}
	if s.View != nil {
		v := *s.View
		dto.View = &v
	}
	return dto
}

var changeSeq atomic.Int64

func init() {
	changeSeq.Store(1)
}

func ChangeSeq() int64 {
	return changeSeq.Load()
}

var (
	saveMu  sync.Mutex
	saveGen = map[string]uint64{}
	saveWG  sync.WaitGroup
)

func scenarioPath(id string) string {
	return filepath.Join(persist.FlowsDir(), id+".json")
}

func scenarioFileState(id string) (exists, gone bool) {
	_, err := os.Stat(scenarioPath(id))
	return err == nil, errors.Is(err, os.ErrNotExist)
}

func (s *Scenario) Save() error {
	return writeScenarioDTO(s.toDTO())
}

func saveScenarioAsync(dto scenarioDTO, done func(error)) {
	path := scenarioPath(dto.ID)
	saveMu.Lock()
	saveGen[dto.ID]++
	gen := saveGen[dto.ID]
	saveMu.Unlock()
	saveWG.Add(1)
	go func() {
		defer saveWG.Done()
		data, err := json.MarshalIndent(dto, "", "  ")
		if err == nil {
			saveMu.Lock()
			if saveGen[dto.ID] == gen {
				if err = persist.AtomicWriteFile(path, data); err == nil {
					changeSeq.Add(1)
				}
			}
			saveMu.Unlock()
		}
		if done != nil {
			done(err)
		}
	}()
}

func readScenarioDTO(id string) (scenarioDTO, error) {
	var dto scenarioDTO
	data, err := os.ReadFile(filepath.Join(persist.FlowsDir(), id+".json"))
	if err != nil {
		return dto, err
	}
	err = json.Unmarshal(data, &dto)
	return dto, err
}

func writeScenarioDTO(dto scenarioDTO) error {
	data, err := json.MarshalIndent(dto, "", "  ")
	if err != nil {
		return err
	}
	saveMu.Lock()
	defer saveMu.Unlock()
	saveGen[dto.ID]++
	if err := persist.AtomicWriteFile(scenarioPath(dto.ID), data); err != nil {
		return err
	}
	changeSeq.Add(1)
	return nil
}

func RenameScenario(id, name string) error {
	dto, err := readScenarioDTO(id)
	if err != nil {
		return err
	}
	dto.Name = strings.TrimSpace(name)
	return writeScenarioDTO(dto)
}

func DuplicateScenario(id string) (string, error) {
	if ed := openEditor; ed != nil && ed.Scenario != nil && ed.Scenario.ID == id {
		ed.FlushView()
	}
	dto, err := readScenarioDTO(id)
	if err != nil {
		return "", err
	}
	dto.ID = persist.NewRandomID()
	if dto.Name == "" {
		dto.Name = "Untitled"
	}
	dto.Name += " Copy"
	if err := writeScenarioDTO(dto); err != nil {
		return "", err
	}
	insertScenarioAfter(id, dto.ID)
	changeSeq.Add(1)
	return dto.ID, nil
}

func insertScenarioAfter(afterID, id string) {
	ListScenarios()
	order := readScenarioOrder()
	kept := order[:0:0]
	for _, o := range order {
		if o != id {
			kept = append(kept, o)
		}
	}
	at := len(kept)
	for i, o := range kept {
		if o == afterID {
			at = i + 1
			break
		}
	}
	kept = append(kept[:at:at], append([]string{id}, kept[at:]...)...)
	_ = writeScenarioOrder(kept)
}

var (
	goneMu        sync.Mutex
	goneNeighbour = map[string]string{}
)

func rememberNeighbour(id string) {
	var ids []string
	for _, inf := range ListScenarios() {
		if !inf.Separator {
			ids = append(ids, inf.ID)
		}
	}
	for i, o := range ids {
		if o != id {
			continue
		}
		n := ""
		if i+1 < len(ids) {
			n = ids[i+1]
		} else if i > 0 {
			n = ids[i-1]
		}
		goneMu.Lock()
		if len(goneNeighbour) > 256 {
			goneNeighbour = map[string]string{}
		}
		goneNeighbour[id] = n
		goneMu.Unlock()
		return
	}
}

func takeNeighbour(id string) string {
	goneMu.Lock()
	defer goneMu.Unlock()
	n := goneNeighbour[id]
	delete(goneNeighbour, id)
	return n
}

const lastOpenFile = "last_open"

func readLastOpen() string {
	data, err := os.ReadFile(filepath.Join(persist.FlowsDir(), lastOpenFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func writeLastOpen(id string) {
	_ = persist.AtomicWriteFile(filepath.Join(persist.FlowsDir(), lastOpenFile), []byte(id))
}

func ImportScenario(data []byte) (string, error) {
	var dto scenarioDTO
	if err := json.Unmarshal(data, &dto); err != nil {
		return "", err
	}
	if len(dto.Nodes) == 0 {
		return "", errEmptyScenario
	}
	dto.ID = persist.NewRandomID()
	if err := writeScenarioDTO(dto); err != nil {
		return "", err
	}
	return dto.ID, nil
}

func encodeScenario(s *Scenario) (string, error) {
	dto := s.toDTO()
	dto.View = nil
	data, err := json.Marshal(dto)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func decodeScenario(data string) (*Scenario, error) {
	var dto scenarioDTO
	if err := json.Unmarshal([]byte(data), &dto); err != nil {
		return nil, err
	}
	return scenarioFromDTO(dto), nil
}

func scenarioFromDTO(dto scenarioDTO) *Scenario {
	s := &Scenario{ID: dto.ID}
	if s.ID == "" {
		s.ID = persist.NewRandomID()
	}
	s.NameEd.SingleLine = true
	s.NameEd.SetText(dto.Name)
	if dto.View != nil && dto.View.Zoom > 0 {
		v := *dto.View
		s.View = &v
	}
	for _, nd := range dto.Nodes {
		s.Nodes = append(s.Nodes, nodeFromDTO(nd))
	}
	for _, ed := range dto.Edges {
		if s.NodeByID(ed.From) == nil || s.NodeByID(ed.To) == nil {
			continue
		}
		s.Edges = append(s.Edges, edgeFromDTO(ed))
	}
	hasStart := false
	for _, n := range s.Nodes {
		if n.Kind == KindStart {
			hasStart = true
			break
		}
	}
	if !hasStart {
		s.Nodes = append([]*Node{NewNode(KindStart, 80, 200)}, s.Nodes...)
	}
	return s
}

type ScenarioInfo struct {
	ID        string
	Name      string
	Separator bool
	mod       int64
}

type scenarioMeta struct {
	mod  int64
	size int64
	id   string
	name string
}

var (
	listMu       sync.Mutex
	listCacheDir string
	listCache    = map[string]scenarioMeta{}
)

func scenarioMetaFor(dir string, ent os.DirEntry) scenarioMeta {
	meta := scenarioMeta{mod: -1, size: -1}
	if info, err := ent.Info(); err == nil {
		meta.mod = info.ModTime().UnixNano()
		meta.size = info.Size()
		if c, ok := listCache[ent.Name()]; ok && c.mod == meta.mod && c.size == meta.size {
			return c
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, ent.Name()))
	if err != nil {
		return meta
	}
	var head struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &head); err == nil {
		meta.id = head.ID
		meta.name = head.Name
	}
	return meta
}

const scenarioOrderFile = "order.json"

func scenarioOrderPath() string {
	return filepath.Join(persist.FlowsDir(), scenarioOrderFile)
}

func readScenarioOrder() []string {
	data, err := os.ReadFile(scenarioOrderPath())
	if err != nil {
		return nil
	}
	var ids []string
	if err := json.Unmarshal(data, &ids); err != nil {
		return nil
	}
	return ids
}

func writeScenarioOrder(ids []string) error {
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return persist.AtomicWriteFile(scenarioOrderPath(), data)
}

func SetScenarioOrder(ids []string) error {
	seen := make(map[string]bool, len(ids))
	clean := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	if err := writeScenarioOrder(clean); err != nil {
		return err
	}
	changeSeq.Add(1)
	return nil
}

func AddScenarioSeparator(afterID string) (string, error) {
	order := readScenarioOrder()
	seen := make(map[string]bool, len(order))
	for _, id := range order {
		seen[id] = true
	}
	for _, inf := range ListScenarios() {
		if !seen[inf.ID] {
			order = append(order, inf.ID)
			seen[inf.ID] = true
		}
	}
	id := persist.NewSeparatorID()
	at := len(order)
	if afterID != "" {
		for i, o := range order {
			if o == afterID {
				at = i + 1
				break
			}
		}
	}
	order = append(order[:at:at], append([]string{id}, order[at:]...)...)
	if err := writeScenarioOrder(order); err != nil {
		return "", err
	}
	changeSeq.Add(1)
	return id, nil
}

func dropFromScenarioOrder(id string) {
	order := readScenarioOrder()
	if len(order) == 0 {
		return
	}
	kept := order[:0]
	for _, o := range order {
		if o != id {
			kept = append(kept, o)
		}
	}
	if len(kept) != len(order) {
		_ = writeScenarioOrder(kept)
	}
}

func ListScenarios() []ScenarioInfo {
	dir := persist.FlowsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []ScenarioInfo
	listMu.Lock()
	if listCacheDir != dir {
		listCacheDir = dir
		listCache = map[string]scenarioMeta{}
	}
	seen := make(map[string]bool, len(entries))
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") || ent.Name() == scenarioOrderFile {
			continue
		}
		meta := scenarioMetaFor(dir, ent)
		if meta.mod >= 0 {
			listCache[ent.Name()] = meta
			seen[ent.Name()] = true
		}
		if meta.id == "" {
			continue
		}
		mod := meta.mod
		if mod < 0 {
			mod = 0
		}
		out = append(out, ScenarioInfo{ID: meta.id, Name: meta.name, mod: mod})
	}
	for name := range listCache {
		if !seen[name] {
			delete(listCache, name)
		}
	}
	listMu.Unlock()
	order := readScenarioOrder()
	rank := make(map[string]int, len(order))
	for i, id := range order {
		if _, dup := rank[id]; dup {
			continue
		}
		rank[id] = i
		if persist.IsSeparatorID(id) {
			out = append(out, ScenarioInfo{ID: id, Separator: true})
		}
	}
	var fresh []ScenarioInfo
	for _, inf := range out {
		if _, ok := rank[inf.ID]; !ok {
			fresh = append(fresh, inf)
		}
	}
	if len(fresh) > 0 {
		sort.SliceStable(fresh, func(i, j int) bool { return fresh[i].mod > fresh[j].mod })
		merged := make([]string, 0, len(fresh)+len(order))
		for _, inf := range fresh {
			merged = append(merged, inf.ID)
		}
		merged = append(merged, order...)
		_ = writeScenarioOrder(merged)
		rank = make(map[string]int, len(merged))
		for i, id := range merged {
			if _, dup := rank[id]; !dup {
				rank[id] = i
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].ID] < rank[out[j].ID] })
	return out
}

func LoadScenario(id string) (*Scenario, error) {
	data, err := os.ReadFile(filepath.Join(persist.FlowsDir(), id+".json"))
	if err != nil {
		return nil, err
	}
	var dto scenarioDTO
	if err := json.Unmarshal(data, &dto); err != nil {
		return nil, err
	}
	return scenarioFromDTO(dto), nil
}

func DeleteScenario(id string) error {
	if persist.IsSeparatorID(id) {
		dropFromScenarioOrder(id)
		changeSeq.Add(1)
		return nil
	}
	rememberNeighbour(id)
	saveMu.Lock()
	saveGen[id]++
	err := os.Remove(scenarioPath(id))
	saveMu.Unlock()
	if err != nil {
		return err
	}
	dropFromScenarioOrder(id)
	changeSeq.Add(1)
	return nil
}

var blockSeq atomic.Int64

func BlockSeq() int64 {
	return blockSeq.Load()
}

func blocksDir() string {
	dir := filepath.Join(persist.FlowsDir(), "blocks")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

type BlockInfo struct {
	ID   string
	Name string
	mod  int64
}

func ListBlocks() []BlockInfo {
	entries, err := os.ReadDir(blocksDir())
	if err != nil {
		return nil
	}
	var out []BlockInfo
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(blocksDir(), ent.Name()))
		if err != nil {
			continue
		}
		var dto scenarioDTO
		if err := json.Unmarshal(data, &dto); err != nil || dto.ID == "" {
			continue
		}
		var mod int64
		if info, err := ent.Info(); err == nil {
			mod = info.ModTime().UnixNano()
		}
		out = append(out, BlockInfo{ID: dto.ID, Name: dto.Name, mod: mod})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod > out[j].mod })
	return out
}

func LoadBlock(id string) (scenarioDTO, error) {
	var dto scenarioDTO
	data, err := os.ReadFile(filepath.Join(blocksDir(), id+".json"))
	if err != nil {
		return dto, err
	}
	err = json.Unmarshal(data, &dto)
	return dto, err
}

func SaveBlock(dto scenarioDTO) error {
	if dto.ID == "" {
		dto.ID = persist.NewRandomID()
	}
	data, err := json.MarshalIndent(dto, "", "  ")
	if err != nil {
		return err
	}
	if err := persist.AtomicWriteFile(filepath.Join(blocksDir(), dto.ID+".json"), data); err != nil {
		return err
	}
	blockSeq.Add(1)
	return nil
}

func DeleteBlock(id string) error {
	if err := os.Remove(filepath.Join(blocksDir(), id+".json")); err != nil {
		return err
	}
	blockSeq.Add(1)
	return nil
}

func LoadLatest() *Scenario {
	dir := persist.FlowsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return NewScenario()
	}
	type candidate struct {
		path string
		mod  int64
	}
	var cands []candidate
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") || ent.Name() == scenarioOrderFile {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		cands = append(cands, candidate{filepath.Join(dir, ent.Name()), info.ModTime().UnixNano()})
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].mod > cands[j].mod })
	for _, c := range cands {
		data, err := os.ReadFile(c.path)
		if err != nil {
			continue
		}
		var dto scenarioDTO
		if err := json.Unmarshal(data, &dto); err != nil || dto.ID == "" {
			continue
		}
		return scenarioFromDTO(dto)
	}
	return NewScenario()
}
