package prefs

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/browser/profile"
	"rete/internal/persist"
	"rete/pkg/forward"
)

func TestBlockerThatCannotBeFetchedDoesNotHoldTheLaunchUp(t *testing.T) {
	if blockerFetchTimeout > 6*time.Second {
		t.Errorf("a browser start waits up to %v for the blocker package before the browser is even launched", blockerFetchTimeout)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-hang }))
	defer srv.Close()
	defer close(hang)
	oldSource, oldTimeout := blockerSource, blockerFetchTimeout
	blockerSource, blockerFetchTimeout = srv.URL+"/latest.xpi", 150*time.Millisecond
	t.Cleanup(func() { blockerSource, blockerFetchTimeout = oldSource, oldTimeout })

	s := newBlockerSpot(t)
	began := time.Now()
	s.seed()
	if took := time.Since(began); took > 3*time.Second {
		t.Fatalf("seedBlocker took %v with a source that does not answer", took)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "extensions", blockerID+".xpi")); err == nil {
		t.Fatalf("something was installed without a package")
	}
}

func TestFirefoxGuardsSpellOutBothStates(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	value := func(p profile.Profile, isolated bool, name string) any {
		for _, pref := range FirefoxGuards(p, isolated) {
			if pref.Name == name {
				return pref.Value
			}
		}
		return nil
	}
	p := profile.Profile{ID: "p"}
	on, off := map[string]any{}, map[string]any{}
	for _, pref := range FirefoxGuards(p, true) {
		on[pref.Name] = pref.Value
	}
	for _, pref := range FirefoxGuards(p, false) {
		off[pref.Name] = pref.Value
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
	if value(p, true, "browser.download.dir") != profile.DownloadDir("p") || value(p, true, "browser.download.folderList") != 2 {
		t.Errorf("downloads of an isolated profile do not go to its own folder")
	}
	if value(p, false, "browser.download.folderList") != 1 {
		t.Errorf("downloads stay in the profile's folder after isolation is lifted")
	}
	behind := profile.Profile{ID: "p", Proxy: forward.Proxy{Enabled: true, Host: "proxy.test", Port: 1080}}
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

	installed := func(s *blockerSpot) bool {
		st, err := os.Stat(filepath.Join(s.dir, "extensions", blockerID+".xpi"))
		return err == nil && st.Size() == int64(len(pkg))
	}
	first := newBlockerSpot(t)
	first.seed()
	if !installed(first) {
		t.Fatalf("the blocker was not put into the profile")
	}
	second := newBlockerSpot(t)
	second.seed()
	second.seed()
	if !installed(second) {
		t.Fatalf("the blocker was not put into a second profile")
	}
	if n := served.Load(); n != 1 {
		t.Errorf("the package was downloaded %d times, want once for all profiles", n)
	}
	second.prof.NoBlocker = true
	second.seed()
	if installed(second) {
		t.Errorf("the blocker stays in a profile that was told to do without")
	}

	persist.SetConfigOverride(t.TempDir())
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>sign in to continue</html>"))
	}))
	defer srv2.Close()
	blockerSource = srv2.URL
	third := newBlockerSpot(t)
	third.seed()
	if _, err := os.Stat(filepath.Join(third.dir, "extensions", blockerID+".xpi")); err == nil {
		t.Errorf("a page was installed as an extension")
	}
}

type blockerSpot struct {
	dir  string
	prof profile.Profile
	addr string
}

func newBlockerSpot(t *testing.T) *blockerSpot {
	t.Helper()
	fwd, err := forward.Start(forward.Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fwd.Close)
	return &blockerSpot{dir: t.TempDir(), addr: fwd.Addr()}
}

func (b *blockerSpot) seed() { SeedBlocker(b.dir, b.prof, b.addr) }
