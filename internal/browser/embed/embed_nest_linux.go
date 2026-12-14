//go:build linux && !nox11

package embed

import (
	"context"
	"errors"
	"image"
	"strings"
	"sync"
	"time"

	"rete/pkg/debuglog"
	"rete/pkg/wlnest"
)

type nestView struct {
	srv    *wlnest.Server
	unhost func()

	mu       sync.Mutex
	visible  bool
	released bool
}

var (
	nestMu     sync.Mutex
	nestViews  []*nestView
	nestKeymap []byte
	nestFormat uint32
	nestMods   [4]uint32
	nestHasMap bool
)

func init() {
}

func nestUsable() bool {
	err := wlnest.Usable()
	if err != nil {
		nestRefused.Do(func() { debuglog.Print("the browser cannot be embedded: ", debuglog.Err(err)) })
	}
	return err == nil
}

var nestRefused sync.Once

func newNestView(host Host) (*View, error) {
	srv, err := wlnest.Listen(initialViewSize)
	if err != nil {
		return nil, err
	}
	if host.Invalidate != nil {
		srv.OnDirty(host.Invalidate)
	}
	n := &nestView{srv: srv}
	if host.Parent != nil {
		handle, release := host.Parent()
		n.unhost = release
		srv.SetParentHandle(strings.TrimPrefix(handle, "wayland:"))
	}
	nestMu.Lock()
	nestViews = append(nestViews, n)
	keymap, format, has, mods := nestKeymap, nestFormat, nestHasMap, nestMods
	nestMu.Unlock()
	if has {
		srv.Keymap(format, keymap)
		srv.Modifiers(mods[0], mods[1], mods[2], mods[3])
	}
	return &View{Host: host, nest: n}, nil
}

func nestServers() []*wlnest.Server {
	nestMu.Lock()
	defer nestMu.Unlock()
	out := make([]*wlnest.Server, len(nestViews))
	for i, n := range nestViews {
		out[i] = n.srv
	}
	return out
}

func NestedKeymap(format uint32, keymap []byte) {
	nestMu.Lock()
	nestFormat, nestKeymap, nestHasMap = format, append([]byte(nil), keymap...), true
	nestMu.Unlock()
	for _, srv := range nestServers() {
		srv.Keymap(format, keymap)
	}
}

func NestedModifiers(depressed, latched, locked, group uint32) {
	nestMu.Lock()
	nestMods = [4]uint32{depressed, latched, locked, group}
	nestMu.Unlock()
	for _, srv := range nestServers() {
		srv.Modifiers(depressed, latched, locked, group)
	}
}

func NestedKey(keycode uint32, pressed bool) bool {
	for _, srv := range nestServers() {
		if srv.Key(keycode, pressed) {
			return true
		}
	}
	return false
}

func (v *View) Nested() *wlnest.Server {
	if v == nil || v.nest == nil {
		return nil
	}
	return v.nest.srv
}

func (v *View) Drawn() bool { return v != nil && v.nest != nil }

func (v *View) AwaitWindow(ctx context.Context, done <-chan struct{}, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for !v.nest.srv.Ready() {
		if time.Now().After(deadline) || ctx.Err() != nil {
			return errors.New("the browser did not open a window")
		}
		select {
		case <-done:
			return ErrViewClosed
		case <-time.After(10 * time.Millisecond):
		}
	}
	return nil
}

func (n *nestView) alive() bool {
	n.mu.Lock()
	released := n.released
	n.mu.Unlock()
	return !released && n.srv.Ready()
}

func (n *nestView) ready() bool { return n.alive() }

func (n *nestView) shown() bool {
	n.mu.Lock()
	visible := n.visible
	n.mu.Unlock()
	return visible && n.alive()
}

func (n *nestView) setBounds(r image.Rectangle) { n.srv.Resize(r.Size()) }

func (n *nestView) setVisible(on bool) {
	n.mu.Lock()
	n.visible = on
	n.mu.Unlock()
	n.srv.SetVisible(on)
}

func (n *nestView) focus() {}

func (n *nestView) release() {
	n.mu.Lock()
	if n.released {
		n.mu.Unlock()
		return
	}
	n.released = true
	n.mu.Unlock()
	nestMu.Lock()
	for i, cur := range nestViews {
		if cur == n {
			nestViews = append(nestViews[:i], nestViews[i+1:]...)
			break
		}
	}
	nestMu.Unlock()
	n.srv.Close()
	if n.unhost != nil {
		n.unhost()
	}
}
