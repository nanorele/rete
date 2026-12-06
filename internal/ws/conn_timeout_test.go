package ws

import (
	"errors"
	"net"
	"testing"
	"time"
)

func TestConnWriteTimeoutUnblocksStalledWrite(t *testing.T) {
	a, b := net.Pipe()
	defer func() { _ = b.Close() }()
	c, err := NewConn(a, nil, true, ExtParams{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetWriteTimeout(100 * time.Millisecond)

	done := make(chan error, 1)
	go func() { done <- c.WriteMessage(OpBinary, make([]byte, 1<<20)) }()
	select {
	case err := <-done:
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Fatalf("WriteMessage to a peer that never reads returned %v, want a timeout", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("WriteMessage is still blocked 5s after a 100ms write timeout")
	}
	if err := c.WriteMessage(OpText, []byte("x")); !errors.Is(err, ErrConnClosed) {
		t.Errorf("after a timed-out (partial) frame the connection must be closed, got %v", err)
	}
}
