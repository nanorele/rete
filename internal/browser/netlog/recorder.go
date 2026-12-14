package netlog

import (
	"strings"
	"sync"
	"time"

	"rete/pkg/har"
)

const (
	maxWSMessages  = 2000
	maxWSFrameSize = 256 << 10
)

type Recorder struct {
	log *Log

	mu   sync.Mutex
	reqs map[string]*recRequest
}

type recRequest struct {
	id       uint64
	started  time.Time
	frames   int
	received int64
}

func NewRecorder(log *Log) *Recorder {
	return &Recorder{log: log, reqs: make(map[string]*recRequest)}
}

func skipURL(u string) bool {
	for _, p := range []string{"data:", "blob:", "about:", "chrome:", "chrome-extension:", "chrome-untrusted:", "devtools:", "edge:", "moz-extension:", "resource:", "javascript:"} {
		if strings.HasPrefix(u, p) {
			return true
		}
	}
	return false
}

func (r *Recorder) Begin(key string, e har.Entry) {
	if skipURL(e.Request.URL) {
		return
	}
	now := time.Now()
	if e.StartedDateTime == "" {
		e.StartedDateTime = now.UTC().Format(time.RFC3339Nano)
	}
	id := r.log.Add(e)
	if id == 0 {
		return
	}
	r.mu.Lock()
	r.reqs[key] = &recRequest{id: id, started: now}
	r.mu.Unlock()
}

func (r *Recorder) Has(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reqs[key] != nil
}

func (r *Recorder) Ref(key string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if req := r.reqs[key]; req != nil {
		return req.id
	}
	return 0
}

func (r *Recorder) Amend(id uint64, fn func(e *har.Entry)) {
	r.log.Update(id, fn)
}

func (r *Recorder) Grow(key string, n int64) {
	r.mu.Lock()
	if req := r.reqs[key]; req != nil {
		req.received += n
	}
	r.mu.Unlock()
}

func (r *Recorder) Received(key string) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if req := r.reqs[key]; req != nil {
		return req.received
	}
	return 0
}

func (r *Recorder) Update(key string, fn func(e *har.Entry)) {
	r.mu.Lock()
	req := r.reqs[key]
	r.mu.Unlock()
	if req != nil {
		r.log.Update(req.id, fn)
	}
}

func (r *Recorder) End(key string, fn func(e *har.Entry)) {
	r.mu.Lock()
	req := r.reqs[key]
	delete(r.reqs, key)
	r.mu.Unlock()
	if req == nil {
		return
	}
	elapsed := float64(time.Since(req.started).Nanoseconds()) / 1e6
	r.log.Update(req.id, func(e *har.Entry) {
		if e.Time <= 0 {
			e.Time = elapsed
		}
		if fn != nil {
			fn(e)
		}
	})
	r.log.Finish(req.id)
}

func (r *Recorder) WSFrame(key string, sent bool, opcode int, data string) {
	r.mu.Lock()
	req := r.reqs[key]
	if req != nil {
		req.frames++
		if req.frames > maxWSMessages {
			req = nil
		}
	}
	r.mu.Unlock()
	if req == nil {
		return
	}
	if len(data) > maxWSFrameSize {
		data = data[:maxWSFrameSize]
	}
	kind := "receive"
	if sent {
		kind = "send"
	}
	msg := har.WSMessage{Type: kind, Time: float64(time.Now().UnixMicro()) / 1e6, Opcode: opcode, Data: data}
	r.log.Update(req.id, func(e *har.Entry) {
		e.WebSocketMessages = append(e.WebSocketMessages, msg)
	})
}

func (r *Recorder) Drop() {
	r.mu.Lock()
	clear(r.reqs)
	r.mu.Unlock()
}
