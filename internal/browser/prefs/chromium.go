package prefs

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"rete/internal/browser/engine"
	"rete/internal/browser/profile"
	"rete/internal/persist"
)

const blocked = 2

var chromiumQuiet = map[string]any{
	"translate.enabled":             false,
	"browser.check_default_browser": false,
}

var edgeQuiet = map[string]any{
	"browser.show_tab_preview":                             false,
	"edge_quick_search.show_mini_menu":                     false,
	"edge_quick_search.show_smart_actions":                 false,
	"edge_quick_search.PDF_show_mini_menu":                 false,
	"edge_quick_search.PDF_show_smart_actions_mini_menu":   false,
	"smart_explore.on_image_hover":                         false,
	"visual_search.enabled":                                false,
	"edge.video_translate.live_video_translation_enabled":  false,
	"edge.video_translate.settings_toggle_pref":            false,
	"edge.show_pip_overlay_control":                        false,
	"edge.show_minimised_pip_overlay":                      false,
	"edge_shopping_assistant_enabled":                      false,
	"edge_tipping_assistant_enabled":                       false,
	"edge_rewards.show":                                    false,
	"browser.show_hub_popup_on_download_start":             false,
	"copilot_vision.interactive_read_aloud_enabled":        false,
	"edge.copilot_address_bar_suggestions_enabled":         false,
	"user_experience_metrics.personalization_data_consent": false,
}

var chromiumGuards = []string{
	"geolocation", "media_stream_camera", "media_stream_mic", "notifications",
	"usb_guard", "serial_guard", "hid_guard", "bluetooth_guard", "bluetooth_scanning", "nfc_devices",
	"midi_sysex", "sensors", "idle_detection", "local_fonts", "window_placement",
	"file_system_read_guard", "file_system_write_guard", "clipboard",
	"local_network", "local_network_access", "loopback_network",
	"ar", "vr", "hand_tracking", "captured_surface_control", "automatic_downloads",
}

const (
	contentSettings = "profile.default_content_setting_values"
	isolationMark   = "rete.isolated"
)

type prefTree map[string]any

func (t prefTree) node(path string, create bool) (map[string]any, string) {
	parts := strings.Split(path, ".")
	cur := map[string]any(t)
	for _, key := range parts[:len(parts)-1] {
		next, ok := cur[key].(map[string]any)
		if !ok {
			if !create {
				return nil, ""
			}
			next = map[string]any{}
			cur[key] = next
		}
		cur = next
	}
	return cur, parts[len(parts)-1]
}

func (t prefTree) set(path string, value any) {
	node, key := t.node(path, true)
	node[key] = value
}

func (t prefTree) del(path string) {
	if node, key := t.node(path, false); node != nil {
		delete(node, key)
	}
}

func (t prefTree) get(path string) any {
	if node, key := t.node(path, false); node != nil {
		return node[key]
	}
	return nil
}

func WriteChromium(dir string, p profile.Profile) error {
	path := filepath.Join(dir, "Default", "Preferences")
	prefs := prefTree{}
	if data, err := os.ReadFile(path); err == nil {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var loaded map[string]any
		if dec.Decode(&loaded) == nil && loaded != nil {
			prefs = loaded
		}
	}
	applyChromiumPrefs(prefs, p)
	out, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), persist.PrivateDir); err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o600)
}

func applyChromiumPrefs(prefs prefTree, p profile.Profile) {
	for name, value := range chromiumQuiet {
		prefs.set(name, value)
	}
	if p.Engine == engine.Edge {
		for name, value := range edgeQuiet {
			prefs.set(name, value)
		}
	}

	switch {
	case p.Proxy.Active():
		prefs.set("webrtc.ip_handling_policy", "disable_non_proxied_udp")
	case p.Isolated():
		prefs.set("webrtc.ip_handling_policy", "default_public_interface_only")
	default:
		prefs.set("webrtc.ip_handling_policy", "default")
	}

	was, _ := prefs.get(isolationMark).(bool)
	switch {
	case p.Isolated():
		for _, name := range chromiumGuards {
			prefs.set(contentSettings+"."+name, blocked)
		}
		prefs.set(contentSettings+".geolocation_with_options", map[string]any{"approximate": blocked, "precise": blocked})
		downloads := profile.DownloadDir(p.ID)
		_ = os.MkdirAll(downloads, persist.PrivateDir)
		prefs.set("download.default_directory", downloads)
		prefs.set("download.prompt_for_download", false)
		prefs.set("savefile.default_directory", downloads)
		prefs.set("external_protocol_dialog.show_always_open_checkbox", false)
		prefs.del("protocol_handler.allowed_origin_protocol_pairs")
		prefs.set(isolationMark, true)
	case was:
		for _, name := range chromiumGuards {
			prefs.del(contentSettings + "." + name)
		}
		prefs.del(contentSettings + ".geolocation_with_options")
		prefs.del("download.default_directory")
		prefs.del("download.prompt_for_download")
		prefs.del("savefile.default_directory")
		prefs.del("external_protocol_dialog.show_always_open_checkbox")
		prefs.set(isolationMark, false)
	}
}
