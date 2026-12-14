package mitm

import (
	"image"
	"os"
	"time"

	"rete/internal/persist"
	"rete/internal/ui/binview"
	"rete/internal/ui/widgets"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/widget"
)

const (
	ViewIntercept  = "intercept"
	ViewHistory    = "history"
	ViewWebSockets = "websockets"
)

type UIState struct {
	Store *Store
	Proxy *Proxy

	host   *Host
	redraw redrawGate

	AutoStart     bool
	AutoInstallCA bool
	AutoRemoveCA  bool

	StartBtn   widget.Clickable
	ClearBtn   widget.Clickable
	View       string
	SegHistory widget.Clickable
	SegInterc  widget.Clickable
	SegWS      widget.Clickable
	Filter     widget.Editor
	FilterClr  widget.Clickable

	ClearConfirmOpen bool
	ClearYesBtn      widget.Clickable
	ClearNoBtn       widget.Clickable

	List         widget.List
	RowClicks    []*widget.Clickable
	RowMore      []*widget.Clickable
	Selected     uint64
	StatusBanner string
	SortColumn   string
	SortAsc      bool
	SortClicks   [len(histCols)]widget.Clickable
	HideNoiseSw  widget.Bool
	CtxOpen      bool
	CtxFlowID    uint64
	CtxPos       struct{ X, Y int }
	LocalPtr     struct{ X, Y int }
	PtrTag       int
	OverlayCatch int
	modalTag     int
	ctxMenuTag   int
	CtxCopyURL, CtxCopyCurl, CtxCopyReq, CtxAddScope,
	CtxDelete, CtxAnnotate widget.Clickable
	AnnotateOpen    bool
	AnnotateFlowID  uint64
	AnnotateComment widget.Editor
	AnnotateColors  [6]widget.Clickable
	AnnotateSave    widget.Clickable

	SplitRatio float32
	SplitDrag  gesture.Drag
	SplitDragX float32
	SplitPx    float32
	LeftDrawn  int

	InspectorCollapsed bool
	InspectorToggle    widget.Clickable
	narrow             bool
	narrowInspector    bool

	StatusClose   widget.Clickable
	statusShown   string
	statusAt      time.Time
	statusLeaving string
	statusLeaveAt time.Time

	TabReq  widget.Clickable
	TabResp widget.Clickable
	ActTab  int

	ViewRaw, ViewPretty, ViewHex, ViewRender widget.Clickable
	RenderMode                               int

	SecHeaders, SecBody, SecParams, SecCookies widget.Clickable
	SecTab                                     int

	ReqHeadersList  widget.List
	RespHeadersList widget.List
	ParamsList      widget.List
	CookiesList     widget.List
	BodyList        widget.List
	InspCopy        widget.Clickable

	BodyViewer    *workspace.ResponseViewer
	BodyViewerKey paneTextKey
	BodySearch    workspace.SearchBox
	BodySearchBtn widget.Clickable
	BodyBin       binview.Picker
	BodyDrag      gesture.Drag
	BodyDragY     float32
	WSBin         binview.Picker

	WSList   widget.List
	WSRowClk []*widget.Clickable

	WSCtxOpen    bool
	WSCtxID      uint64
	WSCtxCopyMsg widget.Clickable
	WSCtxCopyURL widget.Clickable
	wsCtxMenuTag int
	wsDetailFor  uint64

	menuView      string
	inspectedFor  uint64
	inspFlow      *Flow
	annotateFocus bool
	filterTag     int
	WSSelected    uint64

	histVis         [len(histCols)]bool
	wsVis           [len(wsColWidths)]bool
	flowFilterBuf   []*Flow
	flowFilterKey   flowFilterKey
	flowFilterValid bool
	rowLive         map[uint64]*rowWidgets
	rowNext         map[uint64]*rowWidgets
	wsRowLive       map[uint64]*rowWidgets
	wsRowNext       map[uint64]*rowWidgets
	wsBinID         uint64
	wsBin           bool
	wsFilterBuf     []*WSMessage
	wsFilterRev     uint64
	wsFilterQuery   string
	wsFilterValid   bool

	paramsKey   paneTextKey
	paramsCache [][2]string

	paneCacheKey paneTextKey
	paneCache    struct {
		txt   string
		lines []string
	}

	InterceptSwitch widget.Bool
	InterceptRespSw widget.Bool
	HeldEditor      widget.Editor
	HeldEditorFor   uint64
	heldLoaded      string
	heldTail        []byte
	heldNote        string
	ForwardBtn      widget.Clickable
	DropBtn         widget.Clickable

	BindAddr   widget.Editor
	bindSeeded bool

	GenCABtn        widget.Clickable
	InstallCABtn    widget.Clickable
	RemoveCABtn     widget.Clickable
	ExportPEMBtn    widget.Clickable
	ExportDERBtn    widget.Clickable
	DecryptSwitch   widget.Bool
	HelpBtn         widget.Clickable
	RevealBtn       widget.Clickable
	CopyPathBtn     widget.Clickable
	CABanner        string
	DecryptHint     string
	HelpOpen        bool
	caLoadAttempted bool
	caBusy          bool
	caDone          chan caJobResult
	caQueue         []caQueued
	TrustNotifySet  bool
	NotifySet       bool

	SecTargetsOpen bool
	SecTLSOpen     bool
	SecIRulesOpen  bool
	SecMROpen      bool
	SecScopeOpen   bool
	SecTargetsHdr  widget.Clickable
	SecTLSHdr      widget.Clickable
	SecIRulesHdr   widget.Clickable
	SecMRHdr       widget.Clickable
	SecScopeHdr    widget.Clickable
	SidebarList    widget.List
	sbRowH         []int
	sbRowW         int
	sbScrollable   bool
	sbTotal        int
	sbViewH        int
	sbPad          int
	sbTrack        int
	sbThumb        image.Rectangle
	sbGrabY        float32
	sbDrag         gesture.Drag
	sbHover        widgets.Hover
	sbThumbHover   widgets.Hover
	sbFade         widgets.Fade

	TargetInput  widget.Editor
	TargetAddBtn widget.Clickable
	TargetBanner string
	TargetRows   map[string]*TargetRow

	IRulesReqTab   widget.Clickable
	IRulesRespTab  widget.Clickable
	IRulesActive   string
	IRuleFieldBtn  widget.Clickable
	IRuleFieldSel  int
	IRuleValInput  widget.Editor
	IRuleOrBtn     widget.Clickable
	IRuleOr        bool
	IRuleAddBtn    widget.Clickable
	IRuleEnableSw  widget.Bool
	IRulePresetImg widget.Clickable
	IRuleRows      []*CondRow

	MRTypeBtn   widget.Clickable
	MRTypeSel   int
	MRAreaBtn   widget.Clickable
	MRAreaSel   int
	MRPatInput  widget.Editor
	MRReplInput widget.Editor
	MRCommInput widget.Editor
	MRRegexSw   widget.Bool
	MRAddBtn    widget.Clickable
	MRPresetCSP widget.Clickable
	MRRows      []*MRRow

	ScopeKindBtn  widget.Clickable
	ScopeKindSel  int
	ScopeFieldBtn widget.Clickable
	ScopeFieldSel int
	ScopePatInput widget.Editor
	ScopeAddBtn   widget.Clickable
	ScopeRows     []*ScopeRow

	Config       Config
	configLoaded bool
	dirty        bool
	saveAt       time.Time
	savePending  bool
}

type rowWidgets struct {
	Click widget.Clickable
	More  widget.Clickable
	ctx   int
}

type flowFilterKey struct {
	rev       uint64
	query     string
	hideNoise bool
	col       string
	asc       bool
}

type TargetRow struct {
	Edit, Remove, Copy, Expand   widget.Clickable
	Expanded                     bool
	UpstreamAuto, UpstreamManual widget.Clickable
	TLSDecrypt, TLSTunnel        widget.Clickable
	AddrInput, DelayInput        widget.Editor
	DoH                          widget.Bool
	delaySeeded                  bool
}

type CondRow struct {
	Enable widget.Bool
	Remove widget.Clickable
	Op     widget.Clickable
}

type MRRow struct {
	Enable widget.Bool
	Remove widget.Clickable
	Up     widget.Clickable
	Down   widget.Clickable
}

type ScopeRow struct {
	Enable widget.Bool
	Remove widget.Clickable
}

func (s *UIState) Ensure() {
	if s.Store == nil {
		s.Store = NewStore()
	}
	if s.Proxy == nil {
		s.Proxy = NewProxy(s.Store)
	}
	if s.SplitRatio <= 0 {
		s.SplitRatio = 0.62
	}
	if s.View == "" {
		s.View = ViewHistory
	}
	if s.IRulesActive == "" {
		s.IRulesActive = HeldRequest
	}
	if s.SortColumn == "" {
		s.SortColumn = "#"
		s.SortAsc = true
	}
	if !s.bindSeeded {
		s.bindSeeded = true
		if s.BindAddr.Text() == "" {
			s.BindAddr.SetText(DefaultAddr)
		}
	}
	s.BindAddr.SingleLine = true
	s.Filter.SingleLine = true
	s.Filter.Submit = true
	s.TargetInput.SingleLine = true
	s.IRuleValInput.SingleLine = true
	s.MRPatInput.SingleLine = true
	s.MRReplInput.SingleLine = true
	s.MRCommInput.SingleLine = true
	s.ScopePatInput.SingleLine = true
	if s.TargetRows == nil {
		s.TargetRows = make(map[string]*TargetRow)
	}
	if s.Proxy != nil && s.Proxy.Rules == nil {
		s.Proxy.Rules = NewRules()
	}

	if !s.configLoaded {
		s.configLoaded = true
		s.Config = LoadConfig()
		s.applyLoadedConfig()
	}

	if !s.caLoadAttempted {
		s.caLoadAttempted = true
		dir := persist.MITMDir()
		MigrateLegacyCA(dir)
		if _, err := os.Stat(CACertPath(dir)); err == nil {
			if ca, err := LoadCA(dir); err == nil {
				s.Proxy.SetCA(ca)
			}
		}
		if s.DecryptSwitch.Value && s.Proxy.CA() != nil {
			s.Proxy.SetIntercept(true)
		} else {
			s.DecryptSwitch.Value = s.Proxy.Intercepting()
		}
	}
}

func (s *UIState) applyLoadedConfig() {
	c := s.Config
	if c.BindAddr != "" {
		s.BindAddr.SetText(c.BindAddr)
	}
	if c.View != "" {
		s.View = c.View
	}
	if c.InspectorWidthPx > 0 {
	}
	s.InspectorCollapsed = c.InspectorCollapsed
	s.SecTargetsOpen = boolOr(c.SecTargetsOpen, true)
	s.SecTLSOpen = boolOr(c.SecTLSOpen, true)
	s.SecIRulesOpen = boolOr(c.SecIRulesOpen, false)
	s.SecMROpen = boolOr(c.SecMROpen, false)
	s.SecScopeOpen = boolOr(c.SecScopeOpen, false)
	if c.SortColumn != "" {
		s.SortColumn = c.SortColumn
		s.SortAsc = c.SortAsc
	}
	c.ApplyTo(s.Proxy)
	if c.Decrypt {
		s.DecryptSwitch.Value = true
	}
	s.InterceptRespSw.Value = c.InterceptResponses
	s.Proxy.Manual.SetInterceptResponses(c.InterceptResponses)
}

func (s *UIState) MarkDirty() { s.dirty = true }

func (s *UIState) Dirty() bool {
	d := s.dirty
	s.dirty = false
	return d
}

func (s *UIState) SnapshotConfig() Config {
	c := s.Config
	c.BindAddr = s.BindAddr.Text()
	c.View = s.View
	c.Decrypt = s.DecryptSwitch.Value
	c.InspectorCollapsed = s.InspectorCollapsed
	targets, tls, irules, mr, scope := s.SecTargetsOpen, s.SecTLSOpen, s.SecIRulesOpen, s.SecMROpen, s.SecScopeOpen
	c.SecTargetsOpen, c.SecTLSOpen, c.SecIRulesOpen, c.SecMROpen, c.SecScopeOpen = &targets, &tls, &irules, &mr, &scope
	c.SortColumn = s.SortColumn
	c.SortAsc = s.SortAsc
	c.InterceptResponses = s.InterceptRespSw.Value
	c.CaptureFrom(s.Proxy)
	s.Config = c
	return c
}

func MITMDir() string { return persist.MITMDir() }
