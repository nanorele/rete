package browser

import (
	"encoding/base64"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"rete/internal/har"
)

const (
	maxWSMessages  = 2000
	maxWSFrameSize = 256 << 10
)

// recorder turns the network events of a browser session into journal
// entries. Requests are tracked by a driver-chosen key until they finish.
type recorder struct {
	log *NetLog

	mu   sync.Mutex
	reqs map[string]*recRequest
}

type recRequest struct {
	id       uint64
	started  time.Time
	frames   int
	received int64
}

func newRecorder(log *NetLog) *recorder {
	return &recorder{log: log, reqs: make(map[string]*recRequest)}
}

// skipURL reports whether a request is browser-internal noise rather than
// network traffic.
func skipURL(u string) bool {
	for _, p := range []string{"data:", "blob:", "about:", "chrome:", "chrome-extension:", "chrome-untrusted:", "devtools:", "edge:", "moz-extension:", "resource:", "javascript:"} {
		if strings.HasPrefix(u, p) {
			return true
		}
	}
	return false
}

func (r *recorder) begin(key string, e har.Entry) {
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

func (r *recorder) has(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reqs[key] != nil
}

func (r *recorder) grow(key string, n int64) {
	r.mu.Lock()
	if req := r.reqs[key]; req != nil {
		req.received += n
	}
	r.mu.Unlock()
}

func (r *recorder) received(key string) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if req := r.reqs[key]; req != nil {
		return req.received
	}
	return 0
}

func (r *recorder) update(key string, fn func(e *har.Entry)) {
	r.mu.Lock()
	req := r.reqs[key]
	r.mu.Unlock()
	if req != nil {
		r.log.Update(req.id, fn)
	}
}

// end closes a request: its duration is stamped and the entry is written to
// the journal file.
func (r *recorder) end(key string, fn func(e *har.Entry)) {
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

func (r *recorder) wsFrame(key string, sent bool, opcode int, data string) {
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

// drop forgets every request still in flight, leaving the entries as they
// are. It is used when the browser goes away.
func (r *recorder) drop() {
	r.mu.Lock()
	clear(r.reqs)
	r.mu.Unlock()
}

func sortedHeaders(m map[string]string) []har.Header {
	if len(m) == 0 {
		return nil
	}
	out := make([]har.Header, 0, len(m))
	for k, v := range m {
		for _, line := range strings.Split(v, "\n") {
			out = append(out, har.Header{Name: k, Value: line})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Name, out[j].Name
		ap, bp := strings.HasPrefix(a, ":"), strings.HasPrefix(b, ":")
		if ap != bp {
			return ap
		}
		return strings.ToLower(a) < strings.ToLower(b)
	})
	return out
}

func headerValue(hs []har.Header, name string) string {
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func queryOf(rawURL string) []har.Header {
	i := strings.IndexByte(rawURL, '?')
	if i < 0 {
		return nil
	}
	q := rawURL[i+1:]
	if j := strings.IndexByte(q, '#'); j >= 0 {
		q = q[:j]
	}
	if q == "" {
		return nil
	}
	var out []har.Header
	for _, part := range strings.Split(q, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		out = append(out, har.Header{Name: k, Value: v})
	}
	return out
}

// setBody stores a response body on an entry, as text when it is valid UTF-8
// and base64 otherwise. Bodies over the cap are dropped; only their size is
// kept.
func setBody(e *har.Entry, body []byte) {
	e.Response.Content.Size = int64(len(body))
	if len(body) == 0 || len(body) > MaxBodyBytes {
		e.Response.Content.Text = ""
		e.Response.Content.Encoding = ""
		return
	}
	if utf8.Valid(body) {
		e.Response.Content.Text = string(body)
		e.Response.Content.Encoding = ""
		return
	}
	e.Response.Content.Text = base64.StdEncoding.EncodeToString(body)
	e.Response.Content.Encoding = "base64"
}

// setBodyEncoded stores a body the browser already delivered as text or
// base64, without decoding it when it fits.
func setBodyEncoded(e *har.Entry, data string, isBase64 bool) {
	if !isBase64 {
		e.Response.Content.Size = int64(len(data))
		if len(data) > MaxBodyBytes {
			return
		}
		e.Response.Content.Text = data
		e.Response.Content.Encoding = ""
		return
	}
	size := base64.StdEncoding.DecodedLen(len(data))
	if size > MaxBodyBytes+2 {
		e.Response.Content.Size = int64(size)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		e.Response.Content.Size = int64(size)
		e.Response.Content.Text = data
		e.Response.Content.Encoding = "base64"
		return
	}
	setBody(e, raw)
}
