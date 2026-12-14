package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rete/internal/browser/engine"
	"rete/internal/persist"
	"rete/pkg/debuglog"
	"rete/pkg/forward"
	"rete/pkg/urlbar"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "rete-profile-test-")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		_ = os.Setenv(name, dir)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestStateRoundTripAndSanitizing(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	if st := LoadState(); len(st.Profiles) != 0 || len(st.Tabs) != 0 {
		t.Fatalf("state without a file = %+v", st)
	}
	a := Profile{ID: "a", Name: "A", Color: "#112233", Engine: engine.Firefox,
		Proxy: forward.Proxy{Enabled: true, Scheme: forward.SchemeSOCKS5, Host: "h", Port: 1080, User: "u", Pass: "p"}}
	in := State{
		Profiles: []Profile{a, {ID: "a", Name: "duplicate"}, {Name: "no id"}, {ID: "b", Name: "B", Engine: engine.Edge}},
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

	p := New("Work", 12)
	if p.ID == "" || p.Color != Colors[12%len(Colors)] || p.Name != "Work" {
		t.Fatalf("profile = %+v", p)
	}
	if q := New("Other", 0); q.ID == p.ID {
		t.Fatalf("profile IDs collide")
	}
	dirs := map[string]bool{}
	for _, k := range engine.All {
		d := DataDir(p.ID, k)
		if dirs[d] {
			t.Fatalf("engines share the data directory %s", d)
		}
		dirs[d] = true
		if filepath.Dir(d) != DirOf(p.ID) {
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
	if err := RemoveData(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(DirOf(p.ID)); !os.IsNotExist(err) {
		t.Fatalf("profile directory survived removal")
	}
	if RemoveData("") == nil || ClearBrowsingData("") == nil {
		t.Fatalf("an empty profile id must be refused, not resolved to the profiles root")
	}
}

func TestProfilesAreIsolatedAndBlockAdsUnlessToldOtherwise(t *testing.T) {
	p := New("fresh", 0)
	if !p.Isolated() || !p.Blocker() {
		t.Fatalf("a new profile: isolated=%v blocker=%v", p.Isolated(), p.Blocker())
	}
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
	for _, k := range engine.All {
		if k.ExtensionsURL() == "" || urlbar.Normalize(k.ExtensionsURL()) != k.ExtensionsURL() {
			t.Errorf("%s: the extensions page %q would not be opened as it is", k, k.ExtensionsURL())
		}
	}
}

func TestProfileIDCannotLeaveTheProfilesFolder(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	root := filepath.Join(Dir(), "profiles")
	keep := filepath.Join(root, "keep", "requests.jsonl")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{keep, statePath()} {
		if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"..", ".", " .. ", ". .", "..."} {
		dir := filepath.Clean(DirOf(id))
		if filepath.Dir(dir) != root || dir == root {
			t.Errorf("ProfileDir(%q) = %s, which is not a folder inside %s", id, dir, root)
			continue
		}
		if journal := JournalPath(id); filepath.Dir(journal) != dir {
			t.Errorf("JournalPath(%q) = %s, outside %s", id, journal, dir)
		}
		if err := RemoveData(id); err != nil {
			t.Errorf("RemoveProfileData(%q): %v", id, err)
		}
		if err := ClearBrowsingData(id); err != nil {
			t.Errorf("ClearBrowsingData(%q): %v", id, err)
		}
		for _, file := range []string{keep, statePath()} {
			if _, err := os.Stat(file); err != nil {
				t.Fatalf("removing the data of profile %q deleted %s", id, file)
			}
		}
	}
}

func TestProfileDataIsRemovedOnceTheBrowserLetsGoOfIt(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	for name, remove := range map[string]func(string) error{"RemoveProfileData": RemoveData, "ClearBrowsingData": ClearBrowsingData} {
		id := "p-" + name
		dir := DataDir(id, engine.Chrome)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		cookies := filepath.Join(dir, "Cookies")
		if err := os.WriteFile(cookies, []byte("session=secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		held, err := os.Open(cookies)
		if err != nil {
			t.Fatal(err)
		}
		release := time.AfterFunc(300*time.Millisecond, func() { _ = held.Close() })
		err = remove(id)
		release.Stop()
		_ = held.Close()
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, statErr := os.Stat(cookies); statErr == nil {
			t.Errorf("%s left %s behind: a browser that was just stopped still holds its files for a moment", name, cookies)
		}
	}
}

func TestStateFileThatCannotBeReadIsKeptAside(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	kept := statePath() + ".corrupt"
	logPath := filepath.Join(t.TempDir(), debuglog.FileName)
	debuglog.Enable(logPath)
	t.Cleanup(debuglog.Disable)

	if st := LoadState(); len(st.Profiles) != 0 {
		t.Fatalf("state without a file = %+v", st)
	}
	if _, err := os.Stat(kept); err == nil {
		t.Fatalf("a missing state file left %s behind", kept)
	}
	if log, _ := os.ReadFile(logPath); len(log) != 0 {
		t.Fatalf("a missing state file is reported in the diagnostic log: %q", log)
	}

	first := []byte(`{"profiles":[{"id":"a","name":"Work","engine":"chrome"},{"id":"b","name":"Bank"`)
	if err := os.WriteFile(statePath(), first, 0o600); err != nil {
		t.Fatal(err)
	}
	if st := LoadState(); len(st.Profiles) != 0 || len(st.Tabs) != 0 {
		t.Fatalf("a broken state file produced %+v", st)
	}
	if got, err := os.ReadFile(kept); err != nil || string(got) != string(first) {
		t.Fatalf("the unreadable state file was not kept as %s (%v): the next save replaces it with a fresh profile and the person's profiles are gone", filepath.Base(kept), err)
	}
	if _, err := os.Stat(statePath()); err == nil {
		t.Errorf("the unreadable file is still in place as well")
	}
	if log, _ := os.ReadFile(logPath); !strings.Contains(string(log), filepath.Base(kept)) {
		t.Errorf("the diagnostic log does not say where the file went: %q", log)
	}

	if err := SaveState(State{Profiles: []Profile{{ID: "new", Name: "Default", Engine: engine.Chrome}}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(kept); string(got) != string(first) {
		t.Fatalf("saving a fresh state touched the copy that was kept aside")
	}
	if st := LoadState(); len(st.Profiles) != 1 || st.Profiles[0].ID != "new" {
		t.Fatalf("state after a fresh save = %+v", st)
	}

	second := []byte("second{")
	if err := os.WriteFile(statePath(), second, 0o600); err != nil {
		t.Fatal(err)
	}
	LoadState()
	if got, _ := os.ReadFile(kept); string(got) != string(second) {
		t.Fatalf("the copy kept aside is %q, want the latest unreadable file", got)
	}
}
