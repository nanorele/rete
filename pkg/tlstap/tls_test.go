package tlstap

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTapHelloRetryRequestKeepsConnection(t *testing.T) {
	r := newTapRig(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(tapHandler))
	srv.TLS = &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{tls.CurveP384},
		NextProtos:       []string{"http/1.1"},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	c := r.client(t, srv, &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{tls.X25519, tls.CurveP384},
	})
	started := time.Now()
	resp, err := c.Get(srv.URL + "/doc?q=1")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.TLS == nil || !resp.TLS.HelloRetryRequest {
		t.Fatal("the handshake went through without a HelloRetryRequest")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		es := r.rec.entries()
		if len(es) == 1 && es[0].Response.Status == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the request after a HelloRetryRequest was not recorded within %v: %+v", time.Since(started), es)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := r.rec.entries()[0].Response.Content.Text; got != `{"hello":"world"}` {
		t.Errorf("body after a HelloRetryRequest = %q", got)
	}
}

func TestDecodeServerCompatCCSBeforeHelloDoesNotBlock(t *testing.T) {
	r := newTapRig(t)
	c := r.tap.newConn("example.test:443", nil)
	done := make(chan struct{})
	go func() {
		c.decode(false)
		close(done)
	}()
	hrr := append([]byte{2, 0, 0, 38, 3, 3}, helloRetryRandom...)
	hrr = append(hrr, 0, 0x13, 0x01, 0)
	rec := append([]byte{recHandshake, 3, 3, 0, byte(len(hrr))}, hrr...)
	_, _ = c.down.Write(rec)
	_, _ = c.down.Write([]byte{recChangeCipher, 3, 3, 0, 1, 1})
	c.down.close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the server direction waited for its own ServerHello on a compatibility ChangeCipherSpec")
	}
	c.up.mu.Lock()
	broken := c.up.broken
	c.up.mu.Unlock()
	if broken {
		t.Error("the connection was failed by a compatibility ChangeCipherSpec")
	}
}
