package rpctest

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"testing"

	"rete/pkg/ws"
)

type Call struct {
	Session string
	Method  string
	Params  json.RawMessage
}

type Browser struct {
	t    testing.TB
	bidi bool
	ln   net.Listener

	mu    sync.Mutex
	conn  *ws.Conn
	calls []Call
	reply func(c Call) (any, string)
	ready chan struct{}
}

func New(t testing.TB, bidi bool) *Browser {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &Browser{t: t, bidi: bidi, ln: ln, ready: make(chan struct{})}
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

func (f *Browser) URL() string { return "ws://" + f.ln.Addr().String() + "/session" }

func (f *Browser) Addr() string { return f.ln.Addr().String() }

func (f *Browser) SetReply(fn func(c Call) (any, string)) {
	f.mu.Lock()
	f.reply = fn
	f.mu.Unlock()
}

func (f *Browser) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

func (f *Browser) Called(session, method string) bool {
	for _, c := range f.Calls() {
		if c.Method == method && c.Session == session {
			return true
		}
	}
	return false
}

func (f *Browser) Emit(session, method string, params any) {
	<-f.ready
	m := map[string]any{"method": method, "params": params}
	if f.bidi {
		m["type"] = "event"
	} else if session != "" {
		m["sessionId"] = session
	}
	f.Write(m)
}

func (f *Browser) Write(v any) {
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

func (f *Browser) serve() {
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
		call := Call{Session: m.SessionID, Method: m.Method, Params: m.Params}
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
		f.Write(out)
	}
}
