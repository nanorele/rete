package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"rete/internal/ws"
)

type fakeCall struct {
	Session string
	Method  string
	Params  json.RawMessage
}

// fakeBrowser is a debugging endpoint that speaks just enough of the DevTools
// Protocol or WebDriver BiDi envelope to drive a driver without a browser.
type fakeBrowser struct {
	t    *testing.T
	bidi bool
	ln   net.Listener

	mu    sync.Mutex
	conn  *ws.Conn
	calls []fakeCall
	// reply returns the result of a command, or an error message.
	reply func(c fakeCall) (any, string)
	ready chan struct{}
}

func newFakeBrowser(t *testing.T, bidi bool) *fakeBrowser {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeBrowser{t: t, bidi: bidi, ln: ln, ready: make(chan struct{})}
	t.Cleanup(func() {
		_ = ln.Close()
		f.mu.Lock()
		if f.conn != nil {
			_ = f.conn.Close()
		}
		f.mu.Unlock()
	})
	go f.serve()
	return f
}

func (f *fakeBrowser) url() string { return "ws://" + f.ln.Addr().String() + "/session" }

func (f *fakeBrowser) serve() {
	c, err := f.ln.Accept()
	if err != nil {
		return
	}
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		_ = c.Close()
		return
	}
	res, err := ws.Upgrade(c, br, req, ws.UpgradeOptions{})
	if err != nil {
		_ = c.Close()
		return
	}
	f.mu.Lock()
	f.conn = res.Conn
	f.mu.Unlock()
	close(f.ready)
	for {
		op, data, err := res.Conn.ReadMessage()
		if err != nil {
			return
		}
		if op != ws.OpText {
			continue
		}
		var m struct {
			ID        int64           `json:"id"`
			Method    string          `json:"method"`
			Params    json.RawMessage `json:"params"`
			SessionID string          `json:"sessionId"`
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		call := fakeCall{Session: m.SessionID, Method: m.Method, Params: m.Params}
		f.mu.Lock()
		f.calls = append(f.calls, call)
		reply := f.reply
		f.mu.Unlock()
		var result any = map[string]any{}
		errMsg := ""
		if reply != nil {
			if r, e := reply(call); r != nil || e != "" {
				result, errMsg = r, e
			}
		}
		out := map[string]any{"id": m.ID}
		switch {
		case errMsg != "" && f.bidi:
			out["type"], out["error"], out["message"] = "error", "unknown error", errMsg
		case errMsg != "":
			out["error"] = map[string]any{"code": -32000, "message": errMsg}
		default:
			if f.bidi {
				out["type"] = "success"
			}
			out["result"] = result
		}
		f.write(out)
	}
}

func (f *fakeBrowser) write(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		f.t.Errorf("marshal: %v", err)
		return
	}
	f.mu.Lock()
	conn := f.conn
	f.mu.Unlock()
	if conn != nil {
		_ = conn.WriteMessage(ws.OpText, data)
	}
}

// emit pushes an event to the driver.
func (f *fakeBrowser) emit(session, method string, params any) {
	<-f.ready
	m := map[string]any{"method": method, "params": params}
	if f.bidi {
		m["type"] = "event"
	} else if session != "" {
		m["sessionId"] = session
	}
	f.write(m)
}

func (f *fakeBrowser) called(session, method string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.Method == method && c.Session == session {
			return true
		}
	}
	return false
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

type recordedEvents struct {
	mu      sync.Mutex
	changed int
	opened  []*Page
	closed  []*Page
}

func (r *recordedEvents) events() Events {
	return Events{
		PageChanged: func(*Page) { r.mu.Lock(); r.changed++; r.mu.Unlock() },
		PageOpened:  func(p *Page) { r.mu.Lock(); r.opened = append(r.opened, p); r.mu.Unlock() },
		PageClosed:  func(p *Page) { r.mu.Lock(); r.closed = append(r.closed, p); r.mu.Unlock() },
	}
}

func (r *recordedEvents) closedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.closed)
}

// newTestSession builds a session that has no browser process behind it.
func newTestSession(t *testing.T, rec *recordedEvents) *Session {
	t.Helper()
	fwd, err := StartForwarder(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fwd.Close)
	s := &Session{
		log:   NewNetLog(""),
		fwd:   fwd,
		dir:   t.TempDir(),
		done:  make(chan struct{}),
		pages: make(map[string]*Page),
	}
	if rec != nil {
		s.events = rec.events()
	}
	return s
}

func dialFake(t *testing.T, f *fakeBrowser, onEvent func(rpcEvent)) *rpcConn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rpc, err := dialRPC(ctx, f.url(), onEvent)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(rpc.Close)
	return rpc
}
