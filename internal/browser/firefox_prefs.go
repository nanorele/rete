package browser

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// firefoxQuiet switches off what the browser offers on its own initiative:
// prompts, previews and recommendations that pop up over the page. The hosted
// browser has no toolbar to anchor them to, and the application is not the
// place for them.
var firefoxQuiet = map[string]any{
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

// firefoxGuards are the settings that follow the profile's isolation and its
// proxy. A setting written here stays in the browser's own file, so each has
// its ordinary value spelled out for the profiles that are not isolated.
func firefoxGuards(p Profile, isolated bool) []struct {
	name  string
	value any
} {
	type pref = struct {
		name  string
		value any
	}
	permission := 0
	if isolated {
		permission = blocked
	}
	out := []pref{
		// A browser reaches this computer directly, proxy or not. For an
		// isolated profile that goes through the forwarder as well, which
		// is where pages are kept away from it.
		{"network.proxy.allow_hijacking_localhost", isolated},
		{"permissions.default.geo", permission},
		{"permissions.default.camera", permission},
		{"permissions.default.microphone", permission},
		{"permissions.default.desktop-notification", permission},
		{"permissions.default.xr", permission},
		{"media.getusermedia.screensharing.enabled", !isolated},
		// Calls between browsers go around a proxy and give away the
		// address it is there to hide: with a proxy in use they are kept on
		// it, and an isolated profile keeps its local addresses to itself.
		{"media.peerconnection.ice.proxy_only", p.Proxy.Active()},
		{"media.peerconnection.ice.default_address_only", isolated || p.Proxy.Active()},
		{"media.peerconnection.ice.no_host", isolated || p.Proxy.Active()},
		// Starting another application takes a question, and what has no
		// handler of its own is not started at all.
		{"network.protocol-handler.external-default", !isolated},
		{"network.protocol-handler.warn-external-default", true},
	}
	if isolated {
		downloads := DownloadDir(p.ID)
		_ = os.MkdirAll(downloads, privateDir)
		out = append(out,
			pref{"browser.download.dir", downloads},
			pref{"browser.download.folderList", 2},
			pref{"browser.download.useDownloadDir", true},
		)
	} else {
		out = append(out, pref{"browser.download.folderList", 1})
	}
	return out
}

const (
	// blockerID is the identifier of uBlock Origin, the content blocker a
	// Firefox profile comes with.
	blockerID  = "uBlock0@raymondhill.net"
	blockerURL = "https://addons.mozilla.org/firefox/downloads/latest/ublock-origin/latest.xpi"
	// blockerMaxSize bounds what is accepted as the extension package.
	blockerMaxSize = 32 << 20
)

// blockerSource is where the extension is downloaded from; tests point it
// elsewhere.
var blockerSource = blockerURL

var blockerFetchTimeout = 6 * time.Second

// blockerCache is where the downloaded package is kept for all profiles.
func blockerCache() string { return filepath.Join(Dir(), "addons", blockerID+".xpi") }

// seedBlocker makes the profile's extension folder agree with the profile:
// the content blocker is put there, or taken away. The browser picks the
// change up when it starts and checks the package's signature itself, so
// nothing but a genuine package ever gets installed.
//
// The package is fetched once, through the profile's own connection, and
// kept for the other profiles. A profile started while it cannot be fetched
// simply runs without the blocker until the next start.
func seedBlocker(s *Session) {
	target := filepath.Join(s.dir, "extensions", blockerID+".xpi")
	if !s.Profile.Blocker() {
		_ = os.Remove(target)
		return
	}
	if _, err := os.Stat(target); err == nil {
		return
	}
	data, err := os.ReadFile(blockerCache())
	if err != nil || !isPackage(data) {
		ctx, cancel := context.WithTimeout(context.Background(), blockerFetchTimeout)
		data, err = fetchBlocker(ctx, s.fwd.Addr())
		cancel()
		if err != nil {
			return
		}
		if os.MkdirAll(filepath.Dir(blockerCache()), privateDir) == nil {
			_ = os.WriteFile(blockerCache(), data, privateFile)
		}
	}
	if os.MkdirAll(filepath.Dir(target), privateDir) == nil {
		_ = os.WriteFile(target, data, privateFile)
	}
}

// isPackage reports whether data looks like an extension package: a zip
// archive of a plausible size.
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
