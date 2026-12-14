package mitm

import (
	"context"
	"image"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nanorele/gio/io/key"
)

func TestResolveDoH_IPLiteralShortCircuits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := resolveDoH(ctx, "203.0.113.7"); got != "203.0.113.7" {
		t.Fatalf("IP literal must be returned as-is without any network call, got %q", got)
	}
	if got := resolveDoH(ctx, "2001:db8::1"); got != "2001:db8::1" {
		t.Fatalf("IPv6 literal must be returned as-is, got %q", got)
	}
}

func TestResolveDoH_InvalidHostYieldsEmpty(t *testing.T) {
	ctx := context.Background()
	if got := resolveDoH(ctx, "bad\x7fhost"); got != "" {
		t.Fatalf("unparsable request URL must yield empty, got %q", got)
	}
}

func TestResolveDoH_CancelledContextYieldsEmpty(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := resolveDoH(ctx, "example.invalid"); got != "" {
		t.Fatalf("cancelled context must yield empty, got %q", got)
	}
}

func TestRules_SetIgnoresEmptyHost(t *testing.T) {
	r := &Rules{}
	r.Set("   ", HostRule{Delay: time.Second})
	if r.Len() != 0 {
		t.Fatal("blank host must not create an entry")
	}
	r.Set("Example.COM:8443", HostRule{Delay: 5 * time.Millisecond})
	if r.Len() != 1 {
		t.Fatalf("want 1 rule after set on a nil map, got %d", r.Len())
	}
	if _, ok := r.Get("example.com"); !ok {
		t.Fatal("host should be normalized to a bare lowercase host")
	}
}

func TestDelayConn_AppliesDelayOnce(t *testing.T) {
	r := NewRules()
	r.Set("slow.example.com", HostRule{Delay: 40 * time.Millisecond})

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		buf := make([]byte, 4)
		_, _ = io.ReadFull(server, buf)
		_, _ = server.Write([]byte("pong"))
	}()

	dc := &delayConn{Conn: client, rules: r, host: "slow.example.com"}
	start := time.Now()
	if _, err := dc.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	first := time.Since(start)
	if first < 30*time.Millisecond {
		t.Errorf("the first write must apply the configured delay, took %v", first)
	}

	buf := make([]byte, 4)
	start = time.Now()
	if _, err := io.ReadFull(dc, buf); err != nil {
		t.Fatal(err)
	}
	if second := time.Since(start); second > 30*time.Millisecond {
		t.Errorf("the delay must apply only once, second op took %v", second)
	}
	if string(buf) != "pong" {
		t.Errorf("payload = %q", buf)
	}
}

func TestDelayConn_NoRuleNoDelay(t *testing.T) {
	r := NewRules()
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() { _, _ = io.ReadFull(server, make([]byte, 2)) }()

	dc := &delayConn{Conn: client, rules: r, host: "fast.example.com"}
	start := time.Now()
	if _, err := dc.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 30*time.Millisecond {
		t.Errorf("an unconfigured host must not be delayed, took %v", took)
	}
}

func TestRules_SetGetRemove(t *testing.T) {
	r := NewRules()
	r.Set("  Example.COM:8080 ", HostRule{Delay: 50 * time.Millisecond, UseDoH: true})
	if got, ok := r.Get("example.com"); !ok || got.Delay != 50*time.Millisecond || !got.UseDoH {
		t.Errorf("Get after normalised Set = %+v ok=%v", got, ok)
	}
	if _, ok := r.Get("other.test"); ok {
		t.Error("missing host must report not found")
	}
	r.Set("", HostRule{Delay: time.Second})
	if r.Len() != 1 {
		t.Errorf("an empty host must be rejected, len=%d", r.Len())
	}

	r.Set("b.test", HostRule{})
	snap := r.Snapshot()
	if len(snap) != 2 || snap[0].Host != "b.test" || snap[1].Host != "example.com" {
		t.Errorf("Snapshot must be sorted by host: %+v", snap)
	}

	r.Remove("EXAMPLE.com")
	if r.Len() != 1 {
		t.Errorf("Remove failed, len=%d", r.Len())
	}
	r.Remove("nonexistent.test")
	if r.Len() != 1 {
		t.Error("removing a missing host must not change the map")
	}
}

func TestNormalizeRuleHostAndDomain(t *testing.T) {
	cases := map[string]string{
		"  Example.COM  ": "example.com",
		"example.com:443": "example.com",
		"":                "",
		"[::1]:80":        "::1",
	}
	for in, want := range cases {
		if got := normalizeRuleHost(in); got != want {
			t.Errorf("normalizeRuleHost(%q) = %q, want %q", in, got, want)
		}
	}
	if got := normalizeDomain("Example.COM."); got != "example.com" {
		t.Errorf("normalizeDomain trailing dot = %q", got)
	}
}

func TestB4_DisabledRemoveCADoesNothing(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testAdmin.Store(true)
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrames(2)
	rig.s.RemoveCABtn.Click()
	rig.sidebarFrames(2)
	waitCAIdle(t, rig)
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("Remove is drawn disabled (nothing installed) but its handler ran: %v", calls)
	}

	testTrustByCN.Store(true)
	rig.sidebarFrames(2)
	rig.s.RemoveCABtn.Click()
	rig.sidebarFrames(2)
	waitCAIdle(t, rig)
	if got := strings.Join(trustCalls(), ","); got != "remove" {
		t.Errorf("an enabled Remove must still run once, calls = %q", got)
	}
}

func TestH20_FilterUsesAppWordRules(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	rig.focus(&rig.s.Filter)
	rig.s.Filter.SetText("alpha beta-gamma")
	rig.s.Filter.SetCaret(16, 16)
	rig.r.Queue(key.Event{Name: key.NameDeleteBackward, Modifiers: key.ModShortcut, State: key.Press})
	rig.frames(2)
	if got := rig.s.Filter.Text(); got != "alpha beta-" {
		t.Errorf("Ctrl+Backspace in the filter left %q, want %q", got, "alpha beta-")
	}
}

func fakeDoH(t *testing.T, answer string) (hits *atomic.Int32, queries *sync.Map) {
	t.Helper()
	hits = &atomic.Int32{}
	queries = &sync.Map{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		queries.Store(n, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		if answer == "" {
			_, _ = io.WriteString(w, `{"Status":3}`)
			return
		}
		_, _ = io.WriteString(w, `{"Status":0,"Answer":[{"type":1,"data":"`+answer+`"}]}`)
	}))
	prev := dohEndpoint
	dohEndpoint = srv.URL + "/resolve?name=%s&type=A"
	t.Cleanup(func() {
		dohEndpoint = prev
		srv.Close()
	})
	return hits, queries
}

func TestResolveDoHEscapesHost(t *testing.T) {
	hits, queries := fakeDoH(t, "198.51.100.7")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if got := resolveDoH(ctx, "app.example.com"); got != "198.51.100.7" {
		t.Fatalf("a valid name must resolve through DoH, got %q", got)
	}
	q, _ := queries.Load(int32(1))
	if q != "name=app.example.com&type=A" {
		t.Fatalf("DoH query = %q, want the bare name and type A", q)
	}

	before := hits.Load()
	for _, host := range []string{"a&type=AAAA.example.com", "x.example.com&name=evil.example.net", "a b.example.com", "*.example.com", "x.example.com/../admin?"} {
		if got := resolveDoH(ctx, host); got != "" {
			t.Errorf("resolveDoH(%q) = %q, want empty for a name that is not a hostname", host, got)
		}
	}
	queries.Range(func(_, v any) bool {
		raw := v.(string)
		if strings.Count(raw, "&") != 1 || !strings.HasSuffix(raw, "&type=A") {
			t.Errorf("host text leaked into the DoH query string: %q", raw)
		}
		return true
	})
	if after := hits.Load(); after != before {
		t.Errorf("invalid names must not be sent to the resolver, %d request(s) leaked", after-before)
	}

	if got := resolveDoH(ctx, "App.Example.com."); got != "198.51.100.7" {
		t.Fatalf("case and a trailing dot must not prevent resolution, got %q", got)
	}
	last, _ := queries.Load(hits.Load())
	if last != "name=app.example.com&type=A" {
		t.Errorf("DoH query = %q, want the normalized name", last)
	}
}

func TestResolveDoHIgnoresNonIPAnswer(t *testing.T) {
	fakeDoH(t, "evil.example.net:80/")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got := resolveDoH(ctx, "app.example.com"); got != "" {
		t.Fatalf("a DoH answer that is not an IP address must be ignored, got %q", got)
	}
}
