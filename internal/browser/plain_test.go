package browser

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"testing"
	"time"

	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/profile"
)

func newPlainRig(t *testing.T, ready, known bool) (*plainDriver, *int) {
	t.Helper()
	s := newTestSession(t, nil)
	s.Profile = profile.Profile{ID: "plain", Engine: engine.Chrome}
	s.Engine = engine.Installed{Kind: engine.Chrome, Path: "/stub/browser"}
	d := newPlainDriver(s)
	s.drv = d
	d.started = time.Now().Add(-time.Hour)
	launched := new(int)
	oldReady, oldTimeout, oldRun := remoteReady, remoteTimeout, runRemote
	remoteReady = func(bool, string, *embed.View) (bool, bool) { return ready, known }
	remoteTimeout = 150 * time.Millisecond
	runRemote = func(*exec.Cmd) error {
		*launched++
		return nil
	}
	t.Cleanup(func() { remoteReady, remoteTimeout, runRemote = oldReady, oldTimeout, oldRun })
	return d, launched
}

func TestPlainRemoteTimeoutIsError(t *testing.T) {
	d, launched := newPlainRig(t, false, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := d.navigate(ctx, d.page, "https://example.com/")
	if *launched != 0 {
		t.Fatalf("a separate browser was launched %d time(s) although the session's browser never became reachable", *launched)
	}
	if !errors.Is(err, errNoRemote) {
		t.Fatalf("navigate = %v, want the browser reported as unreachable", err)
	}
	if got := d.page.Info().URL; got == "https://example.com/" {
		t.Error("the page claims an address the browser was never sent to")
	}
	if err := d.awaitRemote(ctx); !errors.Is(err, errNoRemote) {
		t.Errorf("the start-up wait = %v, want it to fail when the browser cannot be reached", err)
	}
	d.s.Profile.Engine = engine.Firefox
	if err := d.addTab(ctx); !errors.Is(err, errNoRemote) || *launched != 0 {
		t.Errorf("addTab = %v with %d launches", err, *launched)
	}
}

func TestPlainRemoteWithoutDetectorStillLaunchesOnceSettled(t *testing.T) {
	d, launched := newPlainRig(t, false, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.navigate(ctx, d.page, "https://example.com/"); err != nil || *launched != 1 {
		t.Fatalf("navigate on a platform without a detector = %v with %d launches", err, *launched)
	}
}

func TestPlainRemoteReadyLaunchesAndRefusesAnEndedSession(t *testing.T) {
	d, launched := newPlainRig(t, true, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.navigate(ctx, d.page, "https://example.com/"); err != nil || *launched != 1 {
		t.Fatalf("navigate = %v with %d launches", err, *launched)
	}
	gone := make(chan struct{})
	close(gone)
	d.s.gone = gone
	if err := d.remote(ctx, "https://example.org/"); !errors.Is(err, ErrSessionClosed) || *launched != 1 {
		t.Fatalf("remote after the browser exited = %v with %d launches", err, *launched)
	}
}

func TestPageTitleStripsTheBrowserName(t *testing.T) {
	for in, want := range map[string]string{
		"Example Domain — Mozilla Firefox":         "Example Domain",
		"Mozilla Firefox":                          "",
		"A - B — Mozilla Firefox Private Browsing": "A - B",
		"Plain title":                              "Plain title",
		"News - Site - Mozilla Firefox":            "News - Site",
		"New Tab - Google Chrome":                  "New Tab",
		"Docs - Wiki - Google Chrome":              "Docs - Wiki",
		"Inbox and 2 more pages - Microsoft​ Edge": "Inbox",
		"Google Chrome":                            "",
	} {
		if got := pageTitle(in); got != want {
			t.Errorf("pageTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTidyTabs(t *testing.T) {
	cases := []struct {
		front, learned string
		in, want       []WindowTab
	}{
		{"Example Domain", "",
			[]WindowTab{{Title: "Example Domain - Memory usage - 18.6 MB", Active: true}, {Title: "Other - Memory usage - 40 MB"}},
			[]WindowTab{{Title: "Example Domain", Active: true}, {Title: "Other"}}},
		{"Example Domain - Profile 1", "",
			[]WindowTab{{Title: "New tab"}, {Title: "Example Domain - Memory usage - 20.9 MB", Active: true}},
			[]WindowTab{{Title: "New tab"}, {Title: "Example Domain", Active: true}}},
		{"A - B - Profile 1", "",
			[]WindowTab{{Title: "A - B", Active: true}},
			[]WindowTab{{Title: "A - B", Active: true}}},
		{"", " - Memory usage - ",
			[]WindowTab{{Title: "Page - Memory usage - 3 MB"}},
			[]WindowTab{{Title: "Page"}}},
	}
	for _, c := range cases {
		got := slices.Clone(c.in)
		tidyTabs(got, c.front, c.learned)
		if !slices.Equal(got, c.want) {
			t.Errorf("tidyTabs(%q) = %v, want %v", c.front, got, c.want)
		}
	}
}
