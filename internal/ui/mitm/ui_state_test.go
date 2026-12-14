package mitm

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/persist"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
)

type semLabel struct {
	text   string
	bounds image.Rectangle
}

func (rig *uiRig) pinFont() {
	rig.host.Theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
}

func semLabels(r *input.Router) []semLabel {
	var out []semLabel
	for _, n := range r.AppendSemantics(nil) {
		if n.Desc.Label == "" {
			continue
		}
		out = append(out, semLabel{text: n.Desc.Label, bounds: n.Desc.Bounds})
	}
	return out
}

func (rig *uiRig) labels() []semLabel { return semLabels(&rig.r) }

func findLabel(ls []semLabel, txt string) (semLabel, bool) {
	for _, l := range ls {
		if l.text == txt {
			return l, true
		}
	}
	return semLabel{}, false
}

func findLabelPrefix(ls []semLabel, prefix string) (semLabel, bool) {
	for _, l := range ls {
		if strings.HasPrefix(l.text, prefix) {
			return l, true
		}
	}
	return semLabel{}, false
}

func (rig *uiRig) sidebarFrameW(w int) layout.Dimensions {
	gtx := rig.gtx()
	gtx.Constraints = layout.Exact(image.Pt(w, rig.sz.Y))
	dims := rig.s.LayoutSidebar(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	return dims
}

func (rig *uiRig) click(x, y float32) {
	rig.press(x, y)
	rig.release(x, y)
}

func pointerPress(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse}
}

func pointerRelease(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse}
}

func (rig *uiRig) sidebarClick(w int, x, y float32) {
	rig.r.Queue(pointerPress(x, y))
	rig.sidebarFrameW(w)
	rig.r.Queue(pointerRelease(x, y))
	rig.sidebarFrameW(w)
	rig.sidebarFrameW(w)
}

func mustLabel(t *testing.T, ls []semLabel, txt string) semLabel {
	t.Helper()
	l, ok := findLabel(ls, txt)
	if !ok {
		t.Fatalf("label %q is not on screen", txt)
	}
	return l
}

func TestAudit05_StatusBannerIsRendered(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	rig.pinFont()
	msg := "Start failed: listen tcp 127.0.0.1:8888: bind: address already in use"
	rig.s.StatusBanner = msg
	rig.frames(2)
	l, ok := findLabel(rig.labels(), msg)
	if !ok {
		t.Fatalf("StatusBanner %q is set but drawn nowhere", msg)
	}
	if l.bounds.Min.Y < 0 || l.bounds.Min.Y >= rig.sz.Y || l.bounds.Dx() < 200 {
		t.Errorf("status banner is off-screen or squeezed: %v", l.bounds)
	}
}

func TestAudit05_InterceptActionStubIsGone(t *testing.T) {
	rig, _ := heldRig(t, []byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	if _, ok := findLabelPrefix(rig.labels(), "Action"); ok {
		t.Error("Intercept view still shows the \"Action\" button, which is never handled")
	}
	mustLabel(t, rig.labels(), "Forward")
}

func TestMain(m *testing.M) {
	installTrustFn = func(string) error {
		testTrustMu.Lock()
		testTrustCalls = append(testTrustCalls, "install")
		testTrustMu.Unlock()
		return nil
	}
	uninstallTrustFn = func(ca *CA) error {
		testTrustMu.Lock()
		testTrustCalls = append(testTrustCalls, "remove")
		testTrustRemoved = ca
		testTrustMu.Unlock()
		return nil
	}
	trustInstalledFn = func() bool { return testTrustByCN.Load() }
	trustInstalledForFn = func(ca *CA) bool { return ca != nil && testTrustForCA.Load() }
	isAdminFn = func() bool { return testAdmin.Load() }
	os.Exit(m.Run())
}

func TestAuditCA_NoCAOnDiskReportsNotGeneratedNotInstalled(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testTrustByCN.Store(true)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrameW(300)
	rig.sidebarFrameW(300)
	if rig.s.Proxy.CA() != nil {
		t.Fatal("precondition: a fresh profile must not have a CA")
	}
	ls := rig.labels()
	if _, ok := findLabel(ls, "not installed"); !ok {
		for _, bad := range []string{"loaded · trusted", "loaded · not trusted"} {
			if _, found := findLabel(ls, bad); found {
				t.Errorf("TLS / CA header reads %q although this profile has no CA", bad)
			}
		}
		t.Error("TLS / CA header does not read \"not installed\"")
	}
	if _, ok := findLabel(ls, "Not generated"); !ok {
		if _, found := findLabel(ls, "Generated & trusted by the system"); found {
			t.Error("Root certificate status reads \"Generated & trusted by the system\" although nothing was generated")
		}
		t.Error("Root certificate status does not read \"Not generated\"")
	}
	if _, err := os.Stat(CACertPath(MITMDir())); err == nil {
		t.Error("rendering the sidebar created a CA on disk")
	}
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("rendering the sidebar touched the trust store: %v", calls)
	}
}

func TestDecryptRefusalIsExplainedNextToTheToggle(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrameW(300)
	rig.sidebarFrameW(300)
	sw, ok := findLabelPrefix(rig.labels(), "Decrypt HTTPS")
	if !ok {
		t.Fatal("toggle label not on screen")
	}
	rig.sidebarClick(300, float32(sw.bounds.Min.X-20), float32(sw.bounds.Min.Y+8))
	rig.sidebarFrameW(300)
	if rig.s.DecryptSwitch.Value {
		t.Fatal("precondition: without a CA the toggle must stay off")
	}
	labels := rig.labels()
	hint, ok := findLabelPrefix(labels, "Generate a CA")
	if !ok {
		t.Fatal("refusing to enable decryption must explain why on screen")
	}
	if d := hint.bounds.Min.Y - sw.bounds.Min.Y; d < 0 || d > 60 {
		t.Errorf("the explanation is %dpx away from the toggle; it must sit right under it", d)
	}
}

func benchMB(v uint64) float64 { return float64(v) / (1 << 20) }

func kbPerFrame(rig *uiRig, frames int) float64 {
	for i := 0; i < 5; i++ {
		rig.frame()
	}
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	for i := 0; i < frames; i++ {
		rig.frame()
	}
	runtime.ReadMemStats(&b)
	return float64(b.TotalAlloc-a.TotalAlloc) / float64(frames) / (1 << 10)
}

func seedBenchFlows(rig *uiRig, n, bodySize int) {
	for i := 0; i < n; i++ {
		rig.s.Store.Add(&Flow{
			Kind:       FlowHTTP,
			ClientAddr: "127.0.0.1:5000",
			Started:    time.Unix(1700000000, 0),
			Ended:      time.Unix(1700000001, 0),
			Scheme:     "https",
			Method:     "POST",
			Host:       "api" + strconv.Itoa(i%17) + ".example.com",
			Path:       "/v2/resource/" + strconv.Itoa(i),
			URL:        "https://api" + strconv.Itoa(i%17) + ".example.com/v2/resource/" + strconv.Itoa(i),
			Status:     "200 OK",
			StatusCode: 200,
			ReqHeaders: [][2]string{{"Content-Type", "application/json"}, {"Accept", "*/*"}},
			RespHeaders: [][2]string{
				{"Content-Type", "application/json"}, {"Server", "nginx"}, {"Date", "now"},
			},
			ReqBody:  benchBody(bodySize/8, byte(i)),
			RespBody: benchBody(bodySize, byte(i)),
			ReqSize:  int64(bodySize / 8),
			RespSize: int64(bodySize),
		})
	}
}

func TestMITMHistoryChurn(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	os.Stdout.WriteString("\n=== MITM history/inspector churn ===\n")
	for _, c := range []struct {
		flows    int
		bodySize int
		selected bool
	}{
		{0, 0, false},
		{200, 4 << 10, false},
		{200, 4 << 10, true},
		{2000, 4 << 10, true},
		{200, 1 << 20, true},
	} {
		rig := newUIRig(t, image.Pt(1280, 720))
		rig.s.View = ViewHistory
		seedBenchFlows(rig, c.flows, c.bodySize)
		if c.selected {
			rig.s.Selected = uint64(c.flows / 2)
		}
		runtime.GC()
		var live runtime.MemStats
		runtime.ReadMemStats(&live)
		churn := kbPerFrame(rig, 40)
		t.Logf("flows=%4d body=%7s selected=%-5v  churn=%9.1f KB/frame  heap=%7.1fMB", c.flows, benchSizeName(c.bodySize), c.selected, churn, benchMB(live.HeapAlloc))
		runtime.KeepAlive(rig)
	}
}

func benchSizeName(n int) string {
	switch {
	case n >= 1<<20:
		return strconv.Itoa(n>>20) + "MB"
	case n >= 1<<10:
		return strconv.Itoa(n>>10) + "KB"
	default:
		return strconv.Itoa(n) + "B"
	}
}

func setupTestConfigDir(t *testing.T) string {
	tempDir := t.TempDir()

	configPath := filepath.Join(tempDir, "rete-test")
	persist.SetConfigOverride(configPath)

	t.Cleanup(func() {
		persist.SetConfigOverride("")
	})

	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", tempDir)
	case "darwin":
		t.Setenv("HOME", tempDir)
	default:
		t.Setenv("XDG_CONFIG_HOME", tempDir)
	}

	return tempDir
}

func TestSortClicksCoversEveryHistColumn(t *testing.T) {
	var s UIState
	if len(s.SortClicks) != len(histCols) {
		t.Errorf("len(SortClicks) = %d, len(histCols) = %d; every column needs a clickable",
			len(s.SortClicks), len(histCols))
	}
}

type uiRig struct {
	s    *UIState
	host *Host
	r    input.Router
	sz   image.Point
	now  time.Time
}

func (rig *uiRig) gtx() layout.Context {
	rig.now = rig.now.Add(16 * time.Millisecond)
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.sz),
		Source:      rig.r.Source(),
		Now:         rig.now,
	}
}

func (rig *uiRig) frame() layout.Dimensions {
	gtx := rig.gtx()
	dims := rig.s.Layout(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	return dims
}

func (rig *uiRig) frames(n int) layout.Dimensions {
	var d layout.Dimensions
	for i := 0; i < n; i++ {
		d = rig.frame()
	}
	return d
}

func (rig *uiRig) sidebarFrame() layout.Dimensions {
	gtx := rig.gtx()
	gtx.Constraints = layout.Exact(image.Pt(300, rig.sz.Y))
	dims := rig.s.LayoutSidebar(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	return dims
}

func (rig *uiRig) sidebarFrames(n int) layout.Dimensions {
	var d layout.Dimensions
	for i := 0; i < n; i++ {
		d = rig.sidebarFrame()
	}
	return d
}

func (rig *uiRig) press(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
}

func (rig *uiRig) move(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
}

func (rig *uiRig) release(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rig.frames(2)
}

func TestUILayout_DirtyFlag(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.frames(1)
	rig.s.MarkDirty()
	if !rig.s.Dirty() {
		t.Fatal("MarkDirty must set the flag")
	}
	if rig.s.Dirty() {
		t.Error("Dirty must clear the flag after reading")
	}
}

func TestUIEvents_ContextMenuActions(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	seedFlows(rig.s)
	rig.frames(2)
	first := rig.s.Store.Snapshot()[0]

	steps := []struct {
		name  string
		click func()
		check func(*testing.T)
	}{
		{"copy-url", func() { rig.s.CtxCopyURL.Click() }, func(t *testing.T) {
			if rig.s.StatusBanner != "URL copied" {
				t.Errorf("banner = %q", rig.s.StatusBanner)
			}
		}},
		{"copy-curl", func() { rig.s.CtxCopyCurl.Click() }, func(t *testing.T) {
			if rig.s.StatusBanner != "curl copied" {
				t.Errorf("banner = %q", rig.s.StatusBanner)
			}
		}},
		{"copy-req", func() { rig.s.CtxCopyReq.Click() }, func(t *testing.T) {
			if rig.s.StatusBanner != "Request copied" {
				t.Errorf("banner = %q", rig.s.StatusBanner)
			}
		}},
		{"add-scope", func() { rig.s.CtxAddScope.Click() }, func(t *testing.T) {
			if rig.s.Proxy.ScopeR.Len() != 1 {
				t.Errorf("scope len = %d, want 1", rig.s.Proxy.ScopeR.Len())
			}
		}},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			rig.s.CtxOpen = true
			rig.s.CtxFlowID = first.ID
			st.click()
			rig.frames(2)
			if rig.s.CtxOpen {
				t.Error("the menu must close after an action")
			}
			st.check(t)
		})
	}
}

func TestUIState_EnsureDefaults(t *testing.T) {
	setupTestConfigDir(t)
	var s UIState
	s.Ensure()
	if s.Store == nil || s.Proxy == nil {
		t.Fatal("Ensure must allocate the store and proxy")
	}
	if s.SplitRatio != 0.62 {
		t.Errorf("SplitRatio = %v, want 0.62", s.SplitRatio)
	}
	if s.View != ViewHistory || s.IRulesActive != HeldRequest {
		t.Errorf("view/irules = %q/%q", s.View, s.IRulesActive)
	}
	if s.SortColumn != "#" || !s.SortAsc {
		t.Errorf("sort = %q asc=%v", s.SortColumn, s.SortAsc)
	}
	if s.BindAddr.Text() != DefaultAddr {
		t.Errorf("BindAddr = %q, want %q", s.BindAddr.Text(), DefaultAddr)
	}
	if s.TargetRows == nil {
		t.Error("TargetRows must be allocated")
	}
	if !s.SecTargetsOpen || !s.SecTLSOpen {
		t.Error("the primary sections must default to open")
	}

	store, proxy := s.Store, s.Proxy
	s.SplitRatio = 0.9
	s.Ensure()
	if s.Store != store || s.Proxy != proxy || s.SplitRatio != 0.9 {
		t.Error("a second Ensure must not reset existing state")
	}
}

func TestUIState_ApplyLoadedConfig(t *testing.T) {
	setupTestConfigDir(t)
	var s UIState
	s.Ensure()
	s.Config = Config{
		BindAddr: "127.0.0.1:7777", View: ViewWebSockets,
		SortColumn: "Size", SortAsc: false,
		InspectorCollapsed: true, Decrypt: true, InterceptResponses: true,
	}
	s.applyLoadedConfig()

	if s.BindAddr.Text() != "127.0.0.1:7777" || s.View != ViewWebSockets {
		t.Errorf("bind/view = %q/%q", s.BindAddr.Text(), s.View)
	}
	if s.SortColumn != "Size" || s.SortAsc {
		t.Errorf("sort = %q asc=%v", s.SortColumn, s.SortAsc)
	}
	if !s.InspectorCollapsed || !s.DecryptSwitch.Value || !s.InterceptRespSw.Value {
		t.Error("toggles not applied")
	}
	if !s.Proxy.Manual.InterceptResponses() {
		t.Error("the response-intercept flag must reach the interceptor")
	}
}

func TestSidebarSectionDefaultsOnFirstRun(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	if !rig.s.SecTargetsOpen || !rig.s.SecTLSOpen {
		t.Errorf("Targets and TLS must start expanded: targets=%v tls=%v", rig.s.SecTargetsOpen, rig.s.SecTLSOpen)
	}
	if rig.s.SecIRulesOpen || rig.s.SecMROpen || rig.s.SecScopeOpen {
		t.Errorf("the remaining sections must start collapsed: irules=%v mr=%v scope=%v",
			rig.s.SecIRulesOpen, rig.s.SecMROpen, rig.s.SecScopeOpen)
	}
}

func TestSidebarSectionStatePersistsAcrossRestart(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.sidebarFrames(2)
	rig.s.Dirty()

	rig.s.SecTargetsHdr.Click()
	rig.s.SecScopeHdr.Click()
	rig.s.InspectorToggle.Click()
	rig.sidebarFrames(2)
	rig.frames(2)

	if rig.s.SecTargetsOpen || !rig.s.SecScopeOpen {
		t.Fatalf("toggles did not land: targets=%v scope=%v", rig.s.SecTargetsOpen, rig.s.SecScopeOpen)
	}
	if !rig.s.InspectorCollapsed {
		t.Fatal("the inspector toggle did not collapse the inspector")
	}
	if !rig.s.savePending {
		t.Fatal("toggling sections must schedule a config save")
	}
	if err := SaveConfig(rig.s.SnapshotConfig()); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	restarted := &UIState{}
	restarted.Ensure()
	t.Cleanup(func() {
		if restarted.Proxy != nil && restarted.Proxy.Running() {
			restarted.Proxy.Stop()
		}
	})
	if restarted.SecTargetsOpen {
		t.Error("a collapsed Targets section reopened after restart")
	}
	if !restarted.SecScopeOpen {
		t.Error("an expanded Scope section collapsed after restart")
	}
	if !restarted.SecTLSOpen {
		t.Error("the untouched TLS section lost its expanded state")
	}
	if !restarted.InspectorCollapsed {
		t.Error("the collapsed inspector reopened after restart")
	}
}

func TestSidebarSectionStoredFalseBeatsDefault(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	rig.s.SecTargetsOpen = false
	rig.s.SecTLSOpen = false
	if err := SaveConfig(rig.s.SnapshotConfig()); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	restarted := &UIState{}
	restarted.Ensure()
	t.Cleanup(func() {
		if restarted.Proxy != nil && restarted.Proxy.Running() {
			restarted.Proxy.Stop()
		}
	})
	if restarted.SecTargetsOpen || restarted.SecTLSOpen {
		t.Errorf("stored collapsed sections must beat the first-run defaults: targets=%v tls=%v",
			restarted.SecTargetsOpen, restarted.SecTLSOpen)
	}
}

func (rig *uiRig) focus(tag event.Tag) {
	gtx := rig.gtx()
	gtx.Execute(key.FocusCmd{Tag: tag})
	rig.s.Layout(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	rig.frame()
}

func (rig *uiRig) sidebarFocus(tag event.Tag) {
	gtx := rig.gtx()
	gtx.Constraints = layout.Exact(image.Pt(300, rig.sz.Y))
	gtx.Execute(key.FocusCmd{Tag: tag})
	rig.s.LayoutSidebar(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	rig.sidebarFrame()
}

func (rig *uiRig) pressEnter(sidebar bool) {
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	if sidebar {
		rig.sidebarFrames(2)
	} else {
		rig.frames(2)
	}
}

func (rig *uiRig) rightClick(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonSecondary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rig.frames(2)
}

func (rig *uiRig) sidebarClick300(x, y float32) {
	rig.sidebarClick(300, x, y)
}

func flowByPath(t *testing.T, s *UIState, path string) *Flow {
	t.Helper()
	for _, f := range s.Store.Snapshot() {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("no flow with path %q", path)
	return nil
}

func TestP16_RightClickOpensRowMenuAtPointer(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	row := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	x, y := float32(row.bounds.Min.X+30), float32(row.bounds.Min.Y+6)
	rig.rightClick(x, y)
	want := flowByPath(t, rig.s, "/checkout").ID
	if !rig.s.CtxOpen {
		t.Fatal("right-click on a History row did not open the row menu")
	}
	if rig.s.CtxFlowID != want {
		t.Errorf("row menu targets flow %d, want %d", rig.s.CtxFlowID, want)
	}
	if dx, dy := rig.s.CtxPos.X-int(x), rig.s.CtxPos.Y-int(y); dx < -2 || dx > 2 || dy < -2 || dy > 2 {
		t.Errorf("row menu anchored at %v, pointer at (%v,%v)", rig.s.CtxPos, x, y)
	}
	mustLabel(t, rig.labels(), "Copy URL")
}

func htmlFlow(rig *uiRig) uint64 {
	f := rig.s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "www.example.com", Path: "/", URL: "https://www.example.com/",
		Version: "HTTP/1.1", Status: "200 OK", StatusCode: 200,
		ReqHeaders:  [][2]string{{"Accept", "text/html"}},
		RespHeaders: [][2]string{{"Content-Type", "text/html; charset=utf-8"}},
		RespBody:    []byte("<html><body><h1>Hello page</h1></body></html>"),
		Started:     time.Unix(1700000000, 0), Ended: time.Unix(1700000001, 0),
	})
	return f.ID
}

func TestP18_RenderIsOnlyOfferedForHTML(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	rig.s.Selected = pngFlow(rig)
	rig.s.ActTab = 1
	rig.s.RenderMode = 3
	rig.frames(3)
	ls := rig.labels()
	if _, ok := findLabelPrefix(ls, "Rendered HTML"); ok {
		t.Error("an image/png response is shown as \"Rendered HTML\"")
	}
	if _, ok := findLabel(ls, "Render"); ok {
		t.Error("Render is offered for an image/png response")
	}
	if rig.s.BodyViewer != nil && strings.Contains(rig.s.BodyViewer.Text(), "IHDR") && !strings.Contains(rig.s.BodyViewer.Text(), "00000000") {
		t.Errorf("binary bytes are dumped as text: %q", rig.s.BodyViewer.Text())
	}

	rig.s.Selected = htmlFlow(rig)
	rig.frames(3)
	ls = rig.labels()
	mustLabel(t, ls, "Render")
	if _, ok := findLabelPrefix(ls, "Rendered HTML"); !ok {
		t.Error("Render mode is not shown for a text/html response")
	}
}

func TestH10_EnterInFilterDoesNotTypeASpace(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	rig.focus(&rig.s.Filter)
	rig.s.Filter.SetText("api")
	rig.s.Filter.SetCaret(3, 3)
	rig.pressEnter(false)
	if got := rig.s.Filter.Text(); got != "api" {
		t.Errorf("Enter in the flow filter changed %q to %q", "api", got)
	}
}

func TestB14_SwitchLabelsToggle(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen, rig.s.SecMROpen = false, false, true
	rig.sidebarFrames(2)
	l := mustLabel(t, rig.labels(), "regex")
	rig.sidebarClick300(float32(l.bounds.Min.X+6), float32(l.bounds.Min.Y+5))
	if !rig.s.MRRegexSw.Value {
		t.Error("clicking the \"regex\" label did not toggle its switch")
	}

	rig2 := newUIRig(t, image.Pt(1300, 800))
	rig2.pinFont()
	rig2.s.View = ViewIntercept
	rig2.frames(2)
	l = mustLabel(t, rig2.labels(), "intercept responses")
	rig2.click(float32(l.bounds.Min.X+10), float32(l.bounds.Min.Y+5))
	if !rig2.s.InterceptRespSw.Value {
		t.Error("clicking the \"intercept responses\" label did not toggle its switch")
	}
}

func TestB12_RowHoverReachesThePaneEdge(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	row := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	rig.move(float32(rig.s.LeftDrawn-4), float32(row.bounds.Min.Y+6))
	rig.frames(2)
	if c := rig.s.RowClicks[1]; c == nil || !c.Hovered() {
		t.Error("the last 10px of a History row are a dead strip: the row is not hovered there")
	}
}

const p4SidebarW = 300

func (rig *uiRig) sbEvent(ev event.Event) {
	rig.r.Queue(ev)
	rig.sidebarFrame()
}

func (rig *uiRig) sbMove(x, y float32) {
	rig.sbEvent(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
}

func (rig *uiRig) sbDrag(x, y float32) {
	rig.sbEvent(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
}

func (rig *uiRig) sbClick(x, y float32) {
	rig.sbEvent(pointerPress(x, y))
	rig.sbEvent(pointerRelease(x, y))
	rig.sidebarFrames(2)
}

func (rig *uiRig) sbWheel(x, y, dy float32) {
	rig.sbEvent(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(x, y), Scroll: f32.Pt(0, dy), Source: pointer.Mouse})
	rig.sidebarFrames(2)
}

func (rig *uiRig) sbAtTop() bool {
	p := rig.s.SidebarList.Position
	return p.First == 0 && p.Offset == 0
}

func tallAccordion(t *testing.T) *uiRig {
	t.Helper()
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	s := rig.s
	s.SecTargetsOpen, s.SecTLSOpen, s.SecIRulesOpen, s.SecMROpen, s.SecScopeOpen = true, true, true, true, true
	for _, p := range []string{"alpha", "beta", "gamma", "delta", "omega"} {
		s.Proxy.ScopeR.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: p})
	}
	rig.sidebarFrames(3)
	if !s.SidebarList.Position.BeforeEnd {
		t.Fatal("precondition: the accordion must overflow an 800px sidebar")
	}
	return rig
}

func shortAccordion(t *testing.T) *uiRig {
	t.Helper()
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	s := rig.s
	s.SecTargetsOpen, s.SecTLSOpen, s.SecIRulesOpen, s.SecMROpen, s.SecScopeOpen = false, false, false, false, false
	rig.sidebarFrames(3)
	return rig
}

func TestP4B13_DraggingTheScrollThumbScrollsTheAccordion(t *testing.T) {
	rig := tallAccordion(t)
	x := float32(p4SidebarW - 5)
	rig.sbMove(x, 12)
	rig.sidebarFrames(2)
	rig.sbEvent(pointerPress(x, 12))
	for y := float32(32); y <= 212; y += 20 {
		rig.sbDrag(x, y)
	}
	rig.sidebarFrames(2)
	if rig.sbAtTop() {
		t.Fatal("pressing at the right edge of an overflowing accordion and dragging 200px down scrolls nothing: there is no scroll thumb")
	}
	for y := float32(232); y <= 1000; y += 40 {
		rig.sbDrag(x, y)
	}
	rig.sidebarFrames(2)
	if rig.s.SidebarList.Position.BeforeEnd {
		t.Errorf("dragging the thumb to the bottom did not reach the end of the accordion: %+v", rig.s.SidebarList.Position)
	}
	for y := float32(960); y >= -200; y -= 40 {
		rig.sbDrag(x, y)
	}
	rig.sbEvent(pointerRelease(x, -200))
	rig.sidebarFrames(2)
	if !rig.sbAtTop() {
		t.Errorf("dragging the thumb back up did not return to the top: %+v", rig.s.SidebarList.Position)
	}
	s := rig.s
	if !s.SecTargetsOpen || !s.SecTLSOpen || !s.SecIRulesOpen || !s.SecMROpen || !s.SecScopeOpen {
		t.Error("dragging the thumb collapsed a section underneath it")
	}
}

func TestP4B13_ThumbDoesNotCoverTheControls(t *testing.T) {
	rig := tallAccordion(t)
	hdr := mustLabel(t, rig.labels(), "TLS / CA")
	y := float32(hdr.bounds.Min.Y + 6)
	rig.sbMove(p4SidebarW-4, y)
	rig.sbClick(p4SidebarW-4, y)
	if !rig.s.SecTLSOpen {
		t.Fatal("a click in the scrollbar strip at the right edge collapsed the section under it: the strip lies over the header")
	}
	if !rig.sbAtTop() {
		t.Errorf("a plain click in the scrollbar strip scrolled the accordion: %+v", rig.s.SidebarList.Position)
	}
	rig.sbClick(p4SidebarW-24, y)
	if rig.s.SecTLSOpen {
		t.Error("the header chevron next to the scrollbar strip no longer toggles its section")
	}
}

func TestP4B13_NoStripWhenTheAccordionFits(t *testing.T) {
	rig := shortAccordion(t)
	hdr := mustLabel(t, rig.labels(), "Scope")
	y := float32(hdr.bounds.Min.Y + 6)
	rig.sbMove(p4SidebarW-3, y)
	rig.sbClick(p4SidebarW-3, y)
	if !rig.s.SecScopeOpen {
		t.Error("with nothing to scroll the right edge of a header is dead: the scrollbar strip is reserved although the content fits")
	}
}

func TestP4B13_WheelWorksOverTheStripAndTheThumb(t *testing.T) {
	rig := tallAccordion(t)
	rig.sbMove(p4SidebarW-4, 700)
	rig.sbWheel(p4SidebarW-4, 700, 90)
	if rig.sbAtTop() {
		t.Fatal("the wheel over the scrollbar strip does not scroll the accordion")
	}
	rig.sbWheel(p4SidebarW-4, 700, -4000)
	if !rig.sbAtTop() {
		t.Fatalf("wheel up did not return to the top: %+v", rig.s.SidebarList.Position)
	}
	rig.sbMove(p4SidebarW-4, 12)
	rig.sbWheel(p4SidebarW-4, 12, 90)
	if rig.sbAtTop() {
		t.Error("the wheel over the scroll thumb does not scroll the accordion")
	}
}

func TestP4B13_ThumbGeometryAndFade(t *testing.T) {
	rig := shortAccordion(t)
	if rig.s.sbRowW != p4SidebarW || !rig.s.sbThumb.Empty() {
		t.Errorf("content fits: rows are %dpx wide (want %d) and the thumb is %v (want none)", rig.s.sbRowW, p4SidebarW, rig.s.sbThumb)
	}

	rig = tallAccordion(t)
	s := rig.s
	if s.sbRowW != p4SidebarW-10 {
		t.Errorf("overflowing accordion: rows are %dpx wide, want %d (10px strip reserved)", s.sbRowW, p4SidebarW-10)
	}
	th := s.sbThumb
	if th.Empty() || th.Min.X != p4SidebarW-10 || th.Max.X != p4SidebarW || th.Min.Y != 2 {
		t.Fatalf("thumb rect %v, want a strip in x %d..%d starting at y=2", th, p4SidebarW-10, p4SidebarW)
	}
	if want := (800 - 4) * 800 / s.sbTotal; th.Dy() < want-1 || th.Dy() > want+1 || s.sbTotal <= 800 {
		t.Errorf("thumb is %dpx long for %dpx of content in an 800px view, want %d", th.Dy(), s.sbTotal, want)
	}
	if v := s.sbFade.Value(); v != 0 {
		t.Errorf("thumb opacity %v with the pointer outside the sidebar, want 0", v)
	}
	rig.r.WakeupTime()
	rig.sidebarFrame()
	if _, ok := rig.r.WakeupTime(); ok {
		t.Error("an idle accordion schedules frames")
	}

	rig.sbMove(150, 300)
	n := 0
	for ; n < 30 && s.sbFade.Value() < 1; n++ {
		rig.r.WakeupTime()
		rig.sidebarFrame()
		if _, ok := rig.r.WakeupTime(); !ok && s.sbFade.Value() < 1 {
			t.Fatalf("fade-in stalls at %v: no frame scheduled", s.sbFade.Value())
		}
	}
	if s.sbFade.Value() != 1 || n < 3 {
		t.Errorf("hovering the sidebar: thumb opacity %v after %d frames, want a fade to 1 over about 100ms", s.sbFade.Value(), n)
	}
	rig.r.WakeupTime()
	rig.sidebarFrame()
	if _, ok := rig.r.WakeupTime(); ok {
		t.Error("a fully shown thumb keeps scheduling frames")
	}

	rig.sbWheel(150, 300, 120)
	if got := s.sbThumb.Min.Y; got <= 2 {
		t.Errorf("the thumb did not move after a wheel scroll: y=%d", got)
	}
	rig.sbWheel(150, 300, 100000)
	if s.SidebarList.Position.BeforeEnd {
		t.Fatal("precondition: wheel did not reach the end")
	}
	rig.sidebarFrames(2)
	if got := s.sbThumb.Max.Y; got != 800-2 {
		t.Errorf("at the end of the list the thumb ends at y=%d, want %d", got, 800-2)
	}

	rig.sbMove(700, 300)
	for i := 0; i < 30 && s.sbFade.Value() > 0; i++ {
		rig.sidebarFrame()
	}
	if v := s.sbFade.Value(); v != 0 {
		t.Errorf("thumb opacity %v after the pointer left the sidebar, want 0", v)
	}

	s.SecTLSOpen, s.SecIRulesOpen, s.SecMROpen, s.SecScopeOpen, s.SecTargetsOpen = false, false, false, false, false
	rig.sidebarFrames(3)
	if s.sbRowW != p4SidebarW || !s.sbThumb.Empty() {
		t.Errorf("after collapsing everything rows are %dpx wide and the thumb is %v: the strip stays reserved", s.sbRowW, s.sbThumb)
	}
	if !rig.sbAtTop() {
		t.Errorf("collapsed accordion is not at the top: %+v", s.SidebarList.Position)
	}
}

func (rig *uiRig) statusFrame() layout.Dimensions {
	gtx := rig.gtx()
	gtx.Constraints.Min = image.Point{}
	d := rig.s.statusBar(gtx)
	rig.r.Frame(gtx.Ops)
	return d
}

func TestP4B18_CloseButtonAndNewMessageDuringLeave(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	rig.s.StatusBanner = "Start failed: address already in use"
	full := rig.statusFrame().Size.Y
	rig.now = rig.now.Add(time.Minute)
	if h := rig.statusFrame().Size.Y; h != full {
		t.Fatalf("an error banner must stay until closed, height %d -> %d", full, h)
	}
	rig.r.WakeupTime()
	rig.statusFrame()
	if _, ok := rig.r.WakeupTime(); ok {
		t.Error("a resting error banner schedules frames")
	}
	rig.s.StatusClose.Click()
	h1 := rig.statusFrame().Size.Y
	h2 := rig.statusFrame().Size.Y
	if rig.s.StatusBanner != "" {
		t.Fatal("the close button did not clear the message")
	}
	if h1 <= 0 || h2 <= 0 || h2 >= full {
		t.Errorf("closing the banner must collapse it over a few frames, heights %d, %d (full %d)", h1, h2, full)
	}
	rig.s.StatusBanner = "Proxy stopped"
	if h := rig.statusFrame().Size.Y; h != full {
		t.Errorf("a new message during the leave animation is drawn %dpx tall, want the full %dpx", h, full)
	}
	if _, ok := findLabel(rig.labels(), "Proxy stopped"); !ok {
		t.Error("the new message is not drawn")
	}
}

func (rig *uiRig) hoverRange(x float32, y0, y1 int, hovered func() bool) (top, bottom int) {
	top, bottom = -1, -1
	for y := y0; y < y1; y++ {
		rig.move(x, float32(y))
		rig.frame()
		if hovered() {
			if top < 0 {
				top = y
			}
			bottom = y + 1
		}
	}
	return top, bottom
}

func labelLineHeight(rig *uiRig, size int) int {
	gtx := rig.gtx()
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	return textCell(rig.host.Theme, "Ag", 0, color.NRGBA{}, false)(gtx).Size.Y * size / 11
}

func TestP4N7_RowTextIsCentredInItsClickArea(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	lineH := labelLineHeight(rig, 11)
	check := func(name string, label semLabel, top, bottom int) {
		t.Helper()
		if top < 0 {
			t.Fatalf("%s: row not found under the pointer", name)
		}
		above := label.bounds.Min.Y - top
		below := bottom - (label.bounds.Min.Y + lineH)
		if d := above - below; d < -1 || d > 1 {
			t.Errorf("%s: the row reacts in %d..%d (%dpx) but its text has %dpx above and %dpx below: the hover and selection fill covers only the top of the row", name, top, bottom, bottom-top, above, below)
		}
	}
	row := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	id := flowByPath(t, rig.s, "/checkout").ID
	top, bottom := rig.hoverRange(60, row.bounds.Min.Y-20, row.bounds.Min.Y+40, func() bool { w := rig.s.rowLive[id]; return w != nil && w.Click.Hovered() })
	check("History", row, top, bottom)

	rig.s.View = ViewWebSockets
	rig.frames(2)
	msg := mustLabel(t, rig.labels(), `{"frame":1}`)
	mid := rig.s.Proxy.WS.Snapshot()[1].ID
	top, bottom = rig.hoverRange(60, msg.bounds.Min.Y-20, msg.bounds.Min.Y+40, func() bool { w := rig.s.wsRowLive[mid]; return w != nil && w.Click.Hovered() })
	check("WebSockets", msg, top, bottom)
}

func TestP4N4_MenusDoNotSurviveAViewSwitch(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	rig.s.CtxOpen = true
	rig.s.CtxFlowID = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)
	mustLabel(t, rig.labels(), "Copy as curl")
	rig.s.SegWS.Click()
	rig.frames(2)
	if rig.s.View != ViewWebSockets {
		t.Fatal("precondition: view did not switch")
	}
	if _, ok := findLabel(rig.labels(), "Copy as curl"); ok || rig.s.CtxOpen {
		t.Error("the History row menu is still open over the WebSockets view")
	}

	rig.s.WSCtxOpen = true
	rig.s.WSCtxID = rig.s.Proxy.WS.Snapshot()[0].ID
	rig.frames(2)
	mustLabel(t, rig.labels(), "Copy message")
	rig.s.SegHistory.Click()
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), "Copy message"); ok || rig.s.WSCtxOpen {
		t.Error("the WebSocket row menu is still open over the History view")
	}

	rig.s.CtxOpen = true
	rig.s.ClearConfirmOpen = true
	rig.frames(1)
	rig.s.SetSectionVisible(false)
	rig.s.SetSectionVisible(true)
	rig.frames(2)
	if rig.s.CtxOpen {
		t.Error("the row menu is still open after the Proxy section was left and re-entered")
	}
	if rig.s.ClearConfirmOpen {
		t.Error("the \"Clear N flows?\" confirmation is still open after the Proxy section was left and re-entered")
	}
}

const p5NarrowSidebar = 214

func TestP5M1_EmptyFieldWithALongHintIsATextCursorEverywhere(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen = true
	frame := func() { rig.hostedSidebarFrameW(p5NarrowSidebar) }
	for i := 0; i < 3; i++ {
		frame()
	}
	hint := mustLabel(t, rig.labels(), "example.com  or  *.example.com")
	lh := labelLineHeight(rig, 12)
	box := image.Rect(hint.bounds.Min.X-4, hint.bounds.Min.Y-4, p5NarrowSidebar-20, hint.bounds.Min.Y+lh+4)
	if w := textWidth(rig.host.Theme, 12, "example.com  or  *.example.com", false); w <= box.Dx() {
		t.Fatalf("precondition: the placeholder (%dpx) must be wider than the field (%dpx)", w, box.Dx())
	}
	rig.cursorAt(frame, box.Min.X+40, box.Min.Y+8)
	for i := 0; i < 12; i++ {
		frame()
	}
	bad := 0
	for y := box.Min.Y + 1; y < box.Max.Y-1; y++ {
		for x := box.Min.X + 2; x < box.Max.X-2; x += 6 {
			if got := rig.cursorAt(frame, x, y); got != pointer.CursorText {
				if bad == 0 {
					t.Errorf("empty field with a long placeholder: cursor is %v at (%d,%d) of box %v, want the text I-beam", got, x-box.Min.X, y-box.Min.Y, box.Size())
				}
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d probed points of the empty field do not show the text cursor", bad)
	}
	x, y := float32(box.Min.X+60), float32(box.Max.Y-3)
	for _, ev := range []pointer.Event{pointerPress(x, y), pointerRelease(x, y)} {
		rig.r.Queue(ev)
		frame()
	}
	frame()
	if !rig.gtx().Focused(&rig.s.TargetInput) {
		t.Error("a click in the bottom strip of the empty field did not focus it")
	}
}

func TestP5M1_LongTextFieldKeepsTheTextCursorAndTakesClicksAtItsBottom(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen = true
	rig.s.TargetInput.SetText(strings.Repeat("sub.", 60) + "example.com")
	rig.s.TargetInput.SetCaret(0, 0)
	for i := 0; i < 3; i++ {
		rig.hostedSidebarFrame()
	}
	addBtn := mustLabel(t, rig.labels(), "Add domain")
	lh := labelLineHeight(rig, 12)
	box := image.Rect(20, addBtn.bounds.Min.Y-7-6-lh-8, p4SidebarW-20, addBtn.bounds.Min.Y-7-6)
	rig.cursorAt(rig.hostedSidebarFrame, box.Min.X+40, box.Min.Y+8)
	for i := 0; i < 12; i++ {
		rig.hostedSidebarFrame()
	}
	bad := 0
	for y := box.Min.Y + 5; y < box.Min.Y+4+lh-2; y++ {
		for x := box.Min.X + 6; x < box.Max.X-6; x += 10 {
			if got := rig.cursorAt(rig.hostedSidebarFrame, x, y); got != pointer.CursorText {
				if bad == 0 {
					t.Errorf("long text: cursor is %v over the text line at (%d,%d) of box %v, want the text I-beam", got, x-box.Min.X, y-box.Min.Y, box.Size())
				}
				bad++
			}
		}
	}
	click := func(x, y float32) {
		rig.sbEvent(pointerPress(x, y))
		rig.sbEvent(pointerRelease(x, y))
		rig.sidebarFrames(2)
	}
	hover := func(x, y float32) {
		rig.sbMove(x, y)
		rig.sidebarFrames(12)
	}
	strip := float32(box.Max.Y - 3)

	hover(float32(box.Min.X+12), strip)
	click(float32(box.Min.X+12), strip)
	if !rig.gtx().Focused(&rig.s.TargetInput) {
		t.Error("a click on the scroll thumb at the bottom of the field did not focus the field: the press was eaten")
	}
	click(float32(box.Min.X+120), strip)
	if _, caret := rig.s.TargetInput.CaretPos(); caret < 8 {
		t.Errorf("a click in the bottom strip of the field left the caret at %d instead of placing it under the pointer", caret)
	}

	rig.s.TargetInput.SetCaret(0, 0)
	rig.sidebarFrames(2)
	hover(float32(box.Min.X+12), strip)
	rig.sbEvent(pointerPress(float32(box.Min.X+12), strip))
	for dx := 20; dx <= 100; dx += 20 {
		rig.sbDrag(float32(box.Min.X+12+dx), strip)
	}
	rig.sbEvent(pointerRelease(float32(box.Min.X+112), strip))
	rig.sidebarFrames(2)
	if widgets.GetEditorScrollX(&rig.s.TargetInput) == 0 {
		t.Error("dragging the scroll thumb no longer scrolls the field")
	}
}

func (rig *uiRig) hostedSidebarFrame() { rig.hostedSidebarFrameW(p4SidebarW) }

func (rig *uiRig) hostedSidebarFrameW(w int) {
	gtx := rig.gtx()
	gtx.Constraints = layout.Exact(image.Pt(w, rig.sz.Y))
	host := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	pointer.CursorDefault.Add(gtx.Ops)
	rig.s.LayoutSidebar(gtx, rig.host)
	host.Pop()
	rig.r.Frame(gtx.Ops)
}

func (rig *uiRig) hostedFrame() {
	gtx := rig.gtx()
	host := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	pointer.CursorDefault.Add(gtx.Ops)
	rig.s.Layout(gtx, rig.host)
	host.Pop()
	rig.r.Frame(gtx.Ops)
}

func (rig *uiRig) cursorAt(frame func(), x, y int) pointer.Cursor {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
	frame()
	frame()
	return rig.r.Cursor()
}
