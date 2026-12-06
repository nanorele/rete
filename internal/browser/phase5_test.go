package browser

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/har"
	"rete/internal/persist"
)

func journalLine(t *testing.T, url, body string) []byte {
	t.Helper()
	e := entryFor(url)
	e.Response.Content.Text = body
	line, err := har.MarshalEntry(&e)
	if err != nil {
		t.Fatal(err)
	}
	return append(line, '\n')
}

func journalURLs(l *NetLog) []string {
	var urls []string
	for _, e := range l.Snapshot().Entries {
		urls = append(urls, e.Request.URL)
	}
	return urls
}

func TestJournalEntriesAfterAnOverlongLineAreStillLoaded(t *testing.T) {
	old := journalMaxLen
	journalMaxLen = 4 << 10
	t.Cleanup(func() { journalMaxLen = old })

	path := filepath.Join(t.TempDir(), "requests.jsonl")
	var file []byte
	file = append(file, journalLine(t, "https://a.example/", "")...)
	file = append(file, journalLine(t, "https://huge.example/", strings.Repeat("x", 32*journalMaxLen))...)
	file = append(file, journalLine(t, "https://b.example/", "")...)
	file = append(file, journalLine(t, "https://c.example/", "")...)
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewNetLog(path)
	l.Load()
	t.Cleanup(l.Close)
	got := strings.Join(journalURLs(l), " ")
	if want := "https://a.example/ https://b.example/ https://c.example/"; got != want {
		t.Fatalf("loaded %q, want %q: one record over the line limit must not hide the records after it", got, want)
	}
}

func TestJournalWithATornLastLineKeepsTheNextEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	torn := append(journalLine(t, "https://whole.example/", ""), []byte(`{"startedDateTime":"","request":{"method":"GET","url":"https://torn.exa`)...)
	if err := os.WriteFile(path, torn, 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewNetLog(path)
	l.Finish(l.Add(entryFor("https://next.example/")))
	l.Close()

	again := NewNetLog(path)
	again.Load()
	t.Cleanup(again.Close)
	got := strings.Join(journalURLs(again), " ")
	if want := "https://whole.example/ https://next.example/"; got != want {
		t.Fatalf("loaded %q, want %q: a record cut off by a crash must not swallow the one written after it", got, want)
	}
}

func TestSnapshotDeclaresThePagesItsEntriesReferTo(t *testing.T) {
	l := NewNetLog("")
	for _, e := range []har.Entry{
		{PageRef: "TAB-1", StartedDateTime: "2026-12-06T10:00:00Z", Request: har.Request{Method: "GET", URL: "https://one.example/"}},
		{PageRef: "TAB-1", StartedDateTime: "2026-12-06T10:00:01Z", Request: har.Request{Method: "GET", URL: "https://one.example/app.js"}},
		{StartedDateTime: "2026-12-06T10:00:02Z", Request: har.Request{Method: "GET", URL: "https://worker.example/"}},
		{PageRef: "TAB-2", StartedDateTime: "2026-12-06T10:00:03Z", Request: har.Request{Method: "GET", URL: "https://two.example/"}},
	} {
		l.Add(e)
	}
	data, err := har.Marshal(l.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := har.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]har.Page{}
	for _, p := range doc.Pages {
		if _, dup := pages[p.ID]; dup {
			t.Errorf("page %q is declared twice", p.ID)
		}
		pages[p.ID] = p
	}
	for _, e := range doc.Entries {
		if e.PageRef == "" {
			continue
		}
		if _, ok := pages[e.PageRef]; !ok {
			t.Errorf("%s refers to page %q, which the exported document does not declare", e.Request.URL, e.PageRef)
		}
	}
	if len(doc.Pages) != 2 {
		t.Fatalf("pages = %+v, want the two tabs", doc.Pages)
	}
	if p := doc.Pages[0]; p.ID != "TAB-1" || p.StartedDateTime != "2026-12-06T10:00:00Z" || p.Title != "https://one.example/" {
		t.Errorf("first page = %+v", p)
	}
}

func TestForwarderRefusesARequestAddressedToItself(t *testing.T) {
	f, err := StartForwarder(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	_, port, _ := net.SplitHostPort(f.Addr())
	for _, target := range []string{"/", "http://" + f.Addr() + "/", "http://localhost:" + port + "/x"} {
		c, err := net.Dial("tcp", f.Addr())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, f.Addr()); err != nil {
			t.Fatal(err)
		}
		status := make(chan int, 1)
		go func() {
			resp, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				status <- 0
				return
			}
			_ = resp.Body.Close()
			status <- resp.StatusCode
		}()
		deadline := time.Now().Add(5 * time.Second)
		got := -1
		for got < 0 {
			select {
			case got = <-status:
			case <-time.After(time.Millisecond):
				f.mu.Lock()
				depth := len(f.conns)
				f.mu.Unlock()
				if depth > 4 || time.Now().After(deadline) {
					f.Close()
					_ = c.Close()
					t.Fatalf("GET %s: the forwarder relayed the request to itself, %d connections deep and counting", target, depth)
				}
			}
		}
		_ = c.Close()
		if got != http.StatusBadRequest {
			t.Errorf("GET %s: status %d, want %d", target, got, http.StatusBadRequest)
		}
	}
}

func TestForwarderStillRelaysToOtherLocalPorts(t *testing.T) {
	f, err := StartForwarder(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	srv, hits := localService(t)
	if code := getVia(t, proxied(t, f), srv.URL); code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("status %d, %d hits: a server on another local port must stay reachable", code, hits.Load())
	}
}

func TestProfileIDCannotLeaveTheProfilesFolder(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	root := filepath.Join(Dir(), "profiles")
	keep := filepath.Join(root, "keep", "requests.jsonl")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{keep, statePath()} {
		if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"..", ".", " .. ", ". .", "..."} {
		dir := filepath.Clean(ProfileDir(id))
		if filepath.Dir(dir) != root || dir == root {
			t.Errorf("ProfileDir(%q) = %s, which is not a folder inside %s", id, dir, root)
			continue
		}
		if journal := JournalPath(id); filepath.Dir(journal) != dir {
			t.Errorf("JournalPath(%q) = %s, outside %s", id, journal, dir)
		}
		if err := RemoveProfileData(id); err != nil {
			t.Errorf("RemoveProfileData(%q): %v", id, err)
		}
		if err := ClearBrowsingData(id); err != nil {
			t.Errorf("ClearBrowsingData(%q): %v", id, err)
		}
		for _, file := range []string{keep, statePath()} {
			if _, err := os.Stat(file); err != nil {
				t.Fatalf("removing the data of profile %q deleted %s", id, file)
			}
		}
	}
}

func TestChromiumBodyThatUnpacksPastTheCapIsNotFetched(t *testing.T) {
	fetched := 0
	r := newChromiumRig(t, func(c fakeCall) (any, string) {
		if c.Method == "Network.getResponseBody" {
			fetched++
			return map[string]any{"body": "unpacked", "base64Encoded": false}, ""
		}
		return nil, ""
	})
	const url = "https://api.example.com/export.json"
	unpacked := MaxBodyBytes + 4096
	r.f.emit(testSession, "Network.requestWillBeSent", map[string]any{"requestId": "Z", "request": map[string]any{"url": url, "method": "GET"}})
	r.f.emit(testSession, "Network.responseReceived", map[string]any{"requestId": "Z", "response": map[string]any{"status": 200, "mimeType": "application/json"}})
	r.f.emit(testSession, "Network.dataReceived", map[string]any{"requestId": "Z", "dataLength": MaxBodyBytes, "encodedDataLength": 30000})
	r.f.emit(testSession, "Network.dataReceived", map[string]any{"requestId": "Z", "dataLength": 4096, "encodedDataLength": 100})
	r.f.emit(testSession, "Network.loadingFinished", map[string]any{"requestId": "Z", "encodedDataLength": 30100})
	eventually(t, "the request to finish", func() bool {
		es := r.entries()
		return len(es) == 1 && es[0].Response.BodySize > 0
	})
	e := r.entry(t, url)
	if fetched != 0 {
		t.Errorf("bodies fetched = %d: a body of %d bytes once unpacked is over the cap of %d and must not be downloaded, however small it travelled", fetched, unpacked, MaxBodyBytes)
	}
	if e.Response.Content.Text != "" || e.Response.Content.Size != int64(unpacked) || e.Response.BodySize != 30100 {
		t.Errorf("content size = %d, text = %d bytes, body size = %d; want size %d, no text, body size 30100",
			e.Response.Content.Size, len(e.Response.Content.Text), e.Response.BodySize, unpacked)
	}
}

func TestRPCCallThatTimedOutLeavesNothingPending(t *testing.T) {
	f := newFakeBrowser(t, false)
	hold := make(chan struct{})
	f.reply = func(fakeCall) (any, string) { <-hold; return nil, "" }
	defer close(hold)
	rpc := dialFake(t, f, nil)
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		err := rpc.Call(ctx, "", "slow", nil, nil)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want deadline exceeded", err)
		}
	}
	rpc.mu.Lock()
	pending := len(rpc.pending)
	rpc.mu.Unlock()
	if pending != 0 {
		t.Fatalf("%d calls are still pending after they gave up: each one is kept until the connection closes", pending)
	}
}

func TestReadJournalLines(t *testing.T) {
	long := strings.Repeat("L", 200<<10)
	in := "one\n\r\n  two  \r\n" + long + "\nthree\n" + strings.Repeat("M", 90) + "\nlast"
	var got []string
	readJournal(strings.NewReader(in), 64, func(line []byte) { got = append(got, string(line)) })
	if want := "one|two|three|last"; strings.Join(got, "|") != want {
		t.Fatalf("lines = %q, want %q", strings.Join(got, "|"), want)
	}
	got = nil
	readJournal(strings.NewReader(in), 1<<20, func(line []byte) { got = append(got, string(line)) })
	if len(got) != 6 || got[2] != long || len(got[4]) != 90 {
		t.Fatalf("with room for every line %d lines came back", len(got))
	}
	readJournal(strings.NewReader(""), 64, func([]byte) { t.Errorf("an empty journal produced a line") })
}

func TestJournalLoadStaysWithinTheBodyBudget(t *testing.T) {
	var file strings.Builder
	body := strings.Repeat("b", 1000)
	for i := 0; i < 40; i++ {
		file.Write(journalLine(t, fmt.Sprintf("https://example.com/%d", i), body))
	}
	file.WriteString("{broken\n")
	loaded, total := loadJournal(strings.NewReader(file.String()), 1<<20, 10_500)
	if total != 40 || len(loaded) != 40 {
		t.Fatalf("loaded %d of %d records, want 40 of 40", len(loaded), total)
	}
	var kept int64
	for i := range loaded {
		kept += entryBodySize(&loaded[i])
		if loaded[i].Request.URL != fmt.Sprintf("https://example.com/%d", i) {
			t.Fatalf("record %d is %s", i, loaded[i].Request.URL)
		}
	}
	if kept > 10_500 || kept < 10_000 {
		t.Fatalf("the loaded records hold %d body bytes, the budget is 10500", kept)
	}
	if loaded[0].Response.Content.Text != "" || loaded[39].Response.Content.Text != body {
		t.Fatalf("the budget must take bodies from the oldest records and leave the newest")
	}
}

type readHook struct {
	io.ReadCloser
	before func()
}

func (r *readHook) Read(p []byte) (int, error) {
	if r.before != nil {
		r.before()
		r.before = nil
	}
	return r.ReadCloser.Read(p)
}

func TestJournalClearedWhileItLoadsStaysEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	var file []byte
	for _, u := range []string{"https://a.example/", "https://b.example/", "https://c.example/"} {
		file = append(file, journalLine(t, u, "")...)
	}
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewNetLog(path)
	old := openJournal
	openJournal = func(path string) (io.ReadCloser, error) {
		f, err := old(path)
		if err != nil {
			return nil, err
		}
		return &readHook{ReadCloser: f, before: l.Clear}, nil
	}
	t.Cleanup(func() { openJournal = old })
	l.Load()
	if got := journalURLs(l); len(got) != 0 {
		t.Fatalf("the journal was cleared while it was being read, and afterwards holds %q", got)
	}
	kept := l.Add(entryFor("https://after.example/"))
	l.Finish(kept)
	l.Close()

	openJournal = old
	again := NewNetLog(path)
	again.Load()
	t.Cleanup(again.Close)
	if got := strings.Join(journalURLs(again), " "); got != "https://after.example/" {
		t.Fatalf("after a restart the cleared journal holds %q, want only what was recorded after it was cleared", got)
	}
}

func TestJournalRecordWrittenWhileItLoadsIsNotLoadedTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	if err := os.WriteFile(path, journalLine(t, "https://old.example/", ""), 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewNetLog(path)
	old := openJournal
	openJournal = func(path string) (io.ReadCloser, error) {
		f, err := old(path)
		if err != nil {
			return nil, err
		}
		return &readHook{ReadCloser: f, before: func() { l.Finish(l.Add(entryFor("https://live.example/"))) }}, nil
	}
	t.Cleanup(func() { openJournal = old })
	l.Load()
	t.Cleanup(l.Close)
	if got := strings.Join(journalURLs(l), " "); got != "https://old.example/ https://live.example/" {
		t.Fatalf("journal = %q: a request that finished while the file was being read must appear once", got)
	}
}

func TestReopeningAnAddressDoesNotMakeItThePersonsOwn(t *testing.T) {
	r := newChromiumRig(t, nil)
	r.s.fwd.Isolate()
	r.d.mu.Lock()
	r.d.spare = append(r.d.spare, r.page, r.page)
	r.d.mu.Unlock()
	g, _ := r.s.fwd.watch()

	if _, err := r.s.Reopen(context.Background(), "http://192.168.1.1/setup"); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	eventually(t, "the navigation", func() bool { return r.f.called(testSession, "Page.navigate") })
	if g.isTrusted("192.168.1.1") {
		t.Fatalf("an address a page left in a tab became trusted by restoring the tab: any page of the profile may now reach it")
	}
	if _, err := r.s.Open(context.Background(), "http://192.168.1.1/setup"); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !g.isTrusted("192.168.1.1") {
		t.Fatalf("an address the person typed is not theirs to reach")
	}
}

func TestProfileDataIsRemovedOnceTheBrowserLetsGoOfIt(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	for name, remove := range map[string]func(string) error{"RemoveProfileData": RemoveProfileData, "ClearBrowsingData": ClearBrowsingData} {
		id := "p-" + name
		dir := DataDir(id, EngineChrome)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		cookies := filepath.Join(dir, "Cookies")
		if err := os.WriteFile(cookies, []byte("session=secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		held, err := os.Open(cookies)
		if err != nil {
			t.Fatal(err)
		}
		release := time.AfterFunc(300*time.Millisecond, func() { _ = held.Close() })
		err = remove(id)
		release.Stop()
		_ = held.Close()
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, statErr := os.Stat(cookies); statErr == nil {
			t.Errorf("%s left %s behind: a browser that was just stopped still holds its files for a moment", name, cookies)
		}
	}
}

func TestBlockerThatCannotBeFetchedDoesNotHoldTheLaunchUp(t *testing.T) {
	if blockerFetchTimeout > 6*time.Second {
		t.Errorf("a browser start waits up to %v for the blocker package before the browser is even launched", blockerFetchTimeout)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-hang }))
	defer srv.Close()
	defer close(hang)
	oldSource, oldTimeout := blockerSource, blockerFetchTimeout
	blockerSource, blockerFetchTimeout = srv.URL+"/latest.xpi", 150*time.Millisecond
	t.Cleanup(func() { blockerSource, blockerFetchTimeout = oldSource, oldTimeout })

	s := newTestSession(t, nil)
	began := time.Now()
	seedBlocker(s)
	if took := time.Since(began); took > 3*time.Second {
		t.Fatalf("seedBlocker took %v with a source that does not answer", took)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "extensions", blockerID+".xpi")); err == nil {
		t.Fatalf("something was installed without a package")
	}
}

func TestProxyErrorPageDoesNotNameTheUpstreamProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	n, _ := strconv.Atoi(port)

	for _, scheme := range []string{ProxyHTTP, ProxySOCKS5, ProxyHTTPS} {
		up := Proxy{Enabled: true, Scheme: scheme, Host: "localhost", Port: n, User: "user", Pass: "hunter2"}
		f, err := StartForwarder(up)
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range []string{
			"GET http://site.example/ HTTP/1.1\r\nHost: site.example\r\n\r\n",
			"CONNECT site.example:443 HTTP/1.1\r\nHost: site.example:443\r\n\r\n",
		} {
			c, err := net.Dial("tcp", f.Addr())
			if err != nil {
				t.Fatal(err)
			}
			_ = c.SetDeadline(time.Now().Add(20 * time.Second))
			if _, err := io.WriteString(c, request); err != nil {
				t.Fatal(err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				t.Fatalf("%s %q: %v", scheme, request[:7], err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			_ = c.Close()
			text := string(body)
			if resp.StatusCode != http.StatusBadGateway || !strings.Contains(text, "upstream proxy") {
				t.Errorf("%s %q: status %d, body %q", scheme, request[:7], resp.StatusCode, text)
			}
			for _, secret := range []string{port, "localhost", "127.0.0.1", "::1", "hunter2"} {
				if strings.Contains(text, secret) {
					t.Errorf("%s %q: the error page shows %q of the upstream proxy to the page that asked: %q", scheme, request[:7], secret, text)
				}
			}
		}
		f.Close()
	}
}

func TestProxyErrorTextKeepsWhatTheProxySaid(t *testing.T) {
	up := Proxy{Enabled: true, Scheme: ProxyHTTP, Host: "proxy.corp.example", Port: 3128}
	for _, c := range []struct {
		err  error
		want string
	}{
		{errors.New("proxy rejected the credentials (407)"), "proxy rejected the credentials (407)"},
		{errors.New("socks5: connect failed: host unreachable"), "socks5: connect failed: host unreachable"},
		{fmt.Errorf("handshake with proxy.corp.example:3128 failed at proxy.corp.example"), "handshake with the proxy failed at the proxy"},
		{&net.DNSError{Err: "no such host", Name: "proxy.corp.example", IsNotFound: true}, "the address of the upstream proxy could not be resolved"},
		{&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(10, 1, 2, 3), Port: 3128}, Err: errors.New("connection refused")}, "the upstream proxy could not be reached: connection refused"},
	} {
		if got := proxyErrorText(up, c.err); got != c.want {
			t.Errorf("proxyErrorText(%v) = %q, want %q", c.err, got, c.want)
		}
	}
	direct := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(203, 0, 113, 7), Port: 80}, Err: errors.New("connection refused")}
	if got := proxyErrorText(Proxy{}, direct); got != direct.Error() {
		t.Errorf("without an upstream proxy the error is %q, want it as it is: %q", got, direct.Error())
	}
}

func TestStateFileThatCannotBeReadIsKeptAside(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	kept := statePath() + ".corrupt"

	if st := LoadState(); len(st.Profiles) != 0 {
		t.Fatalf("state without a file = %+v", st)
	}
	if _, err := os.Stat(kept); err == nil {
		t.Fatalf("a missing state file left %s behind", kept)
	}
	if log, _ := os.ReadFile(DiagPath()); len(log) != 0 {
		t.Fatalf("a missing state file is reported in the diagnostic log: %q", log)
	}

	first := []byte(`{"profiles":[{"id":"a","name":"Work","engine":"chrome"},{"id":"b","name":"Bank"`)
	if err := os.WriteFile(statePath(), first, 0o600); err != nil {
		t.Fatal(err)
	}
	if st := LoadState(); len(st.Profiles) != 0 || len(st.Tabs) != 0 {
		t.Fatalf("a broken state file produced %+v", st)
	}
	if got, err := os.ReadFile(kept); err != nil || string(got) != string(first) {
		t.Fatalf("the unreadable state file was not kept as %s (%v): the next save replaces it with a fresh profile and the person's profiles are gone", filepath.Base(kept), err)
	}
	if _, err := os.Stat(statePath()); err == nil {
		t.Errorf("the unreadable file is still in place as well")
	}
	if log, _ := os.ReadFile(DiagPath()); !strings.Contains(string(log), filepath.Base(kept)) {
		t.Errorf("the diagnostic log does not say where the file went: %q", log)
	}

	if err := SaveState(State{Profiles: []Profile{{ID: "new", Name: "Default", Engine: EngineChrome}}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(kept); string(got) != string(first) {
		t.Fatalf("saving a fresh state touched the copy that was kept aside")
	}
	if st := LoadState(); len(st.Profiles) != 1 || st.Profiles[0].ID != "new" {
		t.Fatalf("state after a fresh save = %+v", st)
	}

	second := []byte("second{")
	if err := os.WriteFile(statePath(), second, 0o600); err != nil {
		t.Fatal(err)
	}
	LoadState()
	if got, _ := os.ReadFile(kept); string(got) != string(second) {
		t.Fatalf("the copy kept aside is %q, want the latest unreadable file", got)
	}
}
