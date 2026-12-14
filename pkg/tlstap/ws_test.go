package tlstap

import (
	"bufio"
	"bytes"
	"compress/flate"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/pkg/har"
)

func wsFrameBytes(op int, fin, rsv1 bool, payload []byte, mask []byte) []byte {
	b0 := byte(op)
	if fin {
		b0 |= 0x80
	}
	if rsv1 {
		b0 |= 0x40
	}
	out := []byte{b0}
	m := byte(0)
	if mask != nil {
		m = 0x80
	}
	switch n := len(payload); {
	case n < 126:
		out = append(out, m|byte(n))
	case n < 1<<16:
		out = append(out, m|126, byte(n>>8), byte(n))
	default:
		out = append(out, m|127)
		out = binary.BigEndian.AppendUint64(out, uint64(n))
	}
	if mask != nil {
		out = append(out, mask...)
		p := append([]byte(nil), payload...)
		for i := range p {
			p[i] ^= mask[i%4]
		}
		return append(out, p...)
	}
	return append(out, payload...)
}

type deflater struct {
	buf bytes.Buffer
	w   *flate.Writer
}

func newDeflater() *deflater {
	d := &deflater{}
	d.w, _ = flate.NewWriter(&d.buf, flate.BestSpeed)
	return d
}

func (d *deflater) message(p []byte) []byte {
	d.buf.Reset()
	_, _ = d.w.Write(p)
	_ = d.w.Flush()
	return bytes.TrimSuffix(append([]byte(nil), d.buf.Bytes()...), []byte{0, 0, 0xff, 0xff})
}

func wsMessages(e har.Entry) []string {
	var out []string
	for _, m := range e.WebSocketMessages {
		dir := "<"
		if m.Sent() {
			dir = ">"
		}
		out = append(out, dir+strconv.Itoa(m.Opcode)+":"+m.Data)
	}
	return out
}

func TestWSDirParsesFragmentedMaskedAndCompressed(t *testing.T) {
	r := newTapRig(t)
	r.tap.rec.Begin("ws", har.Entry{Request: har.Request{Method: "GET", URL: "wss://x/"}})
	client, server := newWSPair(r.tap, "ws", "permessage-deflate; client_no_context_takeover")
	mask := []byte{1, 2, 3, 4}
	var stream []byte
	stream = append(stream, wsFrameBytes(1, false, false, []byte("hel"), mask)...)
	stream = append(stream, wsFrameBytes(9, true, false, []byte("ping"), mask)...)
	stream = append(stream, wsFrameBytes(0, true, false, []byte("lo"), mask)...)
	stream = append(stream, wsFrameBytes(2, true, false, []byte{0, 1, 2, 255}, mask)...)
	for i := 0; i < len(stream); i += 3 {
		client.feed(stream[i:min(i+3, len(stream))])
	}
	d := newDeflater()
	for _, msg := range []string{"compressed one", "compressed one again", strings.Repeat("z", 70000)} {
		server.feed(wsFrameBytes(1, true, true, d.message([]byte(msg)), nil))
	}
	r.tap.rec.End("ws", nil)
	es := r.rec.entries()
	if len(es) != 1 {
		t.Fatalf("entries = %d", len(es))
	}
	got := wsMessages(es[0])
	want := []string{">1:hello", ">2:" + base64.StdEncoding.EncodeToString([]byte{0, 1, 2, 255}), "<1:compressed one", "<1:compressed one again"}
	if len(got) < len(want) {
		t.Fatalf("messages = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("message %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func wsServer(t *testing.T) *httptest.Server {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "no", http.StatusBadRequest)
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: x\r\nSec-WebSocket-Extensions: permessage-deflate\r\n\r\n")
		_ = rw.Flush()
		d := newDeflater()
		for i := 0; i < 2; i++ {
			head := make([]byte, 2)
			if _, err := io.ReadFull(rw, head); err != nil {
				return
			}
			n := int(head[1] & 0x7f)
			body := make([]byte, 4+n)
			if _, err := io.ReadFull(rw, body); err != nil {
				return
			}
			for j := 0; j < n; j++ {
				body[4+j] ^= body[j%4]
			}
			_, _ = rw.Write(wsFrameBytes(1, true, true, d.message(append([]byte("echo:"), body[4:]...)), nil))
			_ = rw.Flush()
		}
	}))
	srv.TLS = &tls.Config{NextProtos: []string{"http/1.1"}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestTapRecordsWebSocketOverTLS(t *testing.T) {
	r := newTapRig(t)
	srv := wsServer(t)
	host := strings.TrimPrefix(srv.URL, "https://")
	raw, err := net.Dial("tcp", r.fwd.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	_, _ = io.WriteString(raw, "CONNECT "+host+" HTTP/1.1\r\nHost: "+host+"\r\n\r\n")
	br := bufio.NewReader(raw)
	if resp, err := http.ReadResponse(br, nil); err != nil || resp.StatusCode != 200 {
		t.Fatalf("CONNECT failed: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	tc := tls.Client(raw, &tls.Config{RootCAs: pool, ServerName: "127.0.0.1", KeyLogWriter: r.keylog, NextProtos: []string{"http/1.1"}})
	_, _ = io.WriteString(tc, "GET /chat HTTP/1.1\r\nHost: "+host+"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Extensions: permessage-deflate\r\n\r\n")
	tr := bufio.NewReader(tc)
	resp, err := http.ReadResponse(tr, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade failed: %v", err)
	}
	for _, msg := range []string{"one", "two"} {
		_, _ = tc.Write(wsFrameBytes(1, true, false, []byte(msg), []byte{9, 8, 7, 6}))
		head := make([]byte, 2)
		if _, err := io.ReadFull(tr, head); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(tr, make([]byte, int(head[1]&0x7f))); err != nil {
			t.Fatal(err)
		}
	}
	_ = tc.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		es := r.rec.entries()
		if len(es) == 1 && len(es[0].WebSocketMessages) == 4 && es[0].Time > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	es := r.rec.entries()
	if len(es) != 1 {
		t.Fatalf("entries = %+v", es)
	}
	e := es[0]
	if e.Request.URL != "wss://"+host+"/chat" || e.Response.Status != http.StatusSwitchingProtocols {
		t.Errorf("handshake recorded as %s → %d", e.Request.URL, e.Response.Status)
	}
	var sent, received []string
	for _, m := range wsMessages(e) {
		if strings.HasPrefix(m, ">") {
			sent = append(sent, m)
		} else {
			received = append(received, m)
		}
	}
	if strings.Join(sent, "|") != ">1:one|>1:two" || strings.Join(received, "|") != "<1:echo:one|<1:echo:two" {
		t.Errorf("sent %q, received %q", sent, received)
	}
}

func TestWSFrameNegativeLengthDoesNotPanic(t *testing.T) {
	for _, tc := range []struct {
		name  string
		frame []byte
	}{
		{"unmasked minus 100", []byte{0x82, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x9c}},
		{"masked minus 5", []byte{0x82, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfb, 1, 2, 3, 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTapRig(t)
			r.tap.rec.Begin("ws", har.Entry{Request: har.Request{Method: "GET", URL: "wss://example.test/"}})
			_, server := newWSPair(r.tap, "ws", "")
			if n, err := server.Write(tc.frame); n != len(tc.frame) || err != nil {
				t.Fatalf("write = %d %v", n, err)
			}
			for i := 0; i < 3; i++ {
				_, _ = server.Write(wsFrameBytes(1, true, false, []byte("after the broken frame"), nil))
			}
			if len(server.buf) != 0 || server.skip != 0 {
				t.Errorf("a broken stream kept %d buffered bytes and skip %d", len(server.buf), server.skip)
			}
			r.tap.rec.End("ws", nil)
			if got := wsMessages(r.rec.entries()[0]); len(got) != 0 {
				t.Errorf("garbage frames recorded after a broken length: %q", got)
			}
		})
	}
}

func TestWSOversizedControlFrameKeepsFragmentedMessage(t *testing.T) {
	r := newTapRig(t)
	r.tap.rec.Begin("ws", har.Entry{Request: har.Request{Method: "GET", URL: "wss://example.test/"}})
	_, server := newWSPair(r.tap, "ws", "")
	server.feed(wsFrameBytes(1, false, false, []byte("hel"), nil))
	big := wsMaxMessage + 10
	head := binary.BigEndian.AppendUint64([]byte{0x89, 127}, uint64(big))
	server.feed(head)
	chunk := make([]byte, 64<<10)
	for left := big; left > 0; {
		n := min(left, len(chunk))
		server.feed(chunk[:n])
		left -= n
	}
	server.feed(wsFrameBytes(0, true, false, []byte("lo"), nil))
	server.feed(wsFrameBytes(1, true, false, []byte("next"), nil))
	r.tap.rec.End("ws", nil)
	got := strings.Join(wsMessages(r.rec.entries()[0]), "|")
	if got != "<1:hello|<1:next" {
		t.Errorf("messages around an oversized control frame = %q", got)
	}
}
