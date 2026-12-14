package mitm

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func mkWSFrame(op byte, payload []byte, masked bool) []byte {
	var b bytes.Buffer
	b.WriteByte(0x80 | op)
	n := len(payload)
	maskBit := byte(0)
	if masked {
		maskBit = 0x80
	}
	switch {
	case n < 126:
		b.WriteByte(maskBit | byte(n))
	case n < 1<<16:
		b.WriteByte(maskBit | 126)
		var ext [2]byte
		binary.BigEndian.PutUint16(ext[:], uint16(n))
		b.Write(ext[:])
	default:
		b.WriteByte(maskBit | 127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		b.Write(ext[:])
	}
	if masked {
		key := [4]byte{0x11, 0x22, 0x33, 0x44}
		b.Write(key[:])
		enc := append([]byte(nil), payload...)
		for i := range enc {
			enc[i] ^= key[i&3]
		}
		b.Write(enc)
		return b.Bytes()
	}
	b.Write(payload)
	return b.Bytes()
}

type errWriter struct {
	n   int
	max int
}

func (w *errWriter) Write(p []byte) (int, error) {
	w.n++
	if w.n > w.max {
		return 0, errors.New("write refused")
	}
	return len(p), nil
}

func TestPumpWS_LogsFramesAndForwardsRaw(t *testing.T) {
	p := NewProxy(NewStore())

	var stream bytes.Buffer
	stream.Write(mkWSFrame(0x1, []byte("hello"), true))
	stream.Write(mkWSFrame(0x0, []byte("cont"), true))
	stream.Write(mkWSFrame(0x2, bytes.Repeat([]byte("b"), 200), false))
	stream.Write(mkWSFrame(0x8, []byte{0x03, 0xe8}, false))
	stream.Write(mkWSFrame(0x1, []byte("after-close"), false))

	raw := append([]byte(nil), stream.Bytes()...)
	var out bytes.Buffer
	p.pumpWS(bufio.NewReader(bytes.NewReader(raw)), &out, 42, "wss://x/y", true)

	closeEnd := len(mkWSFrame(0x1, []byte("hello"), true)) +
		len(mkWSFrame(0x0, []byte("cont"), true)) +
		len(mkWSFrame(0x2, bytes.Repeat([]byte("b"), 200), false)) +
		len(mkWSFrame(0x8, []byte{0x03, 0xe8}, false))
	if !bytes.Equal(out.Bytes(), raw[:closeEnd]) {
		t.Fatalf("forwarded bytes mismatch: got %d want %d", out.Len(), closeEnd)
	}

	msgs := p.WS.Snapshot()
	if len(msgs) != 4 {
		t.Fatalf("want 4 logged frames (stray continuation and close included), got %d", len(msgs))
	}
	if msgs[0].Opcode != 0x1 || string(msgs[0].Payload) != "hello" {
		t.Errorf("frame 0: op=%x payload=%q", msgs[0].Opcode, msgs[0].Payload)
	}
	if !msgs[0].ToServer || msgs[0].FlowID != 42 || msgs[0].URL != "wss://x/y" {
		t.Errorf("frame 0 metadata wrong: %+v", msgs[0])
	}
	if msgs[1].Opcode != 0x0 || string(msgs[1].Payload) != "cont" {
		t.Errorf("frame 1: a continuation outside a fragmented message is logged as is, got op=%x payload=%q", msgs[1].Opcode, msgs[1].Payload)
	}
	if msgs[2].Opcode != 0x2 || len(msgs[2].Payload) != 200 {
		t.Errorf("frame 2: op=%x len=%d", msgs[2].Opcode, len(msgs[2].Payload))
	}
	if msgs[3].Opcode != 0x8 {
		t.Errorf("frame 3 should be close, got %x", msgs[3].Opcode)
	}
}

func TestPumpWS_StopsOnReadError(t *testing.T) {
	p := NewProxy(NewStore())
	truncated := mkWSFrame(0x1, []byte("hello"), false)
	truncated = truncated[:len(truncated)-2]

	var out bytes.Buffer
	p.pumpWS(bufio.NewReader(bytes.NewReader(truncated)), &out, 1, "wss://x", false)
	if p.WS.Len() != 0 {
		t.Fatalf("truncated frame must not be logged, got %d", p.WS.Len())
	}
}

func TestPumpWS_StopsOnWriteError(t *testing.T) {
	p := NewProxy(NewStore())
	var stream bytes.Buffer
	stream.Write(mkWSFrame(0x1, []byte("one"), false))
	stream.Write(mkWSFrame(0x1, []byte("two"), false))
	stream.Write(mkWSFrame(0x1, []byte("three"), false))

	w := &errWriter{max: 1}
	p.pumpWS(bufio.NewReader(bytes.NewReader(stream.Bytes())), w, 7, "wss://x", false)
	if p.WS.Len() != 1 {
		t.Fatalf("want exactly 1 logged frame before the write error, got %d", p.WS.Len())
	}
}

func TestPumpWS_ExtendedLengthFrames(t *testing.T) {
	p := NewProxy(NewStore())
	big := bytes.Repeat([]byte("z"), 70000)
	var stream bytes.Buffer
	stream.Write(mkWSFrame(0x2, big, false))
	stream.Write(mkWSFrame(0x8, nil, false))

	var out bytes.Buffer
	p.pumpWS(bufio.NewReader(bytes.NewReader(stream.Bytes())), &out, 3, "wss://big", false)

	msgs := p.WS.Snapshot()
	if len(msgs) != 2 {
		t.Fatalf("want 2 messages, got %d", len(msgs))
	}
	if len(msgs[0].Payload) != len(big) {
		t.Errorf("64-bit length frame payload truncated: %d", len(msgs[0].Payload))
	}
}

func wsFrame(opcode byte, payload []byte, mask bool) []byte {
	var b bytes.Buffer
	b.WriteByte(0x80 | opcode)
	n := len(payload)
	maskBit := byte(0)
	if mask {
		maskBit = 0x80
	}
	switch {
	case n < 126:
		b.WriteByte(maskBit | byte(n))
	case n < 65536:
		b.WriteByte(maskBit | 126)
		var ext [2]byte
		binary.BigEndian.PutUint16(ext[:], uint16(n))
		b.Write(ext[:])
	default:
		b.WriteByte(maskBit | 127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		b.Write(ext[:])
	}
	key := [4]byte{0xAA, 0xBB, 0xCC, 0xDD}
	if mask {
		b.Write(key[:])
		for i, c := range payload {
			b.WriteByte(c ^ key[i%4])
		}
		return b.Bytes()
	}
	b.Write(payload)
	return b.Bytes()
}

func TestReadWSFrame(t *testing.T) {
	cases := []struct {
		name    string
		opcode  byte
		payload []byte
		mask    bool
	}{
		{"short-text", 0x1, []byte("hello"), false},
		{"short-masked", 0x1, []byte("hello"), true},
		{"binary", 0x2, []byte{0, 1, 2, 3}, false},
		{"empty", 0x9, nil, false},
		{"medium", 0x1, bytes.Repeat([]byte("x"), 300), false},
		{"medium-masked", 0x1, bytes.Repeat([]byte("y"), 300), true},
		{"large", 0x2, bytes.Repeat([]byte("z"), 70000), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			frame := wsFrame(c.opcode, c.payload, c.mask)
			r := bufio.NewReader(bytes.NewReader(frame))
			var wire bytes.Buffer
			head, payload, err := relayWSFrame(r, &wire)
			if err != nil {
				t.Fatalf("relayWSFrame: %v", err)
			}
			if head.opcode != c.opcode || !head.fin || head.masked != c.mask || head.length != uint64(len(c.payload)) {
				t.Errorf("head = %+v, want opcode %#x", head, c.opcode)
			}
			if !bytes.Equal(payload, c.payload) && !(len(payload) == 0 && len(c.payload) == 0) {
				t.Errorf("payload len = %d, want %d", len(payload), len(c.payload))
			}
			if !bytes.Equal(wire.Bytes(), frame) {
				t.Errorf("the relayed bytes must reproduce the wire bytes exactly (%d vs %d)", wire.Len(), len(frame))
			}
		})
	}
}

func TestReadWSFrame_Truncated(t *testing.T) {
	full := wsFrame(0x1, []byte("hello"), false)
	for n := 0; n < len(full); n++ {
		r := bufio.NewReader(bytes.NewReader(full[:n]))
		if _, _, err := relayWSFrame(r, io.Discard); err == nil {
			t.Errorf("truncated frame of %d bytes must error", n)
		}
	}
}

func TestRelayWSFrame_RejectsReservedLengthBit(t *testing.T) {
	var b bytes.Buffer
	b.WriteByte(0x82)
	b.WriteByte(127)
	var ext [8]byte
	binary.BigEndian.PutUint64(ext[:], 1<<63|5)
	b.Write(ext[:])
	b.WriteString("hello")
	r := bufio.NewReader(bytes.NewReader(b.Bytes()))
	var wire bytes.Buffer
	if _, _, err := relayWSFrame(r, &wire); err == nil {
		t.Error("a 64-bit length with the top bit set must be rejected")
	} else if !strings.Contains(err.Error(), "reserved bit") {
		t.Errorf("unexpected error: %v", err)
	}
	if wire.Len() != 0 {
		t.Errorf("nothing of an invalid frame may be forwarded, got %d bytes", wire.Len())
	}
}

func TestRelayWSFrame_HugeDeclaredLengthStreamsWithoutBuffering(t *testing.T) {
	var b bytes.Buffer
	b.WriteByte(0x82)
	b.WriteByte(127)
	var ext [8]byte
	binary.BigEndian.PutUint64(ext[:], 1<<40)
	b.Write(ext[:])
	b.Write(bytes.Repeat([]byte("d"), 100000))
	r := bufio.NewReader(bytes.NewReader(b.Bytes()))
	var wire bytes.Buffer
	if _, _, err := relayWSFrame(r, &wire); err == nil {
		t.Fatal("the stream ends long before the declared length, an error is expected")
	}
	if wire.Len() < 2*wsRelayChunk || !bytes.HasPrefix(b.Bytes(), wire.Bytes()) {
		t.Errorf("complete chunks must be forwarded as they arrive, got %d of %d bytes", wire.Len(), b.Len())
	}
}

func readTestWSFrame(r io.Reader) (op byte, fin bool, payload []byte, err error) {
	var hdr [2]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return 0, false, nil, err
	}
	fin = hdr[0]&0x80 != 0
	op = hdr[0] & 0x0f
	n := uint64(hdr[1] & 0x7f)
	switch n {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(r, ext[:]); err != nil {
			return 0, false, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(r, ext[:]); err != nil {
			return 0, false, nil, err
		}
		n = binary.BigEndian.Uint64(ext[:])
	}
	var key [4]byte
	masked := hdr[1]&0x80 != 0
	if masked {
		if _, err = io.ReadFull(r, key[:]); err != nil {
			return 0, false, nil, err
		}
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(r, payload); err != nil {
		return 0, false, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= key[i&3]
		}
	}
	return op, fin, payload, nil
}

type wsRig struct {
	p    *Proxy
	conn *tls.Conn
	br   *bufio.Reader
	resp *http.Response
}

func newWSRig(t *testing.T, serve func(c net.Conn, br *bufio.Reader)) *wsRig {
	t.Helper()
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := ca.LeafFor("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{*leaf}})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				if _, err := http.ReadRequest(br); err != nil {
					return
				}
				serve(c, br)
			}()
		}
	}()

	p := NewProxy(NewStore())
	p.SetCA(ca)
	p.SetIntercept(true)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	interceptDialRoots = pool

	raw, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = raw.Close()
		p.Stop()
		_ = l.Close()
		interceptDialRoots = nil
	})
	_ = raw.SetDeadline(time.Now().Add(20 * time.Second))
	target := l.Addr().String()
	if _, err := io.WriteString(raw, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	connectResp, err := http.ReadResponse(bufio.NewReader(raw), nil)
	if err != nil || connectResp.StatusCode != 200 {
		t.Fatalf("CONNECT failed: %v %v", connectResp, err)
	}
	conn := tls.Client(raw, &tls.Config{ServerName: "127.0.0.1", RootCAs: pool})
	if err := conn.Handshake(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET /socket HTTP/1.1\r\nHost: "+target+"\r\n"+
		"Upgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("read upgrade response: %v", err)
	}
	return &wsRig{p: p, conn: conn, br: br, resp: resp}
}

const wsSwitching = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"

func TestWSCloseHandshakeIsClean(t *testing.T) {
	rig := newWSRig(t, func(c net.Conn, br *bufio.Reader) {
		_, _ = io.WriteString(c, wsSwitching)
		for {
			op, _, payload, err := readTestWSFrame(br)
			if err != nil {
				return
			}
			if op == 0x8 {
				time.Sleep(100 * time.Millisecond)
				_, _ = c.Write(mkWSFrame(0x8, payload, false))
				return
			}
		}
	})
	if rig.resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade status = %d", rig.resp.StatusCode)
	}
	if _, err := rig.conn.Write(mkWSFrame(0x8, []byte{0x03, 0xe8}, true)); err != nil {
		t.Fatal(err)
	}
	op, _, payload, err := readTestWSFrame(rig.br)
	if err != nil {
		t.Fatalf("the connection dropped before the server's close frame arrived: %v", err)
	}
	if op != 0x8 || !bytes.Equal(payload, []byte{0x03, 0xe8}) {
		t.Fatalf("got op=%#x payload=%v, want the echoed close 1000", op, payload)
	}
	if _, _, _, err := readTestWSFrame(rig.br); err == nil {
		t.Fatal("the connection must end after the close handshake")
	}
	msgs := rig.p.WS.Snapshot()
	closes := 0
	for _, m := range msgs {
		if m.Opcode == 0x8 {
			closes++
		}
	}
	if closes != 2 {
		t.Errorf("both close frames must be logged, got %d in %+v", closes, msgs)
	}
}

func TestWSCloseWithoutReplyEndsAfterGrace(t *testing.T) {
	prev := wsCloseGrace
	wsCloseGrace = 150 * time.Millisecond
	defer func() { wsCloseGrace = prev }()
	rig := newWSRig(t, func(c net.Conn, br *bufio.Reader) {
		_, _ = io.WriteString(c, wsSwitching)
		_, _ = io.Copy(io.Discard, br)
	})
	if _, err := rig.conn.Write(mkWSFrame(0x8, nil, true)); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_ = rig.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, _, err := readTestWSFrame(rig.br); err == nil {
		t.Fatal("no frame is expected from a silent server")
	}
	if waited := time.Since(start); waited > 3*time.Second {
		t.Fatalf("a peer that never answers the close must be cut off after the grace period, waited %v", waited)
	}
}

func TestWSLargeFrameForwarded(t *testing.T) {
	const size = 9 << 20
	rig := newWSRig(t, func(c net.Conn, br *bufio.Reader) {
		_, _ = io.WriteString(c, wsSwitching)
		for {
			op, _, payload, err := readTestWSFrame(br)
			if err != nil {
				return
			}
			if _, err := c.Write(mkWSFrame(op, payload, false)); err != nil {
				return
			}
		}
	})
	big := make([]byte, size)
	for i := range big {
		big[i] = byte(i * 7)
	}
	go func() { _, _ = rig.conn.Write(mkWSFrame(0x2, big, true)) }()
	op, _, payload, err := readTestWSFrame(rig.br)
	if err != nil {
		t.Fatalf("a 9 MiB frame broke the connection: %v", err)
	}
	if op != 0x2 || !bytes.Equal(payload, big) {
		t.Fatalf("echo mismatch: op=%#x len=%d", op, len(payload))
	}
	deadline := time.Now().Add(2 * time.Second)
	for rig.p.WS.Len() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	msgs := rig.p.WS.Snapshot()
	if len(msgs) != 2 {
		t.Fatalf("both directions must be logged, got %d", len(msgs))
	}
	for _, m := range msgs {
		if len(m.Payload) != 1<<20 || !bytes.Equal(m.Payload, big[:1<<20]) {
			t.Errorf("the log keeps the first MiB of the unmasked payload, got %d bytes", len(m.Payload))
		}
	}
}

func TestWSNon101ResponseBodyForwarded(t *testing.T) {
	const body = `{"error":"auth"}`
	rig := newWSRig(t, func(c net.Conn, _ *bufio.Reader) {
		_, _ = io.WriteString(c, "HTTP/1.1 401 Unauthorized\r\nContent-Type: application/json\r\nContent-Length: "+
			strconv.Itoa(len(body))+"\r\n\r\n"+body)
	})
	if rig.resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rig.resp.StatusCode)
	}
	got, err := io.ReadAll(rig.resp.Body)
	if err != nil || string(got) != body {
		t.Fatalf("client body = %q, err = %v; want the upstream body", got, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	var wsFlow *Flow
	for time.Now().Before(deadline) {
		for _, f := range rig.p.Store.Snapshot() {
			if f.WebSocket && f.StatusCode == http.StatusUnauthorized && !f.Ended.IsZero() {
				wsFlow = f
			}
		}
		if wsFlow != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if wsFlow == nil || string(wsFlow.RespBody) != body {
		t.Fatalf("the refused upgrade must be recorded with its body: %+v", wsFlow)
	}
}

func TestPumpWSAssemblesFragmentedMessage(t *testing.T) {
	p := NewProxy(NewStore())
	first := mkWSFrame(0x1, []byte("hel"), true)
	first[0] &^= 0x80
	middle := mkWSFrame(0x0, []byte("lo "), true)
	middle[0] &^= 0x80
	var stream bytes.Buffer
	stream.Write(first)
	stream.Write(middle)
	stream.Write(mkWSFrame(0x9, []byte("ping"), true))
	stream.Write(mkWSFrame(0x0, []byte("world"), true))
	stream.Write(mkWSFrame(0x8, nil, true))
	raw := append([]byte(nil), stream.Bytes()...)

	var out bytes.Buffer
	p.pumpWS(bufio.NewReader(bytes.NewReader(raw)), &out, 5, "wss://frag.example.com/", true)
	if !bytes.Equal(out.Bytes(), raw) {
		t.Fatal("fragments must be forwarded byte for byte")
	}
	msgs := p.WS.Snapshot()
	if len(msgs) != 3 {
		t.Fatalf("want ping, the assembled text message and close, got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].Opcode != 0x9 || string(msgs[0].Payload) != "ping" {
		t.Errorf("message 0 = %#x %q", msgs[0].Opcode, msgs[0].Payload)
	}
	if msgs[1].Opcode != 0x1 || string(msgs[1].Payload) != "hello world" {
		t.Errorf("message 1 = %#x %q, want the whole fragmented text", msgs[1].Opcode, msgs[1].Payload)
	}
	if msgs[2].Opcode != 0x8 {
		t.Errorf("message 2 = %#x, want close", msgs[2].Opcode)
	}
}
