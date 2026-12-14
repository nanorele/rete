package prefs

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"rete/internal/browser/profile"
	"rete/internal/persist"
)

var FirefoxQuiet = map[string]any{
	"browser.translations.automaticallyPopup":                            false,
	"browser.tabs.hoverPreview.enabled":                                  false,
	"browser.tabs.hoverPreview.showThumbnails":                           false,
	"media.videocontrols.picture-in-picture.video-toggle.enabled":        false,
	"browser.newtabpage.activity-stream.asrouter.userprefs.cfr.addons":   false,
	"browser.newtabpage.activity-stream.asrouter.userprefs.cfr.features": false,
	"browser.messaging-system.whatsNewPanel.enabled":                     false,
	"browser.uitour.enabled":                                             false,
	"browser.vpn_promo.enabled":                                          false,
	"browser.promo.focus.enabled":                                        false,
	"browser.promo.pin.enabled":                                          false,
	"browser.ml.chat.enabled":                                            false,
	"browser.ml.chat.shortcuts":                                          false,
	"browser.ml.linkPreview.enabled":                                     false,
	"browser.download.alwaysOpenPanel":                                   false,
	"app.update.doorhanger":                                              false,
	"extensions.getAddons.showPane":                                      false,
	"extensions.htmlaboutaddons.recommendations.enabled":                 false,
	"extensions.postDownloadThirdPartyPrompt":                            false,
	"browser.shopping.experience2023.enabled":                            false,
	"browser.startup.upgradeDialog.enabled":                              false,
	"app.shield.optoutstudies.enabled":                                   false,
	"app.normandy.enabled":                                               false,
}

type FirefoxPref struct {
	Name  string
	Value any
}

func FirefoxGuards(p profile.Profile, isolated bool) []FirefoxPref {
	permission := 0
	if isolated {
		permission = blocked
	}
	out := []FirefoxPref{
		{"network.proxy.allow_hijacking_localhost", isolated},
		{"permissions.default.geo", permission},
		{"permissions.default.camera", permission},
		{"permissions.default.microphone", permission},
		{"permissions.default.desktop-notification", permission},
		{"permissions.default.xr", permission},
		{"media.getusermedia.screensharing.enabled", !isolated},
		{"media.peerconnection.ice.proxy_only", p.Proxy.Active()},
		{"media.peerconnection.ice.default_address_only", isolated || p.Proxy.Active()},
		{"media.peerconnection.ice.no_host", isolated || p.Proxy.Active()},
		{"network.protocol-handler.external-default", !isolated},
		{"network.protocol-handler.warn-external-default", true},
	}
	if isolated {
		downloads := profile.DownloadDir(p.ID)
		_ = os.MkdirAll(downloads, persist.PrivateDir)
		out = append(out,
			FirefoxPref{"browser.download.dir", downloads},
			FirefoxPref{"browser.download.folderList", 2},
			FirefoxPref{"browser.download.useDownloadDir", true},
		)
	} else {
		out = append(out, FirefoxPref{"browser.download.folderList", 1})
	}
	return out
}

const (
	blockerID      = "uBlock0@raymondhill.net"
	blockerURL     = "https://addons.mozilla.org/firefox/downloads/latest/ublock-origin/latest.xpi"
	blockerMaxSize = 32 << 20
)

var blockerSource = blockerURL

var blockerFetchTimeout = 6 * time.Second

func blockerCache() string { return filepath.Join(profile.Dir(), "addons", blockerID+".xpi") }

func SeedBlocker(dir string, p profile.Profile, proxyAddr string) {
	target := filepath.Join(dir, "extensions", blockerID+".xpi")
	if !p.Blocker() {
		_ = os.Remove(target)
		return
	}
	if _, err := os.Stat(target); err == nil {
		return
	}
	data, err := os.ReadFile(blockerCache())
	if err != nil || !isPackage(data) {
		ctx, cancel := context.WithTimeout(context.Background(), blockerFetchTimeout)
		data, err = fetchBlocker(ctx, proxyAddr)
		cancel()
		if err != nil {
			return
		}
		if os.MkdirAll(filepath.Dir(blockerCache()), persist.PrivateDir) == nil {
			_ = os.WriteFile(blockerCache(), data, persist.PrivateFile)
		}
	}
	if os.MkdirAll(filepath.Dir(target), persist.PrivateDir) == nil {
		_ = os.WriteFile(target, data, persist.PrivateFile)
	}
}

func isPackage(data []byte) bool {
	return len(data) > 64<<10 && bytes.HasPrefix(data, []byte("PK\x03\x04"))
}

func fetchBlocker(ctx context.Context, proxyAddr string) ([]byte, error) {
	client := &http.Client{Transport: &http.Transport{
		Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: proxyAddr}),
	}}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, blockerSource, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, &url.Error{Op: "Get", URL: blockerSource, Err: io.ErrUnexpectedEOF}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, blockerMaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > blockerMaxSize || !isPackage(data) {
		return nil, &url.Error{Op: "Get", URL: blockerSource, Err: io.ErrUnexpectedEOF}
	}
	return data, nil
}
