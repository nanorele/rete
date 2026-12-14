package mitm

import (
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	UpstreamAuto   = "auto"
	UpstreamManual = "manual"
)

const (
	TLSDecrypt = "decrypt"
	TLSTunnel  = "tunnel"
)

const (
	StatusWaiting  = "waiting"
	StatusProxying = "proxying"
	StatusError    = "error"
)

type Target struct {
	Domain       string
	Upstream     string
	UpstreamAddr string
	TLS          string
	Delay        time.Duration
	DoH          bool

	status  string
	lastErr string
	reqs    int64
}

type TargetView struct {
	Target
	Status   string
	LastErr  string
	Requests int64
}

type Targets struct {
	mu     sync.RWMutex
	list   []*Target
	notify atomic.Pointer[func()]
}

func NewTargets() *Targets { return &Targets{} }

func (t *Targets) SetNotify(fn func()) {
	if fn == nil {
		t.notify.Store(nil)
		return
	}
	t.notify.Store(&fn)
}

func (t *Targets) emit() {
	if p := t.notify.Load(); p != nil {
		(*p)()
	}
}

func normalizeDomain(d string) string {
	d = strings.ToLower(strings.TrimSpace(d))
	d = strings.TrimSuffix(d, ".")
	if h, _, err := net.SplitHostPort(d); err == nil {
		d = h
	}
	return d
}

func (t *Targets) Add(tg *Target) bool {
	d := normalizeDomain(tg.Domain)
	if !ValidDomain(d) {
		return false
	}
	t.mu.Lock()
	for _, e := range t.list {
		if e.Domain == d {
			t.mu.Unlock()
			return false
		}
	}
	tg.Domain = d
	if tg.Upstream == "" {
		tg.Upstream = UpstreamAuto
	}
	if tg.TLS == "" {
		tg.TLS = TLSDecrypt
	}
	tg.status = StatusWaiting
	t.list = append(t.list, tg)
	t.mu.Unlock()
	t.emit()
	return true
}

func (t *Targets) Update(domain string, edit func(*Target)) {
	d := normalizeDomain(domain)
	t.mu.Lock()
	for _, e := range t.list {
		if e.Domain == d {
			edit(e)
			break
		}
	}
	t.mu.Unlock()
	t.emit()
}

func (t *Targets) Remove(domain string) {
	d := normalizeDomain(domain)
	t.mu.Lock()
	for i, e := range t.list {
		if e.Domain == d {
			t.list = append(t.list[:i], t.list[i+1:]...)
			break
		}
	}
	t.mu.Unlock()
	t.emit()
}

func (t *Targets) Len() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.list)
}

func (t *Targets) Snapshot() []TargetView {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]TargetView, len(t.list))
	for i, e := range t.list {
		out[i] = TargetView{
			Target:   *e,
			Status:   e.status,
			LastErr:  e.lastErr,
			Requests: e.reqs,
		}
	}
	return out
}

func (t *Targets) Match(host string) (*Target, bool) {
	h := normalizeDomain(host)
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, e := range t.list {
		if domainMatches(e.Domain, h) {
			cp := *e
			return &cp, true
		}
	}
	return nil, false
}

func (t *Targets) findLocked(domain string) *Target {
	for _, e := range t.list {
		if e.Domain == domain {
			return e
		}
	}
	return nil
}

func (t *Targets) markRequest(domain string) {
	t.mu.Lock()
	if tg := t.findLocked(domain); tg != nil {
		tg.reqs++
		tg.status = StatusProxying
		tg.lastErr = ""
	}
	t.mu.Unlock()
	t.emit()
}

func (t *Targets) markError(domain, err string) {
	t.mu.Lock()
	if tg := t.findLocked(domain); tg != nil {
		tg.status = StatusError
		tg.lastErr = err
	}
	t.mu.Unlock()
	t.emit()
}

func domainMatches(pattern, host string) bool {
	if pattern == host {
		return true
	}
	if strings.HasPrefix(pattern, "*.") {
		suffix := pattern[1:]
		return strings.HasSuffix(host, suffix) && host != suffix[1:]
	}
	return false
}

func ValidDomain(s string) bool {
	s = normalizeDomain(s)
	if s == "" || len(s) > 253 {
		return false
	}
	if strings.HasPrefix(s, "*.") {
		s = s[2:]
	}
	if s == "" {
		return false
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-'
			if !ok {
				return false
			}
		}
		if l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
	}
	return true
}

func HostsLine(domain string) string {
	d := normalizeDomain(domain)
	d = strings.TrimPrefix(d, "*.")
	return "127.0.0.1    " + d
}
