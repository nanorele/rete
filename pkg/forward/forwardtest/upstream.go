package forwardtest

import (
	"bufio"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
)

type HTTPUpstream struct {
	ln       net.Listener
	User     string
	Pass     string
	TLSPort  string
	Tunnels  atomic.Int64
	Requests atomic.Int64
}

func NewHTTPUpstream(t testing.TB, user, pass string) *HTTPUpstream {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u := &HTTPUpstream{ln: ln, User: user, Pass: pass}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go u.handle(c)
		}
	}()
	return u
}

func (u *HTTPUpstream) Host() string {
	host, _, _ := net.SplitHostPort(u.ln.Addr().String())
	return host
}

func (u *HTTPUpstream) Port() int {
	_, port, _ := net.SplitHostPort(u.ln.Addr().String())
	n, _ := strconv.Atoi(port)
	return n
}

func (u *HTTPUpstream) handle(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(u.User+":"+u.Pass))
	if u.User != "" && req.Header.Get("Proxy-Authorization") != want {
		_, _ = io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n")
		return
	}
	if req.Method != http.MethodConnect {
		u.Requests.Add(1)
		req.RequestURI = ""
		req.Header.Del("Proxy-Authorization")
		req.Header.Del("Proxy-Connection")
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
			return
		}
		resp.Close = true
		_ = resp.Write(c)
		_ = resp.Body.Close()
		return
	}
	if _, port, _ := net.SplitHostPort(req.Host); u.TLSPort != "" && port != u.TLSPort {
		_, _ = io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
		return
	}
	remote, err := net.Dial("tcp", req.Host)
	if err != nil {
		_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
		return
	}
	defer remote.Close()
	u.Tunnels.Add(1)
	_, _ = io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
	go func() { _, _ = io.Copy(remote, br) }()
	_, _ = io.Copy(c, remote)
}
