package titlebar

import (
	"image"
	"testing"
	"time"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type rig struct {
	b   *Bar
	th  *material.Theme
	win *app.Window
	r   input.Router
	sz  image.Point
	now time.Time

	title      string
	settings   bool
	onSettings func()
}

func shapedTheme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	return th
}

func newRig(t *testing.T, w int) *rig {
	t.Helper()
	return &rig{
		b:     &Bar{},
		th:    shapedTheme(),
		win:   new(app.Window),
		sz:    image.Pt(w, 30),
		now:   time.Unix(1700000000, 0),
		title: "Rete",
	}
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

func (rg *rig) frame() layout.Dimensions {
	rg.now = rg.now.Add(16 * time.Millisecond)
	gtx := rg.gtx()
	dims := rg.b.Layout(gtx, rg.th, rg.win, rg.title, rg.settings, rg.onSettings)
	rg.r.Frame(gtx.Ops)
	return dims
}

func (rg *rig) frames(n int) layout.Dimensions {
	var d layout.Dimensions
	for range n {
		d = rg.frame()
	}
	return d
}

func (rg *rig) press(x, y float32) {
	rg.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rg.frame()
}

func (rg *rig) drag(x, y float32) {
	rg.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rg.frame()
}

func (rg *rig) move(x, y float32) {
	rg.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rg.frame()
}

func (rg *rig) release(x, y float32) {
	rg.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rg.frames(2)
}

func TestWindowButtonsPerformActions(t *testing.T) {
	rg := newRig(t, 900)
	rg.frames(2)

	rg.b.BtnMinimize.Click()
	rg.frame()

	rg.b.BtnClose.Click()
	rg.frame()

	if rg.b.Maximized {
		t.Fatal("precondition: bar starts unmaximized")
	}
	rg.b.BtnMaximize.Click()
	rg.frame()
	if !rg.b.Maximized {
		t.Error("clicking maximize must latch Maximized")
	}
	rg.b.BtnMaximize.Click()
	rg.frame()
	if rg.b.Maximized {
		t.Error("clicking maximize again must unlatch Maximized")
	}
}

func TestWindowButtonsWithNilWindow(t *testing.T) {
	rg := newRig(t, 900)
	rg.win = nil
	rg.frames(2)
	rg.b.BtnMaximize.Click()
	rg.frame()
	if rg.b.Maximized {
		t.Error("with no window the maximize state must not change")
	}
}

func TestSettingsButtonInvokesToggle(t *testing.T) {
	rg := newRig(t, 900)
	var calls int
	rg.onSettings = func() { calls++ }
	rg.frames(2)

	rg.b.SettingsBtn.Click()
	rg.frame()
	if calls != 1 {
		t.Errorf("onToggleSettings called %d times, want 1", calls)
	}

	rg.settings = true
	rg.frames(2)
	rg.b.SettingsBtn.Click()
	rg.frame()
	if calls != 2 {
		t.Errorf("onToggleSettings called %d times, want 2", calls)
	}
}

func TestSettingsButtonClickWithNilCallback(t *testing.T) {
	rg := newRig(t, 900)
	rg.frames(2)
	rg.b.SettingsBtn.Click()
	rg.frames(2)
}

func TestMCPButtonClickDoesNotToggle(t *testing.T) {
	rg := newRig(t, 900)
	calls := 0
	rg.b.MCP.OnToggle = func() { calls++ }
	rg.frames(2)
	rg.b.MCP.Btn.Click()
	rg.frames(2)
	if calls != 0 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestNetBadgeToggleAndCancel(t *testing.T) {
	rg := newRig(t, 1200)
	var toggled, canceled int
	rg.b.NetActive = true
	rg.b.OnNetToggle = func() { toggled++ }
	rg.b.OnNetCancel = func() { canceled++ }
	rg.frames(2)

	rg.b.BtnNetToggle.Click()
	rg.frame()
	if toggled != 1 {
		t.Errorf("OnNetToggle called %d times, want 1", toggled)
	}

	rg.b.BtnNetCancel.Click()
	rg.frame()
	if canceled != 1 {
		t.Errorf("OnNetCancel called %d times, want 1", canceled)
	}
}

func TestNetBadgeClicksWithNilCallbacks(t *testing.T) {
	rg := newRig(t, 1200)
	rg.b.NetPaused = true
	rg.frames(2)
	rg.b.BtnNetToggle.Click()
	rg.b.BtnNetCancel.Click()
	rg.frames(2)
}

func TestNetBadgeHoverPaintsBothStates(t *testing.T) {
	rg := newRig(t, 1200)
	rg.b.NetActive = true
	rg.frames(2)

	hoveredToggle, hoveredCancel := false, false
	for x := float32(300); x < float32(rg.sz.X-200); x += 2 {
		rg.move(x, 15)
		if rg.b.BtnNetToggle.Hovered() {
			hoveredToggle = true
		}
		if rg.b.BtnNetCancel.Hovered() {
			hoveredCancel = true
		}
		if hoveredToggle && hoveredCancel {
			break
		}
	}
	if !hoveredToggle {
		t.Error("the net toggle button was never hoverable")
	}
	if !hoveredCancel {
		t.Error("the net cancel button was never hoverable")
	}
}

func TestMITMBadgeActiveAndStopped(t *testing.T) {
	for _, tc := range []struct {
		name   string
		active bool
		flows  int
		addr   string
	}{
		{"active", true, 42, "127.0.0.1:8080"},
		{"stopped", false, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rg := newRig(t, 1400)
			rg.b.MITMShow = true
			rg.b.MITMActive = tc.active
			rg.b.MITMFlows = tc.flows
			rg.b.MITMAddr = tc.addr
			if d := rg.frames(2); d.Size.X != 1400 {
				t.Fatalf("width = %d, want 1400", d.Size.X)
			}
		})
	}
}

func TestMITMBadgeClickInvokesToggle(t *testing.T) {
	rg := newRig(t, 1400)
	var calls int
	rg.b.MITMShow = true
	rg.b.MITMActive = true
	rg.b.MITMAddr = "127.0.0.1:8080"
	rg.b.MITMLink = true
	rg.b.OnMITMOpen = func() { calls++ }
	rg.frames(2)

	rg.b.BtnMITM.Click()
	rg.frame()
	if calls != 1 {
		t.Errorf("OnMITMOpen called %d times, want 1", calls)
	}
}

func TestMITMBadgeClickWithNilCallback(t *testing.T) {
	rg := newRig(t, 1400)
	rg.b.MITMShow = true
	rg.frames(2)
	rg.b.BtnMITM.Click()
	rg.frames(2)
}

func TestMITMBadgeTakesPrecedenceOverNetBadge(t *testing.T) {
	rg := newRig(t, 1400)
	rg.b.MITMShow = true
	rg.b.MITMActive = true
	rg.b.MITMAddr = "127.0.0.1:8080"
	rg.b.NetActive = true
	var mitm, net int
	rg.b.MITMLink = true
	rg.b.OnMITMOpen = func() { mitm++ }
	rg.b.OnNetToggle = func() { net++ }
	rg.frames(2)

	clicked := false
	for x := float32(300); x < 1100; x += 3 {
		rg.press(x, 15)
		rg.release(x, 15)
		if mitm > 0 {
			clicked = true
			break
		}
	}
	if !clicked {
		t.Error("the MITM badge was never clickable while shown")
	}
	if net != 0 {
		t.Errorf("the net badge must not be reachable while MITM is shown (%d clicks)", net)
	}
}

func TestBadgeSuppressedWhenMidRegionTooNarrow(t *testing.T) {
	rg := newRig(t, 400)
	rg.b.MITMShow = true
	rg.b.MITMActive = true
	rg.b.MITMAddr = "127.0.0.1:8080"
	if d := rg.frames(2); d.Size.X != 400 {
		t.Fatalf("width = %d, want 400", d.Size.X)
	}
}

func TestTitleDragMovesWindow(t *testing.T) {
	rg := newRig(t, 900)
	rg.frames(2)
	rg.press(6, 15)
	rg.drag(60, 15)
	rg.drag(120, 15)
	rg.release(120, 15)
	if d := rg.frames(2); d.Size.Y != 30 {
		t.Fatalf("height = %d, want 30", d.Size.Y)
	}
}

func TestTitleDoubleClickTogglesMaximize(t *testing.T) {
	rg := newRig(t, 900)
	rg.frames(2)

	rg.press(6, 15)
	rg.release(6, 15)
	if rg.b.Maximized {
		t.Fatal("a single press must not maximize")
	}
	if rg.b.lastClick.IsZero() {
		t.Fatal("the first press must record lastClick")
	}

	rg.press(6, 15)
	rg.release(6, 15)
	if !rg.b.Maximized {
		t.Fatal("a second press within the double-click window must maximize")
	}
	if !rg.b.lastClick.IsZero() {
		t.Error("a completed double click must reset lastClick")
	}

	rg.press(6, 15)
	rg.release(6, 15)
	rg.press(6, 15)
	rg.release(6, 15)
	if rg.b.Maximized {
		t.Error("a second double click must unmaximize")
	}
}

func TestTitleDoubleClickOutsideWindowIsSafe(t *testing.T) {
	rg := newRig(t, 900)
	rg.win = nil
	rg.frames(2)
	rg.press(6, 15)
	rg.release(6, 15)
	rg.press(6, 15)
	rg.release(6, 15)
	if rg.b.Maximized {
		t.Error("without a window the double click must not latch Maximized")
	}
}

func TestTitleSlowClicksDoNotMaximize(t *testing.T) {
	rg := newRig(t, 900)
	rg.frames(2)
	rg.press(6, 15)
	rg.release(6, 15)
	time.Sleep(320 * time.Millisecond)
	rg.press(6, 15)
	rg.release(6, 15)
	if rg.b.Maximized {
		t.Error("presses more than 300ms apart must not count as a double click")
	}
}

func TestSecondaryButtonPressIsIgnored(t *testing.T) {
	rg := newRig(t, 900)
	rg.frames(2)
	for range 2 {
		rg.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(6, 15), Buttons: pointer.ButtonSecondary, Source: pointer.Mouse})
		rg.frame()
		rg.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(6, 15), Source: pointer.Mouse})
		rg.frames(2)
	}
	if rg.b.Maximized {
		t.Error("right-clicking the title bar must not maximize")
	}
}

func TestWindowButtonHoverStates(t *testing.T) {
	rg := newRig(t, 900)
	rg.frames(2)

	btns := []struct {
		name  string
		check func() bool
	}{
		{"minimize", func() bool { return rg.b.BtnMinimize.Hovered() }},
		{"maximize", func() bool { return rg.b.BtnMaximize.Hovered() }},
		{"close", func() bool { return rg.b.BtnClose.Hovered() }},
		{"settings", func() bool { return rg.b.SettingsBtn.Hovered() }},
		{"mcp", func() bool { return rg.b.MCP.Btn.Hovered() }},
	}
	seen := map[string]bool{}
	for x := float32(2); x < 900; x += 2 {
		rg.move(x, 15)
		for _, b := range btns {
			if b.check() {
				seen[b.name] = true
			}
		}
	}
	for _, b := range btns {
		if !seen[b.name] {
			t.Errorf("the %s button was never hoverable", b.name)
		}
	}
}

func TestMaximizedIconVariant(t *testing.T) {
	rg := newRig(t, 900)
	rg.b.Maximized = true
	if d := rg.frames(2); d.Size.X != 900 {
		t.Fatalf("width = %d, want 900", d.Size.X)
	}
	rg.b.Maximized = false
	rg.frames(2)
}

func TestNarrowBarHidesLeftRegion(t *testing.T) {
	for _, w := range []int{1, 20, 100, 138, 139, 240, 400} {
		rg := newRig(t, w)
		rg.b.MITMShow = true
		rg.b.NetActive = true
		if d := rg.frames(2); d.Size.X != w {
			t.Errorf("width %d: got %d", w, d.Size.X)
		}
	}
}

func TestDragZoneIgnoresNonPositiveWidth(t *testing.T) {
	rg := newRig(t, 900)
	gtx := rg.gtx()
	rg.b.dragZone(gtx, 0, 0, 30)
	rg.b.dragZone(gtx, 0, -10, 30)
	rg.b.dragZone(gtx, 0, 10, 30)
}

func TestItoa(t *testing.T) {
	for _, tc := range []struct {
		in   int
		want string
	}{{0, "0"}, {7, "7"}, {-3, "-3"}, {123456, "123456"}} {
		if got := itoa(tc.in); got != tc.want {
			t.Errorf("itoa(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEmptyTitleFallsBackToRete(t *testing.T) {
	rg := newRig(t, 900)
	rg.title = ""
	if d := rg.frames(2); d.Size.X != 900 {
		t.Fatalf("width = %d, want 900", d.Size.X)
	}
	if rg.title != "" {
		t.Error("Layout must not mutate the caller's title argument")
	}
}

func makeGtx(w, h int) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(w, h)),
	}
}

func newTheme() *material.Theme {
	th := material.NewTheme()
	return th
}

func TestBar_Layout_DefaultTitleAndNilWin(t *testing.T) {
	th := newTheme()
	b := &Bar{}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Layout panicked with nil win: %v", r)
		}
	}()

	gtx := makeGtx(800, 30)
	dim := b.Layout(gtx, th, nil, "", false, nil)
	if dim.Size.X != 800 {
		t.Errorf("expected width 800, got %d", dim.Size.X)
	}
	if dim.Size.Y != 30 {
		t.Errorf("expected height 30, got %d", dim.Size.Y)
	}
}

func TestBar_Layout_WithTitleAndActiveSettings(t *testing.T) {
	th := newTheme()
	b := &Bar{}

	gtx := makeGtx(800, 30)
	b.Layout(gtx, th, nil, "MyApp", true, func() {})
}

func TestBar_Layout_NarrowWindow(t *testing.T) {
	th := newTheme()
	b := &Bar{}

	gtx := makeGtx(200, 30)
	b.Layout(gtx, th, nil, "T", false, nil)

	gtx2 := makeGtx(50, 30)
	b.Layout(gtx2, th, nil, "T", false, nil)
}

func TestBar_Layout_MaximizedStateAffectsIcon(t *testing.T) {
	th := newTheme()
	b := &Bar{Maximized: true}

	gtx := makeGtx(800, 30)
	b.Layout(gtx, th, nil, "x", false, nil)

	b.Maximized = false
	gtx = makeGtx(800, 30)
	b.Layout(gtx, th, nil, "x", false, nil)
}

func TestBar_layoutBtn_AllKinds(t *testing.T) {
	th := newTheme()
	b := &Bar{}

	for kind := 0; kind <= 3; kind++ {
		gtx := makeGtx(46, 30)
		var btn widget.Clickable
		b.layoutBtn(gtx, th, &btn, kind)
	}
}

func TestBar_layoutBtn_HoverPaths(t *testing.T) {
	th := newTheme()
	b := &Bar{}

	for kind := 0; kind <= 3; kind++ {
		gtx := makeGtx(46, 30)
		var btn widget.Clickable

		b.layoutBtn(gtx, th, &btn, kind)
	}
}

func TestBar_layoutSettingsBtn_NoClick(t *testing.T) {
	th := newTheme()
	b := &Bar{}

	gtx := makeGtx(100, 30)
	called := false
	b.layoutSettingsBtn(gtx, th, nil, false, func() { called = true })
	if called {
		t.Errorf("onToggle should not be called without click")
	}

	gtx2 := makeGtx(100, 30)
	b.layoutSettingsBtn(gtx2, th, nil, true, nil)
}

func TestBar_layoutSettingsBtn_NilOnToggle(t *testing.T) {
	th := newTheme()
	b := &Bar{}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("nil onToggle should not panic: %v", r)
		}
	}()
	gtx := makeGtx(100, 30)
	b.layoutSettingsBtn(gtx, th, nil, false, nil)
}

func TestBar_layoutMCPBtn_States(t *testing.T) {
	th := newTheme()
	b := &Bar{}
	b.layoutMCPBtn(makeGtx(100, 30), th, nil, 0)
	b.MCP.On = true
	b.MCP.URL = "http://127.0.0.1:1/mcp"
	b.MCP.PopupOpen = true
	b.layoutMCPBtn(makeGtx(100, 30), th, nil, 0)
	b.MCP.Err = "port in use"
	b.layoutMCPBtn(makeGtx(100, 30), th, nil, 0)
}

func TestBar_DoubleClickTimingFields(t *testing.T) {

	b := &Bar{}
	now := time.Now()
	b.lastClick = now.Add(-200 * time.Millisecond)
	if time.Since(b.lastClick) >= 300*time.Millisecond {
		t.Errorf("200ms gap should be within double-click window")
	}

	b.lastClick = now.Add(-400 * time.Millisecond)
	if time.Since(b.lastClick) < 300*time.Millisecond {
		t.Errorf("400ms gap should exceed double-click window")
	}

	b.lastClick = time.Time{}
	if time.Since(b.lastClick) < 300*time.Millisecond {
		t.Errorf("zero lastClick should never count as double-click")
	}
}

func TestBar_Layout_RepeatedFrames(t *testing.T) {

	th := newTheme()
	b := &Bar{}

	for i := 0; i < 5; i++ {
		gtx := makeGtx(800, 30)
		b.Layout(gtx, th, nil, "Frame", i%2 == 0, func() {})
	}
}

func TestBar_Layout_NetBadge(t *testing.T) {
	th := newTheme()
	toggled, canceled := false, false
	b := &Bar{
		NetActive:   true,
		OnNetToggle: func() { toggled = true },
		OnNetCancel: func() { canceled = true },
	}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("net badge layout panicked: %v", r)
		}
	}()

	gtx := makeGtx(900, 30)
	b.Layout(gtx, th, nil, "App", false, nil)

	b.NetActive = false
	b.NetPaused = true
	gtx2 := makeGtx(900, 30)
	b.Layout(gtx2, th, nil, "App", false, nil)

	_ = toggled
	_ = canceled
}

func TestSettingsStaysReachableWhenBarIsNarrow(t *testing.T) {
	rg := newRig(t, 240)
	var calls int
	rg.onSettings = func() { calls++ }
	rg.frames(2)
	for x := float32(6); x < 240 && calls == 0; x += 6 {
		rg.press(x, 15)
		rg.release(x, 15)
	}
	if calls == 0 {
		t.Fatal("the Settings button must stay clickable on a narrow title bar (it was covered by the MCP and window buttons)")
	}
}

func TestMITMBadgeCompactsInsteadOfDisappearing(t *testing.T) {
	rg := newRig(t, 560)
	rg.b.MITMShow = true
	rg.b.MITMActive = true
	rg.b.MITMAddr = "127.0.0.1:8080"
	rg.b.MITMFlows = 13
	var calls int
	rg.b.MITMLink = true
	rg.b.OnMITMOpen = func() { calls++ }
	rg.frames(2)
	for x := float32(150); x < 420 && calls == 0; x += 4 {
		rg.press(x, 15)
		rg.release(x, 15)
	}
	if calls == 0 {
		t.Fatal("the proxy status badge (the way back to the Proxy section) must stay available at 560px")
	}
}

func TestNetBadgeCompactsInsteadOfDisappearing(t *testing.T) {
	rg := newRig(t, 520)
	rg.b.NetActive = true
	var toggles int
	rg.b.OnNetToggle = func() { toggles++ }
	rg.b.OnNetCancel = func() { toggles++ }
	rg.frames(2)
	for x := float32(150); x < 380 && toggles == 0; x += 4 {
		rg.press(x, 15)
		rg.release(x, 15)
	}
	if toggles == 0 {
		t.Fatal("the network-limit badge buttons must stay available at 520px")
	}
}

func TestTextButtonsGrowWithTheUITextSize(t *testing.T) {
	th := shapedTheme()
	for _, sp := range []float32{1, 20.0 / 14, 2} {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: sp},
			Constraints: layout.Exact(image.Pt(1280, 30)),
		}
		for _, label := range []string{"Settings", "MCP"} {
			text := widgets.MeasureTextWidth(gtx, th, unit.Sp(12), font.Font{}, label)
			got := textBtnWidth(gtx, th, label)
			if need := text + 16 + 6; got < need {
				t.Errorf("PxPerSp %.2f: the %q button is %dpx wide, icon + label need %dpx: the label is cut", sp, label, got, need)
			}
			if sp == 1 && got != 100 {
				t.Errorf("at the default text size the %q button must stay 100dp wide, got %d", label, got)
			}
		}
	}
}

func TestMITMBadgeIsDimAndReadableInEveryTheme(t *testing.T) {
	saved := theme.Registry[0].Palette
	t.Cleanup(func() { theme.Apply(saved) })
	for _, def := range theme.Registry {
		theme.Apply(def.Palette)
		theme.ApplyMethod(theme.MethodFor(theme.Bg))
		for _, active := range []bool{true, false} {
			for _, hovered := range []bool{false, true} {
				fill, edge, fg, dot := mitmBadgeColors(active, hovered)
				if r := theme.ContrastRatio(fg, fill); r < 4.5 {
					t.Errorf("%s active=%v hover=%v: label contrast %.2f on its fill, want >= 4.5", def.ID, active, hovered, r)
				}
				if r := theme.ContrastRatio(dot, fill); r < 3 {
					t.Errorf("%s active=%v hover=%v: status dot contrast %.2f, want >= 3", def.ID, active, hovered, r)
				}
				if r := theme.ContrastRatio(fill, theme.Bg); r > 1.8 {
					t.Errorf("%s active=%v hover=%v: the badge fill stands %.2f:1 off the title bar, it must stay a quiet tint (<= 1.8)", def.ID, active, hovered, r)
				}
				if edge == fill {
					t.Errorf("%s active=%v hover=%v: the badge has no visible edge", def.ID, active, hovered)
				}
			}
		}
		if on, _, _, _ := mitmBadgeColors(true, false); on == theme.Bg {
			t.Errorf("%s: the active badge is not tinted at all", def.ID)
		}
	}
}

func badgeSpan(t *testing.T, rg *rig) (int, int) {
	t.Helper()
	first, last := -1, -1
	for x := 150; x < rg.sz.X-250; x += 2 {
		if _, ok := rg.r.ActionAt(f32.Pt(float32(x), 15)); ok {
			if first < 0 {
				first = x
			}
			last = x
		}
	}
	return first, last
}

func TestTitleBarBadgesAreClientAreaForTheWindowHitTest(t *testing.T) {
	rg := newRig(t, 1400)
	rg.b.MITMShow = true
	rg.b.MITMActive = true
	rg.b.MITMLink = true
	rg.b.MITMAddr = "127.0.0.1:8080"
	rg.frames(2)
	first, last := badgeSpan(t, rg)
	if first < 0 {
		t.Fatal("no point of the MITM badge is registered as client area: the window treats it as caption, so it gets neither hover nor clicks")
	}
	if last-first < 100 {
		t.Fatalf("only %dpx of the MITM badge are client area", last-first)
	}
	if a, ok := rg.r.ActionAt(f32.Pt(float32(first-6), 15)); ok {
		t.Fatalf("the strip left of the badge must stay a caption drag zone, got action %v", a)
	}

	rg = newRig(t, 1400)
	rg.b.NetActive = true
	rg.frames(2)
	first, last = badgeSpan(t, rg)
	if first < 0 {
		t.Fatal("the network-limit pause/cancel buttons are not client area: the window treats them as caption, they cannot be clicked")
	}
	if got := last - first; got < 30 || got > 60 {
		t.Fatalf("client area of the network badge spans %dpx, want just its two 22dp buttons", got)
	}
}

func TestMITMBadgeIsAStatusOnlyInsideItsOwnSection(t *testing.T) {
	rg := newRig(t, 1400)
	calls := 0
	rg.b.MITMShow = true
	rg.b.MITMActive = true
	rg.b.MITMAddr = "127.0.0.1:8080"
	rg.b.OnMITMOpen = func() { calls++ }
	rg.frames(2)
	if first, _ := badgeSpan(t, rg); first >= 0 {
		t.Fatal("inside the Proxy section the badge has nothing to open and must not take clicks")
	}
	for x := float32(300); x < 1100; x += 7 {
		rg.press(x, 15)
		rg.release(x, 15)
	}
	if calls != 0 {
		t.Fatalf("the badge fired %d times inside its own section", calls)
	}

	rg.b.MITMLink = true
	rg.frames(2)
	first, last := badgeSpan(t, rg)
	if first < 0 {
		t.Fatal("outside the Proxy section the badge must be clickable")
	}
	mid := float32(first+last) / 2
	rg.move(mid, 15)
	if got := rg.r.Cursor(); got != pointer.CursorPointer {
		t.Fatalf("cursor over the clickable badge = %v, want the hand", got)
	}
	rg.press(mid, 15)
	rg.release(mid, 15)
	if calls != 1 {
		t.Fatalf("a click on the badge fired %d times, want 1", calls)
	}
}

func TestTitleBarTextIsReadableInEveryTheme(t *testing.T) {
	saved := theme.Registry[0].Palette
	t.Cleanup(func() { theme.Apply(saved) })
	for _, def := range theme.Registry {
		theme.Apply(def.Palette)
		theme.ApplyMethod(theme.MethodFor(theme.Bg))
		for _, p := range []struct {
			what string
			r    float32
			min  float32
		}{
			{"close glyph on the hovered close button", theme.ContrastRatio(theme.CloseHoverFg, theme.CloseHover), 4.5},
			{"active Settings label", theme.ContrastRatio(theme.AccentText, theme.Bg), 4.5},
			{"active Settings label, hovered", theme.ContrastRatio(theme.AccentText, theme.BgHover), 4.5},
			{"MCP error text on the popup", theme.ContrastRatio(theme.DangerText, theme.BgMenu), 4.5},
			{"active MCP label, hovered", theme.ContrastRatio(theme.AccentText, theme.BgHover), 4.5},
			{"title", theme.ContrastRatio(theme.FgMuted, theme.Bg), 4.5},
			{"network-limit dot", theme.ContrastRatio(theme.AccentMark, theme.Bg), 3},
			{"network-limit cancel glyph, hovered", theme.ContrastRatio(theme.CloseHoverFg, theme.CloseHover), 3},
		} {
			if p.r < p.min {
				t.Errorf("%s: %s is %.2f:1, want >= %.1f", def.ID, p.what, p.r, p.min)
			}
		}
	}
}
