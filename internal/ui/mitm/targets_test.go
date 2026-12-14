package mitm

import (
	"bufio"
	"bytes"
	"image"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/unit"
)

func TestAudit06_TargetDelayCanBeCleared(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecTargetsOpen = true
	rig.s.Proxy.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamAuto, TLS: TLSDecrypt, Delay: 250 * time.Millisecond})
	rig.sidebarFrames(2)
	row := rig.s.TargetRows["shop.example.com"]
	row.Expanded = true
	rig.sidebarFrames(2)
	if got := row.DelayInput.Text(); got != "250" {
		t.Fatalf("precondition: delay field = %q, want the stored 250", got)
	}
	row.DelayInput.SetText("")
	rig.sidebarFrames(3)
	if got := row.DelayInput.Text(); got != "" {
		t.Errorf("emptied Delay field was refilled with %q", got)
	}
	if got := rig.s.Proxy.Targets.Snapshot()[0].Delay; got != 0 {
		t.Errorf("an emptied Delay field must mean no delay, target still has %v", got)
	}
}

func TestAudit10_ChevronStaysOnScreenInNarrowSidebar(t *testing.T) {
	const w = 124
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, false
	rig.s.Proxy.Targets.Add(&Target{Domain: "a.example.com"})
	rig.s.Proxy.Targets.Add(&Target{Domain: "b.example.com"})
	rig.sidebarFrameW(w)
	rig.sidebarFrameW(w)
	l, ok := findLabelPrefix(rig.labels(), "Targets")
	if !ok {
		t.Fatal("Targets header not on screen")
	}
	rig.sidebarClick(w, float32(w-14), float32(l.bounds.Min.Y+6))
	if !rig.s.SecTargetsOpen {
		t.Errorf("clicking the right end of the Targets header (x=%d of %d) did not expand it: the chevron is off-screen", w-14, w)
	}
}

func TestAudit10_AccordionRowsFitDefaultSidebar(t *testing.T) {
	const w = 213
	rig := newUIRig(t, image.Pt(1200, 2400))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen, rig.s.SecMROpen = true, true, true
	rig.s.Proxy.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamAuto, TLS: TLSDecrypt})
	rig.sidebarFrameW(w)
	rig.s.TargetRows["shop.example.com"].Expanded = true
	rig.sidebarFrameW(w)
	rig.sidebarFrameW(w)
	ls := rig.labels()
	th := rig.host.Theme
	checks := []struct {
		txt  string
		size unit.Sp
		bold bool
	}{
		{"regex", 11, false},
		{"DoH resolve", 11, false},
		{"Export PEM", 12, false},
		{"Export DER", 12, false},
		{"Remove", 12, false},
		{"request", 12, false},
		{"header", 12, false},
	}
	for _, c := range checks {
		l, ok := findLabel(ls, c.txt)
		if !ok {
			t.Errorf("%q is not on screen in a %dpx sidebar", c.txt, w)
			continue
		}
		need := textWidth(th, c.size, c.txt, c.bold)
		if l.bounds.Dx() < need || l.bounds.Min.X+need > w {
			t.Errorf("%q does not fit a %dpx sidebar: %dpx available at x=%d, needs %dpx", c.txt, w, l.bounds.Dx(), l.bounds.Min.X, need)
		}
	}
}

func TestTargets_MarkOnUnknownDomainIsNoop(t *testing.T) {
	tg := NewTargets()
	tg.markRequest("nobody.example.com")
	tg.markError("nobody.example.com", "boom")
	if tg.Len() != 0 {
		t.Fatal("marking an unknown domain must not create entries")
	}
	tg.Update("nobody.example.com", func(*Target) { t.Error("edit must not run for an unknown domain") })
}

func reverseTarget(addr string) *Target {
	return &Target{
		Domain:       "rev.example.com",
		Upstream:     UpstreamManual,
		UpstreamAddr: addr,
		TLS:          TLSDecrypt,
	}
}

func newReverseRequest(t *testing.T, method, uri, body string) *http.Request {
	t.Helper()
	raw := method + " " + uri + " HTTP/1.1\r\nHost: rev.example.com\r\nX-Probe: yes\r\n"
	raw += "Content-Length: " + itoaLen(body) + "\r\n\r\n" + body
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("ReadRequest: %v", err)
	}
	return req
}

func itoaLen(s string) string {
	n := len(s)
	if n == 0 {
		return "0"
	}
	var d []byte
	for n > 0 {
		d = append([]byte{byte('0' + n%10)}, d...)
		n /= 10
	}
	return string(d)
}

func runReverse(t *testing.T, p *Proxy, tg *Target, req *http.Request) *http.Response {
	t.Helper()
	cli, srv := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.handleReverseHTTP(srv, req, tg)
		_ = srv.Close()
	}()
	_ = cli.SetDeadline(time.Now().Add(10 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(cli), req)
	if err != nil {
		_ = cli.Close()
		<-done
		t.Fatalf("ReadResponse: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	_ = cli.Close()
	<-done
	return resp
}

func TestReverseHTTP_ResolveFailureMarksTargetError(t *testing.T) {
	p := NewProxy(NewStore())
	tg := reverseTarget("")
	p.Targets.Add(tg)

	resp := runReverse(t, p, tg, newReverseRequest(t, "GET", "/", ""))
	if resp.StatusCode != 502 {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	views := p.Targets.Snapshot()
	if len(views) != 1 || views[0].Status != StatusError || views[0].LastErr == "" {
		t.Errorf("target should be in error state: %+v", views)
	}
	flows := p.Store.Snapshot()
	if len(flows) != 1 || flows[0].StatusCode != 502 || flows[0].Error == "" {
		t.Errorf("flow should record the resolve failure: %+v", flows)
	}
}

func TestReverseHTTP_UpstreamDialFailure(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	dead := l.Addr().String()
	_ = l.Close()

	p := NewProxy(NewStore())
	tg := reverseTarget(dead)
	p.Targets.Add(tg)

	resp := runReverse(t, p, tg, newReverseRequest(t, "GET", "/", ""))
	if resp.StatusCode != 502 {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	views := p.Targets.Snapshot()
	if len(views) != 1 || views[0].Status != StatusError {
		t.Errorf("target should be in error state: %+v", views)
	}
}

func TestReverseHTTP_TargetDelayIsApplied(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer up.Close()

	p := NewProxy(NewStore())
	tg := reverseTarget(strings.TrimPrefix(up.URL, "http://"))
	tg.Delay = 60 * time.Millisecond
	p.Targets.Add(tg)

	start := time.Now()
	resp := runReverse(t, p, tg, newReverseRequest(t, "GET", "/", ""))
	if elapsed := time.Since(start); elapsed < 50*time.Millisecond {
		t.Fatalf("target delay not applied: %v", elapsed)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestTargetsConcurrentMatchAndUpdateNoRace(t *testing.T) {
	tg := NewTargets()
	tg.Add(&Target{Domain: "example.com", Upstream: UpstreamManual, UpstreamAddr: "1.1.1.1:80"})

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if m, ok := tg.Match("example.com"); ok {
						_ = m.UpstreamAddr
						_ = m.Upstream
						_ = m.TLS
						_ = m.Delay
					}
					tg.markRequest("example.com")
				}
			}
		}()
	}
	for i := 0; i < 300; i++ {
		addr := "2.2.2.2:90"
		if i%2 == 0 {
			addr = "3.3.3.3:70"
		}
		tg.Update("example.com", func(x *Target) { x.UpstreamAddr = addr })
	}
	close(stop)
	wg.Wait()
}

func targetByDomain(t *testing.T, s *UIState, domain string) Target {
	t.Helper()
	for _, v := range s.Proxy.Targets.Snapshot() {
		if v.Domain == domain {
			return v.Target
		}
	}
	t.Fatalf("target %q not found", domain)
	return Target{}
}

func TestTargetExpandPreservesUpstreamAddr(t *testing.T) {
	cases := []struct {
		name     string
		upstream string
		addr     string
	}{
		{"manual upstream", UpstreamManual, "127.0.0.1:8080"},
		{"auto upstream", UpstreamAuto, "10.0.0.5:9000"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1200, 800))
			s := rig.s
			s.Proxy.Targets.Add(&Target{Domain: "example.com", Upstream: c.upstream, UpstreamAddr: c.addr})
			row := &TargetRow{}
			s.TargetRows["example.com"] = row

			row.Expand.Click()
			s.targetsEvents(rig.gtx())

			if got := targetByDomain(t, s, "example.com").UpstreamAddr; got != c.addr {
				t.Errorf("UpstreamAddr = %q after expanding the row, want %q preserved", got, c.addr)
			}
			if !row.Expanded {
				t.Error("row did not expand")
			}
			if row.AddrInput.Text() != c.addr {
				t.Errorf("AddrInput = %q, want the row seeded with %q", row.AddrInput.Text(), c.addr)
			}
		})
	}
}

func TestTargetEditAddrStillApplies(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	s := rig.s
	s.Proxy.Targets.Add(&Target{Domain: "example.com", Upstream: UpstreamManual, UpstreamAddr: "1.1.1.1:80"})
	row := &TargetRow{}
	s.TargetRows["example.com"] = row

	row.Expand.Click()
	s.targetsEvents(rig.gtx())

	row.AddrInput.SetText("2.2.2.2:90")
	s.targetsEvents(rig.gtx())

	if got := targetByDomain(t, s, "example.com").UpstreamAddr; got != "2.2.2.2:90" {
		t.Errorf("UpstreamAddr = %q, want the edited value applied", got)
	}
}

func TestTargetClearAddrStillApplies(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	s := rig.s
	s.Proxy.Targets.Add(&Target{Domain: "example.com", Upstream: UpstreamManual, UpstreamAddr: "1.1.1.1:80"})
	row := &TargetRow{}
	s.TargetRows["example.com"] = row

	row.Expand.Click()
	s.targetsEvents(rig.gtx())

	row.AddrInput.SetText("")
	s.targetsEvents(rig.gtx())

	if got := targetByDomain(t, s, "example.com").UpstreamAddr; got != "" {
		t.Errorf("UpstreamAddr = %q, want the user's explicit clear to apply", got)
	}
}

func TestTargetCollapsedRowDoesNotTouchAddr(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	s := rig.s
	s.Proxy.Targets.Add(&Target{Domain: "example.com", Upstream: UpstreamManual, UpstreamAddr: "1.1.1.1:80"})
	s.TargetRows["example.com"] = &TargetRow{}

	s.targetsEvents(rig.gtx())

	if got := targetByDomain(t, s, "example.com").UpstreamAddr; got != "1.1.1.1:80" {
		t.Errorf("UpstreamAddr = %q, want untouched while collapsed", got)
	}
}

func TestUILayout_SidebarAddTarget(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecTargetsOpen = true
	rig.sidebarFrames(2)

	rig.s.TargetInput.SetText("added.example.com")
	rig.s.TargetAddBtn.Click()
	rig.sidebarFrames(2)
	if rig.s.Proxy.Targets.Len() != 1 {
		t.Fatalf("target was not added, len=%d", rig.s.Proxy.Targets.Len())
	}
	if rig.s.TargetInput.Text() != "" {
		t.Errorf("the input must be cleared after adding, got %q", rig.s.TargetInput.Text())
	}

	rig.s.TargetInput.SetText("not-a-domain")
	rig.s.TargetAddBtn.Click()
	rig.sidebarFrames(2)
	if rig.s.Proxy.Targets.Len() != 1 {
		t.Errorf("an invalid domain must not be added, len=%d", rig.s.Proxy.Targets.Len())
	}
	if rig.s.TargetBanner == "" {
		t.Error("an invalid domain must set a banner")
	}
}

func TestTargets_AddValidationAndDuplicates(t *testing.T) {
	tg := NewTargets()
	cases := []struct {
		domain string
		want   bool
	}{
		{"example.com", true},
		{"EXAMPLE.com", false},
		{"sub.example.com", true},
		{"*.wild.example.com", true},
		{"example.com:443", false},
		{"nodot", false},
		{"", false},
		{"-bad.example.com", false},
		{"bad-.example.com", false},
		{"under_score.com", false},
		{strings.Repeat("a", 64) + ".com", false},
	}
	for _, c := range cases {
		got := tg.Add(&Target{Domain: c.domain})
		if got != c.want {
			t.Errorf("Add(%q) = %v, want %v", c.domain, got, c.want)
		}
	}
}

func TestTargets_AddAppliesDefaults(t *testing.T) {
	tg := NewTargets()
	if !tg.Add(&Target{Domain: "a.example.com"}) {
		t.Fatal("add failed")
	}
	v := tg.Snapshot()[0]
	if v.Upstream != UpstreamAuto || v.TLS != TLSDecrypt || v.Status != StatusWaiting {
		t.Errorf("defaults wrong: %+v", v)
	}
}

func TestTargets_MatchWildcard(t *testing.T) {
	tg := NewTargets()
	tg.Add(&Target{Domain: "exact.example.com"})
	tg.Add(&Target{Domain: "*.wild.example.com"})

	cases := []struct {
		host string
		want bool
	}{
		{"exact.example.com", true},
		{"EXACT.example.com", true},
		{"exact.example.com:443", true},
		{"a.wild.example.com", true},
		{"a.b.wild.example.com", true},
		{"wild.example.com", false},
		{"other.example.com", false},
		{"", false},
	}
	for _, c := range cases {
		_, ok := tg.Match(c.host)
		if ok != c.want {
			t.Errorf("Match(%q) = %v, want %v", c.host, ok, c.want)
		}
	}
}

func TestTargets_UpdateRemoveAndStatus(t *testing.T) {
	tg := NewTargets()
	tg.Add(&Target{Domain: "a.example.com"})
	tg.Update("A.EXAMPLE.COM", func(x *Target) { x.UpstreamAddr = "1.2.3.4:80" })
	if got := tg.Snapshot()[0].UpstreamAddr; got != "1.2.3.4:80" {
		t.Errorf("Update must normalise the domain, got %q", got)
	}
	tg.Update("missing.example.com", func(x *Target) { x.UpstreamAddr = "boom" })

	m, ok := tg.Match("a.example.com")
	if !ok {
		t.Fatal("match failed")
	}
	if same, _ := tg.Match("a.example.com"); same == m {
		t.Error("Match must return a copy, not the shared internal pointer")
	}
	tg.markRequest(m.Domain)
	if v := tg.Snapshot()[0]; v.Status != StatusProxying || v.Requests != 1 {
		t.Errorf("markRequest: %+v", v)
	}
	tg.markError(m.Domain, "dial failed")
	if v := tg.Snapshot()[0]; v.Status != StatusError || v.LastErr != "dial failed" {
		t.Errorf("markError: %+v", v)
	}

	tg.Remove("missing.example.com")
	if tg.Len() != 1 {
		t.Errorf("removing a missing domain changed the list, len=%d", tg.Len())
	}
	tg.Remove("A.example.com")
	if tg.Len() != 0 {
		t.Errorf("Remove failed, len=%d", tg.Len())
	}
}

func TestTargets_Notify(t *testing.T) {
	tg := NewTargets()
	var n int
	tg.SetNotify(func() { n++ })
	tg.Add(&Target{Domain: "a.example.com"})
	if n == 0 {
		t.Error("Add must notify")
	}
	tg.SetNotify(nil)
	before := n
	tg.Remove("a.example.com")
	if n != before {
		t.Error("SetNotify(nil) must stop notifications")
	}
}

func TestHostsLine(t *testing.T) {
	cases := map[string]string{
		"example.com":      "127.0.0.1    example.com",
		"*.example.com":    "127.0.0.1    example.com",
		"EXAMPLE.com:443 ": "127.0.0.1    example.com",
	}
	for in, want := range cases {
		if got := HostsLine(in); got != want {
			t.Errorf("HostsLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUIEvents_TargetRowControls(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecTargetsOpen = true
	rig.s.Proxy.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamAuto, TLS: TLSDecrypt})
	rig.sidebarFrames(2)

	row := rig.s.TargetRows["shop.example.com"]
	if row == nil {
		t.Fatal("target row was not created by the sidebar layout")
	}

	row.UpstreamManual.Click()
	rig.sidebarFrames(2)
	if got := rig.s.Proxy.Targets.Snapshot()[0].Upstream; got != UpstreamManual {
		t.Errorf("Upstream = %q, want %q", got, UpstreamManual)
	}
	row.UpstreamAuto.Click()
	rig.sidebarFrames(2)
	if got := rig.s.Proxy.Targets.Snapshot()[0].Upstream; got != UpstreamAuto {
		t.Errorf("Upstream = %q, want %q", got, UpstreamAuto)
	}

	row.TLSTunnel.Click()
	rig.sidebarFrames(2)
	if got := rig.s.Proxy.Targets.Snapshot()[0].TLS; got != TLSTunnel {
		t.Errorf("TLS = %q, want %q", got, TLSTunnel)
	}
	row.TLSDecrypt.Click()
	rig.sidebarFrames(2)
	if got := rig.s.Proxy.Targets.Snapshot()[0].TLS; got != TLSDecrypt {
		t.Errorf("TLS = %q, want %q", got, TLSDecrypt)
	}

	row.Copy.Click()
	rig.sidebarFrames(2)
	if rig.s.StatusBanner != "Copied hosts line" {
		t.Errorf("banner = %q", rig.s.StatusBanner)
	}

	row.Expand.Click()
	rig.sidebarFrames(2)
	if !row.Expanded {
		t.Error("Expand must open the row")
	}

	row.Remove.Click()
	rig.sidebarFrames(2)
	if rig.s.Proxy.Targets.Len() != 0 {
		t.Errorf("Remove failed, len=%d", rig.s.Proxy.Targets.Len())
	}
	if rig.s.TargetRows["shop.example.com"] != nil {
		t.Error("Remove must drop the row state")
	}
}

func TestUIEvents_TargetDelayInput(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecTargetsOpen = true
	rig.s.Proxy.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamAuto, TLS: TLSDecrypt})
	rig.sidebarFrames(2)

	row := rig.s.TargetRows["shop.example.com"]
	row.Expanded = true
	row.DelayInput.SetText("250")
	rig.sidebarFrames(2)
	if got := rig.s.Proxy.Targets.Snapshot()[0].Delay; got != 250*time.Millisecond {
		t.Errorf("Delay = %v, want 250ms", got)
	}

	row.DelayInput.SetText("not-a-number")
	rig.sidebarFrames(2)
	if got := rig.s.Proxy.Targets.Snapshot()[0].Delay; got != 250*time.Millisecond {
		t.Errorf("an unparseable delay must be ignored, got %v", got)
	}
}

func TestB11_TargetRowExpandsFromItsStatusLine(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTLSOpen = false
	rig.s.Proxy.Targets.Add(&Target{Domain: "shop.example.com"})
	rig.sidebarFrames(2)
	l, ok := findLabelPrefix(rig.labels(), "waiting ·")
	if !ok {
		t.Fatal("target status line not on screen")
	}
	rig.sidebarClick300(float32(l.bounds.Min.X+20), float32(l.bounds.Min.Y+5))
	if !rig.s.TargetRows["shop.example.com"].Expanded {
		t.Error("clicking a target's status line did not expand the row; only the domain text does")
	}
}

func TestP4B11_RowMenuButtonIsAFullHeightTarget(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	row := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	want := flowByPath(t, rig.s, "/checkout").ID
	x := float32(rig.s.LeftDrawn - listGutter(rig.gtx(), rig.host.Theme, &rig.s.List) - widgets.TableHInset - 8)
	y0, y1 := row.bounds.Min.Y-20, row.bounds.Min.Y+40
	rowTop, rowBottom := rig.hoverRange(60, y0, y1, func() bool { w := rig.s.rowLive[want]; return w != nil && w.Click.Hovered() })
	btnTop, btnBottom := rig.hoverRange(x, y0, y1, func() bool { w := rig.s.rowLive[want]; return w != nil && w.More.Hovered() })
	if rowTop < 0 || btnTop < 0 {
		t.Fatalf("row %d..%d, menu button %d..%d: not found", rowTop, rowBottom, btnTop, btnBottom)
	}
	if btnTop != rowTop || btnBottom != rowBottom {
		t.Errorf("the row is %d..%d (%dpx) but its menu button reacts only in %d..%d (%dpx)", rowTop, rowBottom, rowBottom-rowTop, btnTop, btnBottom, btnBottom-btnTop)
	}
	mid := float32(rowTop+rowBottom) / 2
	left, right := 100, 100
	for dx := -16; dx <= 16; dx++ {
		rig.move(x+float32(dx), mid)
		rig.frame()
		if w := rig.s.rowLive[want]; w != nil && w.More.Hovered() {
			if left == 100 {
				left = dx
			}
			right = dx + 1
		}
	}
	if w := right - left; w < 18 || w > 22 {
		t.Errorf("the row menu button is %dpx wide (%d..%d around its glyph), want 18-22", w, left, right)
	}
	if left+right < -1 || left+right > 1 {
		t.Errorf("the row menu button is not centred on its glyph: %d..%d", left, right)
	}
	for _, y := range []float32{float32(rowTop + 1), float32(rowBottom - 2)} {
		rig.s.CtxOpen = false
		rig.s.CtxFlowID = 0
		rig.frames(1)
		rig.move(x, y)
		rig.frames(2)
		if got := rig.r.Cursor(); got != pointer.CursorPointer {
			t.Errorf("y=%v: cursor %v over the row menu button, want the hand", y, got)
		}
		rig.click(x, y)
		if !rig.s.CtxOpen || rig.s.CtxFlowID != want {
			t.Errorf("y=%v: a click at the edge of the row over its menu button did not open the row menu (open=%v flow=%d want %d)", y, rig.s.CtxOpen, rig.s.CtxFlowID, want)
		}
	}
	rig.s.CtxOpen = false
	rig.frames(2)
	after := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	if after.bounds.Min.X != row.bounds.Min.X || after.bounds.Max.X != row.bounds.Max.X {
		t.Errorf("the row text moved sideways: %v -> %v", row.bounds, after.bounds)
	}
	tm := mustLabel(t, rig.labels(), "3.00s")
	if gap := int(x) - 8 - tm.bounds.Max.X; gap != 6 {
		t.Errorf("the gap between the last column and the menu glyph is %dpx, want 6", gap)
	}
}

func TestP5M1_SidebarFieldsShowTheTextCursorInsideTheAppSidebar(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 1700))
	rig.pinFont()
	s := rig.s
	s.SecTargetsOpen, s.SecTLSOpen, s.SecIRulesOpen, s.SecMROpen, s.SecScopeOpen = true, true, true, true, true
	s.Proxy.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamManual, TLS: TLSDecrypt})
	for i := 0; i < 3; i++ {
		rig.hostedSidebarFrame()
	}
	s.TargetRows["shop.example.com"].Expanded = true
	for i := 0; i < 3; i++ {
		rig.hostedSidebarFrame()
	}

	fields := []string{
		"example.com  or  *.example.com",
		"real ip:port",
		"0",
		"example.com",
		"Header-Name",
		"new value  (empty = delete)",
		"optional comment",
		"substring or regex",
	}
	for _, hint := range fields {
		l := mustLabel(t, rig.labels(), hint)
		if got := rig.cursorAt(rig.hostedSidebarFrame, l.bounds.Min.X+8, l.bounds.Min.Y+6); got != pointer.CursorText {
			t.Errorf("field %q: cursor is %v over the text field, want the text I-beam", hint, got)
		}
	}
	for _, name := range []string{"Add domain", "Add condition", "Add rule", "Add scope rule", "Targets · reverse proxy", "Generate CA", "request", "include"} {
		l := mustLabel(t, rig.labels(), name)
		if got := rig.cursorAt(rig.hostedSidebarFrame, l.bounds.Min.X+3, l.bounds.Min.Y+5); got != pointer.CursorPointer {
			t.Errorf("button %q: cursor is %v, want the hand", name, got)
		}
	}
	l := mustLabel(t, rig.labels(), "ADD REVERSE-PROXY DOMAIN")
	if got := rig.cursorAt(rig.hostedSidebarFrame, l.bounds.Min.X+3, l.bounds.Min.Y+4); got != pointer.CursorDefault {
		t.Errorf("caption: cursor is %v over plain text, want the default arrow", got)
	}
}
