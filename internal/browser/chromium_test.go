package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"rete/internal/browser/netlog"
	"rete/internal/browser/rpc"
	"rete/internal/browser/rpc/rpctest"
	"rete/pkg/har"
	"rete/pkg/urlbar"
)

type chromiumRig struct {
	t    *testing.T
	f    *rpctest.Browser
	s    *Session
	d    *chromiumDriver
	rec  *recordedEvents
	page *Page
}

const (
	testTarget  = "TARGET-1"
	testSession = "SESSION-1"
)

func startChromiumRig(t *testing.T, reply func(c rpctest.Call) (any, string)) *chromiumRig {
	t.Helper()
	r := &chromiumRig{t: t, f: rpctest.New(t, false), rec: &recordedEvents{}}
	r.f.SetReply(reply)
	r.s = newTestSession(t, r.rec)
	r.d = newChromiumDriver(r.s)
	r.s.drv = r.d
	r.d.rpc = dialFake(t, r.f, r.d.onEvent)
	r.d.initial[testTarget] = true
	r.f.Emit("", "Target.attachedToTarget", map[string]any{
		"sessionId":  testSession,
		"targetInfo": map[string]any{"targetId": testTarget, "type": "page", "url": urlbar.Blank, "title": ""},
	})
	select {
	case <-r.d.initDone:
	case <-context.Background().Done():
	}
	return r
}

func newChromiumRig(t *testing.T, reply func(c rpctest.Call) (any, string)) *chromiumRig {
	t.Helper()
	r := startChromiumRig(t, reply)
	p, err := r.d.open(context.Background())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	r.page = p
	return r
}

func (r *chromiumRig) entries() []har.Entry { return r.s.log.Snapshot().Entries }

func (r *chromiumRig) entry(t *testing.T, url string) har.Entry {
	t.Helper()
	for _, e := range r.entries() {
		if e.Request.URL == url {
			return e
		}
	}
	t.Fatalf("no entry for %s in %d entries", url, len(r.entries()))
	return har.Entry{}
}

func TestChromiumAttachEnablesRecordingBeforeResuming(t *testing.T) {
	r := newChromiumRig(t, nil)
	if r.page.ID != testTarget || r.page.native != testSession {
		t.Fatalf("page = %q / %q", r.page.ID, r.page.native)
	}
	eventually(t, "the target to be resumed", func() bool {
		return r.f.Called(testSession, "Runtime.runIfWaitingForDebugger")
	})
	order := map[string]int{}
	for i, c := range r.f.Calls() {
		if c.Session == testSession {
			order[c.Method] = i + 1
		}
	}
	resume := order["Runtime.runIfWaitingForDebugger"]
	for _, m := range []string{"Network.enable", "Page.enable", "Target.setAutoAttach"} {
		if order[m] == 0 || order[m] > resume {
			t.Errorf("%s was sent at %d, the resume at %d: a paused target must be instrumented first", m, order[m], resume)
		}
	}
}

func TestChromiumInternalTargetsAreNotPages(t *testing.T) {
	r := newChromiumRig(t, nil)
	for i, info := range []map[string]any{
		{"targetId": "EXT", "type": "service_worker", "url": "chrome-extension://abc/background.js"},
		{"targetId": "DEV", "type": "page", "url": "devtools://devtools/bundled/inspector.html"},
		{"targetId": "PRE", "type": "page", "url": "https://example.com/next", "subtype": "prerender"},
	} {
		sid := "S-" + string(rune('a'+i))
		r.f.Emit("", "Target.attachedToTarget", map[string]any{"sessionId": sid, "targetInfo": info})
		eventually(t, "resume of "+sid, func() bool { return r.f.Called(sid, "Runtime.runIfWaitingForDebugger") })
		if r.s.page(info["targetId"].(string)) != nil {
			t.Errorf("%v became a page", info)
		}
	}
	if r.f.Called("S-a", "Network.enable") {
		t.Errorf("extension traffic would be recorded")
	}
	if !r.f.Called("S-c", "Network.enable") {
		t.Errorf("prerender traffic would be missed")
	}
}

func TestChromiumRecordsRequestWithRawHeadersAndBody(t *testing.T) {
	r := newChromiumRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "Network.getResponseBody" {
			return map[string]any{"body": `{"ok":true}`, "base64Encoded": false}, ""
		}
		return nil, ""
	})
	const url = "https://api.example.com/items?page=2&q=a"
	r.f.Emit(testSession, "Network.requestWillBeSentExtraInfo", map[string]any{
		"requestId": "R1", "headers": map[string]any{":method": "POST", "Cookie": "sid=1", "Content-Type": "application/json"},
	})
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
		"requestId": "R1", "wallTime": 1796551200.5,
		"request": map[string]any{"url": url, "method": "POST", "headers": map[string]any{"Accept": "*/*"}, "postData": `{"a":1}`, "hasPostData": true},
	})
	r.f.Emit(testSession, "Network.responseReceivedExtraInfo", map[string]any{
		"requestId": "R1", "statusCode": 201, "headers": map[string]any{"Set-Cookie": "a=1\nb=2", "content-type": "application/json"},
	})
	r.f.Emit(testSession, "Network.responseReceived", map[string]any{
		"requestId": "R1",
		"response": map[string]any{"url": url, "status": 201, "statusText": "Created", "mimeType": "application/json",
			"protocol": "h2", "remoteIPAddress": "203.0.113.7", "headers": map[string]any{"content-type": "application/json"}},
	})
	r.f.Emit(testSession, "Network.loadingFinished", map[string]any{"requestId": "R1", "encodedDataLength": 180})
	eventually(t, "the body", func() bool {
		es := r.entries()
		return len(es) == 1 && es[0].Response.Content.Text != ""
	})
	e := r.entry(t, url)
	if e.Request.Method != "POST" || e.Request.PostData.Text != `{"a":1}` || e.Request.PostData.MimeType != "application/json" {
		t.Errorf("request = %+v", e.Request)
	}
	if got := har.HeaderValue(e.Request.Headers, "Cookie"); got != "sid=1" {
		t.Errorf("raw request headers were not used: %+v", e.Request.Headers)
	}
	if e.Request.Headers[0].Name != ":method" {
		t.Errorf("pseudo headers should sort first: %+v", e.Request.Headers)
	}
	if len(e.Request.QueryString) != 2 || e.Request.QueryString[0] != (har.Header{Name: "page", Value: "2"}) {
		t.Errorf("query = %+v", e.Request.QueryString)
	}
	if e.Response.Status != 201 || e.Response.StatusText != "Created" || e.Response.HTTPVersion != "h2" || e.ServerIPAddress != "203.0.113.7" {
		t.Errorf("response = %+v", e.Response)
	}
	cookies := 0
	for _, h := range e.Response.Headers {
		if h.Name == "Set-Cookie" {
			cookies++
		}
	}
	if cookies != 2 {
		t.Errorf("multi-value raw header was not split: %+v", e.Response.Headers)
	}
	if e.Response.Content.Text != `{"ok":true}` || e.Response.Content.Size != 11 || e.Response.BodySize != 180 {
		t.Errorf("content = %+v, bodySize = %d", e.Response.Content, e.Response.BodySize)
	}
	if e.PageRef != testTarget {
		t.Errorf("pageref = %q", e.PageRef)
	}
	if !strings.HasPrefix(e.StartedDateTime, "2026-12-06T") {
		t.Errorf("started = %q", e.StartedDateTime)
	}
	if e.Time < 0 {
		t.Errorf("duration = %v", e.Time)
	}
}

func TestChromiumBinaryBodyIsKeptAsBase64AndHugeBodySkipped(t *testing.T) {
	raw := []byte{0xff, 0xd8, 0xff, 0x00, 0x10}
	fetched := 0
	r := newChromiumRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "Network.getResponseBody" {
			fetched++
			return map[string]any{"body": base64.StdEncoding.EncodeToString(raw), "base64Encoded": true}, ""
		}
		return nil, ""
	})
	for id, size := range map[string]int{"IMG": 5, "BIG": netlog.MaxBodyBytes + 1} {
		u := "https://cdn.example.com/" + id
		r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{"requestId": id, "request": map[string]any{"url": u, "method": "GET"}})
		r.f.Emit(testSession, "Network.responseReceived", map[string]any{"requestId": id, "response": map[string]any{"status": 200, "mimeType": "image/jpeg"}})
		r.f.Emit(testSession, "Network.loadingFinished", map[string]any{"requestId": id, "encodedDataLength": size})
	}
	eventually(t, "both requests to finish", func() bool {
		es := r.entries()
		return len(es) == 2 && es[0].Response.BodySize > 0 && es[1].Response.BodySize > 0
	})
	img := r.entry(t, "https://cdn.example.com/IMG")
	if img.Response.Content.Encoding != "base64" || img.Response.Content.Size != int64(len(raw)) {
		t.Errorf("image content = %+v", img.Response.Content)
	}
	if body, _, err := img.DecodeBody(); err != nil || string(body) != string(raw) {
		t.Errorf("decoded body = %v, %v", body, err)
	}
	big := r.entry(t, "https://cdn.example.com/BIG")
	if big.Response.Content.Text != "" || big.Response.Content.Size != int64(netlog.MaxBodyBytes+1) {
		t.Errorf("oversized body was stored: size=%d text=%d", big.Response.Content.Size, len(big.Response.Content.Text))
	}
	if fetched != 1 {
		t.Errorf("bodies fetched = %d, want 1: an oversized body must not be downloaded", fetched)
	}
}

func TestChromiumRedirectSplitsIntoTwoEntries(t *testing.T) {
	r := newChromiumRig(t, nil)
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
		"requestId": "R", "request": map[string]any{"url": "http://example.com/", "method": "GET"},
	})
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
		"requestId": "R", "request": map[string]any{"url": "https://example.com/", "method": "GET"},
		"redirectResponse": map[string]any{"status": 301, "statusText": "Moved Permanently", "headers": map[string]any{"Location": "https://example.com/"}},
	})
	r.f.Emit(testSession, "Network.responseReceived", map[string]any{"requestId": "R", "response": map[string]any{"status": 200}})
	eventually(t, "both hops", func() bool {
		es := r.entries()
		return len(es) == 2 && es[1].Response.Status == 200
	})
	first := r.entry(t, "http://example.com/")
	if first.Response.Status != 301 || first.Response.RedirectURL != "https://example.com/" {
		t.Errorf("redirect hop = %+v", first.Response)
	}
	if r.entry(t, "https://example.com/").Response.Status != 200 {
		t.Errorf("final hop lost its response")
	}
}

func TestChromiumRedirectExtraInfoLateGoesToRedirectEntry(t *testing.T) {
	for _, flagged := range []bool{false, true} {
		r := newChromiumRig(t, nil)
		hop := map[string]any{
			"requestId": "R", "request": map[string]any{"url": "https://example.com/final", "method": "GET"},
			"redirectResponse": map[string]any{"status": 302, "statusText": "Found", "headers": map[string]any{"Location": "https://example.com/final"}},
		}
		final := map[string]any{"requestId": "R", "response": map[string]any{"status": 200, "statusText": "OK", "headers": map[string]any{"content-type": "text/html"}}}
		if flagged {
			hop["redirectHasExtraInfo"] = true
			final["hasExtraInfo"] = true
		}
		r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
			"requestId": "R", "request": map[string]any{"url": "https://example.com/start", "method": "GET"},
		})
		r.f.Emit(testSession, "Network.requestWillBeSent", hop)
		r.f.Emit(testSession, "Network.responseReceivedExtraInfo", map[string]any{
			"requestId": "R", "statusCode": 302, "headers": map[string]any{"Location": "https://example.com/final", "Set-Cookie": "hop=1"},
		})
		r.f.Emit(testSession, "Network.responseReceived", final)
		if flagged {
			r.f.Emit(testSession, "Network.responseReceivedExtraInfo", map[string]any{
				"requestId": "R", "statusCode": 200, "headers": map[string]any{"content-type": "text/html", "X-Final": "yes"},
			})
		}
		r.f.Emit(testSession, "Network.loadingFinished", map[string]any{"requestId": "R", "encodedDataLength": 10})
		eventually(t, "both hops", func() bool {
			es := r.entries()
			return len(es) == 2 && es[1].Response.BodySize > 0
		})
		first, last := r.entry(t, "https://example.com/start"), r.entry(t, "https://example.com/final")
		if last.Response.Status != 200 || har.HeaderValue(last.Response.Headers, "Location") != "" || har.HeaderValue(last.Response.Headers, "content-type") != "text/html" {
			t.Errorf("flags=%v: the final hop took the answer of the redirect: %d %+v", flagged, last.Response.Status, last.Response.Headers)
		}
		if first.Response.Status != 302 || har.HeaderValue(first.Response.Headers, "Set-Cookie") != "hop=1" {
			t.Errorf("flags=%v: the redirect hop lost its raw headers: %d %+v", flagged, first.Response.Status, first.Response.Headers)
		}
		if flagged && har.HeaderValue(last.Response.Headers, "X-Final") != "yes" {
			t.Errorf("the final hop lost its raw headers: %+v", last.Response.Headers)
		}
	}
}

func TestChromiumRedirectRequestExtraEarlyNotAppliedToPrevious(t *testing.T) {
	r := newChromiumRig(t, nil)
	r.f.Emit(testSession, "Network.requestWillBeSentExtraInfo", map[string]any{"requestId": "R", "headers": map[string]any{"Cookie": "first=1"}})
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
		"requestId": "R", "request": map[string]any{"url": "https://example.com/start", "method": "GET", "headers": map[string]any{"Accept": "*/*"}},
	})
	r.f.Emit(testSession, "Network.requestWillBeSentExtraInfo", map[string]any{"requestId": "R", "headers": map[string]any{"Cookie": "second=2"}})
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
		"requestId": "R", "request": map[string]any{"url": "https://example.com/final", "method": "GET", "headers": map[string]any{"Accept": "*/*"}},
		"redirectResponse": map[string]any{"status": 302, "headers": map[string]any{"Location": "https://example.com/final"}},
	})
	r.f.Emit(testSession, "Network.responseReceived", map[string]any{"requestId": "R", "response": map[string]any{"status": 200}})
	eventually(t, "both hops", func() bool {
		es := r.entries()
		return len(es) == 2 && es[1].Response.Status == 200
	})
	if got := har.HeaderValue(r.entry(t, "https://example.com/start").Request.Headers, "Cookie"); got != "first=1" {
		t.Errorf("the first hop was sent with Cookie %q, the headers of the next hop overwrote its own", got)
	}
	if got := har.HeaderValue(r.entry(t, "https://example.com/final").Request.Headers, "Cookie"); got != "second=2" {
		t.Errorf("the second hop has Cookie %q, want its own raw headers", got)
	}
}

func TestChromiumRequestExtraArrivingLateStillReachesItsHop(t *testing.T) {
	r := newChromiumRig(t, nil)
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
		"requestId": "R", "request": map[string]any{"url": "https://example.com/start", "method": "GET"},
	})
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
		"requestId": "R", "request": map[string]any{"url": "https://example.com/final", "method": "GET"},
		"redirectResponse": map[string]any{"status": 302, "headers": map[string]any{"Location": "https://example.com/final"}},
	})
	r.f.Emit(testSession, "Network.requestWillBeSentExtraInfo", map[string]any{"requestId": "R", "headers": map[string]any{"Cookie": "first=1"}})
	r.f.Emit(testSession, "Network.requestWillBeSentExtraInfo", map[string]any{"requestId": "R", "headers": map[string]any{"Cookie": "second=2"}})
	eventually(t, "the late headers", func() bool {
		es := r.entries()
		return len(es) == 2 && har.HeaderValue(es[1].Request.Headers, "Cookie") != ""
	})
	if got := har.HeaderValue(r.entry(t, "https://example.com/start").Request.Headers, "Cookie"); got != "first=1" {
		t.Errorf("the first hop has Cookie %q", got)
	}
	if got := har.HeaderValue(r.entry(t, "https://example.com/final").Request.Headers, "Cookie"); got != "second=2" {
		t.Errorf("the second hop has Cookie %q", got)
	}
}

func TestChromiumCachedRedirectLeavesExtraInfoToTheNextHop(t *testing.T) {
	r := newChromiumRig(t, nil)
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
		"requestId": "R", "request": map[string]any{"url": "https://example.com/start", "method": "GET", "headers": map[string]any{"Accept": "text/html"}},
	})
	r.f.Emit(testSession, "Network.requestWillBeSentExtraInfo", map[string]any{"requestId": "R", "headers": map[string]any{"Cookie": "second=2"}})
	r.f.Emit(testSession, "Network.responseReceivedExtraInfo", map[string]any{"requestId": "R", "statusCode": 200, "headers": map[string]any{"X-Final": "yes"}})
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{
		"requestId": "R", "request": map[string]any{"url": "https://example.com/final", "method": "GET"},
		"redirectResponse":     map[string]any{"status": 301, "headers": map[string]any{"Location": "https://example.com/final"}},
		"redirectHasExtraInfo": false,
	})
	r.f.Emit(testSession, "Network.responseReceived", map[string]any{"requestId": "R", "hasExtraInfo": true, "response": map[string]any{"status": 200}})
	eventually(t, "both hops", func() bool {
		es := r.entries()
		return len(es) == 2 && es[1].Response.Status == 200
	})
	first, last := r.entry(t, "https://example.com/start"), r.entry(t, "https://example.com/final")
	if har.HeaderValue(first.Request.Headers, "Cookie") != "" || har.HeaderValue(first.Request.Headers, "Accept") != "text/html" {
		t.Errorf("a hop answered from the cache kept the raw headers of the next hop: %+v", first.Request.Headers)
	}
	if first.Response.Status != 301 || har.HeaderValue(first.Response.Headers, "X-Final") != "" {
		t.Errorf("a hop answered from the cache took the raw answer of the next hop: %+v", first.Response)
	}
	if har.HeaderValue(last.Request.Headers, "Cookie") != "second=2" || har.HeaderValue(last.Response.Headers, "X-Final") != "yes" {
		t.Errorf("the hop that went to the network lost its raw headers: %+v / %+v", last.Request.Headers, last.Response.Headers)
	}
}

func TestChromiumOpenSkipsDestroyedSpare(t *testing.T) {
	var r *chromiumRig
	r = startChromiumRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "Target.createTarget" {
			r.f.Emit("", "Target.attachedToTarget", map[string]any{
				"sessionId":  "SESSION-2",
				"targetInfo": map[string]any{"targetId": "TARGET-2", "type": "page", "url": urlbar.Blank, "title": ""},
			})
			return map[string]any{"targetId": "TARGET-2"}, ""
		}
		return nil, ""
	})
	r.f.Emit("", "Target.targetDestroyed", map[string]any{"targetId": testTarget})
	eventually(t, "the first tab to be closed", func() bool { return r.s.page(testTarget) == nil })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := r.d.open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.Info().Closed || p.ID != "TARGET-2" {
		t.Fatalf("open handed out %q (closed=%v), want a new tab instead of the one that was closed in the browser", p.ID, p.Info().Closed)
	}
}

func TestChromiumFailedRequestAndInternalURLs(t *testing.T) {
	r := newChromiumRig(t, nil)
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{"requestId": "D", "request": map[string]any{"url": "data:text/plain,hi", "method": "GET"}})
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{"requestId": "F", "request": map[string]any{"url": "https://down.example.com/", "method": "GET"}})
	r.f.Emit(testSession, "Network.loadingFailed", map[string]any{"requestId": "F", "errorText": "net::ERR_CONNECTION_REFUSED"})
	eventually(t, "the failure", func() bool {
		es := r.entries()
		return len(es) == 1 && es[0].Response.StatusText != ""
	})
	e := r.entries()[0]
	if e.Request.URL != "https://down.example.com/" || e.Response.Status != 0 || e.Response.StatusText != "net::ERR_CONNECTION_REFUSED" {
		t.Errorf("entry = %+v", e)
	}
}

func TestChromiumWebSocketFrames(t *testing.T) {
	r := newChromiumRig(t, nil)
	const url = "wss://live.example.com/socket"
	r.f.Emit(testSession, "Network.webSocketCreated", map[string]any{"requestId": "W", "url": url})
	r.f.Emit(testSession, "Network.webSocketWillSendHandshakeRequest", map[string]any{"requestId": "W", "request": map[string]any{"headers": map[string]any{"Upgrade": "websocket"}}})
	r.f.Emit(testSession, "Network.webSocketHandshakeResponseReceived", map[string]any{"requestId": "W", "response": map[string]any{"status": 101, "statusText": "Switching Protocols"}})
	r.f.Emit(testSession, "Network.webSocketFrameSent", map[string]any{"requestId": "W", "response": map[string]any{"opcode": 1, "payloadData": "ping"}})
	r.f.Emit(testSession, "Network.webSocketFrameReceived", map[string]any{"requestId": "W", "response": map[string]any{"opcode": 2, "payloadData": "AAEC"}})
	r.f.Emit(testSession, "Network.webSocketClosed", map[string]any{"requestId": "W"})
	eventually(t, "both frames", func() bool {
		es := r.entries()
		return len(es) == 1 && len(es[0].WebSocketMessages) == 2
	})
	e := r.entry(t, url)
	if !e.IsWebSocket() || e.Response.Status != 101 {
		t.Errorf("entry = %+v", e)
	}
	if m := e.WebSocketMessages[0]; !m.Sent() || m.Binary() || m.Data != "ping" {
		t.Errorf("sent frame = %+v", m)
	}
	if m := e.WebSocketMessages[1]; m.Sent() || !m.Binary() || m.Data != "AAEC" {
		t.Errorf("received frame = %+v", m)
	}
}

func TestChromiumPageStateAndHistory(t *testing.T) {
	history := `{"currentIndex":1,"entries":[{"id":1,"url":"about:blank"},{"id":2,"url":"https://example.com/"}]}`
	resets := 0
	r := newChromiumRig(t, func(c rpctest.Call) (any, string) {
		switch c.Method {
		case "Page.getNavigationHistory":
			return json.RawMessage(history), ""
		case "Page.resetNavigationHistory":
			resets++
		}
		return nil, ""
	})
	r.f.Emit(testSession, "Page.frameStartedLoading", map[string]any{"frameId": testTarget})
	eventually(t, "loading", func() bool { return r.page.Info().Loading })
	r.f.Emit(testSession, "Page.frameStartedLoading", map[string]any{"frameId": "CHILD-FRAME"})
	r.f.Emit("", "Target.targetInfoChanged", map[string]any{"targetInfo": map[string]any{"targetId": testTarget, "type": "page", "url": "https://example.com/", "title": "Example"}})
	r.f.Emit(testSession, "Page.frameNavigated", map[string]any{"frame": map[string]any{"id": testTarget, "url": "https://example.com/"}})
	r.f.Emit(testSession, "Page.frameStoppedLoading", map[string]any{"frameId": testTarget})
	eventually(t, "the page to settle", func() bool {
		i := r.page.Info()
		return !i.Loading && i.URL == "https://example.com/" && i.Title == "Example" && r.f.Called(testSession, "Page.resetNavigationHistory")
	})
	if i := r.page.Info(); i.CanBack || i.CanForward {
		t.Errorf("a new window must not offer going back to its blank page: %+v", i)
	}

	history = `{"currentIndex":1,"entries":[{"id":2,"url":"https://example.com/"},{"id":3,"url":"https://example.com/next"},{"id":4,"url":"https://example.com/third"}]}`
	r.f.Emit(testSession, "Page.navigatedWithinDocument", map[string]any{"frameId": testTarget, "url": "https://example.com/next"})
	eventually(t, "back and forward", func() bool {
		i := r.page.Info()
		return i.CanBack && i.CanForward && i.URL == "https://example.com/next"
	})
	if resets != 1 {
		t.Errorf("history was reset %d times, want once", resets)
	}
	if err := r.d.traverse(context.Background(), r.page, 1); err != nil {
		t.Fatal(err)
	}
	var nav struct {
		EntryID int `json:"entryId"`
	}
	for _, c := range r.f.Calls() {
		if c.Method == "Page.navigateToHistoryEntry" {
			_ = json.Unmarshal(c.Params, &nav)
		}
	}
	if nav.EntryID != 4 {
		t.Errorf("forward went to entry %d, want 4", nav.EntryID)
	}

	r.f.Emit("", "Target.targetDestroyed", map[string]any{"targetId": testTarget})
	eventually(t, "the page to close", func() bool { return r.rec.closedCount() == 1 && r.page.Info().Closed })
	if r.s.page(testTarget) != nil {
		t.Errorf("closed page is still registered")
	}
}

func TestChromiumHistoryRetriesWhileThePageSwapsProcess(t *testing.T) {
	attempts := 0
	r := newChromiumRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "Page.getNavigationHistory" {
			attempts++
			if attempts < 3 {
				return nil, "Not attached to an active page"
			}
			return json.RawMessage(`{"currentIndex":1,"entries":[{"id":1,"url":"https://a.example/"},{"id":2,"url":"https://b.example/"}]}`), ""
		}
		return nil, ""
	})
	r.d.refreshHistory(r.page)
	if !r.page.Info().CanBack {
		t.Fatalf("history was not read after %d attempts", attempts)
	}
}

func TestChromiumOpenCreatesATabWhateverTheEventOrder(t *testing.T) {
	for _, eventFirst := range []bool{true, false} {
		var r *chromiumRig
		attach := func() {
			r.f.Write(map[string]any{"method": "Target.attachedToTarget", "params": map[string]any{
				"sessionId":  "SESSION-2",
				"targetInfo": map[string]any{"targetId": "TARGET-2", "type": "page", "url": urlbar.Blank},
			}})
		}
		r = newChromiumRig(t, func(c rpctest.Call) (any, string) {
			if c.Method == "Target.createTarget" {
				if eventFirst {
					attach()
				} else {
					go func() {
						eventually(t, "the reply to be read", func() bool {
							r.d.mu.Lock()
							defer r.d.mu.Unlock()
							return r.d.await["TARGET-2"] != nil
						})
						attach()
					}()
				}
				return map[string]any{"targetId": "TARGET-2"}, ""
			}
			return nil, ""
		})
		p, err := r.d.open(context.Background())
		if err != nil {
			t.Fatalf("eventFirst=%v: %v", eventFirst, err)
		}
		if p.ID != "TARGET-2" || p.native != "SESSION-2" {
			t.Fatalf("eventFirst=%v: page = %q / %q", eventFirst, p.ID, p.native)
		}
		var params struct {
			URL       string `json:"url"`
			NewWindow bool   `json:"newWindow"`
		}
		for _, c := range r.f.Calls() {
			if c.Method == "Target.createTarget" {
				_ = json.Unmarshal(c.Params, &params)
			}
		}
		if params.URL != urlbar.Blank || params.NewWindow {
			t.Errorf("createTarget params = %+v: a page must be a tab of the hosted window, never a new window", params)
		}
		r.rec.mu.Lock()
		if len(r.rec.opened) != 0 {
			t.Errorf("eventFirst=%v: a tab asked for by open was reported as opened by the browser", eventFirst)
		}
		r.rec.mu.Unlock()
	}
}

func TestChromiumTabsOpenedByThePageAreReportedButOtherWindowsAreNot(t *testing.T) {
	windows := map[string]int{testTarget: 7, "TAB": 7, "POPUP": 9}
	r := newChromiumRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "Browser.getWindowForTarget" {
			var p struct {
				TargetID string `json:"targetId"`
			}
			_ = json.Unmarshal(c.Params, &p)
			return map[string]any{"windowId": windows[p.TargetID]}, ""
		}
		return nil, ""
	})
	r.d.mu.Lock()
	r.d.window = 7
	r.d.mu.Unlock()
	for id, sid := range map[string]string{"TAB": "S-TAB", "POPUP": "S-POPUP"} {
		r.f.Emit("", "Target.attachedToTarget", map[string]any{
			"sessionId":  sid,
			"targetInfo": map[string]any{"targetId": id, "type": "page", "url": "https://example.com/" + id, "openerId": testTarget},
		})
	}
	eventually(t, "the new tab to be reported", func() bool {
		r.rec.mu.Lock()
		defer r.rec.mu.Unlock()
		return len(r.rec.opened) == 1
	})
	eventually(t, "the popup window to be dropped", func() bool { return r.s.page("POPUP") == nil })
	r.rec.mu.Lock()
	opened := r.rec.opened[0]
	r.rec.mu.Unlock()
	if opened.ID != "TAB" || opened.Opener() != testTarget {
		t.Fatalf("opened = %q (opener %q)", opened.ID, opened.Opener())
	}
	if r.s.page("TAB") != opened {
		t.Fatalf("the new tab is not registered")
	}
	if !r.f.Called("S-POPUP", "Network.enable") {
		t.Errorf("requests of a separate window would not be recorded")
	}
}

func TestChromiumActivateAndShowing(t *testing.T) {
	state := "hidden"
	r := newChromiumRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "Runtime.evaluate" {
			return map[string]any{"result": map[string]any{"type": "string", "value": state}}, ""
		}
		return nil, ""
	})
	if on, err := r.d.showing(context.Background(), r.page); err != nil || on {
		t.Fatalf("showing = %v, %v for a hidden tab", on, err)
	}
	state = "visible"
	if on, err := r.d.showing(context.Background(), r.page); err != nil || !on {
		t.Fatalf("showing = %v, %v for a visible tab", on, err)
	}
	if err := r.d.activate(context.Background(), r.page); err != nil {
		t.Fatal(err)
	}
	if !r.f.Called("", "Target.activateTarget") {
		t.Fatalf("activation was not sent to the browser")
	}
}

func dialFake(t *testing.T, f *rpctest.Browser, onEvent func(rpc.Event)) *rpc.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rpc, err := rpc.Dial(ctx, f.URL(), onEvent)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(rpc.Close)
	return rpc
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

type recordedEvents struct {
	mu      sync.Mutex
	changed int
	opened  []*Page
	closed  []*Page
}

func (r *recordedEvents) events() Events {
	return Events{
		PageChanged: func(*Page) { r.mu.Lock(); r.changed++; r.mu.Unlock() },
		PageOpened:  func(p *Page) { r.mu.Lock(); r.opened = append(r.opened, p); r.mu.Unlock() },
		PageClosed:  func(p *Page) { r.mu.Lock(); r.closed = append(r.closed, p); r.mu.Unlock() },
	}
}

func (r *recordedEvents) closedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.closed)
}

func TestMain(m *testing.M) {
	if os.Getenv("RETE_LIVE_BROWSER") != "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "rete-browser-test-")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		_ = os.Setenv(name, dir)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestChromiumBodyThatUnpacksPastTheCapIsNotFetched(t *testing.T) {
	fetched := 0
	r := newChromiumRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "Network.getResponseBody" {
			fetched++
			return map[string]any{"body": "unpacked", "base64Encoded": false}, ""
		}
		return nil, ""
	})
	const url = "https://api.example.com/export.json"
	unpacked := netlog.MaxBodyBytes + 4096
	r.f.Emit(testSession, "Network.requestWillBeSent", map[string]any{"requestId": "Z", "request": map[string]any{"url": url, "method": "GET"}})
	r.f.Emit(testSession, "Network.responseReceived", map[string]any{"requestId": "Z", "response": map[string]any{"status": 200, "mimeType": "application/json"}})
	r.f.Emit(testSession, "Network.dataReceived", map[string]any{"requestId": "Z", "dataLength": netlog.MaxBodyBytes, "encodedDataLength": 30000})
	r.f.Emit(testSession, "Network.dataReceived", map[string]any{"requestId": "Z", "dataLength": 4096, "encodedDataLength": 100})
	r.f.Emit(testSession, "Network.loadingFinished", map[string]any{"requestId": "Z", "encodedDataLength": 30100})
	eventually(t, "the request to finish", func() bool {
		es := r.entries()
		return len(es) == 1 && es[0].Response.BodySize > 0
	})
	e := r.entry(t, url)
	if fetched != 0 {
		t.Errorf("bodies fetched = %d: a body of %d bytes once unpacked is over the cap of %d and must not be downloaded, however small it travelled", fetched, unpacked, netlog.MaxBodyBytes)
	}
	if e.Response.Content.Text != "" || e.Response.Content.Size != int64(unpacked) || e.Response.BodySize != 30100 {
		t.Errorf("content size = %d, text = %d bytes, body size = %d; want size %d, no text, body size 30100",
			e.Response.Content.Size, len(e.Response.Content.Text), e.Response.BodySize, unpacked)
	}
}
