package browser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"rete/internal/persist"
)

func TestParseProxyURL(t *testing.T) {
	cases := []struct {
		in   string
		want Proxy
		bad  bool
	}{
		{in: "proxy.example:8080", want: Proxy{Enabled: true, Scheme: ProxyHTTP, Host: "proxy.example", Port: 8080}},
		{in: " http://proxy.example:3128 ", want: Proxy{Enabled: true, Scheme: ProxyHTTP, Host: "proxy.example", Port: 3128}},
		{in: "https://u:p%40ss@proxy.example:443", want: Proxy{Enabled: true, Scheme: ProxyHTTPS, Host: "proxy.example", Port: 443, User: "u", Pass: "p@ss"}},
		{in: "socks5://10.0.0.1:1080", want: Proxy{Enabled: true, Scheme: ProxySOCKS5, Host: "10.0.0.1", Port: 1080}},
		{in: "socks5h://user@[::1]:9050", want: Proxy{Enabled: true, Scheme: ProxySOCKS5, Host: "::1", Port: 9050, User: "user"}},
		{in: "1.2.3.4:8000:login:secret", want: Proxy{Enabled: true, Scheme: ProxyHTTP, Host: "1.2.3.4", Port: 8000, User: "login", Pass: "secret"}},
		{in: "login:secret@1.2.3.4:8000", want: Proxy{Enabled: true, Scheme: ProxyHTTP, Host: "1.2.3.4", Port: 8000, User: "login", Pass: "secret"}},
		{in: "", bad: true},
		{in: "proxy.example", bad: true},
		{in: "proxy.example:0", bad: true},
		{in: "proxy.example:70000", bad: true},
		{in: "http://:8080", bad: true},
	}
	for _, c := range cases {
		got, err := ParseProxyURL(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("ParseProxyURL(%q) = %+v, want an error", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("ParseProxyURL(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
	}
}

func TestProxyActiveAndString(t *testing.T) {
	p := Proxy{Enabled: true, Scheme: "SOCKS5", Host: " host ", Port: 1080, User: "u", Pass: "secret"}
	if !p.Active() {
		t.Fatal("configured proxy is not active")
	}
	if got := p.String(); got != "socks5://host:1080" {
		t.Errorf("String() = %q: it must show the route without credentials", got)
	}
	if n := p.Normalized(); n.Scheme != ProxySOCKS5 || n.Host != "host" {
		t.Errorf("Normalized() = %+v", n)
	}
	for _, off := range []Proxy{{}, {Enabled: true, Host: "h"}, {Enabled: true, Port: 80}, {Host: "h", Port: 80}, {Enabled: true, Host: "h", Port: 70000}} {
		if off.Active() || off.String() != "direct" {
			t.Errorf("%+v should be direct", off)
		}
	}
	if (Proxy{}).Normalized() != (Proxy{Scheme: ProxyHTTP}) {
		t.Errorf("an empty proxy should normalize to plain http")
	}
}

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"":                           BlankURL,
		"  ":                         BlankURL,
		"example.com":                "https://example.com",
		"example.com/path?q=1":       "https://example.com/path?q=1",
		"sub.example.com:8443/x":     "https://sub.example.com:8443/x",
		"localhost:3000":             "http://localhost:3000",
		"app.localhost/admin":        "http://app.localhost/admin",
		"127.0.0.1:8080/health":      "http://127.0.0.1:8080/health",
		"[::1]:9000":                 "http://[::1]:9000",
		"http://example.com":         "http://example.com",
		"https://example.com/a b":    "https://example.com/a b",
		"about:blank":                "about:blank",
		"view-source:https://a.test": "view-source:https://a.test",
		"file:///C:/index.html":      "file:///C:/index.html",
		"how to parse har files":     "https://www.google.com/search?q=how+to+parse+har+files",
		"golang":                     "https://www.google.com/search?q=golang",
		"what is 1.5":                "https://www.google.com/search?q=what+is+1.5",
		"end.":                       "https://www.google.com/search?q=end.",
	}
	for in, want := range cases {
		if got := NormalizeURL(in); got != want {
			t.Errorf("NormalizeURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsBlank(t *testing.T) {
	for _, u := range []string{"", BlankURL} {
		if !IsBlank(u) {
			t.Errorf("IsBlank(%q) = false", u)
		}
	}
	for _, u := range []string{"https://example.com/", "data:text/html,", "about:config"} {
		if IsBlank(u) {
			t.Errorf("IsBlank(%q) = true", u)
		}
	}
}

func TestStateRoundTripAndSanitizing(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	if st := LoadState(); len(st.Profiles) != 0 || len(st.Tabs) != 0 {
		t.Fatalf("state without a file = %+v", st)
	}
	a := Profile{ID: "a", Name: "A", Color: "#112233", Engine: EngineFirefox,
		Proxy: Proxy{Enabled: true, Scheme: ProxySOCKS5, Host: "h", Port: 1080, User: "u", Pass: "p"}}
	in := State{
		Profiles: []Profile{a, {ID: "a", Name: "duplicate"}, {Name: "no id"}, {ID: "b", Name: "B", Engine: EngineEdge}},
		Tabs: []TabState{
			{ProfileID: "a", URL: "https://example.com/", Title: "Example"},
			{ProfileID: "gone", URL: "https://orphan.example/"},
			{ProfileID: "b", URL: "about:blank"},
		},
		ActiveTab:  7,
		SelectedID: "b",
		NetOpen:    true,
		NetRatio:   0.42,
	}
	if err := SaveState(in); err != nil {
		t.Fatal(err)
	}
	got := LoadState()
	if len(got.Profiles) != 2 || got.Profiles[0] != a || got.Profiles[1].ID != "b" {
		t.Fatalf("profiles = %+v", got.Profiles)
	}
	if len(got.Tabs) != 2 || got.Tabs[0].Title != "Example" || got.Tabs[1].ProfileID != "b" {
		t.Fatalf("tabs = %+v: a tab of a missing profile must be dropped", got.Tabs)
	}
	if got.ActiveTab != 0 || got.SelectedID != "b" || !got.NetOpen || got.NetRatio != 0.42 {
		t.Fatalf("state = %+v", got)
	}

	if err := os.WriteFile(statePath(), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := LoadState(); len(st.Profiles) != 0 {
		t.Fatalf("a broken state file produced %+v", st)
	}
}

func TestProfileDataDirectories(t *testing.T) {
	root := t.TempDir()
	persist.SetConfigOverride(root)
	t.Cleanup(func() { persist.SetConfigOverride("") })

	p := NewProfile("Work", 12)
	if p.ID == "" || p.Color != ProfileColors[12%len(ProfileColors)] || p.Name != "Work" {
		t.Fatalf("profile = %+v", p)
	}
	if q := NewProfile("Other", 0); q.ID == p.ID {
		t.Fatalf("profile IDs collide")
	}
	dirs := map[string]bool{}
	for _, k := range AllEngines {
		d := DataDir(p.ID, k)
		if dirs[d] {
			t.Fatalf("engines share the data directory %s", d)
		}
		dirs[d] = true
		if filepath.Dir(d) != ProfileDir(p.ID) {
			t.Fatalf("%s is outside the profile directory", d)
		}
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "cookies"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	journal := JournalPath(p.ID)
	if err := os.WriteFile(journal, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ClearBrowsingData(p.ID); err != nil {
		t.Fatal(err)
	}
	for d := range dirs {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Fatalf("%s survived ClearBrowsingData", d)
		}
	}
	if _, err := os.Stat(journal); err != nil {
		t.Fatalf("clearing browsing data must keep the request journal: %v", err)
	}
	if err := RemoveProfileData(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ProfileDir(p.ID)); !os.IsNotExist(err) {
		t.Fatalf("profile directory survived removal")
	}
	if RemoveProfileData("") == nil || ClearBrowsingData("") == nil {
		t.Fatalf("an empty profile id must be refused, not resolved to the profiles root")
	}
}

func TestEngineHelpers(t *testing.T) {
	if !EngineChrome.Chromium() || !EngineEdge.Chromium() || EngineFirefox.Chromium() {
		t.Fatal("Chromium() is wrong")
	}
	for _, k := range AllEngines {
		if k.Label() == "" || k.Label() == string(k) {
			t.Errorf("engine %q has no label", k)
		}
	}
	old := detectHook
	t.Cleanup(func() { detectHook = old })
	detectHook = func() []Engine { return []Engine{{Kind: EngineFirefox, Path: "/usr/bin/firefox"}} }
	if e, ok := Find(EngineFirefox); !ok || e.Path != "/usr/bin/firefox" {
		t.Fatalf("Find = %+v, %v", e, ok)
	}
	if _, ok := Find(EngineChrome); ok {
		t.Fatal("found an engine that is not installed")
	}
	if DefaultEngine() != EngineFirefox {
		t.Fatalf("default engine = %s", DefaultEngine())
	}
	detectHook = func() []Engine { return nil }
	if DefaultEngine() != EngineChrome {
		t.Fatalf("default engine without any browser = %s", DefaultEngine())
	}
}

func TestProfilesAreIsolatedAndBlockAdsUnlessToldOtherwise(t *testing.T) {
	p := NewProfile("fresh", 0)
	if !p.Isolated() || !p.Blocker() {
		t.Fatalf("a new profile: isolated=%v blocker=%v", p.Isolated(), p.Blocker())
	}
	// A profile saved before the settings existed gets the same.
	var old Profile
	if err := json.Unmarshal([]byte(`{"id":"a","name":"Old","engine":"firefox","proxy":{}}`), &old); err != nil {
		t.Fatal(err)
	}
	if !old.Isolated() || !old.Blocker() {
		t.Errorf("a profile from an older version: isolated=%v blocker=%v", old.Isolated(), old.Blocker())
	}
	p.Open, p.NoBlocker = true, true
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var back Profile
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.Isolated() || back.Blocker() {
		t.Errorf("the choices did not survive saving: %s", data)
	}
	for _, k := range AllEngines {
		if k.ExtensionsURL() == "" || NormalizeURL(k.ExtensionsURL()) != k.ExtensionsURL() {
			t.Errorf("%s: the extensions page %q would not be opened as it is", k, k.ExtensionsURL())
		}
	}
}
