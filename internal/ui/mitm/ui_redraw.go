package mitm

import (
	"sync"
	"sync/atomic"
	"time"
)

const redrawMinInterval = 50 * time.Millisecond

type redrawGate struct {
	mu      sync.Mutex
	last    time.Time
	pending bool
	hidden  atomic.Bool
	fire    func()
}

func (g *redrawGate) notify() {
	if g.hidden.Load() {
		return
	}
	g.mu.Lock()
	if g.pending {
		g.mu.Unlock()
		return
	}
	wait := redrawMinInterval - time.Since(g.last)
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
	if fire != nil && !g.hidden.Load() {
		fire()
	}
}

func (s *UIState) SetSectionVisible(visible bool) {
	s.redraw.hidden.Store(!visible)
	if !visible {
		s.CtxOpen = false
		s.WSCtxOpen = false
		s.ClearConfirmOpen = false
	}
}
