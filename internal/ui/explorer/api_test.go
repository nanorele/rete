package explorer

import (
	"errors"
	"testing"

	"rete/internal/browser"
	"rete/internal/browser/embed"
	"rete/internal/browser/profile"
	"rete/pkg/har"
)

func apiRig(t *testing.T) *Section {
	t.Helper()
	fakeSessions(t)
	openTabPage = func(*Section, *runtime, profile.Profile, embed.Host, int64, string, bool) (*browser.Session, *browser.Page, error) {
		return nil, nil, errors.New("stub: no browser in tests")
	}
	rg := newRig(t)
	s := rg.s
	if s.Loaded() {
		t.Fatal("not loaded before Ensure")
	}
	if _, err := s.ProfileByRef(""); !errors.Is(err, ErrNotLoaded) {
		t.Fatalf("ProfileByRef before load = %v", err)
	}
	if _, err := s.Open("x", "", true); !errors.Is(err, ErrNotLoaded) {
		t.Fatalf("Open before load = %v", err)
	}
	for _, err := range []error{s.Navigate(0, "a"), s.TabAction(0, "close"), s.SetRecording("x", true), s.ClearRequests("x")} {
		if !errors.Is(err, ErrNotLoaded) {
			t.Fatalf("before load = %v", err)
		}
	}
	s.Ensure(rg.host)
	return s
}

func TestAPIProfilesAndTabs(t *testing.T) {
	s := apiRig(t)
	id, err := s.ProfileByRef("")
	if err != nil || id != s.Profiles[0].Data.ID {
		t.Fatalf("default profile = %q %v", id, err)
	}
	if got, err := s.ProfileByRef("DEFAULT"); err != nil || got != id {
		t.Errorf("by name = %q %v", got, err)
	}
	if _, err := s.ProfileByRef("missing"); !errors.Is(err, ErrNoProfile) {
		t.Errorf("missing = %v", err)
	}
	if _, err := s.Open("missing", "", true); !errors.Is(err, ErrNoProfile) {
		t.Errorf("open missing profile = %v", err)
	}
	i, err := s.Open(id, "example.invalid/a", true)
	if err != nil || i != 0 || s.Tabs[0].URL != "https://example.invalid/a" || !s.Tabs[0].typed {
		t.Fatalf("open = %d %v %+v", i, err, s.Tabs)
	}
	j, _ := s.Open(id, "", true)
	if j != 1 || s.Active != 1 {
		t.Fatalf("blank tab = %d active=%d", j, s.Active)
	}
	if k, err := s.Open(id, "https://example.invalid/b", false); err != nil || k != 1 || s.Tabs[1].URL != "https://example.invalid/b" {
		t.Errorf("reuse active tab = %d %v %q", k, err, s.Tabs[1].URL)
	}
	infos := s.TabInfos()
	if len(infos) != 2 || !infos[1].Active || infos[0].Open || infos[0].ProfileID != id {
		t.Errorf("tab infos = %+v", infos)
	}
	profs := s.ProfileInfos()
	if len(profs) != 1 || profs[0].Tabs != 2 || !profs[0].Selected || profs[0].Engine == "" {
		t.Errorf("profiles = %+v", profs)
	}
	if err := s.Navigate(5, "x"); !errors.Is(err, ErrTabRange) {
		t.Errorf("navigate range = %v", err)
	}
	if err := s.Navigate(0, "https://example.invalid/c"); err != nil || s.Active != 0 || s.Tabs[0].URL != "https://example.invalid/c" {
		t.Errorf("navigate = %v active=%d url=%q", err, s.Active, s.Tabs[0].URL)
	}
	for _, a := range []string{"back", "forward", "stop"} {
		if err := s.TabAction(0, a); !errors.Is(err, ErrNotLive) {
			t.Errorf("%s on a closed page = %v", a, err)
		}
	}
	if err := s.TabAction(0, "jump"); !errors.Is(err, ErrUnknownAction) {
		t.Errorf("unknown action = %v", err)
	}
	if err := s.TabAction(9, "close"); !errors.Is(err, ErrTabRange) {
		t.Errorf("action range = %v", err)
	}
	if err := s.TabAction(1, "activate"); err != nil || s.Active != 1 {
		t.Errorf("activate = %v", err)
	}
	if err := s.TabAction(1, "reload"); err != nil {
		t.Errorf("reload = %v", err)
	}
	if err := s.TabAction(0, "close"); err != nil || len(s.Tabs) != 1 {
		t.Errorf("close = %v tabs=%d", err, len(s.Tabs))
	}
	s.SetNetOpen(true)
	if !s.NetOpen {
		t.Error("SetNetOpen")
	}
}

func TestAPIRequests(t *testing.T) {
	s := apiRig(t)
	id, _ := s.ProfileByRef("")
	if _, err := s.Requests("missing"); !errors.Is(err, ErrNoProfile) {
		t.Errorf("missing = %v", err)
	}
	rt := s.runtime(id)
	rt.log.Add(har.Entry{Request: har.Request{Method: "GET", URL: "https://example.invalid/x"}})
	doc, err := s.Requests(id)
	if err != nil || len(doc.Entries) != 1 {
		t.Fatalf("requests = %v %v", doc, err)
	}
	if err := s.SetRecording(id, false); err != nil || rt.log.Recording() {
		t.Errorf("recording off = %v", err)
	}
	if p := s.ProfileInfos()[0]; p.Recording || p.Requests != 1 {
		t.Errorf("profile info = %+v", p)
	}
	if err := s.ClearRequests(id); err != nil || rt.log.Len() != 0 {
		t.Errorf("clear = %v", err)
	}
}
