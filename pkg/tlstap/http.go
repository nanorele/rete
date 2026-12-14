package tlstap

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"rete/pkg/har"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"
)

const h2Preface = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"

func (c *tapConn) serveHTTP() {
	up := bufio.NewReaderSize(c.upPlain, 64<<10)
	down := bufio.NewReaderSize(c.downPlain, 64<<10)
	head, err := up.Peek(len(h2Preface))
	if err == nil && string(head) == h2Preface {
		_, _ = up.Discard(len(h2Preface))
		c.serveH2(up, down)
		return
	}
	if err != nil && len(head) == 0 {
		_, _ = io.Copy(io.Discard, down)
		return
	}
	c.serveH1(up, down)
}

func (c *tapConn) begin(key string, method, url, proto string, headers []har.Header, bodySize int64) {
	c.t.begin(key, c.ip, method, url, proto, headers, bodySize)
}

func (t *Tap) begin(key, ip, method, url, proto string, headers []har.Header, bodySize int64) {
	e := har.Entry{
		PageRef:         t.pageRef,
		ServerIPAddress: ip,
		Request: har.Request{
			Method:      method,
			URL:         url,
			HTTPVersion: proto,
			Headers:     headers,
			QueryString: har.QueryOf(url),
			BodySize:    bodySize,
		},
	}
	e.Request.PostData.MimeType = har.HeaderValue(headers, "Content-Type")
	t.rec.Begin(key, e)
	if t.navigate != nil && strings.EqualFold(har.HeaderValue(headers, "Sec-Fetch-Dest"), "document") &&
		strings.EqualFold(har.HeaderValue(headers, "Sec-Fetch-Mode"), "navigate") {
		t.navigate(url)
	}
}

type bodyTap struct {
	r     io.ReadCloser
	limit int64
	buf   bytes.Buffer
	total int64
	over  bool
}

func (c *bodyTap) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.total += int64(n)
	if !c.over {
		if int64(c.buf.Len()+n) > c.limit {
			c.over = true
			c.buf.Reset()
		} else {
			c.buf.Write(p[:n])
		}
	}
	return n, err
}

func (c *bodyTap) Close() error { return c.r.Close() }

type plainRecord struct {
	t    *Tap
	key  string
	post *bodyTap
	body *bodyTap
}

func (t *Tap) Record(req *http.Request) (wrap func(*http.Response), done func(*http.Response, error)) {
	r := t.recordPlain(req)
	return r.wrap, r.done
}

func (t *Tap) recordPlain(req *http.Request) *plainRecord {
	r := &plainRecord{t: t, key: "tap:http:" + strconv.FormatUint(t.seq.Add(1), 10)}
	headers := headerList(req.Header)
	if req.Host != "" {
		headers = append([]har.Header{{Name: "Host", Value: req.Host}}, headers...)
	}
	t.begin(r.key, "", req.Method, req.URL.String(), "http/1.1", headers, req.ContentLength)
	if req.Body != nil && req.Body != http.NoBody {
		r.post = &bodyTap{r: req.Body, limit: maxPostData}
		req.Body = r.post
	}
	return r
}

func (r *plainRecord) wrap(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	r.body = &bodyTap{r: resp.Body, limit: maxBody}
	resp.Body = r.body
}

func (r *plainRecord) done(resp *http.Response, err error) {
	tr := &tapResponse{}
	if err != nil || resp == nil {
		if err != nil {
			tr.failed = err.Error()
		}
	} else {
		tr.status, tr.proto, tr.headers = resp.StatusCode, "http/1.1", headerList(resp.Header)
		if r.body != nil {
			tr.total, tr.over = r.body.total, r.body.over
			if !tr.over {
				tr.body = r.body.buf.Bytes()
			}
		}
	}
	var post string
	if r.post != nil && !r.post.over {
		post = r.post.buf.String()
	}
	r.t.rec.End(r.key, func(e *har.Entry) {
		if post != "" {
			e.Request.PostData.Text = post
		}
		applyTapResponse(e, tr)
	})
}

type tapResponse struct {
	status  int
	proto   string
	headers []har.Header
	body    []byte
	total   int64
	over    bool
	failed  string
}

func applyTapResponse(e *har.Entry, r *tapResponse) {
	if r.status == 0 {
		if e.Response.Status == 0 {
			e.Response.StatusText = r.failed
		}
		return
	}
	e.Response.Status = r.status
	e.Response.StatusText = http.StatusText(r.status)
	e.Response.HTTPVersion = r.proto
	e.Response.Headers = r.headers
	e.Response.Content.MimeType = har.HeaderValue(r.headers, "Content-Type")
	e.Response.BodySize = r.total
	if r.status >= 300 && r.status < 400 {
		e.Response.RedirectURL = har.HeaderValue(r.headers, "Location")
	}
	if r.over {
		e.Response.Content.Size = r.total
		return
	}
	body, ok := decodeBody(har.HeaderValue(r.headers, "Content-Encoding"), r.body)
	if !ok {
		e.Response.Content.Size = r.total
		return
	}
	har.SetBody(e, body, maxBody)
}

func decodeBody(encoding string, raw []byte) ([]byte, bool) {
	var rd io.Reader = bytes.NewReader(raw)
	encs := strings.Split(strings.ToLower(encoding), ",")
	for i := len(encs) - 1; i >= 0; i-- {
		switch strings.TrimSpace(encs[i]) {
		case "", "identity":
		case "gzip", "x-gzip":
			z, err := gzip.NewReader(rd)
			if err != nil {
				return nil, false
			}
			rd = z
		case "deflate":
			data, err := io.ReadAll(io.LimitReader(rd, maxBody+1))
			if err != nil {
				return nil, false
			}
			if z, err := zlib.NewReader(bytes.NewReader(data)); err == nil {
				rd = z
			} else {
				rd = flate.NewReader(bytes.NewReader(data))
			}
		case "br":
			rd = brotli.NewReader(rd)
		case "zstd":
			z, err := zstd.NewReader(rd)
			if err != nil {
				return nil, false
			}
			defer z.Close()
			rd = z
		default:
			return nil, false
		}
	}
	out, err := io.ReadAll(io.LimitReader(rd, maxBody+1))
	if err != nil && len(out) == 0 {
		return nil, false
	}
	return out, true
}

func headerList(h http.Header) []har.Header {
	out := make([]har.Header, 0, len(h))
	for name, values := range h {
		for _, v := range values {
			out = append(out, har.Header{Name: name, Value: v})
		}
	}
	return out
}

type h1Exchange struct {
	key  string
	req  *http.Request
	when time.Time
	ws   chan *wsDir
	fed  chan struct{}
}

func (c *tapConn) serveH1(up, down *bufio.Reader) {
	queue := make(chan *h1Exchange, 64)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(queue)
		for n := 0; ; n++ {
			req, err := http.ReadRequest(up)
			if err != nil {
				return
			}
			post, size := captureBody(req.Body, maxPostData)
			_ = req.Body.Close()
			url := req.RequestURI
			if !strings.Contains(url, "://") {
				host := req.Host
				if host == "" {
					host = c.host
				}
				o := c.origin()
				if host != "" {
					o = o[:strings.Index(o, "://")+3] + host
				}
				url = o + url
			}
			headers := headerList(req.Header)
			if req.Host != "" {
				headers = append([]har.Header{{Name: "Host", Value: req.Host}}, headers...)
			}
			upgrade := strings.EqualFold(req.Header.Get("Upgrade"), "websocket")
			if upgrade {
				url = wsURL(url)
			}
			key := c.key(strconv.Itoa(n))
			c.begin(key, req.Method, url, "http/1.1", headers, size)
			if len(post) > 0 && size <= maxPostData {
				text := string(post)
				c.t.rec.Update(key, func(e *har.Entry) { e.Request.PostData.Text = text })
			}
			x := &h1Exchange{key: key, req: req, when: time.Now()}
			if upgrade {
				x.ws, x.fed = make(chan *wsDir, 1), make(chan struct{})
			}
			select {
			case queue <- x:
			case <-c.t.done:
				return
			}
			if upgrade {
				var d *wsDir
				select {
				case d = <-x.ws:
				case <-c.t.done:
					return
				}
				if d != nil {
					_, _ = io.Copy(d, up)
					close(x.fed)
					return
				}
			}
		}
	}()
	drain := func() {
		for rest := range queue {
			c.t.rec.End(rest.key, nil)
			if rest.ws != nil {
				rest.ws <- nil
			}
		}
	}
	for x := range queue {
		var resp *http.Response
		var err error
		for {
			resp, err = http.ReadResponse(down, x.req)
			if err != nil || resp.StatusCode >= 200 || resp.StatusCode == http.StatusSwitchingProtocols {
				break
			}
			_ = resp.Body.Close()
		}
		if err != nil {
			c.t.rec.End(x.key, func(e *har.Entry) { applyTapResponse(e, &tapResponse{failed: err.Error()}) })
			if x.ws != nil {
				x.ws <- nil
			}
			drain()
			_, _ = io.Copy(io.Discard, down)
			break
		}
		r := &tapResponse{status: resp.StatusCode, proto: "http/1.1", headers: headerList(resp.Header)}
		if x.ws != nil {
			if resp.StatusCode == http.StatusSwitchingProtocols {
				client, server := newWSPair(c.t, x.key, resp.Header.Get("Sec-WebSocket-Extensions"))
				c.t.rec.Update(x.key, func(e *har.Entry) { applyTapResponse(e, r) })
				x.ws <- client
				_, _ = io.Copy(server, down)
				select {
				case <-x.fed:
				case <-c.t.done:
				}
				c.t.rec.End(x.key, nil)
				break
			}
			x.ws <- nil
		}
		r.body, r.total = captureBody(resp.Body, maxBody)
		r.over = r.total > maxBody
		_ = resp.Body.Close()
		c.t.rec.End(x.key, func(e *har.Entry) { applyTapResponse(e, r) })
		if resp.StatusCode == http.StatusSwitchingProtocols {
			_, _ = io.Copy(io.Discard, down)
			break
		}
	}
	drain()
	wg.Wait()
}

func captureBody(r io.Reader, limit int64) ([]byte, int64) {
	if r == nil {
		return nil, 0
	}
	var buf bytes.Buffer
	n, _ := io.Copy(&buf, io.LimitReader(r, limit+1))
	rest, _ := io.Copy(io.Discard, r)
	total := n + rest
	if total > limit {
		return nil, total
	}
	return buf.Bytes(), total
}

type h2Stream struct {
	key      string
	began    bool
	ended    bool
	post     bytes.Buffer
	postOver bool
	resp     tapResponse
	gotResp  bool
	finished bool
	ws       bool
	wsUp     *wsDir
	wsDown   *wsDir
	pending  []byte
	upEnded  bool
	dnEnded  bool
}

type h2State struct {
	c       *tapConn
	mu      sync.Mutex
	streams map[uint32]*h2Stream
}

func (s *h2State) stream(id uint32) *h2Stream {
	st := s.streams[id]
	if st == nil {
		st = &h2Stream{key: s.c.key("h2:" + strconv.FormatUint(uint64(id), 10))}
		s.streams[id] = st
	}
	return st
}

func (s *h2State) finish(id uint32, st *h2Stream) {
	if st.ended {
		return
	}
	st.finished = true
	if !st.began {
		return
	}
	st.ended = true
	delete(s.streams, id)
	r := st.resp
	if !st.gotResp && r.failed == "" {
		r.failed = "stream reset"
	}
	s.c.t.rec.End(st.key, func(e *har.Entry) { applyTapResponse(e, &r) })
}

func newFramer(r io.Reader) *http2.Framer {
	fr := http2.NewFramer(io.Discard, r)
	fr.SetMaxReadFrameSize(1<<24 - 1)
	fr.MaxHeaderListSize = 1 << 24
	dec := hpack.NewDecoder(4096, nil)
	dec.SetAllowedMaxDynamicTableSize(1 << 20)
	dec.SetMaxStringLength(1 << 20)
	fr.ReadMetaHeaders = dec
	return fr
}

func (c *tapConn) serveH2(up, down *bufio.Reader) {
	s := &h2State{c: c, streams: make(map[uint32]*h2Stream)}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.readClient(newFramer(up))
		_, _ = io.Copy(io.Discard, up)
	}()
	s.readServer(newFramer(down))
	_, _ = io.Copy(io.Discard, down)
	wg.Wait()
	s.mu.Lock()
	for id, st := range s.streams {
		if st.began && !st.ended {
			st.ended = true
			r := st.resp
			if !st.gotResp {
				r.failed = "connection closed"
			}
			c.t.rec.End(st.key, func(e *har.Entry) { applyTapResponse(e, &r) })
		}
		delete(s.streams, id)
	}
	s.mu.Unlock()
}

func (s *h2State) streamFailed(err error, client bool) bool {
	var se http2.StreamError
	if !errors.As(err, &se) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if se.StreamID == 0 {
		return true
	}
	if client {
		if st := s.streams[se.StreamID]; st == nil || !st.began {
			delete(s.streams, se.StreamID)
			return true
		}
	}
	st := s.stream(se.StreamID)
	if st.resp.failed == "" {
		st.resp.failed = se.Error()
	}
	s.finish(se.StreamID, st)
	return true
}

func (s *h2State) readClient(fr *http2.Framer) {
	for {
		f, err := fr.ReadFrame()
		if err != nil {
			if s.streamFailed(err, true) {
				continue
			}
			return
		}
		switch f := f.(type) {
		case *http2.MetaHeadersFrame:
			s.clientHeaders(f)
		case *http2.DataFrame:
			s.mu.Lock()
			if st := s.streams[f.StreamID]; st != nil && st.ws {
				switch {
				case st.wsUp != nil:
					st.wsUp.feed(f.Data())
				case len(st.pending) < wsMaxMessage:
					st.pending = append(st.pending, f.Data()...)
				}
				if f.StreamEnded() {
					st.upEnded = true
					if st.dnEnded {
						s.finish(f.StreamID, st)
					}
				}
				s.mu.Unlock()
				continue
			}
			if st := s.streams[f.StreamID]; st != nil && !st.postOver {
				st.post.Write(f.Data())
				if st.post.Len() > maxPostData {
					st.postOver = true
					st.post.Reset()
				}
				if f.StreamEnded() && st.began && !st.postOver && st.post.Len() > 0 {
					text := st.post.String()
					s.c.t.rec.Update(st.key, func(e *har.Entry) { e.Request.PostData.Text = text })
				}
			}
			s.mu.Unlock()
		case *http2.RSTStreamFrame:
			s.mu.Lock()
			if st := s.streams[f.StreamID]; st != nil {
				st.resp.failed = "canceled"
				s.finish(f.StreamID, st)
			}
			s.mu.Unlock()
		}
	}
}

func (s *h2State) clientHeaders(f *http2.MetaHeadersFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stream(f.StreamID)
	if st.began {
		return
	}
	var method, scheme, authority, path, protocol string
	headers := make([]har.Header, 0, len(f.Fields))
	for _, hf := range f.Fields {
		switch hf.Name {
		case ":protocol":
			protocol = hf.Value
		case ":method":
			method = hf.Value
		case ":scheme":
			scheme = hf.Value
		case ":authority":
			authority = hf.Value
		case ":path":
			path = hf.Value
		}
		headers = append(headers, har.Header{Name: hf.Name, Value: hf.Value})
	}
	if scheme == "" {
		scheme = "https"
	}
	if authority == "" {
		authority = strings.TrimPrefix(s.c.origin(), scheme+"://")
	}
	url := scheme + "://" + authority + path
	switch {
	case method == "CONNECT" && strings.EqualFold(protocol, "websocket"):
		st.ws = true
		method, url = "GET", wsURL(url)
	case method == "CONNECT":
		url = scheme + "://" + authority
	}
	st.began = true
	s.c.begin(st.key, method, url, "h2", headers, -1)
	if st.gotResp {
		r := st.resp
		s.c.t.rec.Update(st.key, func(e *har.Entry) { applyTapResponse(e, &r) })
	}
	if st.finished {
		st.finished = false
		s.finish(f.StreamID, st)
	}
}

func (s *h2State) readServer(fr *http2.Framer) {
	for {
		f, err := fr.ReadFrame()
		if err != nil {
			if s.streamFailed(err, false) {
				continue
			}
			return
		}
		switch f := f.(type) {
		case *http2.MetaHeadersFrame:
			s.mu.Lock()
			st := s.stream(f.StreamID)
			if !st.gotResp {
				status := 0
				headers := make([]har.Header, 0, len(f.Fields))
				for _, hf := range f.Fields {
					if hf.Name == ":status" {
						status, _ = strconv.Atoi(hf.Value)
						continue
					}
					headers = append(headers, har.Header{Name: hf.Name, Value: hf.Value})
				}
				if status >= 200 {
					st.gotResp = true
					st.resp.status, st.resp.proto, st.resp.headers = status, "h2", headers
					if st.ws && status < 300 {
						st.wsUp, st.wsDown = newWSPair(s.c.t, st.key, har.HeaderValue(headers, "sec-websocket-extensions"))
						if len(st.pending) > 0 {
							st.wsUp.feed(st.pending)
							st.pending = nil
						}
						if st.began {
							r := st.resp
							s.c.t.rec.Update(st.key, func(e *har.Entry) { applyTapResponse(e, &r) })
						}
					}
				}
			}
			if f.StreamEnded() {
				s.finish(f.StreamID, st)
			}
			s.mu.Unlock()
		case *http2.DataFrame:
			s.mu.Lock()
			if st := s.streams[f.StreamID]; st != nil && st.ws {
				if st.wsDown != nil {
					st.wsDown.feed(f.Data())
				}
				if f.StreamEnded() {
					st.dnEnded = true
					if st.upEnded {
						s.finish(f.StreamID, st)
					}
				}
				s.mu.Unlock()
				continue
			}
			if st := s.streams[f.StreamID]; st != nil {
				data := f.Data()
				st.resp.total += int64(len(data))
				if !st.resp.over {
					if int64(len(st.resp.body)+len(data)) > maxBody {
						st.resp.over, st.resp.body = true, nil
					} else {
						st.resp.body = append(st.resp.body, data...)
					}
				}
				s.c.t.rec.Grow(st.key, int64(len(data)))
				if f.StreamEnded() {
					s.finish(f.StreamID, st)
				}
			}
			s.mu.Unlock()
		case *http2.RSTStreamFrame:
			s.mu.Lock()
			if st := s.streams[f.StreamID]; st != nil {
				s.finish(f.StreamID, st)
			}
			s.mu.Unlock()
		}
	}
}
