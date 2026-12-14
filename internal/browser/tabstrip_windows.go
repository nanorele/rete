//go:build windows && (amd64 || arm64)

package browser

import (
	"slices"
	"strings"

	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/pkg/uia"
)

const tabStripMirrored = true

const (
	stripRetryTicks       = 4
	maxStripCrop    int32 = 200
)

func hasClass(classes, name string) bool {
	return slices.Contains(strings.Fields(classes), name)
}

type stripClasses struct {
	tabsClass, tabsID string
	tab, close        string
	add, addID        string
	overlap           int32
}

var (
	chromeStrip  = stripClasses{tabsClass: "TabContainer", tab: "Tab", close: "TabCloseButton", add: "TabStripControlButton", overlap: 1}
	edgeStrip    = stripClasses{tabsClass: "EdgeTabContainerImpl", tab: "EdgeTab", close: "EdgeTabCloseButton", add: "EdgeNewTabButton", overlap: 1}
	firefoxStrip = stripClasses{tabsID: "tabbrowser-tabs", tab: "tabbrowser-tab", close: "tab-close-button", addID: "tabs-newtab-button"}
)

type tabStrip struct {
	ui      *uia.Automation
	hwnd    uintptr
	tabs    *uia.Element
	wait    int
	learned string
	kind    stripClasses
}

func openTabStrip(kind engine.Kind) *tabStrip {
	t := &tabStrip{kind: chromeStrip}
	switch kind {
	case engine.Edge:
		t.kind = edgeStrip
	case engine.Firefox:
		t.kind = firefoxStrip
	}
	ui, err := uia.New(uia.PropName, uia.PropClassName, uia.PropIsSelected)
	if err != nil {
		return nil
	}
	t.ui = ui
	return t
}

func (t *tabStrip) release() {
	if t == nil {
		return
	}
	t.forget()
	t.ui.Release()
	t.ui = nil
}

func (t *tabStrip) forget() {
	t.tabs.Release()
	t.tabs, t.hwnd = nil, 0
}

func (t *tabStrip) container(hwnd uintptr) *uia.Element {
	if hwnd == 0 {
		t.forget()
		return nil
	}
	if t.tabs != nil && t.hwnd == hwnd {
		return t.tabs
	}
	t.forget()
	if t.wait > 0 {
		t.wait--
		return nil
	}
	t.wait = stripRetryTicks
	root := t.ui.FromHandle(hwnd)
	if root == nil {
		return nil
	}
	defer root.Release()
	if t.kind.tabsID != "" {
		t.tabs = t.ui.FindFirst(root, uia.PropAutomationID, t.kind.tabsID)
	} else {
		t.tabs = t.ui.FindFirst(root, uia.PropClassName, t.kind.tabsClass)
	}
	if t.tabs != nil {
		t.hwnd, t.wait = hwnd, 0
	}
	return t.tabs
}

func (t *tabStrip) items(hwnd uintptr, fn func(i int, e *uia.Element) bool) bool {
	box := t.container(hwnd)
	if box == nil {
		return false
	}
	idx := 0
	if !t.ui.EachDescendant(box, func(e *uia.Element) bool {
		if !hasClass(e.CachedString(uia.PropClassName), t.kind.tab) {
			return true
		}
		more := fn(idx, e)
		idx++
		return more
	}) || idx == 0 {
		t.forget()
		return false
	}
	return true
}

func (t *tabStrip) read(v *embed.View) ([]WindowTab, bool) {
	hwnd := v.Window()
	var tabs []WindowTab
	if !t.items(hwnd, func(_ int, e *uia.Element) bool {
		tabs = append(tabs, WindowTab{Title: e.CachedString(uia.PropName), Active: e.CachedBool(uia.PropIsSelected)})
		return true
	}) {
		v.SetCrop(0)
		return nil, false
	}
	win, ok := embed.WindowRectOf(hwnd)
	if r, got := t.tabs.BoundingRect(); ok && got && r.Bottom > r.Top {
		if crop := r.Bottom - t.kind.overlap - win.Top; crop > 0 && crop < maxStripCrop {
			v.SetCrop(crop)
		}
	}
	v.Unhover()
	t.learned = tidyTabs(tabs, pageTitle(embed.WindowTitle(hwnd)), t.learned)
	return tabs, true
}

func (t *tabStrip) at(v *embed.View, i int, fn func(e *uia.Element) error) error {
	err := errNoTabStrip
	t.items(v.Window(), func(k int, e *uia.Element) bool {
		if k != i {
			return true
		}
		err = fn(e)
		return false
	})
	return err
}

func pressed(e *uia.Element) error {
	if e.Press() != nil {
		return errNoTabStrip
	}
	return nil
}

func (t *tabStrip) pick(v *embed.View, i int) error {
	return t.at(v, i, func(e *uia.Element) error {
		if e.Select() != nil {
			return errNoTabStrip
		}
		return nil
	})
}

func (t *tabStrip) close(v *embed.View, i int) error {
	return t.at(v, i, func(e *uia.Element) error {
		btn := t.child(e, t.kind.close)
		if btn == nil {
			return errNoTabStrip
		}
		defer btn.Release()
		return pressed(btn)
	})
}

func (t *tabStrip) child(e *uia.Element, class string) *uia.Element {
	cur := t.ui.FirstChild(e)
	for cur != nil {
		if hasClass(cur.ClassName(), class) {
			return cur
		}
		next := t.ui.NextSibling(cur)
		cur.Release()
		cur = next
	}
	return nil
}

func (t *tabStrip) add(v *embed.View) error {
	box := t.container(v.Window())
	if box == nil {
		return errNoTabStrip
	}
	if t.kind.addID != "" {
		btn := t.ui.FindFirst(box, uia.PropAutomationID, t.kind.addID)
		if btn == nil {
			return errNoTabStrip
		}
		defer btn.Release()
		return pressed(btn)
	}
	cur := t.ui.Parent(box)
	if cur == nil {
		return errNoTabStrip
	}
	for {
		next := t.ui.NextSibling(cur)
		cur.Release()
		if next == nil {
			return errNoTabStrip
		}
		cur = next
		if hasClass(cur.ClassName(), t.kind.add) {
			defer cur.Release()
			return pressed(cur)
		}
	}
}
