package rpc

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"rete/internal/browser/rpc/rpctest"
)

func TestRPCCallDecodesResultAndErrors(t *testing.T) {
	for _, bidi := range []bool{false, true} {
		f := rpctest.New(t, bidi)
		f.SetReply(func(c rpctest.Call) (any, string) {
			switch c.Method {
			case "ok":
				return map[string]any{"value": 42, "session": c.Session}, ""
			case "bad":
				return nil, "it broke"
			}
			return nil, ""
		})
		rpc := dialFake(t, f, nil)
		ctx := context.Background()

		var res struct {
			Value   int    `json:"value"`
			Session string `json:"session"`
		}
		if err := rpc.Call(ctx, "S1", "ok", map[string]any{"a": 1}, &res); err != nil {
			t.Fatalf("bidi=%v ok: %v", bidi, err)
		}
		if res.Value != 42 || res.Session != "S1" {
			t.Errorf("bidi=%v result = %+v", bidi, res)
		}

		err := rpc.Call(ctx, "", "bad", nil, nil)
		var rerr *Error
		if !errors.As(err, &rerr) || rerr.Method != "bad" || !strings.Contains(rerr.Message, "it broke") {
			t.Errorf("bidi=%v error = %v", bidi, err)
		}
	}
}

func TestRPCEventsArriveInOrderAndMayIssueCommands(t *testing.T) {
	f := rpctest.New(t, false)
	var mu sync.Mutex
	var got []string
	var rpc *Conn
	ready := make(chan struct{})
	rpc = dialFake(t, f, func(ev Event) {
		<-ready
		_ = rpc.Call(context.Background(), ev.Session, "echo", nil, nil)
		mu.Lock()
		got = append(got, ev.Session+":"+ev.Method)
		mu.Unlock()
	})
	close(ready)
	for i := 0; i < 20; i++ {
		f.Emit("S", "Evt."+string(rune('a'+i)), map[string]any{})
	}
	eventually(t, "all events", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 20
	})
	mu.Lock()
	defer mu.Unlock()
	for i, g := range got {
		if want := "S:Evt." + string(rune('a'+i)); g != want {
			t.Fatalf("event %d = %q, want %q", i, g, want)
		}
	}
}

func TestRPCCloseUnblocksPendingCalls(t *testing.T) {
	f := rpctest.New(t, false)
	hold := make(chan struct{})
	f.SetReply(func(c rpctest.Call) (any, string) {
		if c.Method == "hang" {
			<-hold
		}
		return nil, ""
	})
	defer close(hold)
	rpc := dialFake(t, f, nil)
	errc := make(chan error, 1)
	go func() { errc <- rpc.Call(context.Background(), "", "hang", nil, nil) }()
	eventually(t, "the call to reach the browser", func() bool { return f.Called("", "hang") })
	rpc.Close()
	select {
	case err := <-errc:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("err = %v, want errRPCClosed", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("call still blocked after Close")
	}
	select {
	case <-rpc.Done():
	default:
		t.Fatal("Done not closed")
	}
	if err := rpc.Call(context.Background(), "", "after", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("call after close = %v", err)
	}
}

func TestRPCCallHonoursContext(t *testing.T) {
	f := rpctest.New(t, false)
	hold := make(chan struct{})
	f.SetReply(func(rpctest.Call) (any, string) { <-hold; return nil, "" })
	defer close(hold)
	rpc := dialFake(t, f, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if err := rpc.Call(ctx, "", "slow", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}

func TestRPCCallThatTimedOutLeavesNothingPending(t *testing.T) {
	f := rpctest.New(t, false)
	hold := make(chan struct{})
	f.SetReply(func(rpctest.Call) (any, string) { <-hold; return nil, "" })
	defer close(hold)
	rpc := dialFake(t, f, nil)
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		err := rpc.Call(ctx, "", "slow", nil, nil)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want deadline exceeded", err)
		}
	}
	rpc.mu.Lock()
	pending := len(rpc.pending)
	rpc.mu.Unlock()
	if pending != 0 {
		t.Fatalf("%d calls are still pending after they gave up: each one is kept until the connection closes", pending)
	}
}

func dialFake(t *testing.T, f *rpctest.Browser, onEvent func(Event)) *Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, f.URL(), onEvent)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(c.Close)
	return c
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
