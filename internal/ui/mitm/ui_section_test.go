package mitm

import (
	"image"
	"strings"
	"testing"
	"time"
)

func TestAudit09_HistoryHostColumnSurvivesNarrowPane(t *testing.T) {
	for _, w := range []int{700, 560, 420} {
		rig := newUIRig(t, image.Pt(w, 500))
		rig.pinFont()
		seedFlows(rig.s)
		rig.s.Selected = rig.s.Store.Snapshot()[0].ID
		rig.frames(3)
		ls := rig.labels()
		h := mustLabel(t, ls, "Host / Path")
		if h.bounds.Dx() < 100 {
			t.Errorf("section %dpx: Host / Path column is only %dpx wide", w, h.bounds.Dx())
		}
		r := mustLabel(t, ls, "shop.example.com/checkout")
		if r.bounds.Dx() < 100 {
			t.Errorf("section %dpx: host cell is only %dpx wide", w, r.bounds.Dx())
		}
	}
}

func TestAudit09_BodySplitNeverGoesNegative(t *testing.T) {
	for _, w := range []int{250, 200} {
		rig := newUIRig(t, image.Pt(w, 400))
		rig.pinFont()
		seedFlows(rig.s)
		rig.s.Selected = rig.s.Store.Snapshot()[0].ID
		rig.frames(3)
		if rig.s.LeftDrawn > w {
			t.Errorf("section %dpx: centre pane laid out %dpx wide, leaving the inspector a negative width", w, rig.s.LeftDrawn)
		}
		for _, l := range rig.labels() {
			if l.bounds.Min.X > w {
				t.Errorf("section %dpx: %q is laid out at x=%d, past the right edge", w, l.text, l.bounds.Min.X)
				break
			}
		}
	}
}

func TestUILayout_SidebarHelpAndGuides(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecTLSOpen = true
	rig.s.HelpOpen = true
	if d := rig.sidebarFrames(2); d.Size.Y <= 0 {
		t.Fatal("the import guide produced no dimensions")
	}

	rig.s.HelpBtn.Click()
	rig.sidebarFrames(2)
	if rig.s.HelpOpen {
		t.Error("the help button must toggle the guide closed")
	}
	rig.s.HelpBtn.Click()
	rig.sidebarFrames(2)
	if !rig.s.HelpOpen {
		t.Error("the help button must toggle the guide open")
	}
}

func TestUILayout_SidebarWithCA(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	ca, err := GenerateCA()
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	rig.s.Proxy.SetCA(ca)
	rig.s.SecTLSOpen = true
	rig.s.CABanner = "CA generated"
	if d := rig.sidebarFrames(2); d.Size.Y <= 0 {
		t.Fatal("the TLS section with a CA produced no dimensions")
	}
}

func TestShortFingerprint(t *testing.T) {
	if got := shortFingerprint(""); got != "" {
		t.Errorf("empty: got %q", got)
	}
	short := "ab:cd:ef"
	if got := shortFingerprint(short); got != short {
		t.Errorf("short passthrough: got %q want %q", got, short)
	}

	bd := strings.Repeat("a", 17)
	if got := shortFingerprint(bd); got != bd {
		t.Errorf("len17 passthrough: got %q", got)
	}

	in := "0123456789abcdef00"
	got := shortFingerprint(in)
	if !strings.Contains(got, "…") {
		t.Errorf("expected ellipsis in %q", got)
	}
	if !strings.HasPrefix(got, in[:8]) || !strings.HasSuffix(got, in[len(in)-8:]) {
		t.Errorf("expected first 8 and last 8 chars in %q", got)
	}
}

func TestGenLabel(t *testing.T) {
	if genLabel(nil) != "Generate CA" {
		t.Errorf("nil CA should give Generate CA")
	}

	ca, err := GenerateCA()
	if err != nil {
		t.Skipf("GenerateCA failed: %v", err)
	}
	if genLabel(ca) != "Regenerate" {
		t.Errorf("non-nil CA should give Regenerate")
	}
}

func TestHumanSize(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{-1, "-"},
		{0, "0B"},
		{1023, "1023B"},
		{1024, "1.0K"},
		{1024 * 1024, "1.0M"},
		{1536, "1.5K"},
	}
	for _, c := range cases {
		if got := humanSize(c.n); got != c.want {
			t.Errorf("humanSize(%d) = %q want %q", c.n, got, c.want)
		}
	}
}

func TestHumanDuration(t *testing.T) {
	f := &Flow{}
	if got := humanDuration(f); got != "-" {
		t.Errorf("zero Started: got %q want -", got)
	}
	now := time.Now()
	f = &Flow{Started: now.Add(-500 * time.Microsecond), Ended: now}
	if got := humanDuration(f); !strings.HasSuffix(got, "µs") {
		t.Errorf("expected microseconds suffix, got %q", got)
	}
	f = &Flow{Started: now.Add(-50 * time.Millisecond), Ended: now}
	if got := humanDuration(f); !strings.HasSuffix(got, "ms") {
		t.Errorf("expected ms, got %q", got)
	}
	f = &Flow{Started: now.Add(-2 * time.Second), Ended: now}
	if got := humanDuration(f); !strings.HasSuffix(got, "s") {
		t.Errorf("expected s, got %q", got)
	}

	f = &Flow{Started: time.Now().Add(-10 * time.Millisecond)}
	if got := humanDuration(f); got == "-" {
		t.Errorf("live flow should compute, got %q", got)
	}
}

func TestMITMStatusLine(t *testing.T) {
	now := time.Now()
	f := &Flow{Status: "200 OK", ReqSize: 100, RespSize: 200, Started: now.Add(-20 * time.Millisecond), Ended: now}
	got := statusLine(f)
	if !strings.Contains(got, "200 OK") || !strings.Contains(got, "req") || !strings.Contains(got, "resp") {
		t.Errorf("status line missing components: %q", got)
	}

	f2 := &Flow{}
	got2 := statusLine(f2)
	if got2 != "-" {
		t.Errorf("expected just '-' for empty flow, got %q", got2)
	}

	f.BodyRulesSkipped = true
	if got := statusLine(f); !strings.Contains(got, "passed through") {
		t.Errorf("a body that skipped the rules must be called out: %q", got)
	}
}

func TestConsumeStartupFlags_NoAdmin(t *testing.T) {
	setupTestConfigDir(t)
	var st UIState
	st.Ensure()

	st.AutoStart = true
	st.AutoInstallCA = true
	st.AutoRemoveCA = true
	st.consumeStartupFlags()
	if st.AutoStart || st.AutoInstallCA || st.AutoRemoveCA {
		t.Errorf("startup flags should be consumed (reset to false) regardless of admin state")
	}
}

func TestUILayout_AllViewsRender(t *testing.T) {
	for _, view := range []string{ViewHistory, ViewIntercept, ViewWebSockets, "unknown"} {
		t.Run(view, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1400, 800))
			seedFlows(rig.s)
			rig.s.View = view
			if d := rig.frames(2); d.Size.X <= 0 || d.Size.Y <= 0 {
				t.Fatalf("view %q produced no dimensions", view)
			}
		})
	}
}

func TestUILayout_EmptyStoreRenders(t *testing.T) {
	for _, view := range []string{ViewHistory, ViewIntercept, ViewWebSockets} {
		t.Run(view, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1200, 700))
			rig.s.View = view
			if d := rig.frames(2); d.Size.Y <= 0 {
				t.Fatalf("empty view %q produced no dimensions", view)
			}
		})
	}
}

func TestUILayout_OverlaysRender(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*UIState)
	}{
		{"clear-confirm", func(s *UIState) { s.ClearConfirmOpen = true }},
		{"context-menu", func(s *UIState) {
			s.CtxOpen = true
			s.CtxFlowID = s.Store.Snapshot()[0].ID
			s.CtxPos.X, s.CtxPos.Y = 300, 200
		}},
		{"annotate", func(s *UIState) {
			s.AnnotateOpen = true
			s.AnnotateFlowID = s.Store.Snapshot()[0].ID
		}},
		{"help", func(s *UIState) { s.HelpOpen = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1300, 800))
			seedFlows(rig.s)
			rig.frames(1)
			tc.setup(rig.s)
			if d := rig.frames(2); d.Size.Y <= 0 {
				t.Fatalf("overlay %q produced no dimensions", tc.name)
			}
		})
	}
}

func TestUILayout_FilterEditorNarrowsRows(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	seedFlows(rig.s)
	rig.frames(2)

	all := len(rig.s.filteredFlows())
	rig.s.Filter.SetText("checkout")
	rig.frames(2)
	got := rig.s.filteredFlows()
	if len(got) != 1 || got[0].Path != "/checkout" {
		t.Fatalf("filter did not narrow to /checkout: %d rows", len(got))
	}

	rig.s.FilterClr.Click()
	rig.frames(2)
	if rig.s.Filter.Text() != "" {
		t.Errorf("clear button must empty the filter, got %q", rig.s.Filter.Text())
	}
	if len(rig.s.filteredFlows()) != all {
		t.Errorf("clearing the filter must restore all %d rows", all)
	}
}

func TestUILayout_HideNoiseSwitch(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	seedFlows(rig.s)
	rig.frames(2)

	before := len(rig.s.filteredFlows())
	rig.s.HideNoiseSw.Value = true
	after := len(rig.s.filteredFlows())
	if after >= before {
		t.Errorf("hiding noise must drop the .css row: %d -> %d", before, after)
	}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("layout broke with noise hidden")
	}
}

func TestUILayout_SortColumnButtons(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	seedFlows(rig.s)
	rig.frames(2)

	seen := map[string]bool{}
	for i := range rig.s.SortClicks {
		rig.s.SortClicks[i].Click()
		rig.frames(2)
		seen[rig.s.SortColumn] = true
	}
	if len(seen) < 3 {
		t.Errorf("clicking the header columns changed the sort column to only %v", seen)
	}

	rig.s.SortClicks[1].Click()
	rig.frames(2)
	if rig.s.SortColumn != histCols[1] || !rig.s.SortAsc {
		t.Fatalf("first click on a new column must select it ascending: %q asc=%v", rig.s.SortColumn, rig.s.SortAsc)
	}
	rig.s.SortClicks[1].Click()
	rig.frames(2)
	if rig.s.SortColumn != histCols[1] || rig.s.SortAsc {
		t.Errorf("re-clicking the active column must flip direction: %q asc=%v", rig.s.SortColumn, rig.s.SortAsc)
	}
}

func TestUILayout_RowClickSelects(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	seedFlows(rig.s)
	rig.frames(2)

	sel := map[uint64]bool{}
	for y := float32(80); y < 300; y += 2 {
		rig.press(200, y)
		rig.release(200, y)
		sel[rig.s.Selected] = true
	}
	delete(sel, 0)
	if len(sel) < 3 {
		t.Errorf("clicking history rows selected only %d distinct flows: %v", len(sel), sel)
	}
}

func TestUILayout_SplitDragMovesRatio(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	seedFlows(rig.s)
	rig.frames(2)

	before := rig.s.SplitRatio
	x := float32(rig.s.LeftDrawn) + 3
	rig.press(x, 400)
	rig.move(x-150, 400)
	rig.release(x-150, 400)
	if rig.s.SplitRatio >= before {
		t.Errorf("dragging the split left must shrink SplitRatio: %v -> %v", before, rig.s.SplitRatio)
	}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("layout broke after the split drag")
	}
}

func TestUILayout_WebSocketViewAndSelection(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	seedFlows(rig.s)
	rig.s.View = ViewWebSockets
	rig.frames(2)

	msgs := rig.s.Proxy.WS.Snapshot()
	if len(msgs) == 0 {
		t.Fatal("precondition: WS store must have frames")
	}
	for _, m := range msgs {
		rig.s.WSSelected = m.ID
		if d := rig.frames(1); d.Size.Y <= 0 {
			t.Fatalf("WS message %d produced no dimensions", m.ID)
		}
	}
	rig.s.WSSelected = 999999
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("stale WS selection broke the layout")
	}

	rig.s.Filter.SetText("frame")
	if got := rig.s.filteredWS(); len(got) != len(msgs) {
		t.Errorf("filter 'frame' matched %d of %d frames", len(got), len(msgs))
	}
	rig.s.Filter.SetText("no-such-payload")
	if got := rig.s.filteredWS(); len(got) != 0 {
		t.Errorf("non-matching filter returned %d frames", len(got))
	}
	rig.frames(2)
}

func TestUILayout_SidebarAccordionHeaders(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.sidebarFrames(2)

	toggles := []struct {
		name  string
		click func()
		flag  func() bool
	}{
		{"targets", func() { rig.s.SecTargetsHdr.Click() }, func() bool { return rig.s.SecTargetsOpen }},
		{"tls", func() { rig.s.SecTLSHdr.Click() }, func() bool { return rig.s.SecTLSOpen }},
		{"irules", func() { rig.s.SecIRulesHdr.Click() }, func() bool { return rig.s.SecIRulesOpen }},
		{"mr", func() { rig.s.SecMRHdr.Click() }, func() bool { return rig.s.SecMROpen }},
		{"scope", func() { rig.s.SecScopeHdr.Click() }, func() bool { return rig.s.SecScopeOpen }},
	}
	for _, tc := range toggles {
		before := tc.flag()
		tc.click()
		rig.sidebarFrames(2)
		if tc.flag() == before {
			t.Errorf("clicking the %s header did not toggle its section", tc.name)
		}
	}
}

func TestUILayout_SidebarPresets(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecMROpen = true
	rig.s.SecIRulesOpen = true
	rig.sidebarFrames(2)

	rig.s.MRPresetCSP.Click()
	rig.sidebarFrames(2)
	if len(rig.s.Proxy.MR.Snapshot()) == 0 {
		t.Error("the CSP preset must add at least one match&replace rule")
	}

	rig.s.IRulePresetImg.Click()
	rig.sidebarFrames(2)
	if _, conds := rig.s.Proxy.IRules.Snapshot(rig.s.IRulesActive); len(conds) == 0 {
		t.Error("the image preset must add at least one intercept condition")
	}
}

func TestUILayout_SidebarCycleSelectors(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecMROpen = true
	rig.s.SecScopeOpen = true
	rig.s.SecIRulesOpen = true
	rig.sidebarFrames(2)

	cases := []struct {
		name  string
		click func()
		get   func() int
	}{
		{"mr-type", func() { rig.s.MRTypeBtn.Click() }, func() int { return rig.s.MRTypeSel }},
		{"mr-area", func() { rig.s.MRAreaBtn.Click() }, func() int { return rig.s.MRAreaSel }},
		{"scope-kind", func() { rig.s.ScopeKindBtn.Click() }, func() int { return rig.s.ScopeKindSel }},
		{"scope-field", func() { rig.s.ScopeFieldBtn.Click() }, func() int { return rig.s.ScopeFieldSel }},
		{"irule-field", func() { rig.s.IRuleFieldBtn.Click() }, func() int { return rig.s.IRuleFieldSel }},
	}
	for _, tc := range cases {
		seen := map[int]bool{tc.get(): true}
		for i := 0; i < 12; i++ {
			tc.click()
			rig.sidebarFrames(1)
			seen[tc.get()] = true
		}
		if len(seen) < 2 {
			t.Errorf("%s selector never changed value", tc.name)
		}
		if tc.get() < 0 {
			t.Errorf("%s selector went negative: %d", tc.name, tc.get())
		}
	}
}

func TestUILayout_SidebarIRuleTabs(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecIRulesOpen = true
	rig.sidebarFrames(2)

	rig.s.IRulesRespTab.Click()
	rig.sidebarFrames(2)
	if rig.s.IRulesActive != HeldResponse {
		t.Errorf("IRulesActive = %q, want %q", rig.s.IRulesActive, HeldResponse)
	}
	rig.s.IRulesReqTab.Click()
	rig.sidebarFrames(2)
	if rig.s.IRulesActive != HeldRequest {
		t.Errorf("IRulesActive = %q, want %q", rig.s.IRulesActive, HeldRequest)
	}
}

func TestUILayout_NarrowViewport(t *testing.T) {
	for _, sz := range []image.Point{{X: 500, Y: 300}, {X: 800, Y: 400}, {X: 1920, Y: 1080}} {
		rig := newUIRig(t, sz)
		seedFlows(rig.s)
		rig.s.Selected = rig.s.Store.Snapshot()[0].ID
		for _, view := range []string{ViewHistory, ViewIntercept, ViewWebSockets} {
			rig.s.View = view
			if d := rig.frames(2); d.Size.X <= 0 {
				t.Errorf("size %v view %q produced no dimensions", sz, view)
			}
		}
	}
}

func TestUILayout_MRAddRejectsEmptyPattern(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecMROpen = true
	rig.sidebarFrames(2)

	for _, pat := range []string{"", "   "} {
		rig.s.MRPatInput.SetText(pat)
		rig.s.MRReplInput.SetText("injected")
		rig.s.MRAddBtn.Click()
		rig.sidebarFrames(2)
		if n := len(rig.s.Proxy.MR.Snapshot()); n != 0 {
			t.Fatalf("pattern %q added %d rule(s); a rule naming no header would be applied to every message", pat, n)
		}
	}

	rig.s.MRPatInput.SetText("  X-Trace  ")
	rig.s.MRAddBtn.Click()
	rig.sidebarFrames(2)
	rules := rig.s.Proxy.MR.Snapshot()
	if len(rules) != 1 {
		t.Fatalf("a non-empty pattern must still be accepted, len=%d", len(rules))
	}
	if rules[0].Pattern != "X-Trace" {
		t.Errorf("Pattern = %q, want the trimmed name", rules[0].Pattern)
	}
}

func TestAuditCA_StartupFlagsRunInOrder(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testAdmin.Store(true)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.sidebarFrames(1)
	rig.s.AutoInstallCA = true
	rig.s.AutoRemoveCA = true
	rig.s.consumeStartupFlags()
	waitCAIdle(t, rig)
	if got := strings.Join(trustCalls(), ","); got != "install,remove" {
		t.Errorf("trust operations = %q, want install then remove", got)
	}
}

func TestAuditCA_StartupFlagsNeedAdmin(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.sidebarFrames(1)
	rig.s.AutoInstallCA = true
	rig.s.AutoRemoveCA = true
	rig.s.consumeStartupFlags()
	waitCAIdle(t, rig)
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("without administrator rights the trust store was touched: %v", calls)
	}
}

func TestB7_RenderModeDoesNotLeakIntoRequestTab(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	rig.s.Selected = htmlFlow(rig)
	rig.s.ActTab = 1
	rig.s.RenderMode = 3
	rig.frames(3)
	rig.s.TabReq.Click()
	rig.frames(3)
	if _, ok := findLabelPrefix(rig.labels(), "Rendered HTML"); ok {
		t.Error("the Request tab still shows the rendered response")
	}
	if _, ok := findLabel(rig.labels(), "Accept"); !ok {
		t.Error("the Request tab does not show the request (its headers) after leaving Render")
	}
}
