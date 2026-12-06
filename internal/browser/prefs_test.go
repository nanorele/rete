package browser

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"rete/internal/persist"
)

func readPrefs(t *testing.T, dir string) prefTree {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "Default", "Preferences"))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("the preference file is not valid JSON: %v", err)
	}
	return out
}

func TestChromiumPrefsFollowIsolationAndKeepEverythingElse(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	dir := t.TempDir()
	path := filepath.Join(dir, "Default", "Preferences")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// What the browser and the person put there, with a number too large for
	// a float and a permission the person set themselves.
	own := `{"profile":{"name":"Mine","created_by_version":"158.0","default_content_setting_values":{"javascript":1,"popups":1}},"big":13441024889629783123,"translate":{"enabled":true,"recent_target":"de"}}`
	if err := os.WriteFile(path, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	p := Profile{ID: "p1", Engine: EngineChrome}
	if err := writeChromiumPrefs(dir, p); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "13441024889629783123") {
		t.Errorf("a large number in the file was mangled")
	}
	prefs := readPrefs(t, dir)
	if prefs.get("profile.name") != "Mine" || prefs.get("translate.recent_target") != "de" {
		t.Errorf("settings that are not ours were lost: %v", prefs)
	}
	if prefs.get("translate.enabled") != false {
		t.Errorf("the translation prompt is still on")
	}
	for _, name := range []string{"geolocation", "media_stream_camera", "usb_guard", "file_system_write_guard", "local_network_access"} {
		if got := prefs.get(contentSettings + "." + name); got != float64(blocked) {
			t.Errorf("%s = %v in an isolated profile, want it blocked", name, got)
		}
	}
	if prefs.get(contentSettings+".popups") != float64(1) {
		t.Errorf("a permission the person set was changed")
	}
	if got := prefs.get("download.default_directory"); got != DownloadDir("p1") {
		t.Errorf("downloads go to %v, want the profile's own folder", got)
	}
	if got := prefs.get("webrtc.ip_handling_policy"); got != "default_public_interface_only" {
		t.Errorf("webrtc policy = %v for an isolated profile without a proxy", got)
	}
	if prefs.get("edge_quick_search.show_mini_menu") != nil {
		t.Errorf("Edge settings were written for Chrome")
	}

	// Lifting the isolation takes back what it set, and nothing else.
	p.Open = true
	p.Proxy = Proxy{Enabled: true, Host: "proxy.test", Port: 8080}
	if err := writeChromiumPrefs(dir, p); err != nil {
		t.Fatal(err)
	}
	prefs = readPrefs(t, dir)
	if got := prefs.get(contentSettings + ".geolocation"); got != nil {
		t.Errorf("geolocation = %v after isolation was lifted, want the browser's default", got)
	}
	if prefs.get(contentSettings+".popups") != float64(1) || prefs.get(contentSettings+".javascript") != float64(1) {
		t.Errorf("the person's permissions were removed with the isolation")
	}
	if prefs.get("download.default_directory") != nil {
		t.Errorf("downloads still go to the profile's folder")
	}
	if got := prefs.get("webrtc.ip_handling_policy"); got != "disable_non_proxied_udp" {
		t.Errorf("webrtc policy = %v behind a proxy: calls would go around it", got)
	}

	// A profile that never was isolated keeps what the person blocked.
	fresh := t.TempDir()
	fpath := filepath.Join(fresh, "Default", "Preferences")
	_ = os.MkdirAll(filepath.Dir(fpath), 0o755)
	_ = os.WriteFile(fpath, []byte(`{"profile":{"default_content_setting_values":{"geolocation":2}}}`), 0o600)
	if err := writeChromiumPrefs(fresh, Profile{ID: "p2", Engine: EngineEdge, Open: true}); err != nil {
		t.Fatal(err)
	}
	prefs = readPrefs(t, fresh)
	if prefs.get(contentSettings+".geolocation") != float64(blocked) {
		t.Errorf("a block the person set was lifted")
	}
	if prefs.get("edge_quick_search.show_mini_menu") != false || prefs.get("browser.show_tab_preview") != false {
		t.Errorf("Edge's own prompts are still on")
	}
}

func TestChromiumPrefsSurviveABrokenFile(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	dir := t.TempDir()
	path := filepath.Join(dir, "Default", "Preferences")
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(`{"profile": {"name"`), 0o600)
	if err := writeChromiumPrefs(dir, Profile{ID: "p", Engine: EngineChrome}); err != nil {
		t.Fatal(err)
	}
	if readPrefs(t, dir).get("translate.enabled") != false {
		t.Errorf("settings were not written over a broken file")
	}
}

func TestFirefoxGuardsSpellOutBothStates(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	value := func(p Profile, isolated bool, name string) any {
		for _, pref := range firefoxGuards(p, isolated) {
			if pref.name == name {
				return pref.value
			}
		}
		return nil
	}
	p := Profile{ID: "p"}
	// A setting written once stays in the browser's own file: every one
	// that isolation changes must be written back when it is lifted.
	on, off := map[string]any{}, map[string]any{}
	for _, pref := range firefoxGuards(p, true) {
		on[pref.name] = pref.value
	}
	for _, pref := range firefoxGuards(p, false) {
		off[pref.name] = pref.value
	}
	for name, v := range on {
		if name == "browser.download.dir" || name == "browser.download.useDownloadDir" {
			continue
		}
		if _, ok := off[name]; !ok {
			t.Errorf("%s = %v is set by isolation and never taken back", name, v)
		}
	}
	if value(p, true, "permissions.default.camera") != blocked || value(p, false, "permissions.default.camera") != 0 {
		t.Errorf("the camera does not follow isolation")
	}
	if value(p, true, "network.proxy.allow_hijacking_localhost") != true {
		t.Errorf("requests for this computer bypass the forwarder of an isolated profile")
	}
	if value(p, true, "browser.download.dir") != DownloadDir("p") || value(p, true, "browser.download.folderList") != 2 {
		t.Errorf("downloads of an isolated profile do not go to its own folder")
	}
	if value(p, false, "browser.download.folderList") != 1 {
		t.Errorf("downloads stay in the profile's folder after isolation is lifted")
	}
	behind := Profile{ID: "p", Proxy: Proxy{Enabled: true, Host: "proxy.test", Port: 1080}}
	if value(behind, false, "media.peerconnection.ice.proxy_only") != true || value(p, false, "media.peerconnection.ice.proxy_only") != false {
		t.Errorf("calls between browsers do not follow the proxy")
	}
}

func TestBlockerIsFetchedOnceAndFollowsTheProfile(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	pkg := append([]byte("PK\x03\x04"), make([]byte, 80<<10)...)
	var served atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		served.Add(1)
		_, _ = w.Write(pkg)
	}))
	defer srv.Close()
	old := blockerSource
	blockerSource = srv.URL + "/latest.xpi"
	t.Cleanup(func() { blockerSource = old })

	installed := func(s *Session) bool {
		st, err := os.Stat(filepath.Join(s.dir, "extensions", blockerID+".xpi"))
		return err == nil && st.Size() == int64(len(pkg))
	}
	first := newTestSession(t, nil)
	seedBlocker(first)
	if !installed(first) {
		t.Fatalf("the blocker was not put into the profile")
	}
	second := newTestSession(t, nil)
	seedBlocker(second)
	seedBlocker(second)
	if !installed(second) {
		t.Fatalf("the blocker was not put into a second profile")
	}
	if n := served.Load(); n != 1 {
		t.Errorf("the package was downloaded %d times, want once for all profiles", n)
	}
	second.Profile.NoBlocker = true
	seedBlocker(second)
	if installed(second) {
		t.Errorf("the blocker stays in a profile that was told to do without")
	}

	// Something that is not a package is never installed.
	persist.SetConfigOverride(t.TempDir())
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>sign in to continue</html>"))
	}))
	defer srv2.Close()
	blockerSource = srv2.URL
	third := newTestSession(t, nil)
	seedBlocker(third)
	if _, err := os.Stat(filepath.Join(third.dir, "extensions", blockerID+".xpi")); err == nil {
		t.Errorf("a page was installed as an extension")
	}
}
