package workspace

import (
	"testing"
)

func TestReview5SavedHeaderWithOuterSpaceIsClean(t *testing.T) {
	for _, c := range []struct{ name, key, value string }{
		{"trailing space in value", "X-Token", "abc "},
		{"leading space in value", "X-Token", " abc"},
		{"trailing space in key", "X-Token ", "abc"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tab, _ := newLinkedTab(t)
			tab.AddHeader(c.key, c.value)
			tab.checkDirty()
			if !tab.IsDirty {
				t.Fatalf("setup: adding a header did not mark the tab dirty")
			}
			if tab.SaveToCollection() != nil {
				t.Fatalf("setup: unexpected collection")
			}
			tab.RefreshDirty()
			if tab.IsDirty {
				t.Errorf("header %q: %q was saved to the collection, yet the tab is dirty again on the next check: the save mark never clears and closing asks about unsaved changes", c.key, c.value)
			}
		})
	}
}

func TestReview5ParamSyncKeepsUntouchedParamsEncoding(t *testing.T) {
	for _, u := range []string{
		"http://example.com/cb?sig=abc%3D%3D&b=1",
		"http://example.com/cb?next=a%3db&b=1",
	} {
		tab := NewRequestTab("p")
		tab.URLInput.SetText(u)
		tab.syncParamsFromURL()
		if len(tab.Params) != 2 {
			t.Fatalf("setup: %d params parsed from %q", len(tab.Params), u)
		}
		tab.Params[1].Value.SetText("2")
		tab.syncURLFromParams()
		want := u[:len(u)-1] + "2"
		if got := tab.URLInput.Text(); got != want {
			t.Errorf("editing param b rewrote the percent-encoding of another param:\n was:  %s\n want: %s\n got:  %s", u, want, got)
		}
	}
}

func TestReview5ParamEditMarksLinkedTabDirty(t *testing.T) {
	tab, _ := newLinkedTab(t)
	tab.URLInput.SetText("http://example.com?a=1")
	tab.LinkedNode.Request.URL = "http://example.com?a=1"
	rig := newVStackRig()
	rig.tab = tab
	tab.HeadersExpanded = true
	tab.ReqSubTab = reqSubParams
	rig.frames(3)
	if tab.IsDirty {
		t.Fatalf("setup: tab dirty before the edit")
	}
	if len(tab.Params) != 1 {
		t.Fatalf("setup: %d params", len(tab.Params))
	}
	tab.Params[0].DelBtn.Click()
	rig.frames(3)
	if got := tab.URLInput.Text(); got != "http://example.com" {
		t.Fatalf("setup: deleting the param left the URL %q", got)
	}
	if !tab.IsDirty {
		t.Errorf("deleting a query param in the Params tab changed the URL but the tab is not marked dirty")
	}
}
