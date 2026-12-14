package netlimit

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/ui/theme"
	netlim "rete/pkg/netlimit"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/gpu/headless"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func TestAuditBodyScrollsToStartButton(t *testing.T) {
	rg := newRig(t, image.Pt(360, 220))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = true
	rg.bodies(2)
	rg.move(180, 100)
	rg.body()
	for range 6 {
		rg.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(180, 100), Source: pointer.Mouse, Scroll: f32.Pt(0, 300)})
		rg.body()
	}
	reached := false
	for y := float32(12); y < 216 && !reached; y += 4 {
		rg.move(180, y)
		rg.bodies(2)
		reached = rg.s.startBtn.Hovered()
	}
	if !reached {
		t.Error("in a 220px tall sidebar the Start limiting button must be reachable by scrolling")
	}
}

func TestAuditLimitRowStacksWhenNarrow(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.bodies(2)
	row := func(w int) layout.Dimensions {
		gtx := rg.gtx()
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, 800)}
		return rg.s.limitRow(gtx, &rg.s.inEd, &rg.s.inUnit, "Download")
	}
	wide, narrow := row(340), row(120)
	if narrow.Size.Y <= wide.Size.Y {
		t.Errorf("in a 120px row the unit chips must drop below the input so it keeps its width, heights wide=%d narrow=%d", wide.Size.Y, narrow.Size.Y)
	}
}

func TestAuditTrafficNumbersStackWhenNarrow(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.sections(2)
	card := func(w int) layout.Dimensions {
		gtx := rg.gtx()
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, 2000)}
		return rg.s.graphCard(gtx)
	}
	wide, narrow := card(872), card(300)
	if narrow.Size.Y <= wide.Size.Y {
		t.Errorf("in a 300px card the numbers must move under the graph instead of being clipped, heights wide=%d narrow=%d", wide.Size.Y, narrow.Size.Y)
	}
}

func TestAuditDisabledStartButtonIgnoresClicks(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = false
	rg.bodies(2)
	rg.s.startBtn.Click()
	rg.bodies(2)
	if got := rg.s.getErr(); got != "" {
		t.Errorf("a disabled Start limiting button must not act on clicks, got error %q", got)
	}
}

func TestAuditUnitChipsFitNarrowRow(t *testing.T) {
	const w = 108
	rg := newRig(t, image.Pt(w, 800))
	rg.bodies(2)
	want := len(units) - 1
	if rg.s.inUnit.idx == want {
		rg.s.inUnit.idx = 0
	}
	for y := float32(40); y < 220 && rg.s.inUnit.idx != want; y += 5 {
		for x := float32(w - 34); x < w-6 && rg.s.inUnit.idx != want; x += 6 {
			rg.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
			rg.body()
			rg.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
			rg.bodies(2)
		}
	}
	if rg.s.inUnit.idx != want {
		t.Fatalf("in a %dpx sidebar body the last unit chip must stay reachable (it was clipped away)", w)
	}
}

type rig struct {
	s    *Section
	host *Host
	r    input.Router
	sz   image.Point
	now  time.Time
}

func shapedTheme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	return th
}

func newRig(t *testing.T, sz image.Point) *rig {
	t.Helper()
	setupTestConfigDir(t)
	rg := &rig{s: new(Section), sz: sz, now: time.Unix(1700000000, 0)}
	rg.s.Init()
	t.Cleanup(rg.s.Close)
	rg.host = &Host{Theme: shapedTheme(), Window: new(app.Window)}
	rg.s.host = rg.host
	return rg
}

func (rg *rig) gtx() layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rg.sz),
		Source:      rg.r.Source(),
		Now:         rg.now,
	}
}

func (rg *rig) body() layout.Dimensions {
	rg.now = rg.now.Add(16 * time.Millisecond)
	gtx := rg.gtx()
	dims := rg.s.LayoutBody(gtx, rg.host)
	rg.r.Frame(gtx.Ops)
	return dims
}

func (rg *rig) bodies(n int) layout.Dimensions {
	var d layout.Dimensions
	for range n {
		d = rg.body()
	}
	return d
}

func (rg *rig) section() layout.Dimensions {
	rg.now = rg.now.Add(16 * time.Millisecond)
	gtx := rg.gtx()
	dims := rg.s.LayoutSection(gtx, rg.host)
	rg.r.Frame(gtx.Ops)
	return dims
}

func (rg *rig) sections(n int) layout.Dimensions {
	var d layout.Dimensions
	for range n {
		d = rg.section()
	}
	return d
}

func (rg *rig) move(x, y float32) {
	rg.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
}

func TestScopeTogglesSwitchScope(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.bodies(2)

	rg.s.scopeApp.Click()
	rg.body()
	if rg.s.scope != netlim.ScopeApp {
		t.Errorf("scope = %v, want ScopeApp", rg.s.scope)
	}

	rg.s.scopeSys.Click()
	rg.body()
	if rg.s.scope != netlim.ScopeSystem {
		t.Errorf("scope = %v, want ScopeSystem", rg.s.scope)
	}
}

func TestUnitChipsSelectUnit(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.bodies(2)

	for _, sel := range []struct {
		name string
		u    func() *unitSel
	}{
		{"in", func() *unitSel { return &rg.s.inUnit }},
		{"out", func() *unitSel { return &rg.s.outUnit }},
		{"total", func() *unitSel { return &rg.s.totalUnit }},
	} {
		t.Run(sel.name, func(t *testing.T) {
			for i := range units {
				sel.u().clicks[i].Click()
				rg.body()
				if sel.u().idx != i {
					t.Errorf("idx = %d, want %d", sel.u().idx, i)
				}
			}
		})
	}
}

func TestPickerButtonTogglesAndLoadsProcs(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.bodies(2)

	rg.s.pickBtn.Click()
	rg.body()
	if !rg.s.pickerOpen {
		t.Fatal("the picker must open on the first click")
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rg.body()
		if len(rg.s.getProcs()) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(rg.s.getProcs()) == 0 {
		t.Error("loadProcs never populated the process list")
	}

	rg.s.pickBtn.Click()
	rg.body()
	if rg.s.pickerOpen {
		t.Error("the picker must close on the second click")
	}
}

func TestStartButtonRejectsUnlimitedSpec(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = true
	rg.bodies(2)

	rg.s.startBtn.Click()
	rg.bodies(2)
	if got := rg.s.getErr(); !strings.Contains(got, "at least one rate limit") {
		t.Errorf("lastErr = %q, want the unlimited-spec message", got)
	}
}

func TestStartButtonRejectsAppScopeWithoutApp(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = true
	rg.s.scope = netlim.ScopeApp
	rg.s.inEd.SetText("5")
	rg.bodies(2)

	rg.s.startBtn.Click()
	rg.bodies(2)
	if got := rg.s.getErr(); !strings.Contains(got, "select an application") {
		t.Errorf("lastErr = %q, want the missing-application message", got)
	}
}

func TestStartButtonRejectsApplicationThatIsNotRunning(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = true
	rg.s.scope = netlim.ScopeApp
	rg.s.hasApp = true
	rg.s.selApp = netlim.ProcInfo{PID: 4242, Name: "ghost.exe", Exe: "C:/stub/ghost.exe"}
	rg.s.listProcs = func() ([]netlim.ProcInfo, error) { return nil, nil }
	rg.s.inEd.SetText("5")
	rg.bodies(2)

	rg.s.startBtn.Click()
	rg.bodies(2)
	if got := rg.s.getErr(); !strings.Contains(got, "not running") {
		t.Errorf("lastErr = %q, want the application-not-running message", got)
	}
	if rg.s.busy.Load() || rg.s.mgr.State() != netlim.StateIdle {
		t.Error("a limit for a dead pid was submitted")
	}
}

func TestStartButtonIgnoredWhileBusy(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = true
	rg.bodies(2)

	rg.s.busy.Store(true)
	rg.s.startBtn.Click()
	if d := rg.bodies(2); d.Size.Y <= 0 {
		t.Fatal("the busy state produced no dimensions")
	}
	if got := rg.s.getErr(); got != "" {
		t.Errorf("a click while an operation is running was processed: lastErr = %q", got)
	}

	rg.s.busy.Store(false)
	rg.s.startBtn.Click()
	rg.bodies(2)
	if got := rg.s.getErr(); !strings.Contains(got, "at least one rate limit") {
		t.Errorf("lastErr = %q, want the click to be processed once the section is idle again", got)
	}
}

func TestOrphanBannerAndClearButton(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.orphan = true
	if d := rg.bodies(2); d.Size.Y <= 0 {
		t.Fatal("the orphan banner produced no dimensions")
	}

	rg.s.clearOrphanBtn.Click()
	rg.bodies(2)
	if rg.s.orphan {
		t.Error("clicking Clear must drop the orphan flag")
	}
}

func TestControlButtonsIdleBranch(t *testing.T) {
	for _, avail := range []bool{true, false} {
		rg := newRig(t, image.Pt(360, 800))
		rg.s.caps.NeedsElevation = false
		rg.s.caps.Available = avail
		if d := rg.bodies(2); d.Size.Y <= 0 {
			t.Fatalf("available=%v produced no dimensions", avail)
		}
	}
}

func TestControlButtonsElevationBranch(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps.NeedsElevation = true
	if d := rg.bodies(2); d.Size.Y <= 0 {
		t.Fatal("the elevation branch produced no dimensions")
	}
}

func TestStatusNoteVariants(t *testing.T) {
	cases := []struct {
		name  string
		caps  netlim.Caps
		scope netlim.Scope
		want  string
	}{
		{"unavailable-no-note", netlim.Caps{}, netlim.ScopeSystem, "Network limiting is not available on this system."},
		{"unavailable-with-note", netlim.Caps{Note: "install WinDivert"}, netlim.ScopeSystem, "install WinDivert"},
		{"available-clean", netlim.Caps{Available: true, AppLimit: true}, netlim.ScopeSystem, ""},
		{"app-scope-unsupported", netlim.Caps{Available: true}, netlim.ScopeApp, "Per-application limiting is not supported here."},
		{"available-with-note", netlim.Caps{Available: true, AppLimit: true, Note: "heads up"}, netlim.ScopeSystem, "heads up"},
		{"app-unsupported-and-note", netlim.Caps{Available: true, Note: "heads up"}, netlim.ScopeApp,
			"Per-application limiting is not supported here. heads up"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Section{caps: tc.caps, scope: tc.scope}
			if got := s.statusNote(); got != tc.want {
				t.Errorf("statusNote() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStatusNoteIsRenderedInBody(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps = netlim.Caps{Available: true, Note: "heads up"}
	rg.s.scope = netlim.ScopeApp
	if d := rg.bodies(2); d.Size.Y <= 0 {
		t.Fatal("the status note produced no dimensions")
	}
}

func TestGraphCardTrimsHistoryToWindow(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	interval := 700 * time.Millisecond
	rg.s.graphWindow = 2 * interval

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if len(rg.s.mgr.History()) > 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := len(rg.s.mgr.History()); n <= 2 {
		t.Fatalf("the sampler produced only %d history points; need >2 to exercise trimming", n)
	}
	if d := rg.sections(2); d.Size.Y <= 0 {
		t.Fatal("the trimmed graph produced no dimensions")
	}

	rg.s.graphWindow = 5 * time.Minute
	if d := rg.sections(2); d.Size.Y <= 0 {
		t.Fatal("the untrimmed graph produced no dimensions")
	}
}

func TestDiagButtonRunsOnceAndPopulates(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.sections(2)

	rg.s.diagBtn.Click()
	rg.section()

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		rg.s.mu.Lock()
		running, lines := rg.s.diagRunning, rg.s.diagLines
		rg.s.mu.Unlock()
		if !running && len(lines) > 0 {
			break
		}
		rg.section()
		time.Sleep(10 * time.Millisecond)
	}

	rg.s.mu.Lock()
	lines := rg.s.diagLines
	rg.s.mu.Unlock()
	if len(lines) == 0 {
		t.Fatal("the diagnostics run never produced any lines")
	}
	if lines[0].label != "Limiter backend" {
		t.Errorf("first diagnostic = %q, want \"Limiter backend\"", lines[0].label)
	}
	if d := rg.sections(2); d.Size.Y <= 0 {
		t.Fatal("the populated diagnostics card produced no dimensions")
	}
}

func TestDiagButtonIgnoredWhileRunning(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.sections(2)
	rg.s.mu.Lock()
	rg.s.diagRunning = true
	rg.s.mu.Unlock()

	rg.s.diagBtn.Click()
	rg.section()

	rg.s.mu.Lock()
	lines := rg.s.diagLines
	rg.s.mu.Unlock()
	if len(lines) != 0 {
		t.Errorf("a re-entrant diagnostics run must be skipped, got %d lines", len(lines))
	}
}

func TestDiagRowColors(t *testing.T) {
	th := shapedTheme()
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(400, 30)),
	}
	for _, ok := range []int8{1, 0, -1} {
		if d := diagRow(gtx, th, diagLine{label: "Ping", value: "1 ms", ok: ok}); d.Size.X <= 0 {
			t.Errorf("ok=%d produced no dimensions", ok)
		}
	}
}

func TestCurrentNumbersWithPerAppSpeed(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.s.scope = netlim.ScopeApp
	rg.s.hasApp = true
	rg.s.selApp = netlim.ProcInfo{PID: 7, Name: "app.exe"}
	rg.s.caps.PerAppSpeed = true
	if d := rg.sections(2); d.Size.Y <= 0 {
		t.Fatal("the per-app numbers column produced no dimensions")
	}

	rg.s.caps.PerAppSpeed = false
	if d := rg.sections(2); d.Size.Y <= 0 {
		t.Fatal("the plain numbers column produced no dimensions")
	}
}

func TestTrafficGraphWithData(t *testing.T) {
	th := shapedTheme()
	pts := make([]netlim.TrafficPoint, 0, 40)
	for i := range 40 {
		pts = append(pts, netlim.TrafficPoint{InBps: int64(i) * 100000, OutBps: int64(40-i) * 50000})
	}
	cases := []struct {
		name  string
		vis   []netlim.TrafficPoint
		slots int
		w     int
	}{
		{"full", pts, 40, 600},
		{"partial", pts[:5], 40, 600},
		{"single-point", pts[:1], 40, 600},
		{"empty", nil, 40, 600},
		{"one-slot", pts, 1, 600},
		{"narrow", pts, 40, 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gtx := layout.Context{
				Ops:         new(op.Ops),
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(tc.w, 200)),
			}
			var peakIn, peakOut int64
			for _, p := range tc.vis {
				if p.InBps > peakIn {
					peakIn = p.InBps
				}
				if p.OutBps > peakOut {
					peakOut = p.OutBps
				}
			}
			d := trafficGraph(gtx, th, tc.vis, tc.slots, peakIn, peakOut)
			if d.Size.X <= 0 || d.Size.Y <= 0 {
				t.Errorf("dimensions = %v", d.Size)
			}
		})
	}
}

func TestTrafficGraphClampsOversizedValues(t *testing.T) {
	th := shapedTheme()
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(600, 200)),
	}
	pts := []netlim.TrafficPoint{
		{InBps: 1 << 40, OutBps: 1 << 40},
		{InBps: 1, OutBps: 1},
		{InBps: 1 << 40, OutBps: 1 << 40},
	}
	if d := trafficGraph(gtx, th, pts, 3, 10, 10); d.Size.X <= 0 {
		t.Error("values above the reported peak must still render")
	}
}

func TestNiceCeil(t *testing.T) {
	cases := []struct{ in, want int64 }{
		{-5, 1}, {0, 1}, {1, 1}, {2, 2}, {3, 5}, {5, 5}, {6, 10}, {10, 10},
		{11, 20}, {21, 50}, {51, 100}, {100, 100}, {999, 1000},
		{1024 * 1024, 2000000},
	}
	for _, tc := range cases {
		got := niceCeil(tc.in)
		if got != tc.want {
			t.Errorf("niceCeil(%d) = %d, want %d", tc.in, got, tc.want)
		}
		if tc.in > 0 && got < tc.in {
			t.Errorf("niceCeil(%d) = %d must not be below the input", tc.in, got)
		}
	}
}

func TestStateBadgeAndSpecSummary(t *testing.T) {
	th := shapedTheme()
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(500, 30)),
	}
	spec := netlim.LimitSpec{Scope: netlim.ScopeApp, AppName: "app.exe", InBps: 1 << 20, OutBps: 2 << 20, TotalBps: 3 << 20}
	for _, st := range []netlim.State{netlim.StateActive, netlim.StatePaused, netlim.StateIdle} {
		if d := stateBadge(gtx, th, st, spec); d.Size.X <= 0 {
			t.Errorf("state %v produced no dimensions", st)
		}
	}

	cases := []struct {
		name string
		spec netlim.LimitSpec
		want string
	}{
		{"empty", netlim.LimitSpec{}, ""},
		{"system-in-only", netlim.LimitSpec{InBps: 1024}, "↓1.0 KB/s"},
		{"app-named", netlim.LimitSpec{Scope: netlim.ScopeApp, AppName: "a.exe", OutBps: 2048}, "a.exe  ↑2.0 KB/s"},
		{"app-unnamed", netlim.LimitSpec{Scope: netlim.ScopeApp, TotalBps: 1 << 20}, "Σ1.0 MB/s"},
		{"all", netlim.LimitSpec{InBps: 1024, OutBps: 1024, TotalBps: 1024}, "↓1.0 KB/s  ↑1.0 KB/s  Σ1.0 KB/s"},
	}
	for _, tc := range cases {
		if got := specSummary(tc.spec); got != tc.want {
			t.Errorf("%s: specSummary = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFormatRateBoundaries(t *testing.T) {
	cases := map[int64]string{
		-1:                 "-1 B/s",
		0:                  "0 B/s",
		1023:               "1023 B/s",
		1024:               "1.0 KB/s",
		1024*1024 - 1:      "1024.0 KB/s",
		1024 * 1024:        "1.0 MB/s",
		1536 * 1024:        "1.5 MB/s",
		1024 * 1024 * 1024: "1024.0 MB/s",
	}
	for in, want := range cases {
		if got := formatRate(in); got != want {
			t.Errorf("formatRate(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestLighten(t *testing.T) {
	got := lighten(color.NRGBA{R: 10, G: 20, B: 250, A: 128})
	if got.R != 28 || got.G != 38 || got.B != 255 {
		t.Errorf("lighten channels = %d,%d,%d, want 28,38,255", got.R, got.G, got.B)
	}
	if got.A != 128 {
		t.Errorf("lighten must preserve alpha, got %d", got.A)
	}
}

func TestButtonAndChipHoverStates(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.bodies(2)

	seen := map[string]bool{}
	probes := []struct {
		name string
		is   func() bool
	}{
		{"scope-system", rg.s.scopeSys.Hovered},
		{"scope-app", rg.s.scopeApp.Hovered},
		{"unit-chip", rg.s.inUnit.clicks[0].Hovered},
		{"start", rg.s.startBtn.Hovered},
	}
	for y := float32(12); y < 700 && len(seen) < len(probes); y += 2 {
		for _, x := range []float32{60, 250, 300, 330} {
			rg.move(x, y)
			rg.body()
			for _, p := range probes {
				if p.is() {
					seen[p.name] = true
				}
			}
		}
	}
	if !seen["scope-system"] || !seen["scope-app"] {
		t.Errorf("scope toggles were never hoverable: %v", seen)
	}
	if !seen["unit-chip"] {
		t.Errorf("unit chips were never hoverable: %v", seen)
	}
}

func TestLayoutBodyAcrossViewports(t *testing.T) {
	for _, sz := range []image.Point{{X: 200, Y: 300}, {X: 360, Y: 800}, {X: 800, Y: 200}, {X: 1200, Y: 1000}} {
		rg := newRig(t, sz)
		rg.s.scope = netlim.ScopeApp
		rg.s.pickerOpen = true
		rg.s.setProcs([]netlim.ProcInfo{{PID: 1, Name: "a.exe"}})
		if d := rg.bodies(2); d.Size.X <= 0 {
			t.Errorf("size %v produced no dimensions", sz)
		}
		if d := rg.sections(2); d.Size.X <= 0 {
			t.Errorf("size %v section produced no dimensions", sz)
		}
	}
}

func TestFormatRate(t *testing.T) {
	cases := map[int64]string{
		0:               "0 B/s",
		512:             "512 B/s",
		2048:            "2.0 KB/s",
		3 * 1024 * 1024: "3.0 MB/s",
	}
	for in, want := range cases {
		if got := formatRate(in); got != want {
			t.Errorf("formatRate(%d) = %q, want %q", in, got, want)
		}
	}
}

func (rg *rig) later(d time.Duration) {
	rg.now = rg.now.Add(d)
	rg.bodies(2)
}

func TestF3ButtonsShowHandCursor(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = true
	rg.bodies(2)
	found := false
	for y := float32(10); y < 600 && !found; y += 4 {
		rg.move(180, y)
		rg.bodies(2)
		found = rg.s.startBtn.Hovered()
	}
	if !found {
		t.Fatal("setup: Start limiting not found")
	}
	if got := rg.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("Start limiting must show the hand cursor, got %v", got)
	}
}

func TestP4ButtonFillCoversItsLabelAtLargeTextSizes(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	var clk widget.Clickable
	sz := image.Pt(200, 80)
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 2}, Constraints: layout.Constraints{Max: sz}}
	d := button(gtx, rg.host.Theme, &clk, "Start limiting", theme.Danger, theme.DangerFg, true)
	if d.Size.Y <= 30 {
		t.Fatalf("setup: at 2x text the button must be taller than 30px, got %d", d.Size.Y)
	}
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	top, mid, bottom := img.RGBAAt(8, 2), img.RGBAAt(8, d.Size.Y/2), img.RGBAAt(8, d.Size.Y-3)
	if top != mid || bottom != mid {
		t.Errorf("the button fill must cover the whole %dpx tall button: top %v, middle %v, bottom %v", d.Size.Y, top, mid, bottom)
	}
}

func TestNetlimitColoursAreReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	var fails []string
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		check := func(what string, fg, bg color.NRGBA, min float32) {
			bg.A = 255
			if got := theme.ContrastRatio(fg, bg); got < min {
				fails = append(fails, padRight(def.ID, 20)+" "+padRight(what, 44)+" "+strconv.FormatFloat(float64(got), 'f', 2, 32)+" < "+strconv.FormatFloat(float64(min), 'f', 1, 32)+" ("+nrgbaText(fg)+" on "+nrgbaText(bg)+")")
			}
		}
		for name, bg := range map[string]color.NRGBA{"page": theme.Bg, "card": theme.BgDark} {
			check("error text on "+name, errorTextColor(), bg, theme.TextContrast)
			check("busy text on "+name, busyTextColor(), bg, theme.TextContrast)
			check("active state on "+name, activeStateColor(), bg, theme.TextContrast)
			check("failed diagnostic on "+name, diagValueColor(-1), bg, theme.TextContrast)
			check("passed diagnostic on "+name, diagValueColor(1), bg, theme.TextContrast)
			check("neutral diagnostic on "+name, diagValueColor(0), bg, theme.TextContrast)
			check("caption on "+name, theme.FgMuted, bg, theme.TextContrast)
			check("download series on "+name, theme.MethodGet, bg, theme.IconContrast)
			check("upload series on "+name, theme.MethodPost, bg, theme.IconContrast)
		}
		check("leftover-rules warning", theme.Fg, theme.Composite(theme.VarMissing, theme.Bg), theme.TextContrast)
		check("process row", theme.Fg, theme.BgField, theme.TextContrast)
		check("hovered process row", theme.Fg, theme.BgHover, theme.TextContrast)
		check("selected process row", theme.Fg, theme.Composite(theme.AccentDim, theme.BgField), theme.TextContrast)
		for _, b := range []struct {
			name   string
			bg, fg color.NRGBA
		}{
			{"primary button", theme.BtnPrimary, theme.BtnPrimaryFg},
			{"danger button", theme.Danger, theme.DangerFg},
			{"pause button", theme.BgSecondary, theme.Fg},
			{"pick button", theme.BgField, theme.Fg},
			{"inactive toggle and chip", theme.BgField, theme.FgMuted},
		} {
			check(b.name, b.fg, b.bg, theme.TextContrast)
			check("hovered "+b.name, b.fg, hoverFill(b.bg, b.fg), theme.TextContrast)
			if hoverFill(b.bg, b.fg) == b.bg {
				fails = append(fails, padRight(def.ID, 20)+" hovered "+b.name+" does not change its fill")
			}
		}
	}
	if len(fails) > 0 {
		t.Errorf("%d unreadable pairs:\n%s", len(fails), strings.Join(fails, "\n"))
	}
}

func padRight(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}

func nrgbaText(c color.NRGBA) string {
	return "{" + strconv.Itoa(int(c.R)) + " " + strconv.Itoa(int(c.G)) + " " + strconv.Itoa(int(c.B)) + " " + strconv.Itoa(int(c.A)) + "}"
}
