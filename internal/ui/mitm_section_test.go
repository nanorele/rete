package ui

import (
	"image"
	"strconv"
	"testing"
	"time"

	"rete/internal/ui/mitm"
	"rete/pkg/elevate"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
)

func TestMITMAllViewsSmoke(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.SidebarSection = "mitm"
	st := &ui.MITM
	st.Ensure()

	f1 := st.Store.Add(&mitm.Flow{Kind: mitm.FlowHTTP, Src: mitm.SrcForward, Method: "GET",
		Host: "example.com", Port: "443", Path: "/a?x=1", URL: "https://example.com/a?x=1",
		StatusCode: 200, Status: "200 OK", Started: time.Now(),
		ReqHeaders:  [][2]string{{"Host", "example.com"}, {"Cookie", "sid=1"}},
		RespHeaders: [][2]string{{"Content-Type", "text/html"}, {"Set-Cookie", "a=b"}},
		ReqBody:     []byte("k=v"), RespBody: []byte("<html>hi</html>")})
	st.Store.Add(&mitm.Flow{Kind: mitm.FlowHTTP, Src: mitm.SrcReverse, TargetDomain: "rev.example.com",
		Method: "POST", Host: "rev.example.com", Path: "/", StatusCode: 500, Started: time.Now()})
	st.Store.Add(&mitm.Flow{Kind: mitm.FlowTunnel, Method: "CONNECT", Host: "tls.example.com", Port: "443", Started: time.Now()})
	st.Selected = f1.ID
	st.Store.SetAnnotation(f1.ID, "red", "note")

	st.Proxy.Targets.Add(&mitm.Target{Domain: "shop.example.com"})
	st.Proxy.MR.Add(mitm.MatchReplaceRule{Enabled: true, Type: mitm.MRResponse, Area: mitm.MRHeader, Pattern: "X-Frame-Options"})
	st.Proxy.ScopeR.Add(mitm.ScopeRule{Enabled: true, Kind: mitm.ScopeInclude, Field: "host", Pattern: "example"})
	st.Proxy.IRules.Add(mitm.HeldRequest, mitm.InterceptCond{Enabled: true, Field: mitm.CondMethod, Value: "GET"})
	st.Proxy.WS.Add(&mitm.WSMessage{FlowID: f1.ID, URL: "wss://x/y", ToServer: true, Opcode: 0x1, Payload: []byte("ping")})

	gtx := func() layout.Context {
		return layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)), Now: time.Now()}
	}

	st.SecTargetsOpen, st.SecTLSOpen, st.SecIRulesOpen, st.SecMROpen, st.SecScopeOpen = true, true, true, true, true
	st.HelpOpen = true
	ui.layoutMITMSidebar(gtx())

	for _, view := range []string{mitm.ViewHistory, mitm.ViewIntercept, mitm.ViewWebSockets} {
		st.View = view
		for _, tab := range []int{0, 1} {
			st.ActTab = tab
			for _, rm := range []int{0, 1, 2, 3} {
				st.RenderMode = rm
				for _, sec := range []int{0, 1, 2, 3} {
					st.SecTab = sec
					ui.layoutMITMSection(gtx())
				}
			}
		}
	}

	st.CtxOpen = true
	st.CtxFlowID = f1.ID
	ui.layoutMITMSection(gtx())
	st.CtxOpen = false
	st.AnnotateOpen = true
	st.AnnotateFlowID = f1.ID
	ui.layoutMITMSection(gtx())
	st.AnnotateOpen = false
	st.ClearConfirmOpen = true
	ui.layoutMITMSection(gtx())
	st.ClearConfirmOpen = false

	st.InspectorCollapsed = true
	ui.layoutMITMSection(gtx())
}

type elevationRig struct {
	ui     *AppUI
	events []string
	args   []string
	result error
}

func newElevationRig(t *testing.T) *elevationRig {
	t.Helper()
	rig := &elevationRig{ui: newUIRig(t, image.Pt(1200, 800)).ui}
	can, relaunch, stop, exit := canRelaunchElevated, relaunchElevated, stopExplorerBrowsers, exitProcess
	t.Cleanup(func() {
		canRelaunchElevated, relaunchElevated, stopExplorerBrowsers, exitProcess = can, relaunch, stop, exit
	})
	canRelaunchElevated = func() bool { return true }
	relaunchElevated = func(args []string) error {
		rig.events = append(rig.events, "relaunch")
		rig.args = args
		return rig.result
	}
	stopExplorerBrowsers = func(*AppUI) { rig.events = append(rig.events, "stop browsers") }
	exitProcess = func(code int) { rig.events = append(rig.events, "exit "+strconv.Itoa(code)) }
	return rig
}

func TestElevationStopsExplorerBrowsersBeforeRelaunching(t *testing.T) {
	rig := newElevationRig(t)
	var banner string
	rig.ui.elevateAndRelaunch(&banner, "--mitm-start")

	if len(rig.events) < 2 || rig.events[0] != "stop browsers" || rig.events[1] != "relaunch" {
		t.Fatalf("order = %v: the elevated copy is started while the browsers of this one still hold their profiles", rig.events)
	}
	if last := rig.events[len(rig.events)-1]; last != "exit 0" {
		t.Errorf("order = %v: the old process must exit once the elevated copy runs", rig.events)
	}
	if banner != "" {
		t.Errorf("banner = %q after a successful relaunch", banner)
	}
	if len(rig.args) == 0 || rig.args[len(rig.args)-1] != "--mitm-start" {
		t.Errorf("relaunch args = %v, want the startup flag passed on", rig.args)
	}
}

func TestDeniedElevationKeepsTheAppRunning(t *testing.T) {
	rig := newElevationRig(t)
	rig.result = elevate.ErrDenied
	var banner string
	rig.ui.elevateAndRelaunch(&banner, "--mitm-start")

	for _, e := range rig.events {
		if e == "exit 0" {
			t.Fatalf("order = %v: a refused elevation must not close the app", rig.events)
		}
	}
	if banner != "Elevation denied" {
		t.Errorf("banner = %q", banner)
	}
	if rig.ui.rootCtx.Err() != nil {
		t.Error("a refused elevation cancelled the app context")
	}
}

func TestElevationWithoutUACOnlyShowsABanner(t *testing.T) {
	rig := newElevationRig(t)
	canRelaunchElevated = func() bool { return false }
	var banner string
	rig.ui.elevateAndRelaunch(&banner, "--mitm-start")
	if len(rig.events) != 0 || banner == "" {
		t.Errorf("events = %v banner = %q: nothing may be stopped or started when elevation is unavailable", rig.events, banner)
	}
}
