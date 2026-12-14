package prefs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rete/internal/browser/engine"
	"rete/internal/browser/profile"
	"rete/internal/persist"
	"rete/pkg/forward"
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
	own := `{"profile":{"name":"Mine","created_by_version":"158.0","default_content_setting_values":{"javascript":1,"popups":1}},"big":13441024889629783123,"translate":{"enabled":true,"recent_target":"de"}}`
	if err := os.WriteFile(path, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	p := profile.Profile{ID: "p1", Engine: engine.Chrome}
	if err := WriteChromium(dir, p); err != nil {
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
	if got := prefs.get("download.default_directory"); got != profile.DownloadDir("p1") {
		t.Errorf("downloads go to %v, want the profile's own folder", got)
	}
	if got := prefs.get("webrtc.ip_handling_policy"); got != "default_public_interface_only" {
		t.Errorf("webrtc policy = %v for an isolated profile without a proxy", got)
	}
	if prefs.get("edge_quick_search.show_mini_menu") != nil {
		t.Errorf("Edge settings were written for Chrome")
	}

	p.Open = true
	p.Proxy = forward.Proxy{Enabled: true, Host: "proxy.test", Port: 8080}
	if err := WriteChromium(dir, p); err != nil {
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

	fresh := t.TempDir()
	fpath := filepath.Join(fresh, "Default", "Preferences")
	_ = os.MkdirAll(filepath.Dir(fpath), 0o755)
	_ = os.WriteFile(fpath, []byte(`{"profile":{"default_content_setting_values":{"geolocation":2}}}`), 0o600)
	if err := WriteChromium(fresh, profile.Profile{ID: "p2", Engine: engine.Edge, Open: true}); err != nil {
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
	if err := WriteChromium(dir, profile.Profile{ID: "p", Engine: engine.Chrome}); err != nil {
		t.Fatal(err)
	}
	if readPrefs(t, dir).get("translate.enabled") != false {
		t.Errorf("settings were not written over a broken file")
	}
}
