package explorer

import (
	"context"
	"image"
	"image/color"
	"strings"
	"testing"

	"rete/internal/browser"
	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/netlog"
	"rete/internal/browser/profile"
	"rete/internal/ui/theme"
	"rete/pkg/forward"
)

func TestP5ResultsReachTheSidebarInTheFrameTheyArrive(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	ran := false
	rg.s.post(func() { ran = true })
	gtx := rg.gtx(image.Pt(p5SideW, 700))
	rg.s.LayoutSidebar(gtx, rg.host)
	if !ran {
		t.Errorf("a result posted from a goroutine is applied only after the sidebar was drawn: the sidebar shows it one frame late, and no frame is due")
	}
}

func TestP5EnginesThatAreNotInstalledAreDisabledMenuEntries(t *testing.T) {
	for _, def := range theme.Registry {
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			var s Section
			items := s.engineItems(engine.Chrome, func(k engine.Kind) bool { return k != engine.Firefox })
			if len(items) != len(engine.All) {
				t.Fatalf("items = %d", len(items))
			}
			for i, it := range items {
				missing := engine.All[i] == engine.Firefox
				if it.Disabled != missing {
					t.Errorf("%s: Disabled = %v, want %v: an engine that is not installed is drawn weak but still takes the pointer and the click", it.Label, it.Disabled, missing)
				}
				if it.LabelCol.A == 0 {
					continue
				}
				for name, bg := range map[string]color.NRGBA{"menu": theme.BgMenu, "hovered row": theme.BgHover} {
					if got := theme.ContrastRatio(it.LabelCol, bg); got < inkDisabled.min {
						t.Errorf("%s on the %s: contrast %.2f < %.1f", it.Label, name, got, inkDisabled.min)
					}
				}
			}
		})
	}
}

func TestProxyAppliedWhileTheBrowserStartsReachesIt(t *testing.T) {
	fake := fakeSessions(t)
	sess := new(browser.Session)
	started, release := make(chan struct{}), make(chan struct{})
	launched := make(chan forward.Proxy, 1)
	startBrowser = func(_ context.Context, prof profile.Profile, _ *netlog.Log, _ browser.Events, _ embed.Host, _ browser.Options) (*browser.Session, error) {
		launched <- prof.Proxy
		close(started)
		<-release
		return sess, nil
	}
	rg := newRig(t)
	rg.frame()
	p := rg.s.selected()
	rt := rg.s.runtime(p.Data.ID)
	result := make(chan error, 1)
	go func() {
		_, err := rg.s.startSession(rt, p.Data, embed.Host{}, rt.epoch.Load(), "", false)
		result <- err
	}()
	<-started
	if got := <-launched; got.Enabled {
		t.Fatalf("precondition: the browser was launched with a proxy: %+v", got)
	}

	rg.s.ProxySwitch.Value = true
	rg.s.HostEd.SetText("proxy.example.test")
	rg.s.PortEd.SetText("3128")
	rg.s.applyProxy(p)
	want := forward.Proxy{Enabled: true, Scheme: forward.SchemeHTTP, Host: "proxy.example.test", Port: 3128}
	if p.Data.Proxy != want || rg.s.proxyNoteErr {
		t.Fatalf("the proxy was not saved: %+v, note %q", p.Data.Proxy, rg.s.proxyNote)
	}
	if strings.HasPrefix(rg.s.proxyNote, "Saved") {
		t.Errorf("the note under the form says %q while a browser of the profile is starting: it has to say that the browser gets the proxy", rg.s.proxyNote)
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatalf("start: %v", err)
	}
	got, ok := fake.lastProxy(sess)
	if !ok {
		t.Fatalf("a proxy applied while the browser was starting never reached it: the browser runs direct and the form says the proxy is active")
	}
	if got != want {
		t.Errorf("the browser was given %+v, want %+v", got, want)
	}
}

func TestProxyAppliedBeforeTheLaunchIsWhatTheBrowserStartsWith(t *testing.T) {
	fakeSessions(t)
	launched := make(chan forward.Proxy, 1)
	startBrowser = func(_ context.Context, prof profile.Profile, _ *netlog.Log, _ browser.Events, _ embed.Host, _ browser.Options) (*browser.Session, error) {
		launched <- prof.Proxy
		return new(browser.Session), nil
	}
	rg := newRig(t)
	rg.frame()
	p := rg.s.selected()
	rt := rg.s.runtime(p.Data.ID)
	rt.stops.Add(1)
	result := make(chan error, 1)
	data, epoch := p.Data, rt.epoch.Load()
	go func() {
		_, err := rg.s.startSession(rt, data, embed.Host{}, epoch, "", false)
		result <- err
	}()

	rg.s.ProxySwitch.Value = true
	rg.s.HostEd.SetText("proxy.example.test")
	rg.s.PortEd.SetText("3128")
	rg.s.applyProxy(p)
	rt.stops.Done()
	if err := <-result; err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := <-launched; got != p.Data.Proxy {
		t.Errorf("a browser that waited for the previous one to stop was launched with %+v, the profile says %+v", got, p.Data.Proxy)
	}
}

func TestTurningTheProxyOffWorksWithAnInvalidPortField(t *testing.T) {
	fake := fakeSessions(t)
	rg := newRig(t)
	rg.frame()
	p := rg.s.selected()
	p.Data.Proxy = forward.Proxy{Enabled: true, Scheme: forward.SchemeHTTP, Host: "proxy.example.test", Port: 3128}
	rg.s.loadProxyForm(p.Data.Proxy)
	sess := new(browser.Session)
	holdSession(rg.s.runtime(p.Data.ID), sess)

	rg.s.PortEd.SetText("abc")
	rg.s.ProxySwitch.Value = false
	rg.s.proxySwitched(p)
	if p.Data.Proxy.Enabled {
		t.Fatalf("the proxy is still on after its switch was turned off (note %q): the switch shows off and the browser keeps using the proxy", rg.s.proxyNote)
	}
	if p.Data.Proxy.Host != "proxy.example.test" || p.Data.Proxy.Port != 3128 {
		t.Errorf("turning the proxy off rewrote its saved address: %+v", p.Data.Proxy)
	}
	if rg.s.proxyNoteErr {
		t.Errorf("turning the proxy off reported an error: %q", rg.s.proxyNote)
	}
	if got, ok := fake.lastProxy(sess); !ok || got.Enabled {
		t.Errorf("the running browser was not told to stop using the proxy (told %v: %+v)", ok, got)
	}
	if rg.s.PortEd.Text() != "abc" {
		t.Errorf("turning the proxy off threw away what was typed into the form: port %q", rg.s.PortEd.Text())
	}
	if !rg.s.proxyDirty(p) {
		t.Errorf("the form with an unsaved edit is not dirty after the proxy was turned off")
	}
}
