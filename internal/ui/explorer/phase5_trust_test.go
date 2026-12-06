package explorer

import (
	"errors"
	"sync"
	"testing"
	"time"

	"rete/internal/browser"

	"github.com/nanorele/gio/io/key"
)

type p5Opened struct {
	url   string
	typed bool
}

type p5Opener struct {
	mu    sync.Mutex
	calls []p5Opened
}

func (o *p5Opener) last(t *testing.T, rg *rig, url string) p5Opened {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		rg.appFrame(nil)
		o.mu.Lock()
		for i := len(o.calls) - 1; i >= 0; i-- {
			if o.calls[i].url == url {
				c := o.calls[i]
				o.mu.Unlock()
				return c
			}
		}
		n := len(o.calls)
		o.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("no page was opened at %s (%d pages opened)", url, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func p5TrustRig(t *testing.T) (*rig, *p5Opener) {
	t.Helper()
	rg := newRig(t)
	rg.host.Native.Handle = 1
	rg.host.Native.Run = func(f func()) { f() }
	o := &p5Opener{}
	prev := openTabPage
	openTabPage = func(_ *Section, _ *runtime, _ browser.Profile, _ browser.NativeHost, _ int64, target string, typed bool) (*browser.Session, *browser.Page, error) {
		o.mu.Lock()
		o.calls = append(o.calls, p5Opened{target, typed})
		o.mu.Unlock()
		return nil, nil, errors.New("no browser in unit tests")
	}
	t.Cleanup(func() { openTabPage = prev })
	rg.appFrame(nil)
	if _, ok := browser.Find(rg.s.Profiles[0].Data.Engine); !ok {
		t.Skip("no supported browser is installed: a tab stops at that before it asks for a page")
	}
	return rg, o
}

func TestP5OnlyAnAddressThePersonTypedIsOpenedAsTheirs(t *testing.T) {
	rg, o := p5TrustRig(t)

	rg.focus(&rg.s.URL)
	rg.typeText(&rg.s.URL, "http://192.168.1.1/")
	rg.pressKey(key.NameReturn, 0)
	tab := rg.s.activeTab()
	if tab == nil || tab.URL != "http://192.168.1.1/" {
		t.Fatalf("tab = %+v", tab)
	}
	if c := o.last(t, rg, "http://192.168.1.1/"); !c.typed {
		t.Errorf("an address typed into the address bar was opened as one a page chose: a local address the person asked for would be blocked")
	}

	rg.s.applyInfo(tab, browser.PageInfo{URL: "http://192.168.1.1/"})
	rg.s.restartProfile(tab.ProfileID, nil)
	if c := o.last(t, rg, "http://192.168.1.1/"); !c.typed {
		t.Errorf("the typed address stopped being the person's own when its browser was restarted")
	}

	rg.s.applyInfo(tab, browser.PageInfo{URL: "http://10.0.0.5/admin"})
	rg.s.restartProfile(tab.ProfileID, nil)
	tab.errText, tab.retries, tab.retryAt = "", 0, time.Time{}
	if c := o.last(t, rg, "http://10.0.0.5/admin"); c.typed {
		t.Errorf("an address the page moved itself to was reopened as if the person had typed it: an isolated profile would let it reach the local network")
	}
}

func TestP5TypedAddressSurvivesTheBrowserSpellingItOut(t *testing.T) {
	rg, o := p5TrustRig(t)
	rg.focus(&rg.s.URL)
	rg.typeText(&rg.s.URL, "192.168.1.1")
	rg.pressKey(key.NameReturn, 0)
	tab := rg.s.activeTab()
	if tab == nil || tab.URL != "http://192.168.1.1" {
		t.Fatalf("tab = %+v", tab)
	}
	o.last(t, rg, "http://192.168.1.1")
	rg.s.applyInfo(tab, browser.PageInfo{URL: "http://192.168.1.1/"})
	rg.s.restartProfile(tab.ProfileID, nil)
	tab.errText, tab.retries, tab.retryAt = "", 0, time.Time{}
	if c := o.last(t, rg, "http://192.168.1.1/"); !c.typed {
		t.Errorf("the browser reporting the typed address with its trailing slash made it a page's own choice")
	}
}

func TestP5RestoredDuplicatedAndBrowserOpenedTabsAreNotThePersonsOwn(t *testing.T) {
	rg, o := p5TrustRig(t)
	prof := rg.s.Profiles[0].Data

	rg.s.Tabs = append(rg.s.Tabs, &Tab{ProfileID: prof.ID, URL: "http://192.168.0.10/restored"})
	rg.s.setActive(len(rg.s.Tabs) - 1)
	rg.s.flushSave(true)
	again := &Section{}
	t.Cleanup(again.Close)
	again.ensure(rg.host)
	if len(again.Tabs) != 1 || again.Tabs[0].URL != "http://192.168.0.10/restored" {
		t.Fatalf("restored tabs = %+v", again.Tabs)
	}
	rg.s = again
	if c := o.last(t, rg, "http://192.168.0.10/restored"); c.typed {
		t.Errorf("a tab restored from the saved state was opened as an address the person typed")
	}

	rg.rightClickTab(0)
	if !rg.s.ctxOpen {
		t.Fatalf("the tab menu did not open")
	}
	rg.s.CtxDup.Click()
	rg.appFrame(nil)
	if len(rg.s.Tabs) != 2 || rg.s.Active != 1 {
		t.Fatalf("Duplicate left %d tabs, active %d", len(rg.s.Tabs), rg.s.Active)
	}
	rg.s.Tabs[1].URL = "http://192.168.0.10/duplicate"
	if c := o.last(t, rg, "http://192.168.0.10/duplicate"); c.typed {
		t.Errorf("a duplicated tab was opened as an address the person typed")
	}

	rt := rg.s.runtime(prof.ID)
	rt.mu.Lock()
	rt.sess = new(browser.Session)
	rt.mu.Unlock()
	page := &browser.Page{ID: "popup"}
	rg.s.onPageOpened(rt, page)
	popup := rg.s.tabByPage(page)
	if popup == nil {
		t.Fatalf("a tab the browser opened did not appear")
	}
	rg.s.applyInfo(popup, browser.PageInfo{URL: "http://192.168.0.10/popup"})
	rt.mu.Lock()
	rt.sess = nil
	rt.mu.Unlock()
	rg.s.unbind(popup)
	if c := o.last(t, rg, "http://192.168.0.10/popup"); c.typed {
		t.Errorf("a tab the browser opened by itself was reopened as an address the person typed")
	}
}

func TestP5ATypedAddressStaysThePersonsOwnAcrossARestart(t *testing.T) {
	rg, o := p5TrustRig(t)
	prof := rg.s.Profiles[0].Data

	rg.s.Tabs = append(rg.s.Tabs,
		&Tab{ProfileID: prof.ID, URL: "http://192.168.0.20/typed", typed: true},
		&Tab{ProfileID: prof.ID, URL: "http://192.168.0.21/page"},
	)
	rg.s.setActive(0)
	rg.s.flushSave(true)
	again := &Section{}
	t.Cleanup(again.Close)
	again.ensure(rg.host)
	if len(again.Tabs) != 2 {
		t.Fatalf("restored tabs = %+v", again.Tabs)
	}
	rg.s = again
	rg.s.setActive(0)
	if c := o.last(t, rg, "http://192.168.0.20/typed"); !c.typed {
		t.Errorf("an address the person typed came back from the saved state as a page's own choice: it would show the blocked page after every restart")
	}
	rg.s.setActive(1)
	if c := o.last(t, rg, "http://192.168.0.21/page"); c.typed {
		t.Errorf("an address a page chose came back from the saved state as typed by the person")
	}
}
