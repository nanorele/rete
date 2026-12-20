package mitm

import (
	"errors"
	"os"
	"testing"
	"time"
)

func apiState(t *testing.T) *UIState {
	t.Helper()
	setupTestConfigDir(t)
	prev := IsAdminHook
	t.Cleanup(func() { IsAdminHook = prev })
	s := &UIState{}
	s.Ensure()
	t.Cleanup(func() { s.StopProxy() })
	return s
}

func TestAPIStartStopAndSave(t *testing.T) {
	s := apiState(t)
	IsAdminHook = func() bool { return false }
	if err := s.StartProxy("127.0.0.1:0"); !errors.Is(err, ErrNeedsAdmin) {
		t.Fatalf("non-admin start = %v", err)
	}
	IsAdminHook = func() bool { return true }
	if err := s.StartProxy("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if !s.Proxy.Running() || s.BindAddr.Text() != "127.0.0.1:0" {
		t.Fatalf("running=%v bind=%q", s.Proxy.Running(), s.BindAddr.Text())
	}
	if err := s.StartProxy(""); err != nil {
		t.Errorf("starting a running proxy is a no-op: %v", err)
	}
	if _, err := os.Stat(ConfigPath()); err != nil {
		t.Errorf("start saves the config: %v", err)
	}
	s.StopProxy()
	if s.Proxy.Running() || s.StatusBanner != "Proxy stopped" {
		t.Errorf("stop: running=%v banner=%q", s.Proxy.Running(), s.StatusBanner)
	}
	s.BindAddr.SetText("bad address")
	if err := s.StartProxy(""); err == nil {
		t.Error("an invalid address fails")
	}
}

func TestAPISwitches(t *testing.T) {
	s := apiState(t)
	if err := s.SetDecrypt(true); !errors.Is(err, ErrNoCA) {
		t.Fatalf("decrypt without CA = %v", err)
	}
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	s.Proxy.SetCA(ca)
	if err := s.SetDecrypt(true); err != nil || !s.Proxy.Intercepting() || !s.DecryptSwitch.Value {
		t.Fatalf("decrypt on: %v", err)
	}
	on, resp := true, true
	if err := s.SetManualIntercept(&on, &resp); err != nil || !s.Proxy.Manual.On() || !s.InterceptRespSw.Value || s.View != ViewIntercept {
		t.Fatalf("intercept on: %v view=%s", err, s.View)
	}
	if LoadConfig().InterceptResponses != true || LoadConfig().Decrypt != true {
		t.Error("switches are saved")
	}
	off := false
	_ = s.SetManualIntercept(&off, nil)
	if s.Proxy.Manual.On() || !s.Proxy.Manual.InterceptResponses() {
		t.Error("nil leaves responses unchanged")
	}
	if !s.SetView(ViewWebSockets) || s.SetView("nope") || s.View != ViewWebSockets {
		t.Error("SetView")
	}
}

func TestAPIFlowsHelpers(t *testing.T) {
	s := apiState(t)
	a := s.Store.Add(&Flow{Method: "GET", Host: "example.invalid", Path: "/a.png", URL: "https://example.invalid/a.png", StatusCode: 200, Ended: time.Now()})
	b := s.Store.Add(&Flow{Method: "POST", Host: "example.invalid", Path: "/api", URL: "https://example.invalid/api", StatusCode: 500, Src: SrcReverse, ReqBody: []byte("x"), Ended: time.Now()})
	all := s.Store.SnapshotMeta()
	if got := FilterFlows(all, "", true); len(got) != 1 || got[0].ID != b.ID {
		t.Errorf("hide noise = %v", got)
	}
	if got := FilterFlows(all, " STATUS:5 src:rev ", false); len(got) != 1 {
		t.Errorf("tokens = %v", got)
	}
	if got := FilterFlows(all, "a.png", false); len(got) != 1 || got[0].ID != a.ID {
		t.Errorf("text = %v", got)
	}
	if c := FlowCurl(b); c == "" || c[:12] != "curl -X POST" {
		t.Errorf("curl = %q", c)
	}
	if !s.SelectFlow(b.ID) || s.Selected != b.ID || s.SelectFlow(99) {
		t.Error("SelectFlow")
	}
	s.Proxy.WS.Add(&WSMessage{FlowID: b.ID, Payload: []byte("m")})
	s.ClearHistory()
	if s.Store.Len() != 0 || s.Proxy.WS.Len() != 0 || s.Selected != 0 {
		t.Error("ClearHistory")
	}
	if ValidHighlight("red") != nil || ValidHighlight("") != nil || !errors.Is(ValidHighlight("pink"), ErrBadHighlight) {
		t.Error("ValidHighlight")
	}
	if HighlightKeys()[0] != "" || len(ConditionFields()) == 0 || len(ScopeFields()) == 0 {
		t.Error("enum helpers")
	}
}
