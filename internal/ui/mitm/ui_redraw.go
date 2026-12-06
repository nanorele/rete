package mitm

import (
	"sync"
	"sync/atomic"
	"time"
)

const (
	redrawMinInterval    = 50 * time.Millisecond
	redrawStatusInterval = 500 * time.Millisecond
)

type redrawGate struct {
	mu      sync.Mutex
	last    time.Time
	pending bool
	hidden  atomic.Bool
	status  atomic.Bool
	fire    func()
}

func (g *redrawGate) muted() bool {
	return g.hidden.Load() && !g.status.Load()
}

func (g *redrawGate) notify() {
	if g.muted() {
		return
	}
	interval := redrawMinInterval
	if g.hidden.Load() {
		interval = redrawStatusInterval
	}
	g.mu.Lock()
	if g.pending {
		g.mu.Unlock()
		return
	}
	wait := interval - time.Since(g.last)
	if wait > 0 {
		g.pending = true
		g.mu.Unlock()
		time.AfterFunc(wait, g.flush)
		return
	}
	g.last = time.Now()
	fire := g.fire
	g.mu.Unlock()
	if fire != nil {
		fire()
	}
}

func (g *redrawGate) flush() {
	g.mu.Lock()
	g.pending = false
	g.last = time.Now()
	fire := g.fire
	g.mu.Unlock()
	if fire != nil && !g.muted() {
		fire()
	}
}

func (s *UIState) SetStatusVisible(visible bool) {
	s.redraw.status.Store(visible)
}

func (s *UIState) SetSectionVisible(visible bool) {
	s.redraw.hidden.Store(!visible)
	if !visible {
		s.CtxOpen = false
		s.WSCtxOpen = false
		s.ClearConfirmOpen = false
		s.AnnotateOpen = false
	}
}
