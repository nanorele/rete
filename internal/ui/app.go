package ui

import (
	"bytes"
	"context"
	_ "embed"
	"image"
	"image/color"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/colorpicker"
	dropui "rete/internal/ui/dropzones"
	"rete/internal/ui/environments"
	explorerui "rete/internal/ui/explorer"
	"rete/internal/ui/flow"
	harui "rete/internal/ui/har"
	"rete/internal/ui/mitm"
	netui "rete/internal/ui/netlimit"
	"rete/internal/ui/settings"
	"rete/internal/ui/sidebar"
	"rete/internal/ui/tabbar"
	"rete/internal/ui/theme"
	"rete/internal/ui/titlebar"
	"rete/internal/ui/varpopup"
	"rete/internal/ui/widgets"
	"rete/internal/ui/workspace"
	"rete/internal/utils"
	"rete/pkg/folderpick"
	"rete/pkg/fontsubset"
	"slices"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/nanorele/gio-x/explorer"
	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/font/opentype"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/system"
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

type AppUI struct {
	Theme           *material.Theme
	Window          *app.Window
	TitleBar        titlebar.Bar
	Explorer        *explorer.Explorer
	Drop            dropui.State
	sidebarZones    []sidebar.DropZoneRect
	mitmFlowsTbl    *widgets.Table
	pendingEnvClose *environments.EnvironmentUI
	envMenuAtPress  bool
	EnvColorPicker  colorpicker.State
	colorPicked     func(color.NRGBA)
	EnvColorEnvID   string
	windowSize      image.Point
	DraggedEnv      *environments.EnvironmentUI
	DragEnvOriginY  float32
	DragEnvCurrentY float32
	DragEnvActive   bool

	DraggedNode      *collections.CollectionNode
	DragNodeOriginY  float32
	DragNodeCurrentY float32
	DragNodeOriginX  float32
	DragNodeCurrentX float32
	DragNodeActive   bool
	DragNodeWinOrig  f32.Point
	DragNodeWinPos   f32.Point
	Tabs             []*workspace.RequestTab
	ActiveIdx        int
	LayoutPrefs      workspace.LayoutPrefs
	TabsList         widget.List
	TabBar           *tabbar.Strip
	ImportBtn        widget.Clickable
	AddColBtn        widget.Clickable
	ColsMenuBtn      widget.Clickable
	ColsExpandAll    widget.Clickable
	ColsCollapseAll  widget.Clickable
	ColsAddSepBtn    widget.Clickable
	ColsMenuOpen     bool
	Collections      []*collections.CollectionUI
	VisibleCols      []*collections.CollectionNode
	SidebarWidth     int
	SidebarDrag      gesture.Drag
	SidebarDragX     float32
	sidebarDrawnW    int
	contentLeft      int
	popupOpen        bool
	minSizeScale     float32
	uiTaskMu         sync.Mutex
	uiTasks          []func()
	sidebarWidthPx   float32
	scriptsDivY      int
	envDivY          int
	BtnSidebarToggle widget.Clickable
	ColList          widget.List
	prevColFirst     int
	prevColOffset    int
	prevEnvFirst     int
	prevEnvOffset    int
	ColLoadedChan    chan *collections.CollectionUI
	ImportEnvBtn     widget.Clickable
	AddEnvBtn        widget.Clickable
	EnvsMenuBtn      widget.Clickable
	EnvsAddSepBtn    widget.Clickable
	EnvsMenuOpen     bool
	Environments     []*environments.EnvironmentUI
	ActiveEnvID      string
	EnvList          widget.List
	EnvLoadedChan    chan *environments.EnvironmentUI
	SidebarEnvHeight int

	envRowH         int
	colRowH         int
	stickyBandH     int
	stickyScroll    gesture.Scroll
	colBarScroll    gesture.Scroll
	envBarScroll    gesture.Scroll
	scriptBarScroll gesture.Scroll
	colRowYs        map[int]int
	colAfterLastY   int
	SidebarEnvDrag  gesture.Drag
	SidebarEnvDragY float32
	EditingEnv      *environments.EnvironmentUI

	RenamingNode *collections.CollectionNode

	TabCtxClose         widget.Clickable
	TabCtxCloseOthers   widget.Clickable
	settingsCategory    int
	sidebarDividerHover bool
	TabCtxCloseAll      widget.Clickable
	TabCtxToFlow        widget.Clickable

	ColsExpanded    bool
	ColsHeaderClick widget.Clickable
	EnvsExpanded    bool
	EnvsHeaderClick widget.Clickable

	ScriptsExpanded    bool
	ScriptsHeaderClick widget.Clickable
	AddScriptBtn       widget.Clickable
	ScriptsMenuBtn     widget.Clickable
	ScriptsMenuOpen    bool
	ImportScriptBtn    widget.Clickable
	ScriptsAddSepBtn   widget.Clickable
	ScriptList         widget.List
	ScriptRows         []*sidebar.ScriptRow
	scriptSeq          int64
	scriptRowH         int
	draggedScript      *sidebar.ScriptRow
	dragScriptOriginY  float32
	dragScriptCurrentY float32
	dragScriptActive   bool

	SidebarScriptsHeight int
	SidebarScriptsDrag   gesture.Drag
	SidebarScriptsDragY  float32

	ColsBodyHover    widgets.Hover
	ScriptsBodyHover widgets.Hover
	EnvsBodyHover    widgets.Hover
	ColsBodyFade     widgets.Fade
	ScriptsBodyFade  widgets.Fade
	EnvsBodyFade     widgets.Fade

	BtnSecNetlimit widget.Clickable
	Net            netui.Section

	SidebarSection string
	BtnSecRequests widget.Clickable
	BtnSecFlows    widget.Clickable
	BtnSecMITM     widget.Clickable
	BtnSecHAR      widget.Clickable
	Flow           *flow.Editor

	MITM mitm.UIState

	HARView harui.Section

	BtnSecExplorer widget.Clickable
	Web            explorerui.Section

	Settings      model.AppSettings
	SettingsOpen  bool
	SettingsBtn   widget.Clickable
	SettingsState *settings.Editor
	BugReportBtn  widget.Clickable
	BugReportURL  string

	SidebarDropTag bool
	LastPointerPos f32.Point
	windowPlaced   bool

	winWDp    int
	winHDp    int
	winMode   app.WindowMode
	winHWND   uintptr
	winXPx    int
	winYPx    int
	winPosSet bool
	winShown  bool

	VarPopup varpopup.State

	closeConfirm closeConfirm
	confirm      actionConfirm
	refocusFlow  bool
	menuTab      *workspace.RequestTab

	PopupCloseTag   struct{}
	popupCloseTitle bool

	activeEnvVars           map[string]string
	activeEnvDirty          bool
	saveNeeded              bool
	saveMarkedAt            time.Time
	saveFlushTimerSet       bool
	stateSaveMu             sync.Mutex
	stateSaveSeq            uint64
	stateSavedSeq           uint64
	stateSaveWG             sync.WaitGroup
	collectionSaveMu        sync.Mutex
	collectionSaveSeq       uint64
	collectionSavedSeq      map[string]uint64
	collectionSaveWG        sync.WaitGroup
	envSaveMu               sync.Mutex
	envSaveWG               sync.WaitGroup
	envColorSaveDirty       *model.ParsedEnvironment
	dirtyCollections        map[string]*dirtyCollection
	deletedCollections      map[string]struct{}
	collectionFlushTimerSet bool
	collectionFlushArmedAt  time.Time
	collectionFlushArms     int
	rootCtx                 context.Context
	rootCancel              context.CancelFunc

	Title string
}

//go:embed assets/fonts/ttf/Inter-Regular.ttf.br
var fontInterRegular []byte

//go:embed assets/fonts/ttf/Inter-Bold.ttf.br
var fontInterBold []byte

//go:embed assets/fonts/ttf/JetBrainsMono-Regular.ttf.br
var fontJBMRegular []byte

//go:embed assets/fonts/ttf/JetBrainsMono-Bold.ttf.br
var fontJBMBold []byte

//go:embed assets/fonts/ttf/JetBrainsMono-Italic.ttf.br
var fontJBMItalic []byte

//go:embed assets/fonts/ttf/JetBrainsMono-BoldItalic.ttf.br
var fontJBMBoldItalic []byte

//go:embed assets/fonts/ttf/NotoColorEmoji.ttf.br
var fontNotoColorEmoji []byte

//go:embed assets/fonts/ttf/NotoSansHebrew-Regular.ttf.br
var fontNotoHebrew []byte

//go:embed assets/fonts/ttf/NotoSansArabic-Regular.ttf.br
var fontNotoArabic []byte

//go:embed assets/fonts/ttf/NotoSansThai-Regular.ttf.br
var fontNotoThai []byte

//go:embed assets/fonts/ttf/NotoSansDevanagari-Regular.ttf.br
var fontNotoDevanagari []byte

//go:embed assets/fonts/ttf/NotoSansBengali-Regular.ttf.br
var fontNotoBengali []byte

//go:embed assets/fonts/ttf/NotoSansTamil-Regular.ttf.br
var fontNotoTamil []byte

//go:embed assets/fonts/ttf/NotoSansTelugu-Regular.ttf.br
var fontNotoTelugu []byte

//go:embed assets/fonts/ttf/NotoSansKannada-Regular.ttf.br
var fontNotoKannada []byte

//go:embed assets/fonts/ttf/NotoSansMalayalam-Regular.ttf.br
var fontNotoMalayalam []byte

//go:embed assets/fonts/ttf/NotoSansGujarati-Regular.ttf.br
var fontNotoGujarati []byte

//go:embed assets/fonts/ttf/NotoSansGurmukhi-Regular.ttf.br
var fontNotoGurmukhi []byte

//go:embed assets/fonts/ttf/NotoSansSinhala-Regular.ttf.br
var fontNotoSinhala []byte

//go:embed assets/fonts/ttf/NotoSansGeorgian-Regular.ttf.br
var fontNotoGeorgian []byte

//go:embed assets/fonts/ttf/NotoSansArmenian-Regular.ttf.br
var fontNotoArmenian []byte

//go:embed assets/fonts/ttf/NotoSansKhmer-Regular.ttf.br
var fontNotoKhmer []byte

//go:embed assets/fonts/ttf/NotoSansLao-Regular.ttf.br
var fontNotoLao []byte

//go:embed assets/fonts/ttf/NotoSansMyanmar-Regular.ttf.br
var fontNotoMyanmar []byte

//go:embed assets/fonts/ttf/NotoSansEthiopic-Regular.ttf.br
var fontNotoEthiopic []byte

//go:embed assets/fonts/ttf/NotoSansCJK-Regular.otf.br
var fontNotoCJK []byte

var embeddedFonts = map[string][]byte{
	"Inter-Regular.ttf":              fontInterRegular,
	"Inter-Bold.ttf":                 fontInterBold,
	"JetBrainsMono-Regular.ttf":      fontJBMRegular,
	"JetBrainsMono-Bold.ttf":         fontJBMBold,
	"JetBrainsMono-Italic.ttf":       fontJBMItalic,
	"JetBrainsMono-BoldItalic.ttf":   fontJBMBoldItalic,
	"NotoColorEmoji.ttf":             fontNotoColorEmoji,
	"NotoSansHebrew-Regular.ttf":     fontNotoHebrew,
	"NotoSansArabic-Regular.ttf":     fontNotoArabic,
	"NotoSansThai-Regular.ttf":       fontNotoThai,
	"NotoSansDevanagari-Regular.ttf": fontNotoDevanagari,
	"NotoSansBengali-Regular.ttf":    fontNotoBengali,
	"NotoSansTamil-Regular.ttf":      fontNotoTamil,
	"NotoSansTelugu-Regular.ttf":     fontNotoTelugu,
	"NotoSansKannada-Regular.ttf":    fontNotoKannada,
	"NotoSansMalayalam-Regular.ttf":  fontNotoMalayalam,
	"NotoSansGujarati-Regular.ttf":   fontNotoGujarati,
	"NotoSansGurmukhi-Regular.ttf":   fontNotoGurmukhi,
	"NotoSansSinhala-Regular.ttf":    fontNotoSinhala,
	"NotoSansGeorgian-Regular.ttf":   fontNotoGeorgian,
	"NotoSansArmenian-Regular.ttf":   fontNotoArmenian,
	"NotoSansKhmer-Regular.ttf":      fontNotoKhmer,
	"NotoSansLao-Regular.ttf":        fontNotoLao,
	"NotoSansMyanmar-Regular.ttf":    fontNotoMyanmar,
	"NotoSansEthiopic-Regular.ttf":   fontNotoEthiopic,
	"NotoSansCJK-Regular.otf":        fontNotoCJK,
}

func loadEmbeddedTTF(name string) ([]byte, error) {
	b, ok := embeddedFonts[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.ReadAll(brotli.NewReader(bytes.NewReader(b)))
}

var (
	appFontsOnce sync.Once
	appFonts     []font.FontFace
)

func appFontCollection() []font.FontFace {
	appFontsOnce.Do(func() { appFonts = buildFontCollection() })
	return appFonts
}

func buildFontCollection() []font.FontFace {
	var fonts []font.FontFace

	loadTextFont := func(name string) (opentype.Face, bool) {
		b, err := loadEmbeddedTTF(name)
		if err != nil {
			return opentype.Face{}, false
		}
		stripped, err := fontsubset.SubsetEmoji(b)
		if err != nil {
			stripped = b
		}
		face, err := opentype.Parse(stripped)
		if err != nil {
			return opentype.Face{}, false
		}
		return face, true
	}

	addUIFace := func(name string) bool {
		face, ok := loadTextFont(name)
		if !ok {
			return false
		}
		fonts = append(fonts, font.FontFace{Font: face.Font(), Face: face})
		return true
	}
	interLoaded := addUIFace("Inter-Regular.ttf")
	addUIFace("Inter-Bold.ttf")
	if !interLoaded {
		fonts = gofont.Collection()
	}

	addJBM := func(name string, style font.Style, weight font.Weight) {
		face, ok := loadTextFont(name)
		if !ok {
			return
		}
		fonts = append(fonts, font.FontFace{
			Font: font.Font{
				Typeface: widgets.MonoFamilyName,
				Style:    style,
				Weight:   weight,
			},
			Face: face,
		})
	}

	addJBM("JetBrainsMono-Regular.ttf", font.Regular, font.Normal)
	addJBM("JetBrainsMono-Bold.ttf", font.Regular, font.Bold)
	addJBM("JetBrainsMono-Italic.ttf", font.Italic, font.Normal)
	addJBM("JetBrainsMono-BoldItalic.ttf", font.Italic, font.Bold)

	return fonts
}

func NewAppUI() *AppUI {
	th := material.NewTheme()

	th.Shaper = text.NewShaper(
		text.WithCollection(appFontCollection()),
		text.WithLazyCollection(appLazyFontFaces()),
		text.WithoutLigatures(widgets.MonoFamilyName),
	)
	th.Face = "Inter," + widgets.EmojiTypeface

	th.Bg = theme.Bg
	th.Fg = theme.Fg
	th.ContrastBg = theme.Accent
	th.ContrastFg = theme.AccentFg
	th.TextSize = unit.Sp(14)
	settings.Apply(th, model.DefaultSettings())

	win := new(app.Window)
	winWDp, winHDp := 1280, 720
	saved := persist.Load()
	startScale := float32(1)
	if saved.Settings != nil {
		startScale = settings.Sanitize(*saved.Settings).UIScale
	}
	if savedWindowSizeUsable(saved.WindowWidthDp, saved.WindowHeightDp, startScale) {
		winWDp = saved.WindowWidthDp
		winHDp = saved.WindowHeightDp
	}
	winOpts := []app.Option{
		app.Title("Rete"),
		app.Decorated(false),
		app.MinSize(minWindowSize(startScale)),
		app.Size(unit.Dp(float32(winWDp)), unit.Dp(float32(winHDp))),
	}
	switch saved.WindowMode {
	case "maximized":
		winOpts = append(winOpts, app.Maximized.Option())
	case "fullscreen":
		winOpts = append(winOpts, app.Fullscreen.Option())
	}
	win.Option(winOpts...)

	defs := model.DefaultSettings()
	defaultSidebar := defs.DefaultSidebarWidthPx
	if defaultSidebar <= 0 {
		defaultSidebar = 250
	}
	ui := &AppUI{
		Theme:            th,
		Window:           win,
		SidebarWidth:     defaultSidebar,
		minSizeScale:     startScale,
		SidebarEnvHeight: 0,
		ColLoadedChan:    make(chan *collections.CollectionUI, 64),
		EnvLoadedChan:    make(chan *environments.EnvironmentUI, 64),
		TabBar:           tabbar.NewStrip(),
		activeEnvDirty:   true,
		ColsExpanded:     true,
		EnvsExpanded:     true,
		ScriptsExpanded:  true,
		SidebarSection:   "requests",
		dirtyCollections: make(map[string]*dirtyCollection),
		Settings:         model.DefaultSettings(),
	}
	ui.rootCtx, ui.rootCancel = context.WithCancel(context.Background())
	go workspace.CleanupOrphanRespTmp()
	ui.Explorer = explorer.NewExplorer(ui.Window)
	ui.TabsList.Axis = layout.Vertical
	ui.ColList.Axis = layout.Vertical
	ui.EnvList.Axis = layout.Vertical
	ui.ScriptList.Axis = layout.Vertical
	ui.initDropzones()
	ui.loadState()
	ui.initNetlimit()
	return ui
}

func (ui *AppUI) pushColLoaded(col *collections.CollectionUI) {
	for {
		select {
		case ui.ColLoadedChan <- col:
			ui.Window.Invalidate()
			return
		default:
			ui.Window.Invalidate()
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func (ui *AppUI) pushEnvLoaded(env *environments.EnvironmentUI) {
	for {
		select {
		case ui.EnvLoadedChan <- env:
			ui.Window.Invalidate()
			return
		default:
			ui.Window.Invalidate()
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func (ui *AppUI) revealLinkedNode(tab *workspace.RequestTab) {
	if tab == nil || tab.LinkedNode == nil || tab.LinkedNode.Collection == nil {
		return
	}
	changed := false
	var walk func(node *collections.CollectionNode) bool
	walk = func(node *collections.CollectionNode) bool {
		if node == tab.LinkedNode {
			return true
		}
		for _, child := range node.Children {
			if walk(child) {
				if !node.Expanded {
					node.Expanded = true
					changed = true
				}
				return true
			}
		}
		return false
	}
	walk(tab.LinkedNode.Collection.Root)
	if changed {
		ui.updateVisibleCols()
	}
}

func (ui *AppUI) relinkTabs() {
	for _, tab := range ui.Tabs {
		if tab.LinkedNode != nil || tab.PendingColID == "" {
			continue
		}
		for _, col := range ui.Collections {
			if col.Data.ID == tab.PendingColID {
				node := collections.NodeAtPath(col.Data.Root, tab.PendingNodePath)
				if node != nil && node.Request != nil {
					tab.LinkedNode = node
					tab.Examples = node.Request.Examples
					tab.PendingColID = ""
					tab.PendingNodePath = nil
				}
				break
			}
		}
	}
}

func (ui *AppUI) updateVisibleCols() {
	visible := ui.VisibleCols[:0]
	var build func(node *collections.CollectionNode)
	build = func(node *collections.CollectionNode) {
		visible = append(visible, node)
		if node.Expanded && (node.IsFolder || node.Depth == 0) {
			for _, child := range node.Children {
				build(child)
			}
		}
	}
	for _, col := range ui.Collections {
		build(col.Data.Root)
	}
	ui.VisibleCols = visible
}

func (ui *AppUI) refreshActiveEnv() {
	if !ui.activeEnvDirty {
		return
	}
	ui.activeEnvDirty = false
	ui.activeEnvVars = nil
	for _, e := range ui.Environments {
		if e.Data.ID == ui.ActiveEnvID {
			ui.activeEnvVars = make(map[string]string)
			for _, v := range e.Data.Vars {
				if v.Value != "" {
					ui.activeEnvVars[v.Key] = v.Value
				}
			}
			break
		}
	}
}

func (ui *AppUI) activeEnvSnapshot() map[string]string {
	if ui.activeEnvVars == nil {
		return nil
	}
	snap := make(map[string]string, len(ui.activeEnvVars))
	for k, v := range ui.activeEnvVars {
		snap[k] = v
	}
	return snap
}

func (ui *AppUI) importDroppedData(data []byte) {
	go func() {
		id := persist.NewRandomID()
		if col, err := collections.ParseCollection(bytes.NewReader(data), id); err == nil && col != nil && col.Name != "" {
			if werr := persist.AtomicWriteFile(filepath.Join(persist.CollectionsDir(), id+".json"), data); werr == nil {
				ui.pushColLoaded(&collections.CollectionUI{Data: col})
			}
			return
		}

		envID := persist.NewRandomID()
		if env, err := environments.ParseEnvironment(bytes.NewReader(data), envID); err == nil && env != nil && env.Name != "" {
			if werr := persist.AtomicWriteFile(filepath.Join(persist.EnvironmentsDir(), envID+".json"), data); werr == nil {
				ui.pushEnvLoaded(&environments.EnvironmentUI{Data: env})
			}
			return
		}
	}()
}

func (ui *AppUI) Run() error {
	var ops op.Ops
	for {
		e := ui.Window.Event()
		ui.Explorer.ListenEvents(e)
		if h, ok := windowHandleFromEvent(e); ok {
			ui.winHWND = h
		}
		if p, ok := e.(interface{ PortalHandle() (string, func()) }); ok {
			folderpick.SetParentWindow(p.PortalHandle)
		}
		if dp, ok := e.(interface{ DroppedPaths() []string }); ok {
			var pos f32.Point
			if pp, ok := e.(interface{ DroppedPosition() (float32, float32) }); ok {
				x, y := pp.DroppedPosition()
				pos = f32.Point{X: x, Y: y}
			}
			ui.onOSFilesDropped(dp.DroppedPaths(), pos)
		}
		if dg, ok := e.(interface {
			DraggedFiles() (float32, float32, bool)
		}); ok {
			x, y, active := dg.DraggedFiles()
			ui.onOSFilesDragged(f32.Point{X: x, Y: y}, active)
		}
		switch e := e.(type) {
		case transfer.DataEvent:
			rc := e.Open()
			go func() {
				data, err := io.ReadAll(rc)
				if err == nil {
					ui.importDroppedData(data)
				}
			}()
		case app.DestroyEvent:
			if ui.rootCancel != nil {
				ui.rootCancel()
			}
			ui.persistForExit()
			ui.Web.Close()
			return e.Err
		case app.ConfigEvent:
			if ui.windowShown() {
				if e.Config.Mode != ui.winMode {
					ui.winMode = e.Config.Mode
					ui.saveState()
				}
			}
			ui.TitleBar.Maximized = ui.winMode == app.Maximized || ui.winMode == app.Fullscreen
			ui.Window.Invalidate()
		case app.FrameEvent:
			if !ui.windowPlaced {
				ui.windowPlaced = true
				if ui.winMode == app.Windowed && !ui.restoreWindowPos() {
					ui.Window.Perform(system.ActionCenter)
				}
			}

			if ui.windowShown() && ui.winMode == app.Windowed && e.Metric.PxPerDp > 0 && e.Size.X > 0 && e.Size.Y > 0 {
				wDp := int(float32(e.Size.X) / e.Metric.PxPerDp)
				hDp := int(float32(e.Size.Y) / e.Metric.PxPerDp)
				if wDp > 0 && hDp > 0 && (wDp != ui.winWDp || hDp != ui.winHDp) {
					ui.winWDp = wDp
					ui.winHDp = hDp
					ui.saveState()
				}
			}
			ui.trackWindowPos()

			for {
				select {
				case col := <-ui.ColLoadedChan:
					ui.Collections = append(ui.Collections, col)
					ui.relinkTabs()
					ui.updateVisibleCols()
					ui.saveState()
					ui.Window.Invalidate()
				case env := <-ui.EnvLoadedChan:
					ui.Environments = append(ui.Environments, env)
					if ui.ActiveEnvID == "" {
						ui.ActiveEnvID = env.Data.ID
						ui.activeEnvDirty = true
					}
					ui.saveState()
					ui.Window.Invalidate()
				default:
					goto Render
				}
			}
		Render:
			gtx := app.NewContext(&ops, e)
			if ui.Settings.UITextSize > 0 {
				gtx.Metric.PxPerSp *= float32(ui.Settings.UITextSize) / 14
			}
			if ui.Settings.UIScale != ui.minSizeScale {
				ui.minSizeScale = ui.Settings.UIScale
				ui.Window.Option(app.MinSize(minWindowSize(ui.minSizeScale)))
			}
			if ui.Settings.UIScale > 0 {
				gtx.Metric.PxPerDp *= ui.Settings.UIScale
				gtx.Metric.PxPerSp *= ui.Settings.UIScale
			}
			layout.Inset{
				Top:    e.Insets.Top,
				Bottom: e.Insets.Bottom,
				Left:   e.Insets.Left,
				Right:  e.Insets.Right,
			}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return ui.layoutApp(gtx)
			})
			ui.endExplorerFrame()
			e.Frame(gtx.Ops)
			ui.flushSaveState()
			ui.flushCollectionSaves()
		}
	}
}

func closeTabMenus(t *workspace.RequestTab) {
	if t == nil {
		return
	}
	t.SendMenuOpen = false
	t.MethodListOpen = false
	t.ProtocolListOpen = false
	t.BodyTypeOpen = false
	t.ExampleListOpen = false
	t.AuthTypeOpen = false
	t.RespCtxOpen = false
	t.CloseWSMenus()
}

func (ui *AppUI) persistForExit() {
	ui.closeNetlimit()
	for _, tab := range ui.Tabs {
		tab.CancelRequest()
		tab.MarkClosed()
	}
	ui.persistNow()
}

func (ui *AppUI) persistNow() {
	ui.commitVarPopup()
	if ui.EditingEnv != nil {
		ui.commitEditingEnv()
	}
	if ui.Flow != nil {
		ui.Flow.FlushView()
	}
	if ui.envColorSaveDirty != nil {
		ui.saveEnvironmentAsync(ui.envColorSaveDirty)
		ui.envColorSaveDirty = nil
	}
	ui.stateSaveWG.Wait()
	ui.collectionSaveWG.Wait()
	ui.envSaveWG.Wait()
	ui.flushCollectionSavesSync()
	ui.saveStateSync()
}

func (ui *AppUI) loadState() {
	state, raw := persist.LoadWithRaw()

	if bytes.Contains(raw, []byte(`"mono_font"`)) {
		ui.saveNeeded = true
	}

	if state.Settings != nil {
		ui.Settings = settings.Sanitize(*state.Settings)
	} else {
		ui.Settings = model.DefaultSettings()
	}
	settings.Apply(ui.Theme, ui.Settings)
	if !ui.Settings.RestoreTabsOnStartup {
		state.Tabs = nil
	}
	for _, ts := range state.Tabs {
		ui.Tabs = append(ui.Tabs, workspace.TabFromState(ts))
	}
	if len(ui.Tabs) == 0 {
		ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("New request"))
	}
	ui.ActiveIdx = state.ActiveIdx
	if ui.ActiveIdx >= len(ui.Tabs) || ui.ActiveIdx < 0 {
		ui.ActiveIdx = 0
	}

	if state.SidebarWidthPx > 0 {
		ui.SidebarWidth = state.SidebarWidthPx
	} else if ui.Settings.DefaultSidebarWidthPx > 0 {
		ui.SidebarWidth = ui.Settings.DefaultSidebarWidthPx
	}
	if state.SidebarEnvHeightPx > 0 {
		ui.SidebarEnvHeight = state.SidebarEnvHeightPx
	}
	if restorableSection(state.SidebarSection) {
		ui.SidebarSection = state.SidebarSection
	}
	if state.SidebarScriptsHeightPx > 0 {
		ui.SidebarScriptsHeight = state.SidebarScriptsHeightPx
	}
	if state.ColsExpanded != nil {
		ui.ColsExpanded = *state.ColsExpanded
	}
	if state.EnvsExpanded != nil {
		ui.EnvsExpanded = *state.EnvsExpanded
	}
	if state.ScriptsExpanded != nil {
		ui.ScriptsExpanded = *state.ScriptsExpanded
	}

	loadedCols := collections.LoadAll()
	colByID := make(map[string]*collections.ParsedCollection, len(loadedCols))
	for _, c := range loadedCols {
		colByID[c.ID] = c
	}
	addedCols := make(map[string]bool, len(loadedCols))
	for _, id := range state.CollectionIDsOrder {
		if persist.IsSeparatorID(id) && !addedCols[id] {
			ui.Collections = append(ui.Collections, collections.NewSeparator(id))
			addedCols[id] = true
			continue
		}
		if c, ok := colByID[id]; ok && !addedCols[id] {
			ui.Collections = append(ui.Collections, &collections.CollectionUI{Data: c})
			addedCols[id] = true
		}
	}
	for _, c := range loadedCols {
		if !addedCols[c.ID] {
			ui.Collections = append(ui.Collections, &collections.CollectionUI{Data: c})
			addedCols[c.ID] = true
		}
	}
	ui.relinkTabs()

	loadedEnvs := environments.LoadAll()
	envByID := make(map[string]*model.ParsedEnvironment, len(loadedEnvs))
	for _, e := range loadedEnvs {
		envByID[e.ID] = e
	}
	added := make(map[string]bool, len(loadedEnvs))
	for _, id := range state.EnvIDsOrder {
		if persist.IsSeparatorID(id) && !added[id] {
			ui.Environments = append(ui.Environments, &environments.EnvironmentUI{
				Data:        &model.ParsedEnvironment{ID: id},
				IsSeparator: true,
			})
			added[id] = true
			continue
		}
		if e, ok := envByID[id]; ok && !added[id] {
			ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: e})
			added[id] = true
		}
	}
	for _, e := range loadedEnvs {
		if !added[e.ID] {
			ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: e})
			added[e.ID] = true
		}
	}
	ui.ActiveEnvID = state.ActiveEnvID
	ui.activeEnvDirty = true

	if state.CollectionExpanded != nil {
		for _, c := range ui.Collections {
			if c.Data == nil || c.Data.Root == nil {
				continue
			}
			paths, ok := state.CollectionExpanded[c.Data.ID]
			if !ok {
				continue
			}
			var clear func(node *collections.CollectionNode)
			clear = func(node *collections.CollectionNode) {
				if node == nil {
					return
				}
				if node.IsFolder || node.Depth == 0 {
					node.Expanded = false
				}
				for _, child := range node.Children {
					clear(child)
				}
			}
			clear(c.Data.Root)
			for _, path := range paths {
				if node := collections.NodeAtPath(c.Data.Root, path); node != nil {
					node.Expanded = true
				}
			}
		}
	}

	ui.applyWindowState(state)

	ui.updateVisibleCols()
}

func (ui *AppUI) applyWindowState(state persist.AppState) {
	if state.WindowWidthDp > 0 && state.WindowHeightDp > 0 {
		ui.winWDp = state.WindowWidthDp
		ui.winHDp = state.WindowHeightDp
	}
	if state.WindowXPx != nil && state.WindowYPx != nil {
		ui.winXPx = *state.WindowXPx
		ui.winYPx = *state.WindowYPx
		ui.winPosSet = true
	}
	switch state.WindowMode {
	case "maximized":
		ui.winMode = app.Maximized
	case "fullscreen":
		ui.winMode = app.Fullscreen
	default:
		ui.winMode = app.Windowed
	}
}

func (ui *AppUI) buildStateSnapshot() persist.AppState {
	settings := ui.Settings
	settings.DefaultHeaders = slices.Clone(settings.DefaultHeaders)
	settings.SyntaxOverrides = maps.Clone(settings.SyntaxOverrides)
	settings.ThemeOverrides = maps.Clone(settings.ThemeOverrides)
	settings.CustomThemes = slices.Clone(settings.CustomThemes)
	colsExpanded := ui.ColsExpanded
	envsExpanded := ui.EnvsExpanded
	scriptsExpanded := ui.ScriptsExpanded
	state := persist.AppState{
		Tabs:                   make([]persist.TabState, 0, len(ui.Tabs)),
		ActiveIdx:              ui.ActiveIdx,
		ActiveEnvID:            ui.ActiveEnvID,
		SidebarWidthPx:         ui.SidebarWidth,
		SidebarEnvHeightPx:     ui.SidebarEnvHeight,
		SidebarSection:         ui.SidebarSection,
		SidebarScriptsHeightPx: ui.SidebarScriptsHeight,
		ColsExpanded:           &colsExpanded,
		EnvsExpanded:           &envsExpanded,
		ScriptsExpanded:        &scriptsExpanded,
		Settings:               &settings,
	}
	for _, e := range ui.Environments {
		if e.Data != nil {
			state.EnvIDsOrder = append(state.EnvIDsOrder, e.Data.ID)
		}
	}
	for _, c := range ui.Collections {
		if c.Data == nil || c.Data.ID == "" {
			continue
		}
		state.CollectionIDsOrder = append(state.CollectionIDsOrder, c.Data.ID)
		if c.Data.Root == nil || c.Data.IsSeparator() {
			continue
		}
		var paths [][]int
		var walk func(node *collections.CollectionNode)
		walk = func(node *collections.CollectionNode) {
			if node == nil {
				return
			}
			if (node.IsFolder || node.Depth == 0) && node.Expanded {
				if node == c.Data.Root {
					paths = append(paths, []int{})
				} else {
					paths = append(paths, collections.NodePathFrom(c.Data.Root, node))
				}
			}
			for _, child := range node.Children {
				walk(child)
			}
		}
		walk(c.Data.Root)
		if state.CollectionExpanded == nil {
			state.CollectionExpanded = make(map[string][][]int)
		}
		state.CollectionExpanded[c.Data.ID] = paths
	}
	for _, tab := range ui.Tabs {
		state.Tabs = append(state.Tabs, workspace.StateFromTab(tab))
	}
	if ui.winWDp > 0 && ui.winHDp > 0 {
		state.WindowWidthDp = ui.winWDp
		state.WindowHeightDp = ui.winHDp
	}
	if ui.winPosSet {
		x, y := ui.winXPx, ui.winYPx
		state.WindowXPx = &x
		state.WindowYPx = &y
	}
	switch ui.winMode {
	case app.Maximized:
		state.WindowMode = "maximized"
	case app.Fullscreen:
		state.WindowMode = "fullscreen"
	}
	return state
}

func (ui *AppUI) saveStateSync() {
	state := ui.buildStateSnapshot()
	data, err := persist.MarshalIndentEasy(&state, "  ")
	if err != nil {
		return
	}
	ui.stateSaveMu.Lock()
	defer ui.stateSaveMu.Unlock()
	_ = persist.AtomicWriteFile(persist.StateFilePath(), data)
}

const stateSaveDebounce = 400 * time.Millisecond

func (ui *AppUI) saveState() {
	if !ui.saveNeeded {
		ui.saveNeeded = true
		ui.saveMarkedAt = time.Now()
	}
}

func (ui *AppUI) flushSaveState() {
	if !ui.saveNeeded {
		return
	}
	if time.Since(ui.saveMarkedAt) < stateSaveDebounce {
		if ui.Window != nil && !ui.saveFlushTimerSet {
			ui.saveFlushTimerSet = true
			win := ui.Window
			time.AfterFunc(stateSaveDebounce, func() { win.Invalidate() })
		}
		return
	}
	ui.saveNeeded = false
	ui.saveFlushTimerSet = false
	state := ui.buildStateSnapshot()
	ui.stateSaveSeq++
	seq := ui.stateSaveSeq
	ui.stateSaveWG.Add(1)
	go func() {
		defer ui.stateSaveWG.Done()
		data, err := persist.MarshalIndentEasy(&state, "  ")
		if err != nil {
			log.Printf("marshal app state: %v", err)
			return
		}
		ui.stateSaveMu.Lock()
		defer ui.stateSaveMu.Unlock()
		if seq < ui.stateSavedSeq {
			return
		}
		ui.stateSavedSeq = seq
		if werr := persist.AtomicWriteFile(persist.StateFilePath(), data); werr != nil {
			log.Printf("save app state: %v", werr)
		}
	}()
}

const collectionSaveDebounce = 500 * time.Millisecond

type dirtyCollection struct {
	col  *collections.ParsedCollection
	last time.Time
}

func (ui *AppUI) markCollectionDirty(col *collections.ParsedCollection) {
	if col == nil || col.ID == "" {
		return
	}
	col.Rev++
	if ui.dirtyCollections == nil {
		ui.dirtyCollections = make(map[string]*dirtyCollection)
	}
	if e, ok := ui.dirtyCollections[col.ID]; ok {
		e.col = col
		e.last = time.Now()
	} else {
		ui.dirtyCollections[col.ID] = &dirtyCollection{col: col, last: time.Now()}
	}
	ui.scheduleCollectionFlush()
}

func (ui *AppUI) scheduleCollectionFlush() {
	if ui.collectionFlushTimerSet || ui.Window == nil {
		return
	}
	ui.collectionFlushTimerSet = true
	ui.collectionFlushArmedAt = time.Now()
	ui.collectionFlushArms++
	win := ui.Window
	time.AfterFunc(collectionSaveDebounce+20*time.Millisecond, func() {
		win.Invalidate()
	})
}

func (ui *AppUI) flushCollectionSaves() {
	if len(ui.dirtyCollections) == 0 {
		ui.collectionFlushTimerSet = false
		return
	}
	if ui.collectionFlushTimerSet && time.Since(ui.collectionFlushArmedAt) >= collectionSaveDebounce {
		ui.collectionFlushTimerSet = false
	}
	var snaps []*collections.PendingSnapshot
	now := time.Now()
	pending := false
	for id, e := range ui.dirtyCollections {
		if now.Sub(e.last) < collectionSaveDebounce {
			pending = true
			continue
		}
		if _, ok := ui.deletedCollections[id]; ok {
			delete(ui.dirtyCollections, id)
			continue
		}
		if s := collections.SnapshotObject(e.col); s != nil {
			snaps = append(snaps, s)
		}
		delete(ui.dirtyCollections, id)
	}
	if pending {
		ui.scheduleCollectionFlush()
	}
	if len(snaps) == 0 {
		return
	}
	ui.collectionSaveSeq++
	seq := ui.collectionSaveSeq
	ui.collectionSaveWG.Add(1)
	go func() {
		defer ui.collectionSaveWG.Done()
		encoded := make([][]byte, len(snaps))
		for i, s := range snaps {
			encoded[i] = s.Encode()
		}
		ui.collectionSaveMu.Lock()
		defer ui.collectionSaveMu.Unlock()
		if ui.collectionSavedSeq == nil {
			ui.collectionSavedSeq = make(map[string]uint64)
		}
		for i, s := range snaps {
			if _, ok := ui.deletedCollections[s.ID]; ok {
				continue
			}
			if seq < ui.collectionSavedSeq[s.ID] || len(encoded[i]) == 0 {
				continue
			}
			ui.collectionSavedSeq[s.ID] = seq
			if err := persist.WriteCollectionFile(s.ID, encoded[i]); err != nil {
				log.Printf("save collection %s: %v", s.ID, err)
			}
		}
	}()
}

func (ui *AppUI) saveEnvironmentAsync(env *model.ParsedEnvironment) {
	if env == nil {
		return
	}
	path, data, err := persist.EnvironmentBytes(env)
	if err != nil {
		log.Printf("marshal environment %s: %v", env.ID, err)
		return
	}
	ui.envSaveWG.Add(1)
	go func() {
		defer ui.envSaveWG.Done()
		ui.envSaveMu.Lock()
		defer ui.envSaveMu.Unlock()
		if werr := persist.AtomicWriteFile(path, data); werr != nil {
			log.Printf("save environment %s: %v", env.ID, werr)
		}
	}()
}

func (ui *AppUI) flushCollectionSavesSync() {
	for _, e := range ui.dirtyCollections {
		_ = collections.SaveToFile(e.col)
	}
	for k := range ui.dirtyCollections {
		delete(ui.dirtyCollections, k)
	}
}

func (ui *AppUI) openRequestInTab(node *collections.CollectionNode) {

	widgets.GlobalVarHover = nil
	widgets.GlobalVarClick = nil
	ui.commitVarPopup()
	ui.VarPopup.Close()

	for i, t := range ui.Tabs {
		if t.LinkedNode == node {
			ui.ActiveIdx = i
			ui.Window.Invalidate()
			return
		}
	}

	rt := workspace.NewRequestTab(node.Name)
	rt.LinkedNode = node
	req := node.Request
	rt.Method = req.Method
	rt.URLInput.SetText(req.URL)
	rt.ReqEditor.SetText(req.Body)
	for _, kv := range workspace.RequestHeaderRows(req) {
		rt.AddHeader(kv.Key, kv.Value)
	}
	rt.BodyType = req.BodyType
	for _, fp := range req.FormParts {
		part := workspace.NewFormPart(fp.Key, fp.Value, fp.Kind, fp.FilePath, 0)
		part.Disabled = fp.Disabled
		rt.FormParts = append(rt.FormParts, part)
		if fp.Kind == model.FormPartFile && fp.FilePath != "" {
			path := fp.FilePath
			ui.statSizeAsync(path, func(size int64) {
				if part.FilePath == path {
					part.FileSize = size
				}
			})
		}
	}
	for _, kv := range req.URLEncoded {
		part := workspace.NewURLEncodedPart(kv.Key, kv.Value)
		part.Disabled = kv.Disabled
		rt.URLEncoded = append(rt.URLEncoded, part)
	}
	rt.BinaryFilePath = req.BinaryPath
	if req.BinaryPath != "" {
		path := req.BinaryPath
		ui.statSizeAsync(path, func(size int64) {
			if rt.BinaryFilePath == path {
				rt.BinaryFileSize = size
			}
		})
	}
	rt.ApplyAuth(req.Auth)
	rt.ApplyCookies(req.Cookies)
	rt.Examples = req.Examples
	rt.ExampleSel = -1

	rt.UpdateSystemHeaders()

	ui.applySharedLayout(rt)

	ui.Tabs = append(ui.Tabs, rt)
	ui.ActiveIdx = len(ui.Tabs) - 1
	ui.saveState()
	ui.Window.Invalidate()
}

// restoreWindowPos puts the window back where it was closed. It runs on the
// first frame, which the Windows backend still renders hidden (the first
// ShowWindow is deferred until after that frame is presented), so the window
// never appears at the default position first.
func (ui *AppUI) restoreWindowPos() bool {
	if !ui.winPosSet || ui.winHWND == 0 || ui.Window == nil {
		return false
	}
	moved := false
	ui.Window.Run(func() {
		moved = moveWindowTo(ui.winHWND, ui.winXPx, ui.winYPx)
	})
	return moved
}

func (ui *AppUI) windowShown() bool {
	if !ui.winShown && windowVisible(ui.winHWND) {
		ui.winShown = true
	}
	return ui.winShown
}

func (ui *AppUI) trackWindowPos() {
	if !ui.windowShown() || ui.winHWND == 0 || ui.winMode != app.Windowed {
		return
	}
	x, y, ok := windowPosition(ui.winHWND)
	if !ok || (ui.winPosSet && x == ui.winXPx && y == ui.winYPx) {
		return
	}
	ui.winXPx = x
	ui.winYPx = y
	ui.winPosSet = true
	ui.saveState()
}

func (ui *AppUI) syncLayoutPrefs() {
	if len(ui.Tabs) == 0 || ui.ActiveIdx < 0 || ui.ActiveIdx >= len(ui.Tabs) {
		return
	}
	src := ui.Tabs[ui.ActiveIdx]
	if src == nil {
		return
	}
	next := ui.LayoutPrefs
	src.MergeLayoutPrefs(&next)
	if next == ui.LayoutPrefs {
		return
	}
	ui.LayoutPrefs = next
	for _, t := range ui.Tabs {
		if t != nil && t != src {
			t.ApplyLayoutPrefs(next)
		}
	}
}

func (ui *AppUI) applySharedLayout(rt *workspace.RequestTab) {
	ui.syncLayoutPrefs()
	if rt == nil {
		return
	}
	rt.ApplyLayoutPrefs(ui.LayoutPrefs)
}

var probeRegion func(name string, dims layout.Dimensions)

func (ui *AppUI) layoutApp(gtx layout.Context) layout.Dimensions {
	ui.windowSize = gtx.Constraints.Max
	ui.drainDroppedFiles()
	ui.drainUITasks()
	if !ui.requestsVisible() || ui.EditingEnv != nil || len(ui.Tabs) == 0 {
		workspace.SetVisibleTab(nil)
	}

	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: ui,
			Kinds:  pointer.Move | pointer.Press | pointer.Release | pointer.Drag,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		ui.LastPointerPos = pe.Position
		if pe.Kind == pointer.Press {
			gtx.Execute(key.FocusCmd{Tag: ui.pressFocusTarget(pe.Position)})
			ui.envMenuAtPress = false
			for _, e := range ui.Environments {
				if e.MenuOpen {
					ui.envMenuAtPress = true
					break
				}
			}
		}
		if pe.Kind == pointer.Release {
			if ui.EditingEnv != nil && !ui.SettingsOpen && !ui.EnvColorPicker.IsOpen() && !ui.envMenuAtPress {
				sidebarRight := 0
				if !ui.hideSidebar() {
					sidebarRight = ui.sidebarDrawnW + 1
				}
				titleBarH := gtx.Dp(unit.Dp(30))
				if int(pe.Position.X) < sidebarRight && int(pe.Position.Y) >= titleBarH {
					ui.pendingEnvClose = ui.EditingEnv
				}
			}
		}
	}
	event.Op(gtx.Ops, ui)
	if ui.SettingsOpen && ui.SettingsState != nil {
		ui.SettingsState.Update(gtx, ui.settingsHost())
	}

	widgets.GlobalPointerPos = ui.LastPointerPos
	widgets.GlobalWindowSize = ui.windowSize

	dim := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d := ui.layoutTitleBar(gtx)
			ui.Drop.TopY = d.Size.Y
			if probeRegion != nil {
				probeRegion("titlebar", d)
			}
			return d
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			var d layout.Dimensions
			if ui.SettingsOpen {
				paint.FillShape(gtx.Ops, ui.Theme.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
				if ui.SettingsState == nil {
					ui.SettingsState = settings.NewEditor(ui.Settings)
					ui.SettingsState.Category = ui.settingsCategory
				}
				d = ui.SettingsState.Layout(gtx, ui.settingsHost())
			} else {
				d = ui.layoutContent(gtx)
			}
			if probeRegion != nil {
				probeRegion("content", d)
			}
			return d
		}),
	)

	anySidebarMenuOpen := ui.ColsMenuOpen || ui.EnvsMenuOpen || ui.ScriptsMenuOpen
	for _, n := range ui.VisibleCols {
		if n.MenuOpen {
			anySidebarMenuOpen = true
			break
		}
	}
	for _, e := range ui.Environments {
		if e.MenuOpen {
			anySidebarMenuOpen = true
			break
		}
	}
	for _, r := range ui.ScriptRows {
		if r.MenuOpen {
			anySidebarMenuOpen = true
			break
		}
	}
	flowDropOpen := ui.SidebarSection == "flows" && ui.Flow != nil && ui.Flow.EnvDropOpen()
	var activeTab *workspace.RequestTab
	if ui.ActiveIdx >= 0 && ui.ActiveIdx < len(ui.Tabs) {
		activeTab = ui.Tabs[ui.ActiveIdx]
	}
	if ui.menuTab != activeTab {
		closeTabMenus(ui.menuTab)
		ui.menuTab = activeTab
	}
	tabMenuOpen := activeTab != nil && (activeTab.SendMenuOpen || activeTab.MethodListOpen || activeTab.ProtocolListOpen || activeTab.BodyTypeOpen || activeTab.ExampleListOpen || activeTab.AuthTypeOpen || activeTab.RespCtxOpen || activeTab.WSMenuOpen())

	closeAllPopups := func() {
		ui.TabBar.TabCtxMenuOpen = false
		ui.Web.CloseMenus()
		ui.closeAllSidebarMenus()
		if ui.Flow != nil {
			ui.Flow.CloseEnvDrop()
		}
		closeTabMenus(activeTab)
	}

	ui.popupOpen = ui.TabBar.TabCtxMenuOpen || anySidebarMenuOpen || tabMenuOpen || flowDropOpen || ui.explorerMenuOpen()
	if ui.popupOpen {
		layout.Stack{}.Layout(gtx,
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				for {
					ev, ok := gtx.Event(
						pointer.Filter{Target: &ui.PopupCloseTag, Kinds: pointer.Press},
						pointer.Filter{Target: &ui.popupCloseTitle, Kinds: pointer.Press},
						key.Filter{Name: key.NameEscape},
					)
					if !ok {
						break
					}
					if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
						closeAllPopups()
						ui.Window.Invalidate()
					}
					if ke, ok := ev.(key.Event); ok && ke.State == key.Press && ke.Name == key.NameEscape {
						closeAllPopups()
						ui.Window.Invalidate()
					}
				}
				titleH := gtx.Dp(unit.Dp(30))
				pass := pointer.PassOp{}.Push(gtx.Ops)
				title := clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, titleH)}.Push(gtx.Ops)
				event.Op(gtx.Ops, &ui.popupCloseTitle)
				title.Pop()
				pass.Pop()
				body := clip.Rect{Min: image.Pt(0, titleH), Max: gtx.Constraints.Max}.Push(gtx.Ops)
				event.Op(gtx.Ops, &ui.PopupCloseTag)
				pointer.CursorDefault.Add(gtx.Ops)
				body.Pop()
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}),
		)
	}

	openVarPopupFor := func(v *widgets.VarHoverState) {
		if ui.VarPopup.Open && ui.VarPopup.SrcEditor == v.Editor && ui.VarPopup.Range == v.Range {
			return
		}
		if ui.VarPopup.Changed() {
			ui.saveVarPopup()
		}
		var val string
		if ui.activeEnvVars != nil {
			val = ui.activeEnvVars[v.Name]
		}
		ui.VarPopup.OpenAt(v.Name, val, v.Editor, v.Range, v.Pos, ui.ActiveEnvID)
		ui.Window.Invalidate()
	}
	widgets.SweepVarHover()
	if widgets.GlobalVarHover != nil && !ui.SettingsOpen {
		openVarPopupFor(widgets.GlobalVarHover)
	}
	if widgets.GlobalVarClick != nil {
		if !ui.SettingsOpen {
			openVarPopupFor(widgets.GlobalVarClick)
		}
		widgets.GlobalVarClick = nil
	}

	if ui.VarPopup.Open && !ui.SettingsOpen {
		ui.VarPopup.Layout(gtx, ui.varPopupHost())
	}

	if ui.SettingsOpen && ui.SettingsState != nil && ui.SettingsState.ColorPicker.IsOpen() {
		ui.layoutColorPickerOverlay(gtx)
	}

	if ui.EnvColorPicker.IsOpen() && !ui.SettingsOpen {
		for ui.EnvColorPicker.CloseBtn.Clicked(gtx) {
			ui.EnvColorPicker.Close()
		}
	}
	if !ui.EnvColorPicker.IsOpen() && ui.envColorSaveDirty != nil {
		ui.saveEnvironmentAsync(ui.envColorSaveDirty)
		ui.envColorSaveDirty = nil
	}
	if ui.EnvColorPicker.IsOpen() && !ui.SettingsOpen {
		cur := [3]float32{ui.EnvColorPicker.H, ui.EnvColorPicker.S, ui.EnvColorPicker.V}
		if cur != ui.EnvColorPicker.LastHSV && ui.EnvColorPicker.Kind == colorpicker.KindCustom {
			if ui.colorPicked != nil {
				ui.colorPicked(ui.EnvColorPicker.Color())
			}
			ui.EnvColorPicker.LastHSV = cur
		}
		if cur != ui.EnvColorPicker.LastHSV {
			hex := theme.HexFromColor(ui.EnvColorPicker.Color())
			for _, e := range ui.Environments {
				if e.Data != nil && e.Data.ID == ui.EnvColorEnvID {
					e.Data.HighlightColor = hex
					if ui.EditingEnv == e && e.ColorEditor.Text() != hex {
						e.ColorEditor.SetText(hex)
					}
					ui.envColorSaveDirty = e.Data
					break
				}
			}
			ui.EnvColorPicker.LastHSV = cur
		}
		ui.renderColorPickerOverlay(gtx, &ui.EnvColorPicker)
	}

	ui.rebuildDropZones(gtx)
	ui.layoutDropOverlay(gtx)
	ui.restoreModalFocus(gtx)
	ui.layoutCloseConfirm(gtx)
	ui.layoutConfirm(gtx)

	return dim
}

func (ui *AppUI) layoutColorPickerOverlay(gtx layout.Context) {
	ui.renderColorPickerOverlay(gtx, &ui.SettingsState.ColorPicker)
}

func (ui *AppUI) renderColorPickerOverlay(gtx layout.Context, p *colorpicker.State) {
	pickerSize := colorpicker.Size(gtx)
	pickerW, pickerH := pickerSize.X, pickerSize.Y
	gap := gtx.Dp(unit.Dp(6))

	px := int(p.Anchor.X) + gap
	py := int(p.Anchor.Y) + gap
	if px+pickerW > gtx.Constraints.Max.X {
		px = gtx.Constraints.Max.X - pickerW - gap
	}
	if py+pickerH > gtx.Constraints.Max.Y {
		py = int(p.Anchor.Y) - pickerH - gap
	}
	if py+pickerH > gtx.Constraints.Max.Y {
		py = gtx.Constraints.Max.Y - pickerH
	}
	if px < 0 {
		px = 0
	}
	if py < 0 {
		py = 0
	}
	pickerRect := image.Rect(px, py, px+pickerW, py+pickerH)

	macro := op.Record(gtx.Ops)

	backdropStack := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)

	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &p.Backdrop,
			Kinds:  pointer.Press,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		pos := image.Pt(int(pe.Position.X), int(pe.Position.Y))
		if pos.In(pickerRect) {
			continue
		}
		p.Close()
	}
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			p.Close()
		}
	}
	if !p.IsOpen() {
		backdropStack.Pop()
		macro.Stop()
		ui.Window.Invalidate()
		return
	}
	event.Op(gtx.Ops, &p.Backdrop)
	pointer.CursorDefault.Add(gtx.Ops)
	backdropStack.Pop()

	pickerOff := op.Offset(image.Pt(px, py)).Push(gtx.Ops)
	pickerGtx := gtx
	pickerGtx.Constraints.Min = image.Pt(pickerW, pickerH)
	pickerGtx.Constraints.Max = pickerGtx.Constraints.Min
	colorpicker.Render(pickerGtx, ui.Theme, p)
	pickerOff.Pop()
	op.Defer(gtx.Ops, macro.Stop())
}

func (ui *AppUI) closeAllSidebarMenus() {
	ui.ColsMenuOpen = false
	ui.EnvsMenuOpen = false
	ui.ScriptsMenuOpen = false
	for _, n := range ui.VisibleCols {
		n.MenuOpen = false
	}
	for _, e := range ui.Environments {
		e.MenuOpen = false
	}
	for _, r := range ui.ScriptRows {
		r.MenuOpen = false
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func (ui *AppUI) postUI(fn func()) {
	ui.uiTaskMu.Lock()
	ui.uiTasks = append(ui.uiTasks, fn)
	ui.uiTaskMu.Unlock()
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
}

func (ui *AppUI) drainUITasks() {
	ui.uiTaskMu.Lock()
	tasks := ui.uiTasks
	ui.uiTasks = nil
	ui.uiTaskMu.Unlock()
	for _, fn := range tasks {
		fn()
	}
}

func (ui *AppUI) statSizeAsync(path string, apply func(size int64)) {
	go func() {
		fi, err := os.Stat(path)
		if err != nil {
			return
		}
		size := fi.Size()
		ui.postUI(func() { apply(size) })
	}()
}

func savedWindowSizeUsable(wDp, hDp int, uiScale float32) bool {
	minW, minH := minWindowSize(uiScale)
	return wDp >= int(minW) && hDp >= int(minH)
}

func restorableSection(id string) bool {
	switch id {
	case "requests", "flows", "har", "mitm", "netlimit", explorerui.ID:
		return true
	}
	return false
}

func minWindowSize(uiScale float32) (unit.Dp, unit.Dp) {
	if uiScale <= 0 {
		uiScale = 1
	}
	return unit.Dp(480 * uiScale), unit.Dp(360 * uiScale)
}

func (ui *AppUI) pressFocusTarget(pos f32.Point) event.Tag {
	if ui.SidebarSection != "flows" || ui.Flow == nil || ui.SettingsOpen || ui.EditingEnv != nil || ui.modalOpen() {
		return nil
	}
	if int(pos.X) < ui.contentLeft {
		return nil
	}
	return ui.Flow
}

func (ui *AppUI) requestsVisible() bool {
	switch ui.SidebarSection {
	case "mitm", "har", "netlimit", "flows", explorerui.ID:
		return false
	}
	return !ui.SettingsOpen
}

func (ui *AppUI) dispatchSend(rt *workspace.RequestTab) {
	ui.commitVarPopup()
	rt.SendMenuOpen = false
	if rt.Method == workspace.MethodWS {
		ui.triggerWSAction(rt)
		ui.saveState()
		return
	}
	if rt.RunOpen {
		rt.RunnerAction(ui.rootCtx, ui.Window, ui.activeEnvSnapshot())
		return
	}
	rt.ExecuteRequest(ui.rootCtx, ui.Window, ui.activeEnvSnapshot())
	ui.saveState()
}

func (ui *AppUI) contentKeyFilters() []event.Filter {
	filters := make([]event.Filter, 0, 8)
	if ui.RenamingNode == nil {
		filters = append(filters, key.Filter{Name: "S", Required: key.ModShortcut})
	}
	if ui.explorerVisible() {
		filters = append(filters,
			key.Filter{Name: "T", Required: key.ModShortcut},
			key.Filter{Name: "N", Required: key.ModShortcut},
			key.Filter{Name: "L", Required: key.ModShortcut},
			key.Filter{Name: "R", Required: key.ModShortcut},
		)
	}
	return append(filters,
		key.Filter{Name: "W", Required: key.ModShortcut},
		key.Filter{Name: "F", Required: key.ModShortcut},
		key.Filter{Name: key.NameReturn, Required: key.ModShortcut},
		key.Filter{Name: key.NameEnter, Required: key.ModShortcut},
	)
}

func (ui *AppUI) handleContentKeys(gtx layout.Context) {
	if ui.closeConfirm.Open {
		ui.closeConfirmKeys(gtx)
		return
	}
	if ui.confirm.Open {
		ui.confirmKeys(gtx)
		return
	}
	filters := ui.contentKeyFilters()
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		ui.contentShortcut(gtx, e.Name)
		if ui.modalOpen() {
			break
		}
	}
}

func (ui *AppUI) contentShortcut(gtx layout.Context, name key.Name) {
	switch name {
	case "S":
		switch {
		case ui.EditingEnv != nil:
			ui.commitEditingEnv()
			gtx.Execute(key.FocusCmd{})
		case ui.SidebarSection == "flows":
			if ui.Flow != nil {
				ui.Flow.SaveScenario()
			}
		case ui.requestsVisible():
			if ui.ActiveIdx >= 0 && ui.ActiveIdx < len(ui.Tabs) {
				if col := ui.Tabs[ui.ActiveIdx].SaveToCollection(); col != nil {
					ui.markCollectionDirty(col)
				}
			}
		}
	case "W":
		if ui.explorerVisible() {
			ui.Web.CloseActiveTab()
			break
		}
		if ui.requestsVisible() && ui.EditingEnv == nil && len(ui.Tabs) > 0 {
			ui.requestCloseTab(ui.ActiveIdx)
		}
	case "T", "N":
		if ui.explorerVisible() {
			ui.Web.NewTab("")
		}
	case "L":
		if ui.explorerVisible() {
			ui.Web.FocusAddress()
		}
	case "R":
		if ui.explorerVisible() {
			ui.Web.Reload()
		}
	case "F":
		ui.findShortcut(gtx)
	case key.NameReturn, key.NameEnter:
		if ui.EditingEnv != nil {
			ui.commitEditingEnv()
			gtx.Execute(key.FocusCmd{})
			break
		}
		if ui.SidebarSection == "flows" {
			if ui.Flow != nil {
				ui.Flow.ToggleRun(ui.flowHost())
			}
			break
		}
		if ui.requestsVisible() && ui.ActiveIdx >= 0 && ui.ActiveIdx < len(ui.Tabs) {
			ui.dispatchSend(ui.Tabs[ui.ActiveIdx])
		}
	}
}

func (ui *AppUI) flowUndoFilters() []event.Filter {
	if ui.SidebarSection != "flows" || ui.EditingEnv != nil || ui.modalOpen() {
		return nil
	}
	return []event.Filter{
		key.Filter{Name: "Z", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "Y", Required: key.ModShortcut},
	}
}

func (ui *AppUI) drainFlowUndo(gtx layout.Context) {
	filters := ui.flowUndoFilters()
	if len(filters) == 0 || ui.Flow == nil {
		return
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch {
		case e.Name == "Y", e.Name == "Z" && e.Modifiers.Contain(key.ModShift):
			ui.Flow.Redo()
		default:
			ui.Flow.Undo()
		}
		ui.Window.Invalidate()
	}
}

// findShortcut routes Ctrl+F to whichever section is on screen. Sections whose
// panes hold no searchable text must swallow it: falling through to the active
// request tab opened a search box on a pane nobody could see, which then popped
// up on its own the next time the user came back to the workspace.
func (ui *AppUI) findShortcut(gtx layout.Context) {
	if ui.EditingEnv != nil {
		return
	}
	switch ui.SidebarSection {
	case "har":
		ui.harHandleSearchShortcut(gtx)
	case "mitm":
		ui.MITM.HandleSearchShortcut(gtx)
	case explorerui.ID:
		ui.Web.HandleSearchShortcut(gtx)
	case "netlimit", "flows":
	default:
		if ui.ActiveIdx >= 0 && ui.ActiveIdx < len(ui.Tabs) {
			ui.Tabs[ui.ActiveIdx].HandleSearchShortcut(gtx)
		}
	}
}

func (ui *AppUI) layoutContent(gtx layout.Context) layout.Dimensions {
	ui.handleContentKeys(gtx)

	for i := range ui.Tabs {
		tab := ui.Tabs[i]
		for tab.LoadFromFileBtn.Clicked(gtx) {
			go func(tab *workspace.RequestTab) {
				rc, err := ui.Explorer.ChooseFile()
				if err != nil || rc == nil {
					return
				}
				defer func() { _ = rc.Close() }()
				data, rerr := io.ReadAll(io.LimitReader(rc, int64(workspace.RequestBodyMaxBytes)+1))
				ui.postUI(func() {
					if tab.Closed.Load() {
						return
					}
					if rerr != nil {
						_ = tab.ReqEditor.LoadFromReader(errReader{rerr})
						return
					}
					_ = tab.ReqEditor.LoadFromReader(bytes.NewReader(data))
				})
			}(tab)
		}
	}

	for ui.TabBar.AddTabBtn.Clicked(gtx) {
		ui.TabBar.TabCtxMenuOpen = false
		newTab := workspace.NewRequestTab("New request")
		ui.applySharedLayout(newTab)
		ui.Tabs = append(ui.Tabs, newTab)
		ui.ActiveIdx = len(ui.Tabs) - 1
	}

	for i := len(ui.Tabs) - 1; i >= 0; i-- {
		for ui.Tabs[i].CloseBtn.Clicked(gtx) {
			ui.TabBar.TabCtxMenuOpen = false
			ui.requestCloseTab(i)
			break
		}
	}

	if ui.TabBar.MidCloseIdx >= 0 {
		idx := ui.TabBar.MidCloseIdx
		ui.TabBar.MidCloseIdx = -1
		ui.TabBar.TabCtxMenuOpen = false
		ui.requestCloseTab(idx)
	}

	for ui.TabCtxToFlow.Clicked(gtx) {
		if idx := ui.TabBar.TabCtxMenuIdx; idx >= 0 && idx < len(ui.Tabs) {
			ui.copyTabToScenario(ui.Tabs[idx])
		}
		ui.TabBar.TabCtxMenuOpen = false
	}
	for ui.TabCtxClose.Clicked(gtx) {
		ui.TabBar.TabCtxMenuOpen = false
		ui.requestCloseTab(ui.TabBar.TabCtxMenuIdx)
	}
	for ui.TabCtxCloseOthers.Clicked(gtx) {
		keep := ui.TabBar.TabCtxMenuIdx
		ui.TabBar.TabCtxMenuOpen = false
		others := make([]*workspace.RequestTab, 0, len(ui.Tabs))
		for i, t := range ui.Tabs {
			if i != keep {
				others = append(others, t)
			}
		}
		ui.requestCloseTabs(others)
	}
	for ui.TabCtxCloseAll.Clicked(gtx) {
		ui.TabBar.TabCtxMenuOpen = false
		ui.requestCloseTabs(append([]*workspace.RequestTab(nil), ui.Tabs...))
	}

	if len(ui.Tabs) == 0 {
		ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("New request"))
		ui.ActiveIdx = 0
	}

	paint.FillShape(gtx.Ops, ui.Theme.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())

	ui.refreshActiveEnv()

	var moved bool
	var finalX float32
	var released bool

	minSidebarWidth := gtx.Dp(unit.Dp(160))
	maxSidebarWidth := gtx.Constraints.Max.X / 2
	if room := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(320)); room < maxSidebarWidth {
		maxSidebarWidth = room
	}
	clampSidebar := func(w int) int {
		if w > maxSidebarWidth {
			w = maxSidebarWidth
		}
		if w < minSidebarWidth {
			w = minSidebarWidth
		}
		return w
	}

	for {
		e, ok := ui.SidebarDrag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		pos := e.Position.X + float32(ui.sidebarDrawnW)
		switch e.Kind {
		case pointer.Press:
			ui.SidebarDragX = pos
			ui.sidebarWidthPx = float32(clampSidebar(ui.SidebarWidth))
		case pointer.Drag:
			finalX = pos
			moved = true
		case pointer.Cancel, pointer.Release:
			released = true
		}
	}

	if moved {
		ui.sidebarWidthPx += finalX - ui.SidebarDragX
		ui.SidebarDragX = finalX
		ui.SidebarWidth = clampSidebar(int(ui.sidebarWidthPx + 0.5))
		ui.Window.Invalidate()
	}
	if released {
		ui.saveState()
	}

	for ui.BtnSidebarToggle.Clicked(gtx) {
		if ui.SidebarSection == "har" {
			continue
		}
		ui.Settings.HideSidebar = !ui.Settings.HideSidebar
		ui.saveState()
	}

	hideSidebar := ui.hideSidebar()

	dim := layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			horizChildren := []layout.FlexChild{}
			gutterW := gtx.Dp(unit.Dp(36))
			sidebarW := clampSidebar(ui.SidebarWidth)
			gutterOnly := hideSidebar || ui.SidebarSection == "har"
			if gutterOnly {
				sidebarW = gutterW
			}
			ui.contentLeft = sidebarW + 1
			horizChildren = append(horizChildren,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = sidebarW
					gtx.Constraints.Max.X = sidebarW
					d := ui.layoutSidebar(gtx)
					d.Size.X = sidebarW
					if !gutterOnly {
						ui.sidebarDrawnW = d.Size.X
					}
					if probeRegion != nil {
						probeRegion("sidebar", d)
					}
					return d
				}),
			)
			horizChildren = append(horizChildren,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					vis := 1
					h := gtx.Constraints.Max.Y
					if h == 0 {
						h = gtx.Constraints.Min.Y
					}

					lineCol := theme.BorderSubtle
					if !gutterOnly && ui.SidebarDrag.Dragging() {
						lineCol = theme.AccentMark
					} else if !gutterOnly && ui.sidebarDividerHover && !ui.popupOpen {
						lineCol = theme.BorderLight
					}
					paint.FillShape(gtx.Ops, lineCol, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(vis, h)}.Op())

					if gutterOnly {
						return layout.Dimensions{Size: image.Point{X: vis, Y: h}}
					}

					if !ui.popupOpen || ui.SidebarDrag.Dragging() {
						hit := gtx.Dp(unit.Dp(4))
						macro := op.Record(gtx.Ops)
						left := (vis - hit) / 2
						area := clip.Rect{Min: image.Pt(left, 0), Max: image.Pt(left+hit, h)}.Push(gtx.Ops)
						pointer.CursorColResize.Add(gtx.Ops)
						ui.SidebarDrag.Add(gtx.Ops)
						event.Op(gtx.Ops, &ui.SidebarDrag)
						area.Pop()
						op.Defer(gtx.Ops, macro.Stop())
					}
					for {
						ev, ok := gtx.Event(pointer.Filter{Target: &ui.SidebarDrag, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
						if !ok {
							break
						}
						if pe, ok := ev.(pointer.Event); ok {
							switch pe.Kind {
							case pointer.Enter:
								ui.sidebarDividerHover = true
							case pointer.Leave:
								ui.sidebarDividerHover = false
							}
						}
					}
					return layout.Dimensions{Size: image.Point{X: vis, Y: h}}
				}),
			)
			horizChildren = append(horizChildren,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					edge := 1
					if gtx.Constraints.Max.X > edge {
						gtx.Constraints.Max.X -= edge
						if gtx.Constraints.Min.X > gtx.Constraints.Max.X {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
						}
					}
					d := ui.layoutMainContent(gtx)
					d.Size.X += edge
					return d
				}),
			)
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, horizChildren...)
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if !ui.TabBar.TabCtxMenuOpen {
				return layout.Dimensions{}
			}

			anchor := image.Pt(
				int(ui.TabBar.TabCtxMenuPos.X)+ui.contentLeft+gtx.Dp(unit.Dp(4)),
				int(ui.TabBar.TabCtxMenuPos.Y)+gtx.Dp(unit.Dp(4)),
			)
			widgets.DeferMenu(gtx, ui.Theme, &ui.TabBar.TabCtxMenuOpen, anchor, widgets.MenuMinWidthDp, []widgets.MenuItem{
				{Label: "Copy to scenario", Click: &ui.TabCtxToFlow, Icon: widgets.IconFlow},
				{Label: "Close", Click: &ui.TabCtxClose, Icon: widgets.IconClose},
				{Label: "Close others", Click: &ui.TabCtxCloseOthers},
				{Label: "Close all", Click: &ui.TabCtxCloseAll, Icon: widgets.IconClear},
			})

			return layout.Dimensions{}
		}),
	)

	if ui.pendingEnvClose != nil {
		if ui.EditingEnv == ui.pendingEnvClose {
			ui.commitEditingEnv()
			ui.EditingEnv = nil
			ui.Window.Invalidate()
		}
		ui.pendingEnvClose = nil
	}
	ui.drainFlowUndo(gtx)

	return dim
}

func (ui *AppUI) layoutMainContent(gtx layout.Context) layout.Dimensions {
	if ui.EditingEnv != nil {
		return ui.layoutEnvEditor(gtx)
	}

	if ui.SidebarSection == "flows" {
		return ui.layoutFlowSection(gtx)
	}

	if ui.SidebarSection == "netlimit" {
		return ui.layoutNetlimitSection(gtx)
	}

	if ui.SidebarSection == "mitm" {
		return ui.layoutMITMSection(gtx)
	}

	if ui.SidebarSection == "har" {
		return ui.layoutHARSection(gtx)
	}

	if ui.SidebarSection == explorerui.ID {
		return ui.layoutExplorerSection(gtx)
	}

	tabBarChildren := []layout.FlexChild{}
	if !ui.Settings.HideTabBar {
		tabBarChildren = append(tabBarChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ui.layoutTabBar(gtx)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, append(tabBarChildren,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(ui.Tabs) > 0 && ui.ActiveIdx >= 0 && ui.ActiveIdx < len(ui.Tabs) {
				rt := ui.Tabs[ui.ActiveIdx]
				ui.wireWSHost(rt)

				for rt.SendBtn.Clicked(gtx) {
					ui.dispatchSend(rt)
				}
				if rt.URLSubmitted {
					rt.URLSubmitted = false
					ui.dispatchSend(rt)
				}
				for rt.CancelBtn.Clicked(gtx) {
					rt.CancelRequest()
				}
				for rt.SaveToFileBtn.Clicked(gtx) {
					rt.SendMenuOpen = false
					if rt.Method == workspace.MethodWS {
						continue
					}
					suggested := rt.SuggestedFile
					if suggested == "" {
						suggested = utils.FilenameFromURL(rt.URLInput.Text())
					}
					if suggested == "" {
						suggested = "response.json"
					}
					go func() {
						w, err := ui.Explorer.CreateFile(suggested)
						if err != nil || w == nil {
							return
						}
						rt.FileSaveMu.Lock()
						if rt.Closed.Load() {
							rt.FileSaveMu.Unlock()
							_ = w.Close()
							return
						}
						select {
						case rt.FileSaveChan <- w:
							rt.FileSaveMu.Unlock()
							ui.Window.Invalidate()
						default:
							rt.FileSaveMu.Unlock()
							_ = w.Close()
						}
					}()
				}
				select {
				case w := <-rt.FileSaveChan:
					rt.ExecuteRequestToFile(ui.rootCtx, ui.Window, ui.activeEnvSnapshot(), w)
				default:
				}

				isDragging := ui.SidebarDrag.Dragging() || ui.SidebarEnvDrag.Dragging()
				dims := rt.Layout(gtx, ui.Theme, ui.Window, ui.Explorer, ui.activeEnvVars, isDragging, func() {
					ui.syncLayoutPrefs()
					ui.saveState()
				}, ui.markCollectionDirty)
				ui.syncLayoutPrefs()
				if rt.TakeLayoutSaveRequest() {
					ui.saveState()
				}
				return dims
			}

			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = image.Point{X: gtx.Dp(unit.Dp(64)), Y: gtx.Dp(unit.Dp(64))}
						return widgets.IconSearch.Layout(gtx, theme.FgMuted)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(ui.Theme, unit.Sp(16), "No request selected")
						lbl.Color = theme.FgMuted
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(ui.Theme, unit.Sp(14), "Select one from the sidebar or click '+' to create a new one")
						lbl.Color = theme.FgDim
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(24)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if ui.TabBar.AddTabBtn.Clicked(gtx) {
							ui.TabBar.TabCtxMenuOpen = false
							ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("New request"))
							ui.ActiveIdx = len(ui.Tabs) - 1
						}
						btn := widgets.PrimaryButton(ui.Theme, &ui.TabBar.AddTabBtn, "Create Request")
						btn.TextSize = unit.Sp(14)
						btn.Inset = layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(16), Right: unit.Dp(16)}
						return btn.Layout(gtx)
					}),
				)
			})
		}),
	)...)
}

func (ui *AppUI) layoutSidebarToggleBtn(gtx layout.Context) layout.Dimensions {
	return ui.BtnSidebarToggle.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Min
		disabled := ui.SidebarSection == "har"
		bg := theme.BgDark
		if ui.BtnSidebarToggle.Hovered() && !disabled {
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
		if !disabled {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		ic := widgets.IconChevronL
		if ui.hideSidebar() {
			ic = widgets.IconChevronR
		}
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(unit.Dp(36))
			gtx.Constraints.Min = image.Pt(s, s)
			gtx.Constraints.Max = gtx.Constraints.Min
			fg := theme.FgMuted
			if disabled {
				fg = theme.Mix(theme.BgDark, theme.FgMuted, 0.35)
			}
			return ic.Layout(gtx, fg)
		})
	})
}

func (ui *AppUI) SetSidebarSection(id string) {
	ui.SidebarSection = id
}

func (ui *AppUI) hideSidebar() bool {
	return ui.Settings.HideSidebar || ui.SidebarSection == "har"
}

func (ui *AppUI) layoutSidebarSectionBtn(gtx layout.Context, clk *widget.Clickable, ic *widget.Icon, id string) layout.Dimensions {
	for clk.Clicked(gtx) {
		ui.SetSidebarSection(id)
		ui.saveState()
		ui.Window.Invalidate()
	}
	active := ui.SidebarSection == id
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Min
		bg := theme.BgDark
		switch {
		case active:
			bg = theme.BgHover
		case clk.Hovered():
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
		if !active {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		if active {
			indW := gtx.Dp(unit.Dp(2))
			paint.FillShape(gtx.Ops, theme.AccentMark, clip.Rect{Max: image.Pt(indW, size.Y)}.Op())
		}
		col := theme.FgMuted
		if active {
			col = theme.Fg
		}
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(unit.Dp(22))
			gtx.Constraints.Min = image.Pt(s, s)
			gtx.Constraints.Max = gtx.Constraints.Min
			return ic.Layout(gtx, col)
		})
	})
}

func (ui *AppUI) layoutSidebarSectionRequestsBtn(gtx layout.Context) layout.Dimensions {
	return ui.layoutSidebarSectionBtn(gtx, &ui.BtnSecRequests, widgets.IconRequests, "requests")
}

func (ui *AppUI) layoutSidebarSectionFlowsBtn(gtx layout.Context) layout.Dimensions {
	return ui.layoutSidebarSectionBtn(gtx, &ui.BtnSecFlows, widgets.IconLab, "flows")
}

func (ui *AppUI) layoutSidebarSectionMITMBtn(gtx layout.Context) layout.Dimensions {
	return ui.layoutSidebarSectionBtn(gtx, &ui.BtnSecMITM, widgets.IconMITM, "mitm")
}

func (ui *AppUI) layoutSidebarSectionHARBtn(gtx layout.Context) layout.Dimensions {
	return ui.layoutSidebarSectionBtn(gtx, &ui.BtnSecHAR, widgets.IconHAR, "har")
}

func (ui *AppUI) flowHost() *flow.Host {
	var dragLabel string
	extDrag := ui.SidebarSection == "flows" && ui.DragNodeActive && ui.DraggedNode != nil
	if extDrag {
		dragLabel = ui.DraggedNode.Name
	}
	return &flow.Host{
		Win:       ui.Window,
		RootCtx:   ui.rootCtx,
		ActiveEnv: ui.activeEnvSnapshot,
		EnvOptions: func() []flow.EnvOption {
			opts := []flow.EnvOption{{ID: "", Name: "Active environment"}}
			for _, e := range ui.Environments {
				if e != nil && e.Data != nil && !e.IsSeparator {
					opts = append(opts, flow.EnvOption{ID: e.Data.ID, Name: e.Data.Name})
				}
			}
			return opts
		},
		EnvVars: func(id string) map[string]string {
			if id == "" {
				return ui.activeEnvSnapshot()
			}
			for _, e := range ui.Environments {
				if e != nil && e.Data != nil && e.Data.ID == id {
					m := make(map[string]string, len(e.Data.Vars))
					for _, v := range e.Data.Vars {
						if v.Value != "" {
							m[v.Key] = v.Value
						}
					}
					return m
				}
			}
			return nil
		},
		WinSize:           ui.windowSize,
		ExternalDrag:      extDrag,
		ExternalDragPos:   ui.DragNodeWinPos,
		ExternalDragLabel: dragLabel,
	}
}

func (ui *AppUI) layoutFlowSection(gtx layout.Context) layout.Dimensions {
	if ui.Flow == nil {
		ui.Flow = ui.newFlowEditor()
	}
	return ui.Flow.Layout(gtx, ui.Theme, ui.flowHost())
}

func (ui *AppUI) copyTabToScenario(tab *workspace.RequestTab) {
	if ui.Flow == nil {
		ui.Flow = ui.newFlowEditor()
	}
	req := flow.TabRequest{
		Name:   tab.GetCleanTitle(),
		Method: tab.Method,
		URL:    tab.URLInput.Text(),
	}
	for _, h := range tab.Headers {
		if h.IsGenerated {
			continue
		}
		k := h.Key.Text()
		if k == "" {
			continue
		}
		req.Headers = append(req.Headers, [2]string{k, h.Value.Text()})
	}
	if am := tab.AuthModel(); am.Type != "" {
		req.AuthType = am.Type
		req.AuthToken = am.Token
		req.AuthUser = am.Username
		req.AuthPass = am.Password
	}
	for _, c := range tab.CookieModels() {
		req.Cookies = append(req.Cookies, [2]string{c.Key, c.Value})
	}
	switch tab.Method {
	case workspace.MethodWS:
		req.Kind = flow.KindWSRequest
		s := tab.EnsureWS()
		req.Subprotos = s.SubprotocolList()
		req.WSInsecure = s.InsecureSkipVerify
		req.WSMessage = s.ComposerEditor.Text()
		req.WSOpcode = "TEXT"
		if !s.OpcodeText {
			req.WSOpcode = "BIN"
		}
	case workspace.MethodGraphQL:
		req.Kind = flow.KindGQLRequest
		g := tab.EnsureGQL()
		req.GQLQuery = g.Query.Text()
		req.GQLVars = g.Variables.Text()
	default:
		req.Kind = flow.KindRequest
		req.Body = tab.ReqEditor.Text()
		switch tab.BodyType {
		case model.BodyURLEncoded:
			req.BodyType = "urlencoded"
			for _, p := range tab.URLEncoded {
				k := p.Key.Text()
				if k == "" || p.Disabled {
					continue
				}
				req.URLEncoded = append(req.URLEncoded, [2]string{k, p.Value.Text()})
			}
		case model.BodyFormData:
			req.BodyType = "form"
			for _, p := range tab.FormParts {
				k := p.Key.Text()
				if k == "" || p.Disabled {
					continue
				}
				req.FormParts = append(req.FormParts, flow.TabFormPart{
					Key:      k,
					Value:    p.Value.Text(),
					IsFile:   p.Kind == model.FormPartFile,
					FilePath: p.FilePath,
				})
			}
		case model.BodyBinary:
			req.BodyType = "binary"
			req.BinaryPath = tab.BinaryFilePath
		default:
			req.BodyType = "raw"
		}
	}
	ui.Flow.AddRequestNode(req)
	ui.SidebarSection = "flows"
	ui.Window.Invalidate()
}

func (ui *AppUI) dropNodeOnFlowCanvas(node *collections.CollectionNode) bool {
	if ui.SidebarSection != "flows" || ui.Flow == nil || ui.EditingEnv != nil || ui.SettingsOpen {
		return false
	}
	return ui.Flow.DropCollectionNode(node, ui.DragNodeWinPos)
}
