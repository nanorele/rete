package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"rete/pkg/ws"
)

var ErrClosed = errors.New("browser connection closed")

type Error struct {
	Method  string
	Message string
}

func (e *Error) Error() string { return e.Method + ": " + e.Message }

type Event struct {
	Session string
	Method  string
	Params  json.RawMessage
}

type reply struct {
	result json.RawMessage
	err    error
}

type Conn struct {
	conn *ws.Conn

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan reply
	closed  bool
	done    chan struct{}

	evMu    sync.Mutex
	evCond  *sync.Cond
	evQueue []Event
	evStop  bool
}

type wire struct {
	ID        int64           `json:"id,omitempty"`
	Type      string          `json:"type,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     json.RawMessage `json:"error,omitempty"`
	Message   string          `json:"message,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

func Dial(ctx context.Context, url string, onEvent func(Event)) (*Conn, error) {
	res, err := ws.Dial(ctx, url, ws.DialOptions{DialTimeout: 10 * time.Second})
	if err != nil {
		return nil, err
	}
	c := &Conn{
		conn:    res.Conn,
		pending: make(map[int64]chan reply),
		done:    make(chan struct{}),
	}
	c.evCond = sync.NewCond(&c.evMu)
	go c.readLoop()
	go c.eventLoop(onEvent)
	return c, nil
}

func (c *Conn) Done() <-chan struct{} { return c.done }

func (c *Conn) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	pending := c.pending
	c.pending = make(map[int64]chan reply)
	c.mu.Unlock()
	_ = c.conn.Close()
	for _, ch := range pending {
		ch <- reply{err: ErrClosed}
	}
	c.evMu.Lock()
	c.evStop = true
	c.evCond.Broadcast()
	c.evMu.Unlock()
	close(c.done)
}

func (c *Conn) readLoop() {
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
		var m wire
		if err := json.Unmarshal(data, &m); err != nil {
			continue
		}
		if m.ID != 0 && (m.Method == "" || m.Type == "success" || m.Type == "error") {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- reply{result: m.Result, err: wireError(&m)}
			}
			continue
		}
		if m.Method == "" {
			continue
		}
		c.evMu.Lock()
		c.evQueue = append(c.evQueue, Event{Session: m.SessionID, Method: m.Method, Params: m.Params})
		c.evCond.Signal()
		c.evMu.Unlock()
	}
}

func wireError(m *wire) error {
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
			return errors.New(code + ": " + m.Message)
		}
		return errors.New(code)
	}
	return errors.New(string(m.Error))
}

func (c *Conn) eventLoop(onEvent func(Event)) {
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

func (c *Conn) send(session, method string, params any) (int64, chan reply, error) {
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
		return 0, nil, ErrClosed
	}
	c.nextID++
	id := c.nextID
	ch := make(chan reply, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	data, err := json.Marshal(wire{ID: id, Method: method, Params: raw, SessionID: session})
	if err == nil {
		err = c.conn.WriteMessage(ws.OpText, data)
	}
	if err != nil {
		c.forget(id)
		return 0, nil, err
	}
	return id, ch, nil
}

func (c *Conn) forget(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Conn) Call(ctx context.Context, session, method string, params, out any) error {
	id, ch, err := c.send(session, method, params)
	if err != nil {
		return err
	}
	select {
	case r := <-ch:
		if r.err != nil {
			if errors.Is(r.err, ErrClosed) {
				return r.err
			}
			return &Error{Method: method, Message: r.err.Error()}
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

func (c *Conn) Post(session, method string, params any) {
	_, _, _ = c.send(session, method, params)
}
