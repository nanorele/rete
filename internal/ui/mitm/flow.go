package mitm

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type FlowKind int

const (
	FlowHTTP FlowKind = iota
	FlowTunnel
)

const (
	SrcForward = "fwd"
	SrcReverse = "rev"
)

type Flow struct {
	ID         uint64
	Kind       FlowKind
	ClientAddr string
	Started    time.Time
	Ended      time.Time

	Scheme  string
	Method  string
	Host    string
	Port    string
	Path    string
	URL     string
	Version string

	Src          string
	TargetDomain string

	ReqHeaders [][2]string
	ReqBody    []byte
	ReqSize    int64

	Status      string
	StatusCode  int
	RespHeaders [][2]string
	RespBody    []byte
	RespSize    int64

	Error string

	BodyRulesSkipped bool

	BytesIn  int64
	BytesOut int64

	TunnelClosed bool

	WebSocket bool

	Highlight string
	Comment   string

	stored bool

	rev uint64

	respMime string
}

const (
	MaxFlows     = 2000
	MaxFlowBytes = 256 << 20
)

type Store struct {
	mu     sync.RWMutex
	flows  []*Flow
	bytes  int64
	nextID uint64
	rev    uint64
	notify atomic.Pointer[func()]

	metaRev   uint64
	metaCache []*Flow
}

func flowBytes(f *Flow) int64 { return int64(len(f.ReqBody) + len(f.RespBody)) }

func (f *Flow) Live() bool { return f.Ended.IsZero() }

func NewStore() *Store {
	return &Store{}
}

func (s *Store) SetNotify(fn func()) {
	if fn == nil {
		s.notify.Store(nil)
		return
	}
	s.notify.Store(&fn)
}

func (s *Store) emit() {
	if p := s.notify.Load(); p != nil {
		(*p)()
	}
}

func (s *Store) Add(f *Flow) *Flow {
	s.mu.Lock()
	s.nextID++
	f.ID = s.nextID
	if f.Started.IsZero() {
		f.Started = time.Now()
	}
	s.flows = append(s.flows, f)
	f.stored = true
	s.bytes += flowBytes(f)
	drop := 0
	for drop < len(s.flows)-1 && (len(s.flows)-drop > MaxFlows || s.bytes > MaxFlowBytes) {
		s.bytes -= flowBytes(s.flows[drop])
		s.flows[drop].stored = false
		drop++
	}
	if drop > 0 {
		s.flows = append(s.flows[:0], s.flows[drop:]...)
		clear(s.flows[len(s.flows):cap(s.flows)])
	}
	s.rev++
	f.rev = s.rev
	s.mu.Unlock()
	s.emit()
	return f
}

func (s *Store) Rev() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rev
}

func (s *Store) Update(f *Flow, fn func()) {
	s.mu.Lock()
	var before int64
	if f != nil && f.stored {
		before = flowBytes(f)
	}
	fn()
	if f != nil && f.stored {
		s.bytes += flowBytes(f) - before
	}
	s.rev++
	if f != nil {
		f.rev = s.rev
	}
	s.mu.Unlock()
	s.emit()
}

func (s *Store) MarkAllEnded() {
	now := time.Now()
	s.mu.Lock()
	for _, f := range s.flows {
		if f.Ended.IsZero() {
			f.Ended = now
		}
	}
	s.rev++
	s.mu.Unlock()
	s.emit()
}

func (s *Store) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.flows)
}

func (s *Store) At(i int) *Flow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if i < 0 || i >= len(s.flows) {
		return nil
	}
	c := cloneFlow(s.flows[i])
	return c
}

func (s *Store) Snapshot() []*Flow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Flow, len(s.flows))
	for i, f := range s.flows {
		out[i] = cloneFlow(f)
	}
	return out
}

func (s *Store) SnapshotMeta() []*Flow {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.metaCache != nil && s.metaRev == s.rev {
		return s.metaCache
	}
	back := make([]Flow, len(s.flows))
	cache := make([]*Flow, len(s.flows))
	for i, f := range s.flows {
		back[i] = *f
		back[i].respMime = strings.ToLower(contentType(f.RespHeaders))
		back[i].ReqBody = nil
		back[i].RespBody = nil
		back[i].ReqHeaders = nil
		back[i].RespHeaders = nil
		cache[i] = &back[i]
	}
	s.metaCache = cache
	s.metaRev = s.rev
	return s.metaCache
}

func (s *Store) FindByID(id uint64) *Flow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, f := range s.flows {
		if f.ID == id {
			if f.Live() {
				return cloneFlow(f)
			}
			c := *f
			c.stored = false
			return &c
		}
	}
	return nil
}

func (s *Store) Refresh(prev *Flow, id uint64) *Flow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, f := range s.flows {
		if f.ID != id {
			continue
		}
		if !f.Live() {
			c := *f
			c.stored = false
			return &c
		}
		if prev == nil || prev.ID != id || prev.rev != f.rev {
			return cloneFlow(f)
		}
		c := *f
		c.stored = false
		c.ReqBody, c.RespBody = prev.ReqBody, prev.RespBody
		c.ReqHeaders, c.RespHeaders = prev.ReqHeaders, prev.RespHeaders
		return &c
	}
	return nil
}

func cloneFlow(f *Flow) *Flow {
	if f == nil {
		return nil
	}
	c := *f
	c.stored = false
	if f.ReqBody != nil {
		c.ReqBody = append([]byte(nil), f.ReqBody...)
	}
	if f.RespBody != nil {
		c.RespBody = append([]byte(nil), f.RespBody...)
	}
	if f.ReqHeaders != nil {
		c.ReqHeaders = append([][2]string(nil), f.ReqHeaders...)
	}
	if f.RespHeaders != nil {
		c.RespHeaders = append([][2]string(nil), f.RespHeaders...)
	}
	return &c
}

func (s *Store) Clear() {
	s.mu.Lock()
	for _, f := range s.flows {
		f.stored = false
	}
	s.flows = nil
	s.bytes = 0
	s.rev++
	s.mu.Unlock()
	s.emit()
}

func (s *Store) Delete(id uint64) {
	s.mu.Lock()
	for i, f := range s.flows {
		if f.ID == id {
			f.stored = false
			s.bytes -= flowBytes(f)
			s.flows = append(s.flows[:i], s.flows[i+1:]...)
			clear(s.flows[len(s.flows):cap(s.flows)])
			break
		}
	}
	s.rev++
	s.mu.Unlock()
	s.emit()
}

func (s *Store) SetAnnotation(id uint64, highlight, comment string) {
	s.mu.Lock()
	for _, f := range s.flows {
		if f.ID == id {
			f.Highlight = highlight
			f.Comment = comment
			break
		}
	}
	s.rev++
	s.mu.Unlock()
	s.emit()
}
