package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"rete/internal/ws"
)

var errRPCClosed = errors.New("browser connection closed")

// rpcError is a failure reported by the browser for one command.
type rpcError struct {
	Method  string
	Message string
}

func (e *rpcError) Error() string { return e.Method + ": " + e.Message }

type rpcEvent struct {
	Session string
	Method  string
	Params  json.RawMessage
}

type rpcReply struct {
	result json.RawMessage
	err    error
}

// rpcConn is a JSON command/event channel over a WebSocket. It carries both
// the Chrome DevTools Protocol and WebDriver BiDi: their envelopes differ only
// in how replies and errors are tagged.
type rpcConn struct {
	conn *ws.Conn

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan rpcReply
	closed  bool
	done    chan struct{}

	evMu    sync.Mutex
	evCond  *sync.Cond
	evQueue []rpcEvent
	evStop  bool
}

type rpcWire struct {
	ID        int64           `json:"id,omitempty"`
	Type      string          `json:"type,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     json.RawMessage `json:"error,omitempty"`
	Message   string          `json:"message,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

// dialRPC connects to a browser debugging endpoint. Events are delivered to
// onEvent one at a time, in order, on a goroutine of their own, so a handler
// may issue commands.
func dialRPC(ctx context.Context, url string, onEvent func(rpcEvent)) (*rpcConn, error) {
	res, err := ws.Dial(ctx, url, ws.DialOptions{DialTimeout: 10 * time.Second})
	if err != nil {
		return nil, err
	}
	c := &rpcConn{
		conn:    res.Conn,
		pending: make(map[int64]chan rpcReply),
		done:    make(chan struct{}),
	}
	c.evCond = sync.NewCond(&c.evMu)
	go c.readLoop()
	go c.eventLoop(onEvent)
	return c, nil
}

func (c *rpcConn) Done() <-chan struct{} { return c.done }

func (c *rpcConn) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	pending := c.pending
	c.pending = make(map[int64]chan rpcReply)
	c.mu.Unlock()
	_ = c.conn.Close()
	for _, ch := range pending {
		ch <- rpcReply{err: errRPCClosed}
	}
	c.evMu.Lock()
	c.evStop = true
	c.evCond.Broadcast()
	c.evMu.Unlock()
	close(c.done)
}

func (c *rpcConn) readLoop() {
	defer c.Close()
	for {
		op, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		switch op {
		case ws.OpClose:
			return
		case ws.OpPing:
			_ = c.conn.WriteMessage(ws.OpPong, data)
			continue
		case ws.OpText, ws.OpBinary:
		default:
			continue
		}
		var m rpcWire
		if err := json.Unmarshal(data, &m); err != nil {
			continue
		}
		if m.ID != 0 && (m.Method == "" || m.Type == "success" || m.Type == "error") {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- rpcReply{result: m.Result, err: wireError(&m)}
			}
			continue
		}
		if m.Method == "" {
			continue
		}
		c.evMu.Lock()
		c.evQueue = append(c.evQueue, rpcEvent{Session: m.SessionID, Method: m.Method, Params: m.Params})
		c.evCond.Signal()
		c.evMu.Unlock()
	}
}

func wireError(m *rpcWire) error {
	if len(m.Error) == 0 || string(m.Error) == "null" {
		return nil
	}
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(m.Error, &obj) == nil && obj.Message != "" {
		return errors.New(obj.Message)
	}
	var code string
	if json.Unmarshal(m.Error, &code) == nil && code != "" {
		if m.Message != "" {
			return fmt.Errorf("%s: %s", code, m.Message)
		}
		return errors.New(code)
	}
	return errors.New(string(m.Error))
}

func (c *rpcConn) eventLoop(onEvent func(rpcEvent)) {
	for {
		c.evMu.Lock()
		for len(c.evQueue) == 0 && !c.evStop {
			c.evCond.Wait()
		}
		if c.evStop {
			c.evMu.Unlock()
			return
		}
		batch := c.evQueue
		c.evQueue = nil
		c.evMu.Unlock()
		if onEvent == nil {
			continue
		}
		for _, ev := range batch {
			onEvent(ev)
		}
	}
}

func (c *rpcConn) send(session, method string, params any) (int64, chan rpcReply, error) {
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return 0, nil, err
		}
		raw = b
	} else {
		raw = json.RawMessage("{}")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, nil, errRPCClosed
	}
	c.nextID++
	id := c.nextID
	ch := make(chan rpcReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	data, err := json.Marshal(rpcWire{ID: id, Method: method, Params: raw, SessionID: session})
	if err == nil {
		err = c.conn.WriteMessage(ws.OpText, data)
	}
	if err != nil {
		c.forget(id)
		return 0, nil, err
	}
	return id, ch, nil
}

func (c *rpcConn) forget(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// Call sends a command and waits for its reply, decoding the result into out
// when out is not nil.
func (c *rpcConn) Call(ctx context.Context, session, method string, params, out any) error {
	id, ch, err := c.send(session, method, params)
	if err != nil {
		return err
	}
	select {
	case r := <-ch:
		if r.err != nil {
			if errors.Is(r.err, errRPCClosed) {
				return r.err
			}
			return &rpcError{Method: method, Message: r.err.Error()}
		}
		if out != nil && len(r.result) > 0 {
			return json.Unmarshal(r.result, out)
		}
		return nil
	case <-ctx.Done():
		c.forget(id)
		return ctx.Err()
	}
}

// Post sends a command without waiting for the reply.
func (c *rpcConn) Post(session, method string, params any) {
	_, _, _ = c.send(session, method, params)
}
