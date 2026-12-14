package mitm

import (
	"context"
	"sync"
	"sync/atomic"
)

const (
	HeldRequest  = "request"
	HeldResponse = "response"
)

type Interceptor struct {
	on       atomic.Bool
	catchAll atomic.Bool
	doResp   atomic.Bool

	mu     sync.Mutex
	queue  []*Held
	nextID uint64
	notify atomic.Pointer[func()]
}

type Held struct {
	ID     uint64
	FlowID uint64
	Kind   string
	Method string
	URL    string
	Host   string
	Src    string
	Raw    []byte

	resume chan heldResult
}

type heldResult struct {
	edited []byte
	drop   bool
}

func NewInterceptor() *Interceptor { return &Interceptor{} }

func (in *Interceptor) SetNotify(fn func()) {
	if fn == nil {
		in.notify.Store(nil)
		return
	}
	in.notify.Store(&fn)
}

func (in *Interceptor) emit() {
	if fn := in.notify.Load(); fn != nil {
		(*fn)()
	}
}

func (in *Interceptor) SetOn(on bool) {
	in.mu.Lock()
	in.on.Store(on)
	var q []*Held
	if !on {
		q = in.queue
		in.queue = nil
	}
	in.mu.Unlock()
	for _, h := range q {
		h.resume <- heldResult{edited: h.Raw, drop: false}
	}
	in.emit()
}
func (in *Interceptor) On() bool { return in.on.Load() }

func (in *Interceptor) SetInterceptResponses(on bool) { in.doResp.Store(on) }
func (in *Interceptor) InterceptResponses() bool      { return in.doResp.Load() }

func (in *Interceptor) Len() int {
	in.mu.Lock()
	defer in.mu.Unlock()
	return len(in.queue)
}

func (in *Interceptor) Queue() []*Held {
	in.mu.Lock()
	defer in.mu.Unlock()
	out := make([]*Held, len(in.queue))
	copy(out, in.queue)
	return out
}

func (in *Interceptor) Hold(h *Held) ([]byte, bool) {
	return in.HoldContext(context.Background(), h)
}

func (in *Interceptor) HoldContext(ctx context.Context, h *Held) ([]byte, bool) {
	if ctx.Err() != nil {
		if !in.on.Load() {
			return h.Raw, false
		}
		return h.Raw, true
	}
	h.resume = make(chan heldResult, 1)
	in.mu.Lock()
	if !in.on.Load() {
		in.mu.Unlock()
		return h.Raw, false
	}
	in.nextID++
	h.ID = in.nextID
	in.queue = append(in.queue, h)
	in.mu.Unlock()
	in.emit()

	select {
	case res := <-h.resume:
		return res.edited, res.drop
	case <-ctx.Done():
		in.resolve(h.ID, nil, true)
		res := <-h.resume
		return res.edited, res.drop
	}
}

func (in *Interceptor) dropAll() {
	in.mu.Lock()
	q := in.queue
	in.queue = nil
	in.mu.Unlock()
	if len(q) == 0 {
		return
	}
	for _, h := range q {
		h.resume <- heldResult{edited: h.Raw, drop: true}
	}
	in.emit()
}

func (in *Interceptor) resolve(id uint64, edited []byte, drop bool) {
	in.mu.Lock()
	var found *Held
	for i, h := range in.queue {
		if h.ID == id {
			found = h
			in.queue = append(in.queue[:i], in.queue[i+1:]...)
			break
		}
	}
	in.mu.Unlock()
	if found != nil {
		if edited == nil {
			edited = found.Raw
		}
		found.resume <- heldResult{edited: edited, drop: drop}
		in.emit()
	}
}

func (in *Interceptor) Forward(id uint64, edited []byte) { in.resolve(id, edited, false) }

func (in *Interceptor) Drop(id uint64) { in.resolve(id, nil, true) }
