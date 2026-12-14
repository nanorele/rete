package explorer

import (
	"context"
	"errors"
	"testing"

	"rete/internal/browser"
	"rete/internal/browser/embed"
	"rete/internal/browser/netlog"
	"rete/internal/browser/profile"
	"rete/internal/ui/theme"
)

func TestPagesAreToldTheSchemeOfTheApplicationTheme(t *testing.T) {
	want := map[string]browser.ColorScheme{
		"dark": browser.SchemeDark, "light": browser.SchemeLight,
		"solarized-dark": browser.SchemeDark, "solarized-light": browser.SchemeLight, "github-light": browser.SchemeLight,
	}
	seen := 0
	for _, def := range auditedThemes() {
		scheme, ok := want[def.ID]
		if !ok {
			continue
		}
		seen++
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			if got := colorScheme(); got != scheme {
				t.Errorf("colour scheme = %v, want %v", got, scheme)
			}
		})
	}
	if seen != len(want) {
		t.Fatalf("only %d of %d themes were found", seen, len(want))
	}
}

func TestThemeChangeIsNoticedOnce(t *testing.T) {
	var light, dark bool
	for _, def := range auditedThemes() {
		if def.ID == "light" {
			useTheme(t, def.Palette)
			light = true
		}
	}
	rg := newRig(t)
	rg.frame()
	rg.s.EndFrame(false)
	if rg.s.scheme != browser.SchemeLight {
		t.Fatalf("scheme after a frame in a light theme = %v", rg.s.scheme)
	}
	for _, def := range auditedThemes() {
		if def.ID == "dark" {
			useTheme(t, def.Palette)
			dark = true
		}
	}
	rg.frame()
	rg.s.EndFrame(false)
	if rg.s.scheme != browser.SchemeDark {
		t.Errorf("scheme after switching to a dark theme = %v", rg.s.scheme)
	}
	if !light || !dark {
		t.Fatalf("the built-in themes were not found")
	}
}

func TestBrowserStartDoesNotReadThemeGlobals(t *testing.T) {
	fakeSessions(t)
	asked := make(chan browser.ColorScheme, 1)
	startBrowser = func(_ context.Context, _ profile.Profile, _ *netlog.Log, _ browser.Events, _ embed.Host, opts browser.Options) (*browser.Session, error) {
		asked <- opts.Scheme
		return nil, errors.New("no browser in unit tests")
	}
	useTheme(t, theme.Dark)
	rg := newRig(t)
	rg.frame()
	if rg.s.scheme != browser.SchemeDark {
		t.Fatalf("precondition: scheme = %v", rg.s.scheme)
	}
	prof := rg.s.selected().Data
	rt := rg.s.runtime(prof.ID)
	rt.stops.Add(1)
	done := make(chan struct{})
	epoch := rt.epoch.Load()
	go func() {
		defer close(done)
		_, _ = rg.s.startSession(rt, prof, embed.Host{}, epoch, "", false)
	}()
	theme.Apply(theme.Light)
	rt.stops.Done()
	<-done
	if got := <-asked; got != browser.SchemeDark {
		t.Errorf("the browser was started with scheme %v, the interface had shown %v: the start read the theme from its own goroutine", got, browser.SchemeDark)
	}
}

func TestThemeSwitchesWhileBrowsersStartAreNotARace(t *testing.T) {
	fakeSessions(t)
	startBrowser = func(context.Context, profile.Profile, *netlog.Log, browser.Events, embed.Host, browser.Options) (*browser.Session, error) {
		return nil, errors.New("no browser in unit tests")
	}
	useTheme(t, theme.Dark)
	rg := newRig(t)
	rg.frame()
	prof := rg.s.selected().Data
	rt := rg.s.runtime(prof.ID)
	epoch := rt.epoch.Load()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			_, _ = rg.s.startSession(rt, prof, embed.Host{}, epoch, "", false)
		}
	}()
	for i := 0; i < 200; i++ {
		if i%2 == 0 {
			theme.Apply(theme.Light)
		} else {
			theme.Apply(theme.Dark)
		}
		rg.s.syncScheme()
	}
	<-done
}

func TestThemeChangedDuringStartReachesTheNewBrowser(t *testing.T) {
	fake := fakeSessions(t)
	sess := new(browser.Session)
	started, release := make(chan struct{}), make(chan struct{})
	asked := make(chan browser.ColorScheme, 1)
	startBrowser = func(_ context.Context, _ profile.Profile, _ *netlog.Log, _ browser.Events, _ embed.Host, opts browser.Options) (*browser.Session, error) {
		asked <- opts.Scheme
		close(started)
		<-release
		return sess, nil
	}
	useTheme(t, theme.Dark)
	rg := newRig(t)
	rg.frame()
	prof := rg.s.selected().Data
	rt := rg.s.runtime(prof.ID)
	result := make(chan error, 1)
	go func() {
		_, err := rg.s.startSession(rt, prof, embed.Host{}, rt.epoch.Load(), "", false)
		result <- err
	}()
	<-started
	if got := <-asked; got != browser.SchemeDark {
		t.Fatalf("precondition: the browser was started with scheme %v", got)
	}
	theme.Apply(theme.Light)
	rg.s.EndFrame(false)
	close(release)
	if err := <-result; err != nil {
		t.Fatalf("start: %v", err)
	}
	rg.s.EndFrame(false)
	if got, ok := fake.lastScheme(sess); !ok || got != browser.SchemeLight {
		t.Errorf("a theme change made while the browser was starting never reached it (told %v: %v): its pages stay dark under a light interface", ok, got)
	}
}
