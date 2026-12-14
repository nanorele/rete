package tlstap

import (
	"bufio"
	"bytes"
	"io"
	"testing"
	"time"

	"rete/pkg/har"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"
)

func waitEntries(t *testing.T, r *tapRig, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(r.rec.entries()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d entries begun, want %d", len(r.rec.entries()), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func runPlainConn(t *testing.T, r *tapRig, requests []string, answer string) {
	t.Helper()
	c := r.tap.newConn("example.test:80", nil)
	done := make(chan struct{})
	go func() {
		c.run()
		close(done)
	}()
	for _, req := range requests {
		_, _ = io.WriteString(c.up, req)
	}
	waitEntries(t, r, len(requests))
	_, _ = io.WriteString(c.down, answer)
	c.up.close()
	c.down.close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the tap goroutines of a failed connection are still running")
	}
}

const upgradeRequest = "GET /ws HTTP/1.1\r\nHost: example.test\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"

func TestServeH1UpgradeErrorDoesNotLeak(t *testing.T) {
	r := newTapRig(t)
	runPlainConn(t, r, []string{upgradeRequest}, "HTTP/1.1 10")
	r.rec.mu.Lock()
	defer r.rec.mu.Unlock()
	for _, k := range r.rec.keys {
		if r.rec.reqs[k].open {
			t.Errorf("entry %s was left open", k)
		}
	}
}

func TestServeH1ErrorBeforeQueuedUpgradeDoesNotLeak(t *testing.T) {
	r := newTapRig(t)
	runPlainConn(t, r, []string{"GET /a HTTP/1.1\r\nHost: example.test\r\n\r\n", upgradeRequest}, "HTTP/1.1 10")
	r.rec.mu.Lock()
	defer r.rec.mu.Unlock()
	for _, k := range r.rec.keys {
		if r.rec.reqs[k].open {
			t.Errorf("entry %s was left open", k)
		}
	}
}

func h2Headers(t *testing.T, fr *http2.Framer, id uint32, end bool, fields ...string) {
	t.Helper()
	var block bytes.Buffer
	enc := hpack.NewEncoder(&block)
	for i := 0; i+1 < len(fields); i += 2 {
		if err := enc.WriteField(hpack.HeaderField{Name: fields[i], Value: fields[i+1]}); err != nil {
			t.Fatal(err)
		}
	}
	if err := fr.WriteHeaders(http2.HeadersFrameParam{StreamID: id, BlockFragment: block.Bytes(), EndHeaders: true, EndStream: end}); err != nil {
		t.Fatal(err)
	}
}

func TestH2StreamErrorKeepsOtherStreams(t *testing.T) {
	r := newTapRig(t)
	c := r.tap.newConn("example.test:443", nil)
	var up, down bytes.Buffer
	cf := http2.NewFramer(&up, nil)
	cf.AllowIllegalWrites = true
	for _, id := range []uint32{1, 3} {
		h2Headers(t, cf, id, true, ":method", "GET", ":scheme", "https", ":authority", "example.test", ":path", "/s"+string(rune('0'+id)))
	}
	sf := http2.NewFramer(&down, nil)
	sf.AllowIllegalWrites = true
	h2Headers(t, sf, 1, false, ":status", "200", "X-Bad", "upper")
	h2Headers(t, sf, 3, false, ":status", "200", "content-type", "text/plain")
	if err := sf.WriteData(3, true, []byte("third")); err != nil {
		t.Fatal(err)
	}
	c.serveH2(bufio.NewReader(&up), bufio.NewReader(&down))
	es := r.rec.entries()
	if len(es) != 2 {
		t.Fatalf("entries = %+v", es)
	}
	var first, third har.Entry
	for _, e := range es {
		if e.Request.URL == "https://example.test/s1" {
			first = e
		} else {
			third = e
		}
	}
	if third.Response.Status != 200 || third.Response.Content.Text != "third" {
		t.Errorf("stream 3 recorded as %d %q %q after a stream error on stream 1", third.Response.Status, third.Response.StatusText, third.Response.Content.Text)
	}
	if first.Response.Status != 0 || first.Response.StatusText == "" || first.Response.StatusText == "connection closed" {
		t.Errorf("stream 1 recorded as %d %q, want its own stream error", first.Response.Status, first.Response.StatusText)
	}
}
