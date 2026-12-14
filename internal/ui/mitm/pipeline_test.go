package mitm

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestProcessRequest_SkippedWhenOutOfScope(t *testing.T) {
	p := NewProxy(NewStore())
	p.Manual.SetOn(true)
	defer p.Manual.SetOn(false)

	done := make(chan struct{})
	go func() {
		p.processRequest(&Flow{ID: 1, Host: "x"}, "GET", "/", "HTTP/1.1", nil, nil, false)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("an out-of-scope request must not be held")
	}
}

func TestProcessResponse_SkippedWhenResponsesDisabled(t *testing.T) {
	p := NewProxy(NewStore())
	p.Manual.SetOn(true)
	p.Manual.SetInterceptResponses(false)
	defer p.Manual.SetOn(false)

	done := make(chan struct{})
	go func() {
		p.processResponse(&Flow{ID: 1, Host: "x"}, "200 OK", "HTTP/1.1", nil, nil, true)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("responses must not be held when response interception is off")
	}
}

func TestProcessRequest_UnparseableEditIsIgnored(t *testing.T) {
	p := NewProxy(NewStore())
	p.Manual.SetOn(true)
	defer p.Manual.SetOn(false)

	res := make(chan string, 1)
	go func() {
		m, _, _, _, _ := p.processRequest(&Flow{ID: 1, Host: "x"}, "GET", "/", "HTTP/1.1", nil, nil, true)
		res <- m
	}()
	waitQueue(t, p.Manual, 1)
	p.Manual.Forward(p.Manual.Queue()[0].ID, []byte("total garbage"))
	if got := <-res; got != "GET" {
		t.Errorf("an unparseable edit must leave the original in place, got %q", got)
	}
}

func TestPipeline_SerializeRoundTrip(t *testing.T) {
	headers := [][2]string{{"Zeta", "1"}, {"Alpha", "2"}, {"Content-Length", "5"}}
	raw := serializeRequest("POST", "/submit", "HTTP/1.1", headers, []byte("hello"))
	s := string(raw)
	if !strings.HasPrefix(s, "POST /submit HTTP/1.1\r\n") {
		t.Fatalf("bad request line: %q", s)
	}
	if strings.Index(s, "Alpha:") > strings.Index(s, "Zeta:") {
		t.Error("writeHeaderPairs must emit headers in sorted order")
	}

	er, ok := parseRequestRaw(raw)
	if !ok {
		t.Fatal("parseRequestRaw failed on our own output")
	}
	if er.Method != "POST" || er.RequestURI != "/submit" {
		t.Errorf("method/uri = %q %q", er.Method, er.RequestURI)
	}
	if string(er.Body) != "hello" {
		t.Errorf("body = %q", er.Body)
	}
	if headerVal(er.Headers, "alpha") != "2" {
		t.Errorf("headers lost: %+v", er.Headers)
	}
}

func TestPipeline_SerializeResponseRoundTrip(t *testing.T) {
	headers := [][2]string{{"Content-Type", "text/plain"}, {"Content-Length", "2"}}
	raw := serializeResponse("200 OK", "HTTP/1.1", headers, []byte("ok"))
	if !strings.HasPrefix(string(raw), "HTTP/1.1 200 OK\r\n") {
		t.Fatalf("bad status line: %q", raw)
	}
	er, ok := parseResponseRaw(raw)
	if !ok {
		t.Fatal("parseResponseRaw failed on our own output")
	}
	if er.Status != "200 OK" || string(er.Body) != "ok" {
		t.Errorf("status=%q body=%q", er.Status, er.Body)
	}
}

func TestPipeline_SerializeDefaultsProto(t *testing.T) {
	if got := string(serializeRequest("GET", "/", "", nil, nil)); !strings.HasPrefix(got, "GET / HTTP/1.1\r\n") {
		t.Errorf("empty proto must default to HTTP/1.1, got %q", got)
	}
	if got := string(serializeResponse("204 No Content", "", nil, nil)); !strings.HasPrefix(got, "HTTP/1.1 204") {
		t.Errorf("empty proto must default to HTTP/1.1, got %q", got)
	}
}

func TestPipeline_ParseRejectsGarbage(t *testing.T) {
	if _, ok := parseRequestRaw([]byte("this is not http")); ok {
		t.Error("garbage must not parse as a request")
	}
	if _, ok := parseResponseRaw([]byte("this is not http")); ok {
		t.Error("garbage must not parse as a response")
	}
}

func TestPipeline_NormalizeCRLF(t *testing.T) {
	cases := map[string]string{
		"a\nb":       "a\r\nb",
		"a\r\nb":     "a\r\nb",
		"a\r\n\nb":   "a\r\n\r\nb",
		"no newline": "no newline",
		"":           "",
	}
	for in, want := range cases {
		if got := string(normalizeCRLF([]byte(in))); got != want {
			t.Errorf("normalizeCRLF(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPipeline_ParseToleratesBareLF(t *testing.T) {
	raw := []byte("GET /x HTTP/1.1\nHost: example.com\nX-Test: 1\n\nbody")
	er, ok := parseRequestRaw(raw)
	if !ok {
		t.Fatal("bare-LF request must parse after normalisation")
	}
	if er.RequestURI != "/x" || headerVal(er.Headers, "X-Test") != "1" {
		t.Errorf("parsed wrong: %+v", er)
	}
}

func TestPipeline_PairsToHeader(t *testing.T) {
	h := pairsToHeader([][2]string{{"A", "1"}, {"A", "2"}, {"B", "3"}})
	if got := h.Values("A"); len(got) != 2 {
		t.Errorf("duplicate header keys must be preserved, got %v", got)
	}
	if h.Get("B") != "3" {
		t.Errorf("B = %q", h.Get("B"))
	}
}

func TestPipeline_IsWebSocketUpgrade(t *testing.T) {
	cases := []struct {
		upgrade, connection string
		want                bool
	}{
		{"websocket", "Upgrade", true},
		{"WebSocket", "keep-alive, Upgrade", true},
		{"websocket", "keep-alive", false},
		{"h2c", "Upgrade", false},
		{"", "", false},
	}
	for _, c := range cases {
		h := pairsToHeader([][2]string{{"Upgrade", c.upgrade}, {"Connection", c.connection}})
		if got := isWebSocketUpgrade(h); got != c.want {
			t.Errorf("isWebSocketUpgrade(%q,%q) = %v, want %v", c.upgrade, c.connection, got, c.want)
		}
	}
}

func TestResponseInterceptRuleMatchesStatusAndMime(t *testing.T) {
	jsonHdr := [][2]string{{"Content-Type", "application/json"}, {"X-Resp-Only", "1"}}
	cases := []struct {
		name   string
		cond   InterceptCond
		status string
		held   bool
	}{
		{"status equal", InterceptCond{Field: CondStatus, Value: "200"}, "200 OK", true},
		{"status differs", InterceptCond{Field: CondStatus, Value: "404"}, "200 OK", false},
		{"mime contains", InterceptCond{Field: CondMIME, Value: "json"}, "200 OK", true},
		{"mime differs", InterceptCond{Field: CondMIME, Value: "html"}, "200 OK", false},
		{"not status on match", InterceptCond{Field: CondStatus, Value: "404", Not: true}, "404 Not Found", false},
		{"not status on other", InterceptCond{Field: CondStatus, Value: "404", Not: true}, "200 OK", true},
		{"response header", InterceptCond{Field: CondHeader, Value: "X-Resp-Only"}, "200 OK", true},
		{"missing header", InterceptCond{Field: CondHeader, Value: "X-Absent"}, "200 OK", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := NewProxy(NewStore())
			p.Manual.SetOn(true)
			p.Manual.SetInterceptResponses(true)
			defer p.Manual.SetOn(false)
			cond := c.cond
			cond.Enabled = true
			p.IRules.Add(HeldResponse, cond)
			flow := p.Store.Add(&Flow{Host: "api.example.com", Method: "GET", URL: "http://api.example.com/"})

			done := make(chan struct{})
			go func() {
				p.processResponse(flow, c.status, "HTTP/1.1", jsonHdr, []byte("{}"), true)
				close(done)
			}()
			if c.held {
				waitQueue(t, p.Manual, 1)
				q := p.Manual.Queue()
				if q[0].Kind != HeldResponse {
					t.Fatalf("held kind = %q, want response", q[0].Kind)
				}
				p.Manual.Forward(q[0].ID, nil)
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				p.Manual.SetOn(false)
				<-done
				t.Fatal("the response was held although the rule does not match it")
			}
		})
	}
}

func TestResponseInterceptRuleSeesUpstreamResponseThroughProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	p := NewProxy(NewStore())
	p.Manual.SetOn(true)
	p.Manual.SetInterceptResponses(true)
	p.IRules.Add(HeldRequest, InterceptCond{Enabled: true, Field: CondHost, Value: "never.example"})
	p.IRules.Add(HeldResponse, InterceptCond{Enabled: true, Field: CondMIME, Value: "json"})
	p.IRules.Add(HeldResponse, InterceptCond{Enabled: true, Field: CondStatus, Value: "200"})
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 10 * time.Second}
	got := make(chan string, 1)
	go func() {
		resp, err := cl.Get(upstream.URL + "/data")
		if err != nil {
			got <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		got <- string(body)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for p.Manual.Len() == 0 && time.Now().Before(deadline) {
		select {
		case body := <-got:
			t.Fatalf("the JSON 200 response passed without being held: %q", body)
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	q := p.Manual.Queue()
	if len(q) != 1 || q[0].Kind != HeldResponse {
		t.Fatalf("expected one held response, queue = %+v", q)
	}
	p.Manual.Forward(q[0].ID, nil)
	if body := <-got; body != `{"ok":true}` {
		t.Fatalf("client body = %q", body)
	}
}
