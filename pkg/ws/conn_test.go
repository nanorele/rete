package ws

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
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

func clientConn(t *testing.T, r io.Reader) *Conn {
	t.Helper()
	return &Conn{br: bufio.NewReader(r), isClient: true}
}

func serverConn(t *testing.T, r io.Reader) *Conn {
	t.Helper()
	return &Conn{br: bufio.NewReader(r), isClient: false}
}

func TestConnMaskingDirectionRules(t *testing.T) {
	tests := []struct {
		name     string
		isClient bool
		hdr      Header
		payload  []byte
		wantErr  error
	}{
		{
			name: "client rejects masked server frame", isClient: true,
			hdr:     Header{FIN: true, Opcode: OpText, Masked: true, MaskKey: [4]byte{1, 2, 3, 4}},
			payload: []byte("hi"), wantErr: ErrMaskedFromServer,
		},
		{
			name: "client rejects masked control frame", isClient: true,
			hdr:     Header{FIN: true, Opcode: OpPing, Masked: true, MaskKey: [4]byte{1, 2, 3, 4}},
			payload: []byte("p"), wantErr: ErrMaskedFromServer,
		},
		{
			name: "client accepts unmasked server frame", isClient: true,
			hdr: Header{FIN: true, Opcode: OpText}, payload: []byte("hi"), wantErr: nil,
		},
		{
			name: "server rejects unmasked client data", isClient: false,
			hdr: Header{FIN: true, Opcode: OpText}, payload: []byte("hi"), wantErr: ErrUnmaskedFromClient,
		},
		{
			name: "server rejects unmasked client binary", isClient: false,
			hdr: Header{FIN: true, Opcode: OpBinary}, payload: []byte{1}, wantErr: ErrUnmaskedFromClient,
		},
		{
			name: "server accepts masked client data", isClient: false,
			hdr:     Header{FIN: true, Opcode: OpText, Masked: true, MaskKey: [4]byte{9, 8, 7, 6}},
			payload: []byte("hi"), wantErr: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := frameBytes(t, tt.hdr, tt.payload)
			var c *Conn
			if tt.isClient {
				c = clientConn(t, bytes.NewReader(raw))
			} else {
				c = serverConn(t, bytes.NewReader(raw))
			}
			_, payload, err := c.ReadMessage()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && !bytes.Equal(payload, tt.payload) {
				t.Errorf("payload = %q, want %q", payload, tt.payload)
			}
		})
	}
}

func TestConnReadMessagePropagatesReassemblyErrors(t *testing.T) {
	tests := []struct {
		name    string
		frames  []Header
		bodies  [][]byte
		wantErr error
	}{
		{
			name:    "continuation without open message",
			frames:  []Header{{FIN: true, Opcode: OpContinuation}},
			bodies:  [][]byte{[]byte("orphan")},
			wantErr: ErrUnexpectedContinuation,
		},
		{
			name:    "two open data frames",
			frames:  []Header{{Opcode: OpText}, {Opcode: OpText}},
			bodies:  [][]byte{[]byte("a"), []byte("b")},
			wantErr: ErrUnexpectedDataFrame,
		},
		{
			name:    "rsv1 on continuation",
			frames:  []Header{{Opcode: OpText}, {FIN: true, RSV1: true, Opcode: OpContinuation}},
			bodies:  [][]byte{[]byte("a"), []byte("b")},
			wantErr: ErrUnexpectedRSV1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			for i, h := range tt.frames {
				if err := WriteFrame(&buf, h, tt.bodies[i]); err != nil {
					t.Fatal(err)
				}
			}
			c := clientConn(t, &buf)
			_, _, err := c.ReadMessage()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestConnReadMessageFragmentedWithInterleavedControl(t *testing.T) {
	var buf bytes.Buffer
	write := func(h Header, p []byte) {
		if err := WriteFrame(&buf, h, p); err != nil {
			t.Fatal(err)
		}
	}
	write(Header{Opcode: OpText}, []byte("frag-"))
	write(Header{FIN: true, Opcode: OpPing}, []byte("ping1"))
	write(Header{Opcode: OpContinuation}, []byte("ment-"))
	write(Header{FIN: true, Opcode: OpPong}, []byte("pong1"))
	write(Header{FIN: true, Opcode: OpContinuation}, []byte("end"))

	c := clientConn(t, &buf)
	want := []struct {
		op      Opcode
		payload string
	}{
		{OpPing, "ping1"},
		{OpPong, "pong1"},
		{OpText, "frag-ment-end"},
	}
	for i, w := range want {
		op, p, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
		if op != w.op || string(p) != w.payload {
			t.Errorf("message %d: got op=%v %q, want op=%v %q", i, op, p, w.op, w.payload)
		}
	}
}

func TestConnReadMessageEOF(t *testing.T) {
	c := clientConn(t, bytes.NewReader(nil))
	op, p, err := c.ReadMessage()
	if !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want io.EOF", err)
	}
	if op != 0 || p != nil {
		t.Errorf("got op=%v payload=%v, want zero values", op, p)
	}
}

func TestConnUnderlyingAndClose(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	c, err := NewConn(a, nil, true, ExtParams{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Underlying() != a {
		t.Error("Underlying did not return the wrapped net.Conn")
	}
	if c.isDead() {
		t.Error("fresh conn reported dead")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !c.isDead() {
		t.Error("closed conn not reported dead")
	}
	if err := c.Close(); err != nil {
		t.Errorf("second Close: %v, want nil", err)
	}
	if err := c.WriteMessage(OpText, []byte("x")); !errors.Is(err, ErrConnClosed) {
		t.Errorf("write after close err = %v, want ErrConnClosed", err)
	}
}

func TestConnCloseWithExtensions(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	c, err := NewConn(a, nil, true, ExtParams{Negotiated: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.inflater == nil || c.deflater == nil {
		t.Fatal("expected inflater and deflater to be created")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.inflater.Close(); err != nil {
		t.Errorf("Inflater.Close: %v", err)
	}
	if err := c.deflater.Close(); err != nil {
		t.Errorf("Deflater.Close: %v", err)
	}
}

func TestNewConnCreatesReaderWhenNil(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c, err := NewConn(a, nil, false, ExtParams{})
	if err != nil {
		t.Fatal(err)
	}
	if c.br == nil {
		t.Error("expected bufio.Reader to be created")
	}
	if c.isClient {
		t.Error("isClient should be false")
	}
}

func TestNewConnContextTakeoverDirection(t *testing.T) {
	tests := []struct {
		name          string
		isClient      bool
		ext           ExtParams
		wantReaderNCT bool
		wantWriterNCT bool
	}{
		{"client both off", true, ExtParams{Negotiated: true}, false, false},
		{"client server_nct", true, ExtParams{Negotiated: true, ServerNoContextTakeover: true}, true, false},
		{"client client_nct", true, ExtParams{Negotiated: true, ClientNoContextTakeover: true}, false, true},
		{"server server_nct", false, ExtParams{Negotiated: true, ServerNoContextTakeover: true}, false, true},
		{"server client_nct", false, ExtParams{Negotiated: true, ClientNoContextTakeover: true}, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			c, err := NewConn(a, nil, tt.isClient, tt.ext)
			if err != nil {
				t.Fatal(err)
			}
			if c.inflater.noContext != tt.wantReaderNCT {
				t.Errorf("inflater.noContext = %v, want %v", c.inflater.noContext, tt.wantReaderNCT)
			}
			if c.deflater.noContext != tt.wantWriterNCT {
				t.Errorf("deflater.noContext = %v, want %v", c.deflater.noContext, tt.wantWriterNCT)
			}
		})
	}
}

func TestConnWriteMessageFramesCorrectly(t *testing.T) {
	tests := []struct {
		name     string
		isClient bool
		op       Opcode
		payload  []byte
	}{
		{"client text", true, OpText, []byte("hello")},
		{"client empty", true, OpText, nil},
		{"client binary", true, OpBinary, []byte{0, 1, 2, 255}},
		{"client ping", true, OpPing, []byte("p")},
		{"server text", false, OpText, []byte("hello")},
		{"server close", false, OpClose, MakeClosePayload(CloseNormal, "bye")},
		{"large", true, OpBinary, bytes.Repeat([]byte("z"), 70000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			c, err := NewConn(a, nil, tt.isClient, ExtParams{})
			if err != nil {
				t.Fatal(err)
			}
			errc := make(chan error, 1)
			go func() { errc <- c.WriteMessage(tt.op, tt.payload) }()

			hdr, payload, err := ReadFrame(bufio.NewReader(b))
			if err != nil {
				t.Fatalf("ReadFrame: %v", err)
			}
			if err := <-errc; err != nil {
				t.Fatalf("WriteMessage: %v", err)
			}
			if hdr.Opcode != tt.op {
				t.Errorf("opcode = %v, want %v", hdr.Opcode, tt.op)
			}
			if !hdr.FIN {
				t.Error("FIN not set")
			}
			if hdr.RSV1 {
				t.Error("RSV1 set without deflate")
			}
			wantMask := tt.isClient && len(tt.payload) > 0
			if wantMask && !hdr.Masked {
				t.Error("client frame not masked")
			}
			if !tt.isClient && hdr.Masked {
				t.Error("server frame masked")
			}
			if !bytes.Equal(payload, tt.payload) && !(len(payload) == 0 && len(tt.payload) == 0) {
				t.Errorf("payload len = %d, want %d", len(payload), len(tt.payload))
			}
		})
	}
}

func TestConnWriteMessageSetsRSV1OnlyForDataFrames(t *testing.T) {
	tests := []struct {
		name     string
		op       Opcode
		payload  []byte
		wantRSV1 bool
	}{
		{"text compressed", OpText, bytes.Repeat([]byte("ab"), 200), true},
		{"binary compressed", OpBinary, bytes.Repeat([]byte("cd"), 200), true},
		{"empty text not compressed", OpText, nil, false},
		{"ping not compressed", OpPing, []byte("ping"), false},
		{"pong not compressed", OpPong, []byte("pong"), false},
		{"close not compressed", OpClose, MakeClosePayload(CloseNormal, ""), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			c, err := NewConn(a, nil, true, ExtParams{Negotiated: true})
			if err != nil {
				t.Fatal(err)
			}
			errc := make(chan error, 1)
			go func() { errc <- c.WriteMessage(tt.op, tt.payload) }()
			hdr, _, err := ReadFrame(bufio.NewReader(b))
			if err != nil {
				t.Fatalf("ReadFrame: %v", err)
			}
			if err := <-errc; err != nil {
				t.Fatalf("WriteMessage: %v", err)
			}
			if hdr.RSV1 != tt.wantRSV1 {
				t.Errorf("RSV1 = %v, want %v", hdr.RSV1, tt.wantRSV1)
			}
		})
	}
}

func TestConnWriteMessageOnBrokenPipe(t *testing.T) {
	a, b := net.Pipe()
	_ = b.Close()
	c, err := NewConn(a, nil, true, ExtParams{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.WriteMessage(OpText, []byte("x")); err == nil {
		t.Fatal("expected write error on broken pipe")
	}
}

func TestConnConcurrentWritesAreSerialized(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c, err := NewConn(a, nil, true, ExtParams{})
	if err != nil {
		t.Fatal(err)
	}
	const n = 20
	errc := make(chan error, n)
	for i := range n {
		go func(i int) { errc <- c.WriteMessage(OpText, []byte{byte('a' + i)}) }(i)
	}
	br := bufio.NewReader(b)
	got := make(map[byte]int)
	for range n {
		_, payload, err := ReadFrame(br)
		if err != nil {
			t.Fatalf("ReadFrame: %v", err)
		}
		if len(payload) != 1 {
			t.Fatalf("interleaved frame: payload len %d", len(payload))
		}
		got[payload[0]]++
	}
	for range n {
		if err := <-errc; err != nil {
			t.Fatalf("WriteMessage: %v", err)
		}
	}
	if len(got) != n {
		t.Errorf("got %d distinct payloads, want %d", len(got), n)
	}
}

func TestConnReadMessageDecompresses(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	sc, err := NewConn(server, nil, false, ExtParams{Negotiated: true})
	if err != nil {
		t.Fatal(err)
	}
	cc, err := NewConn(client, nil, true, ExtParams{Negotiated: true})
	if err != nil {
		t.Fatal(err)
	}
	payloads := [][]byte{
		bytes.Repeat([]byte("context takeover "), 50),
		bytes.Repeat([]byte("context takeover "), 50),
		[]byte("short"),
		bytes.Repeat([]byte("different data "), 60),
	}
	errc := make(chan error, 1)
	go func() {
		for _, p := range payloads {
			if err := sc.WriteMessage(OpBinary, p); err != nil {
				errc <- err
				return
			}
		}
		errc <- nil
	}()
	for i, want := range payloads {
		op, got, err := cc.ReadMessage()
		if err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
		if op != OpBinary {
			t.Errorf("message %d: op = %v", i, op)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("message %d: payload mismatch (%d vs %d bytes)", i, len(got), len(want))
		}
	}
	if err := <-errc; err != nil {
		t.Fatalf("writer: %v", err)
	}
}

func TestConnReadMessageInflateError(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c, err := NewConn(a, nil, true, ExtParams{Negotiated: true})
	if err != nil {
		t.Fatal(err)
	}
	raw := frameBytes(t, Header{FIN: true, RSV1: true, Opcode: OpText}, []byte{0xFF, 0xFF, 0xFF, 0xFF})
	c.br = bufio.NewReader(bytes.NewReader(raw))
	if _, _, err := c.ReadMessage(); err == nil {
		t.Fatal("expected inflate error on garbage deflate payload")
	}
}

func TestConnReadMessageDeadlineError(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c, err := NewConn(a, nil, true, ExtParams{})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetReadDeadline(time.Now().Add(time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.ReadMessage(); err == nil {
		t.Fatal("expected read deadline error")
	}
}

func TestEchoPlainText(t *testing.T) {
	addr, stop := startEchoServer(t, UpgradeOptions{})
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := Dial(ctx, "ws://"+addr+"/", DialOptions{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	for _, want := range []string{"hello", "world", "third message"} {
		if err := res.Conn.WriteMessage(OpText, []byte(want)); err != nil {
			t.Fatalf("Write: %v", err)
		}
		op, payload, err := res.Conn.ReadMessage()
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if op != OpText || string(payload) != want {
			t.Errorf("got op=%v %q want OpText %q", op, payload, want)
		}
	}
}

func TestEchoPingPong(t *testing.T) {
	addr, stop := startEchoServer(t, UpgradeOptions{})
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := Dial(ctx, "ws://"+addr+"/", DialOptions{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	if err := res.Conn.WriteMessage(OpPing, []byte("pingdata")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	op, payload, err := res.Conn.ReadMessage()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if op != OpPong || string(payload) != "pingdata" {
		t.Errorf("got op=%v %q", op, payload)
	}
}

func TestEchoClose(t *testing.T) {
	addr, stop := startEchoServer(t, UpgradeOptions{})
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := Dial(ctx, "ws://"+addr+"/", DialOptions{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	if err := res.Conn.WriteClose(CloseNormal, "bye"); err != nil {
		t.Fatalf("WriteClose: %v", err)
	}
	op, payload, err := res.Conn.ReadMessage()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if op != OpClose {
		t.Errorf("op=%v", op)
	}
	code, reason := ParseClosePayload(payload)
	if code != CloseNormal || reason != "bye" {
		t.Errorf("got code=%d reason=%q", code, reason)
	}
}

func TestReadMessageRejectsRSV1WithoutDeflate(t *testing.T) {
	c := clientConn(t, bytes.NewReader([]byte{0xC1, 0x03, 'a', 'b', 'c'}))
	if _, p, err := c.ReadMessage(); !errors.Is(err, ErrReservedBits) {
		t.Fatalf("RSV1 text frame without permessage-deflate: payload %q, err = %v, want ErrReservedBits", p, err)
	}
	c = clientConn(t, bytes.NewReader([]byte{0x41, 0x01, 'a', 0x80, 0x01, 'b'}))
	if _, p, err := c.ReadMessage(); !errors.Is(err, ErrReservedBits) {
		t.Fatalf("RSV1 on the first fragment without permessage-deflate: payload %q, err = %v, want ErrReservedBits", p, err)
	}
	withDeflate, err := NewConn(nopNetConn{}, bufio.NewReader(bytes.NewReader([]byte{0xC9, 0x00})), true, ExtParams{Negotiated: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := withDeflate.ReadMessage(); !errors.Is(err, ErrReservedBits) {
		t.Fatalf("RSV1 on a control frame: err = %v, want ErrReservedBits", err)
	}
}

type nopNetConn struct{ net.Conn }

func (nopNetConn) Write(p []byte) (int, error)      { return len(p), nil }
func (nopNetConn) Close() error                     { return nil }
func (nopNetConn) SetWriteDeadline(time.Time) error { return nil }

func TestReadMessageRejectsRSV2RSV3(t *testing.T) {
	for _, first := range []byte{0xA1, 0x91, 0xB2, 0xA9, 0x98} {
		c := clientConn(t, bytes.NewReader([]byte{first, 0x01, 'x'}))
		if _, _, err := c.ReadMessage(); !errors.Is(err, ErrReservedBits) {
			t.Errorf("first byte %#x: err = %v, want ErrReservedBits", first, err)
		}
	}
}

func TestReadMessageRejectsReservedOpcodes(t *testing.T) {
	for _, op := range []byte{0x3, 0x4, 0x5, 0x6, 0x7, 0xB, 0xC, 0xD, 0xE, 0xF} {
		c := clientConn(t, bytes.NewReader([]byte{0x80 | op, 0x01, 'x'}))
		if got, p, err := c.ReadMessage(); !errors.Is(err, ErrInvalidOpcode) {
			t.Errorf("opcode %#x: got %v %q, err = %v, want ErrInvalidOpcode", op, got, p, err)
		}
	}
	for _, op := range []byte{0x1, 0x2, 0x9, 0xA} {
		c := clientConn(t, bytes.NewReader([]byte{0x80 | op, 0x01, 'x'}))
		if got, p, err := c.ReadMessage(); err != nil || got != Opcode(op) || string(p) != "x" {
			t.Errorf("opcode %#x must still be delivered, got %v %q %v", op, got, p, err)
		}
	}
}

func TestReadMessageRejectsOneByteClosePayload(t *testing.T) {
	bad := map[string][]byte{
		"one byte":         {0x03},
		"code 0":           {0x00, 0x00},
		"code 999":         {0x03, 0xE7},
		"code 1004":        {0x03, 0xEC},
		"code 1005":        {0x03, 0xED},
		"code 1006":        {0x03, 0xEE},
		"code 1015":        {0x03, 0xF7},
		"code 2999":        {0x0B, 0xB7},
		"code 5000":        {0x13, 0x88},
		"reason not utf-8": {0x03, 0xE8, 0xff, 0xfe},
	}
	for name, payload := range bad {
		raw := append([]byte{0x88, byte(len(payload))}, payload...)
		c := clientConn(t, bytes.NewReader(raw))
		if _, _, err := c.ReadMessage(); !errors.Is(err, ErrBadClosePayload) {
			t.Errorf("%s: err = %v, want ErrBadClosePayload", name, err)
		}
	}
	good := map[string][]byte{
		"empty":           {},
		"1000":            {0x03, 0xE8},
		"1001 and reason": append([]byte{0x03, 0xE9}, "bye"...),
		"1011":            {0x03, 0xF3},
		"1014":            {0x03, 0xF6},
		"3000":            {0x0B, 0xB8},
		"4999":            {0x13, 0x87},
	}
	for name, payload := range good {
		raw := append([]byte{0x88, byte(len(payload))}, payload...)
		c := clientConn(t, bytes.NewReader(raw))
		op, p, err := c.ReadMessage()
		if err != nil || op != OpClose || !bytes.Equal(p, payload) {
			t.Errorf("%s: got %v % x %v, want the close frame delivered", name, op, p, err)
		}
	}
}

func TestReadMessageAnswersProtocolViolationWithClose1002(t *testing.T) {
	frames := map[string][]byte{
		"rsv1 without deflate": {0xC1, 0x03, 'a', 'b', 'c'},
		"rsv2":                 {0xA1, 0x01, 'x'},
		"reserved opcode":      {0x83, 0x01, 'x'},
		"one byte close":       {0x88, 0x01, 0x03},
	}
	for name, raw := range frames {
		t.Run(name, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = l.Close() }()
			reply := make(chan []byte, 1)
			go func() {
				peer, err := l.Accept()
				if err != nil {
					reply <- nil
					return
				}
				defer func() { _ = peer.Close() }()
				_, _ = peer.Write(raw)
				_ = peer.SetReadDeadline(time.Now().Add(3 * time.Second))
				hdr, payload, err := ReadFrame(peer)
				if err != nil || hdr.Opcode != OpClose || !hdr.Masked {
					reply <- nil
					return
				}
				reply <- payload
			}()
			nc, err := net.Dial("tcp", l.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			c, err := NewConn(nc, nil, true, ExtParams{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			if _, _, err := c.ReadMessage(); err == nil {
				t.Fatal("the violation must fail the read")
			}
			payload := <-reply
			code, _ := ParseClosePayload(payload)
			if payload == nil || code != CloseProtocolError {
				t.Fatalf("peer received close payload % x (code %d), want code 1002", payload, code)
			}
		})
	}
}
