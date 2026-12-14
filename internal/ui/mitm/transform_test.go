package mitm

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nanorele/gio/widget"
)

func TestScopeAndDomainMatch(t *testing.T) {
	if !domainMatches("*.example.com", "a.example.com") {
		t.Error("wildcard should match subdomain")
	}
	if domainMatches("*.example.com", "example.com") {
		t.Error("wildcard should not match apex")
	}
	if !ValidDomain("example.com") || !ValidDomain("*.example.com") || ValidDomain("nodot") {
		t.Error("ValidDomain logic wrong")
	}

	s := NewScope()
	s.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "example"})
	if !s.InScope(&Flow{Host: "api.example.com"}) {
		t.Error("should be in scope")
	}
	if s.InScope(&Flow{Host: "other.test"}) {
		t.Error("should be out of scope")
	}
}

func TestMatchReplaceBody(t *testing.T) {
	m := NewMatchReplace()
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "secret", Replacement: "REDACTED"})
	out := m.ApplyBody(MRResponse, []byte("a secret value"))
	if string(out) != "a REDACTED value" {
		t.Fatalf("body replace failed: %q", out)
	}
	hdrs := m.ApplyHeaders(MRResponse, [][2]string{{"X-Frame-Options", "DENY"}})
	_ = hdrs
}

func TestReverseHTTP_MatchReplaceRewritesRequestAndResponse(t *testing.T) {
	var sawPath string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPath = r.URL.Path
		_, _ = w.Write([]byte("original-body"))
	}))
	defer up.Close()

	p := NewProxy(NewStore())
	tg := reverseTarget(strings.TrimPrefix(up.URL, "http://"))
	p.Targets.Add(tg)
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRFirstLine, Pattern: "/old", Replacement: "/new"})
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "original", Replacement: "rewritten"})

	resp := runReverse(t, p, tg, newReverseRequest(t, "GET", "/old", ""))
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "rewritten-body" {
		t.Fatalf("response body = %q, want rewritten-body", body)
	}
	if sawPath != "/new" {
		t.Fatalf("upstream path = %q, want /new", sawPath)
	}
}

func TestMatchReplaceConcurrentApplyNoRace(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, IsRegex: true, Pattern: `\d+`, Replacement: "N", Type: MRRequest})
	mr.Add(MatchReplaceRule{Enabled: true, IsRegex: false, Pattern: "secret", Replacement: "***", Type: MRRequest})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				mr.ApplyBody(MRRequest, []byte("id=123 secret=abc"))
			}
		}()
	}
	wg.Wait()
}

func TestMatchReplaceConcurrentApplyAndUpdateNoRace(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, IsRegex: true, Pattern: `\d+`, Replacement: "N", Type: MRRequest})

	var wg sync.WaitGroup
	stop := make(chan struct{})

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					mr.ApplyBody(MRRequest, []byte("id=123"))
				}
			}
		}()
	}

	patterns := []string{`\d+`, `[a-z]+`, `id=\d+`, `x`}
	for i := 0; i < 200; i++ {
		p := patterns[i%len(patterns)]
		mr.Update(0, func(r *MatchReplaceRule) { r.Pattern = p })
	}
	close(stop)
	wg.Wait()
}

func TestScopeConcurrentInScopeNoRace(t *testing.T) {
	sc := NewScope()
	sc.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: `^ex.*\.com$`, IsRegex: true})
	sc.Add(ScopeRule{Enabled: true, Kind: ScopeExclude, Field: "path", Pattern: "/health", IsRegex: false})

	flows := []*Flow{
		{Host: "example.com", Path: "/api"},
		{Host: "other.test", Path: "/api"},
		{Host: "example.com", Path: "/health"},
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				sc.InScope(flows[(n+j)%len(flows)])
			}
		}(i)
	}
	wg.Wait()
}

func TestScopeConcurrentInScopeAndUpdateNoRace(t *testing.T) {
	sc := NewScope()
	sc.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "example", IsRegex: true})

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					sc.InScope(&Flow{Host: "example.com", Path: "/api"})
				}
			}
		}()
	}
	for i := 0; i < 200; i++ {
		sc.Update(0, func(r *ScopeRule) { r.IsRegex = i%2 == 0 })
	}
	close(stop)
	wg.Wait()
}

func TestMatchReplaceInvalidRegexDoesNotFallBackToLiteral(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{
		Enabled:     true,
		IsRegex:     true,
		Pattern:     "([unclosed",
		Replacement: "x",
	})
	rules := mr.rules
	if len(rules) != 1 {
		t.Fatalf("len(rules) = %d, want 1", len(rules))
	}
	in := "([unclosed here"
	if got := rules[0].applyString(in); got != in {
		t.Errorf("applyString with an invalid regex = %q, want the input unchanged", got)
	}
}

func TestMatchReplaceValidRegexApplies(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, IsRegex: true, Pattern: `\d+`, Replacement: "N"})
	if got := mr.rules[0].applyString("a1b22c"); got != "aNbNc" {
		t.Errorf("applyString = %q, want aNbNc", got)
	}
}

func TestMatchReplaceLiteralStillWorks(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, IsRegex: false, Pattern: "foo", Replacement: "bar"})
	if got := mr.rules[0].applyString("a foo b"); got != "a bar b" {
		t.Errorf("applyString = %q, want 'a bar b'", got)
	}
}

func TestMatchReplaceUpdateRecompiles(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, IsRegex: true, Pattern: `\d+`, Replacement: "N"})
	mr.Update(0, func(r *MatchReplaceRule) { r.Pattern = `[a-z]+` })
	if got := mr.rules[0].applyString("abc123"); got != "N123" {
		t.Errorf("applyString after Update = %q, want N123", got)
	}
}

func TestMatchReplaceRuleCompiledEagerly(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, IsRegex: true, Pattern: `\d+`, Replacement: "N"})
	if mr.rules[0].re == nil {
		t.Error("Add must compile the regex eagerly so read paths never write under RLock")
	}
}

func TestScopeRuleCompiledEagerly(t *testing.T) {
	sc := NewScope()
	sc.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: `^ex.*\.com$`, IsRegex: true})
	if sc.rules[0].re == nil {
		t.Error("Add must compile the scope regex eagerly")
	}
	if !sc.InScope(&Flow{Host: "example.com"}) {
		t.Error("host should be in scope")
	}
	if sc.InScope(&Flow{Host: "other.test"}) {
		t.Error("host should not be in scope")
	}
}

func TestScopeInvalidRegexNeverMatches(t *testing.T) {
	sc := NewScope()
	sc.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "([bad", IsRegex: true})
	if sc.InScope(&Flow{Host: "([bad"}) {
		t.Error("an invalid scope regex must not fall back to a literal match")
	}
}

func TestApplyHeadersLeavesCallerSliceIntact(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRHeader, Pattern: "Cookie", Replacement: ""})

	in := [][2]string{{"Host", "example.com"}, {"Cookie", "secret=1"}, {"Accept", "*/*"}}
	before := append([][2]string(nil), in...)

	out := mr.ApplyHeaders(MRRequest, in)
	for i := range before {
		if in[i] != before[i] {
			t.Fatalf("caller's slice was rewritten in place: %v, want %v", in, before)
		}
	}
	if len(out) != 2 || out[0][0] != "Host" || out[1][0] != "Accept" {
		t.Errorf("out = %v, want Cookie removed", out)
	}
}

func TestApplyHeadersEmptyPatternIsSkipped(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRHeader, Pattern: "", Replacement: "x"})

	out := mr.ApplyHeaders(MRRequest, [][2]string{{"Host", "h"}})
	if len(out) != 1 || out[0][0] != "Host" {
		t.Fatalf("out = %v, want the input unchanged", out)
	}
	for _, h := range out {
		if h[0] == "" {
			t.Errorf("a rule naming no header injected a nameless header: %v", out)
		}
	}
}

func TestApplyHeadersCollapsesDuplicatesOnReplace(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: "Set-Cookie", Replacement: "a=1"})

	out := mr.ApplyHeaders(MRResponse, [][2]string{
		{"Set-Cookie", "a=old"},
		{"Content-Type", "text/html"},
		{"set-cookie", "b=old"},
	})
	seen := 0
	for _, h := range out {
		if strings.EqualFold(h[0], "Set-Cookie") {
			seen++
			if h[1] != "a=1" {
				t.Errorf("Set-Cookie = %q, want a=1", h[1])
			}
		}
	}
	if seen != 1 {
		t.Errorf("out = %v, want exactly one Set-Cookie header, got %d", out, seen)
	}
	if len(out) != 2 {
		t.Errorf("out = %v, want the untouched Content-Type kept alongside", out)
	}
}

func TestApplyHeadersDeletesEveryDuplicate(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: "Set-Cookie", Replacement: ""})

	out := mr.ApplyHeaders(MRResponse, [][2]string{
		{"Set-Cookie", "a=1"},
		{"set-cookie", "b=2"},
		{"Content-Type", "text/html"},
	})
	if len(out) != 1 || out[0][0] != "Content-Type" {
		t.Errorf("out = %v, want every Set-Cookie removed", out)
	}
}

func TestApplyHeadersAddsWhenAbsent(t *testing.T) {
	mr := NewMatchReplace()
	mr.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRHeader, Pattern: "X-Trace", Replacement: "1"})

	out := mr.ApplyHeaders(MRRequest, [][2]string{{"Host", "h"}})
	if len(out) != 2 || out[1][0] != "X-Trace" || out[1][1] != "1" {
		t.Errorf("out = %v, want X-Trace appended", out)
	}
}

func TestProcessRequest_MatchReplaceOnly(t *testing.T) {
	p := NewProxy(NewStore())
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRHeader, Pattern: "User-Agent", Replacement: "rete"})
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRBody, Pattern: "old", Replacement: "new"})
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRFirstLine, Pattern: "/v1", Replacement: "/v2"})

	f := &Flow{ID: 1, Host: "example.com", URL: "https://example.com/v1/x"}
	method, uri, headers, body, drop := p.processRequest(f, "POST", "/v1/x", "HTTP/1.1",
		[][2]string{{"User-Agent", "curl"}}, []byte("old value"), true)

	if drop {
		t.Fatal("nothing should be dropped without manual interception")
	}
	if method != "POST" || uri != "/v2/x" {
		t.Errorf("method/uri = %q %q", method, uri)
	}
	if headerVal(headers, "User-Agent") != "rete" {
		t.Errorf("headers = %+v", headers)
	}
	if string(body) != "new value" {
		t.Errorf("body = %q", body)
	}
}

func TestProcessResponse_MatchReplaceOnly(t *testing.T) {
	p := NewProxy(NewStore())
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: "X-Frame-Options"})
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "secret", Replacement: "***"})
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRFirstLine, Pattern: "200 OK", Replacement: "201 Created"})

	f := &Flow{ID: 1, Host: "example.com"}
	status, headers, body, drop := p.processResponse(f, "200 OK", "HTTP/1.1",
		[][2]string{{"X-Frame-Options", "DENY"}, {"Server", "nginx"}}, []byte("a secret b"), true)

	if drop {
		t.Fatal("nothing should be dropped without manual interception")
	}
	if status != "201 Created" {
		t.Errorf("status = %q", status)
	}
	if headerVal(headers, "X-Frame-Options") != "" {
		t.Errorf("X-Frame-Options was not stripped: %+v", headers)
	}
	if headerVal(headers, "Server") != "nginx" {
		t.Errorf("other headers must survive: %+v", headers)
	}
	if string(body) != "a *** b" {
		t.Errorf("body = %q", body)
	}
}

func TestUILayout_MRAndScopeRowVariants(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecMROpen = true
	rig.s.SecScopeOpen = true
	for _, typ := range []string{MRRequest, MRResponse} {
		for _, area := range []string{MRFirstLine, MRHeader, MRBody} {
			rig.s.Proxy.MR.Add(MatchReplaceRule{
				Enabled: area == MRBody, Type: typ, Area: area,
				Pattern: "p", Replacement: "r", IsRegex: area == MRHeader, Comment: "note",
			})
		}
	}
	for _, kind := range []string{ScopeInclude, ScopeExclude} {
		for _, field := range []string{"host", "protocol", "port", "path"} {
			rig.s.Proxy.ScopeR.Add(ScopeRule{Enabled: kind == ScopeInclude, Kind: kind, Field: field, Pattern: "x"})
		}
	}
	if d := rig.sidebarFrames(3); d.Size.Y <= 0 {
		t.Fatal("populated MR/scope sections produced no dimensions")
	}
}

func TestUILayout_SidebarSectionsRender(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	seedFlows(rig.s)
	rig.s.Proxy.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamManual, UpstreamAddr: "127.0.0.1:9", TLS: TLSDecrypt})
	rig.s.Proxy.Targets.Add(&Target{Domain: "*.api.example.com", Upstream: UpstreamAuto, TLS: TLSTunnel, DoH: true})
	rig.s.Proxy.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: "X-Frame-Options"})
	rig.s.Proxy.MR.Add(MatchReplaceRule{Enabled: false, Type: MRRequest, Area: MRBody, Pattern: "a", Replacement: "b", IsRegex: true, Comment: "swap"})
	rig.s.Proxy.ScopeR.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "example"})
	rig.s.Proxy.IRules.Add(HeldRequest, InterceptCond{Enabled: true, Field: CondHost, Value: "example.com"})
	rig.s.Proxy.IRules.Add(HeldResponse, InterceptCond{Enabled: true, Or: true, Field: CondStatus, Value: "500"})

	all := []*bool{
		&rig.s.SecTargetsOpen, &rig.s.SecTLSOpen, &rig.s.SecIRulesOpen,
		&rig.s.SecMROpen, &rig.s.SecScopeOpen,
	}
	for _, open := range all {
		*open = false
	}
	if d := rig.sidebarFrames(2); d.Size.Y <= 0 {
		t.Fatal("collapsed sidebar produced no dimensions")
	}
	for _, open := range all {
		*open = true
	}
	if d := rig.sidebarFrames(2); d.Size.Y <= 0 {
		t.Fatal("expanded sidebar produced no dimensions")
	}

	rig.s.TargetRows["shop.example.com"] = &TargetRow{Expanded: true}
	if d := rig.sidebarFrames(2); d.Size.Y <= 0 {
		t.Fatal("expanded target row produced no dimensions")
	}
	for _, kind := range []string{HeldRequest, HeldResponse} {
		rig.s.IRulesActive = kind
		if d := rig.sidebarFrames(2); d.Size.Y <= 0 {
			t.Fatalf("intercept rules (%s) produced no dimensions", kind)
		}
	}
}

func TestUILayout_SidebarAddScopeAndMRAndIRule(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecScopeOpen = true
	rig.s.SecMROpen = true
	rig.s.SecIRulesOpen = true
	rig.sidebarFrames(2)

	rig.s.ScopePatInput.SetText("example.com")
	rig.s.ScopeAddBtn.Click()
	rig.sidebarFrames(2)
	if rig.s.Proxy.ScopeR.Len() != 1 {
		t.Errorf("scope rule was not added, len=%d", rig.s.Proxy.ScopeR.Len())
	}

	rig.s.MRPatInput.SetText("secret")
	rig.s.MRReplInput.SetText("REDACTED")
	rig.s.MRAddBtn.Click()
	rig.sidebarFrames(2)
	if len(rig.s.Proxy.MR.Snapshot()) != 1 {
		t.Errorf("match&replace rule was not added, len=%d", len(rig.s.Proxy.MR.Snapshot()))
	}

	rig.s.IRuleValInput.SetText("example.com")
	rig.s.IRuleAddBtn.Click()
	rig.sidebarFrames(2)
	if _, conds := rig.s.Proxy.IRules.Snapshot(rig.s.IRulesActive); len(conds) != 1 {
		t.Errorf("intercept condition was not added, len=%d", len(conds))
	}
}

func TestUILayout_ConfigRoundTrip(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.Proxy.Targets.Add(&Target{Domain: "a.example.com", Upstream: UpstreamManual, UpstreamAddr: "1.2.3.4:80", TLS: TLSTunnel, Delay: 250 * time.Millisecond, DoH: true})
	rig.s.Proxy.Rules.Set("b.example.com", HostRule{Delay: 100 * time.Millisecond, UseDoH: true})
	rig.s.Proxy.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "p", Replacement: "q", Comment: "c"})
	rig.s.Proxy.ScopeR.Add(ScopeRule{Enabled: true, Kind: ScopeExclude, Field: "path", Pattern: "/health"})
	rig.s.Proxy.IRules.Add(HeldRequest, InterceptCond{Enabled: true, Field: CondMethod, Value: "POST"})
	rig.s.Proxy.IRules.SetEnabled(HeldResponse, false)
	rig.s.BindAddr.SetText("127.0.0.1:9999")
	rig.s.SortColumn = "Status"
	rig.s.SortAsc = false
	rig.s.InspectorCollapsed = true
	rig.s.View = ViewWebSockets

	c := rig.s.SnapshotConfig()
	if err := SaveConfig(c); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded := LoadConfig()
	if loaded.BindAddr != "127.0.0.1:9999" || loaded.View != ViewWebSockets {
		t.Errorf("bind/view not persisted: %+v", loaded)
	}
	if loaded.SortColumn != "Status" || loaded.SortAsc {
		t.Errorf("sort not persisted: %q asc=%v", loaded.SortColumn, loaded.SortAsc)
	}
	if !loaded.InspectorCollapsed {
		t.Error("inspector collapse not persisted")
	}
	if len(loaded.Targets) != 1 || loaded.Targets[0].DelayMs != 250 || !loaded.Targets[0].DoH {
		t.Errorf("targets not persisted: %+v", loaded.Targets)
	}
	if len(loaded.Rules) != 1 || loaded.Rules[0].DelayMs != 100 {
		t.Errorf("rules not persisted: %+v", loaded.Rules)
	}
	if len(loaded.MatchReplace) != 1 || loaded.MatchReplace[0].Comment != "c" {
		t.Errorf("match&replace not persisted: %+v", loaded.MatchReplace)
	}
	if len(loaded.Scope) != 1 || loaded.Scope[0].Kind != ScopeExclude {
		t.Errorf("scope not persisted: %+v", loaded.Scope)
	}
	if len(loaded.InterceptReq) != 1 || loaded.InterceptReq[0].Value != "POST" {
		t.Errorf("intercept conditions not persisted: %+v", loaded.InterceptReq)
	}
	if loaded.IRespEnabled == nil || *loaded.IRespEnabled {
		t.Error("response ruleset enable flag not persisted")
	}

	p2 := NewProxy(NewStore())
	p2.Rules = NewRules()
	loaded.ApplyTo(p2)
	if p2.Targets.Len() != 1 || p2.Rules.Len() != 1 || len(p2.MR.Snapshot()) != 1 || p2.ScopeR.Len() != 1 {
		t.Errorf("ApplyTo did not restore the proxy state")
	}
	if enabled, conds := p2.IRules.Snapshot(HeldResponse); enabled || len(conds) != 0 {
		t.Errorf("response ruleset restored wrong: enabled=%v conds=%d", enabled, len(conds))
	}
}

func TestMatchReplace_HeadersAddReplaceDelete(t *testing.T) {
	cases := []struct {
		name     string
		rule     MatchReplaceRule
		in, want [][2]string
	}{
		{
			"replace-existing",
			MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: "Server", Replacement: "rete"},
			[][2]string{{"Server", "nginx"}, {"X", "1"}},
			[][2]string{{"Server", "rete"}, {"X", "1"}},
		},
		{
			"delete-existing",
			MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: "X-Frame-Options"},
			[][2]string{{"X-Frame-Options", "DENY"}, {"X", "1"}},
			[][2]string{{"X", "1"}},
		},
		{
			"add-missing",
			MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: "X-New", Replacement: "v"},
			[][2]string{{"X", "1"}},
			[][2]string{{"X", "1"}, {"X-New", "v"}},
		},
		{
			"case-insensitive-name",
			MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: "server", Replacement: "t"},
			[][2]string{{"SERVER", "nginx"}},
			[][2]string{{"SERVER", "t"}},
		},
		{
			"disabled-noop",
			MatchReplaceRule{Enabled: false, Type: MRResponse, Area: MRHeader, Pattern: "Server", Replacement: "t"},
			[][2]string{{"Server", "nginx"}},
			[][2]string{{"Server", "nginx"}},
		},
		{
			"wrong-type-noop",
			MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRHeader, Pattern: "Server", Replacement: "t"},
			[][2]string{{"Server", "nginx"}},
			[][2]string{{"Server", "nginx"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := NewMatchReplace()
			m.Add(c.rule)
			got := m.ApplyHeaders(MRResponse, append([][2]string(nil), c.in...))
			if len(got) != len(c.want) {
				t.Fatalf("len = %d, want %d (%v)", len(got), len(c.want), got)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("header %d = %v, want %v", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestMatchReplace_BodyAndFirstLine(t *testing.T) {
	m := NewMatchReplace()
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "secret", Replacement: "REDACTED"})
	m.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRFirstLine, Pattern: "/old", Replacement: "/new"})
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: `v\d+`, IsRegex: true, Replacement: "vX"})

	if got := string(m.ApplyBody(MRResponse, []byte("a secret v12 b"))); got != "a REDACTED vX b" {
		t.Errorf("body = %q", got)
	}
	if got := m.ApplyFirstLine(MRRequest, "/old/path"); got != "/new/path" {
		t.Errorf("first line = %q", got)
	}

	orig := []byte("nothing to change")
	if got := m.ApplyBody(MRResponse, orig); &got[0] != &orig[0] {
		t.Error("an unchanged body must be returned without copying")
	}
	if got := m.ApplyFirstLine(MRResponse, "200 OK"); got != "200 OK" {
		t.Errorf("wrong-type first line must be untouched, got %q", got)
	}
}

func TestMatchReplace_InvalidRegexDoesNotPanic(t *testing.T) {
	m := NewMatchReplace()
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "([unclosed", IsRegex: true, Replacement: "x"})
	if got := string(m.ApplyBody(MRResponse, []byte("unrelated body"))); got != "unrelated body" {
		t.Errorf("an uncompilable regex must leave non-matching text alone, got %q", got)
	}
}

func TestMatchReplace_EmptyPatternIsNoop(t *testing.T) {
	m := NewMatchReplace()
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "", Replacement: "X"})
	if got := string(m.ApplyBody(MRResponse, []byte("abc"))); got != "abc" {
		t.Errorf("an empty pattern must be a no-op, got %q", got)
	}
}

func TestMatchReplace_RemoveUpdateMove(t *testing.T) {
	m := NewMatchReplace()
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "a", Replacement: "1"})
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "b", Replacement: "2"})
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "c", Replacement: "3"})

	m.Move(0, 1)
	if got := m.Snapshot(); got[0].Pattern != "b" || got[1].Pattern != "a" {
		t.Errorf("Move(0,1) = %q,%q", got[0].Pattern, got[1].Pattern)
	}
	m.Move(0, -1)
	m.Move(2, 5)
	m.Move(-1, 1)
	if len(m.Snapshot()) != 3 {
		t.Error("out-of-range moves must not change the list")
	}

	m.Update(1, func(r *MatchReplaceRule) { r.Pattern = "z"; r.Enabled = false })
	if got := m.Snapshot(); got[1].Pattern != "z" || got[1].Enabled {
		t.Errorf("Update failed: %+v", got[1])
	}
	m.Update(99, func(r *MatchReplaceRule) { r.Pattern = "boom" })

	m.Remove(0)
	if len(m.Snapshot()) != 2 {
		t.Errorf("Remove failed, len=%d", len(m.Snapshot()))
	}
	m.Remove(99)
	m.Remove(-1)
	if len(m.Snapshot()) != 2 {
		t.Error("out-of-range removes must not change the list")
	}
}

func TestMatchReplace_UpdateRecompilesRegex(t *testing.T) {
	m := NewMatchReplace()
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "a+", IsRegex: true, Replacement: "X"})
	if got := string(m.ApplyBody(MRResponse, []byte("aaa b"))); got != "X b" {
		t.Fatalf("initial = %q", got)
	}
	m.Update(0, func(r *MatchReplaceRule) { r.Pattern = "b+" })
	if got := string(m.ApplyBody(MRResponse, []byte("aaa bbb"))); got != "aaa X" {
		t.Errorf("Update must invalidate the cached regex, got %q", got)
	}
}

func TestMatchReplace_EnabledFor(t *testing.T) {
	m := NewMatchReplace()
	if m.enabledFor(MRResponse, MRBody) {
		t.Error("an empty ruleset must report nothing enabled")
	}
	m.Add(MatchReplaceRule{Enabled: false, Type: MRResponse, Area: MRBody, Pattern: "a"})
	if m.enabledFor(MRResponse, MRBody) {
		t.Error("a disabled rule must not count")
	}
	m.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "a"})
	if !m.enabledFor(MRResponse, MRBody) {
		t.Error("an enabled rule must be reported")
	}
	if m.enabledFor(MRRequest, MRBody) || m.enabledFor(MRResponse, MRHeader) {
		t.Error("type/area must be matched exactly")
	}
}

func TestScope_Rules(t *testing.T) {
	f := &Flow{Host: "api.example.com", Scheme: "https", Port: "443", Path: "/v1/users"}
	cases := []struct {
		name  string
		rules []ScopeRule
		want  bool
	}{
		{"empty", nil, true},
		{"include-match", []ScopeRule{{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "example"}}, true},
		{"include-miss", []ScopeRule{{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "other"}}, false},
		{"exclude-match", []ScopeRule{{Enabled: true, Kind: ScopeExclude, Field: "path", Pattern: "/v1"}}, false},
		{"exclude-miss", []ScopeRule{{Enabled: true, Kind: ScopeExclude, Field: "path", Pattern: "/health"}}, true},
		{"exclude-wins", []ScopeRule{
			{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "example"},
			{Enabled: true, Kind: ScopeExclude, Field: "path", Pattern: "/v1"},
		}, false},
		{"disabled-ignored", []ScopeRule{{Enabled: false, Kind: ScopeInclude, Field: "host", Pattern: "other"}}, true},
		{"protocol", []ScopeRule{{Enabled: true, Kind: ScopeInclude, Field: "protocol", Pattern: "https"}}, true},
		{"port", []ScopeRule{{Enabled: true, Kind: ScopeInclude, Field: "port", Pattern: "443"}}, true},
		{"unknown-field-uses-host", []ScopeRule{{Enabled: true, Kind: ScopeInclude, Field: "weird", Pattern: "api"}}, true},
		{"regex", []ScopeRule{{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: `^api\.`, IsRegex: true}}, true},
		{"regex-miss", []ScopeRule{{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: `^cdn\.`, IsRegex: true}}, false},
		{"bad-regex", []ScopeRule{{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "([", IsRegex: true}}, false},
		{"case-insensitive", []ScopeRule{{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "EXAMPLE"}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := NewScope()
			for _, r := range c.rules {
				s.Add(r)
			}
			if got := s.InScope(f); got != c.want {
				t.Errorf("InScope = %v, want %v", got, c.want)
			}
		})
	}
}

func TestScope_RemoveUpdateSnapshot(t *testing.T) {
	s := NewScope()
	s.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "a"})
	s.Add(ScopeRule{Enabled: true, Kind: ScopeExclude, Field: "path", Pattern: "b"})
	if s.Len() != 2 {
		t.Fatalf("Len = %d", s.Len())
	}
	s.Update(0, func(r *ScopeRule) { r.Pattern = "z" })
	if got := s.Snapshot(); got[0].Pattern != "z" {
		t.Errorf("Update failed: %+v", got[0])
	}
	s.Update(99, func(r *ScopeRule) { r.Pattern = "boom" })
	s.Remove(0)
	if s.Len() != 1 {
		t.Errorf("Remove failed, len=%d", s.Len())
	}
	s.Remove(99)
	s.Remove(-1)
	if s.Len() != 1 {
		t.Error("out-of-range removes must not change the list")
	}
}

func TestScope_UpdateRecompilesRegex(t *testing.T) {
	s := NewScope()
	s.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: `^api\.`, IsRegex: true})
	if !s.InScope(&Flow{Host: "api.example.com"}) {
		t.Fatal("initial regex should match")
	}
	s.Update(0, func(r *ScopeRule) { r.Pattern = `^cdn\.` })
	if s.InScope(&Flow{Host: "api.example.com"}) {
		t.Error("Update must invalidate the cached regex")
	}
	if !s.InScope(&Flow{Host: "cdn.example.com"}) {
		t.Error("the updated regex must apply")
	}
}

func TestInterceptRules_ShouldIntercept(t *testing.T) {
	f := &Flow{
		Host: "api.example.com", ClientAddr: "10.0.0.5:33", Method: "POST",
		URL: "https://api.example.com/v1", Path: "/v1/users.json?token=abc",
		StatusCode:  404,
		ReqHeaders:  [][2]string{{"X-Auth", "1"}},
		RespHeaders: [][2]string{{"Content-Type", "application/json; charset=utf-8"}},
	}
	cases := []struct {
		name    string
		conds   []InterceptCond
		enabled bool
		inScope bool
		want    bool
	}{
		{"no-rules", nil, true, true, true},
		{"disabled-set", []InterceptCond{{Enabled: true, Field: CondHost, Value: "nope"}}, false, true, true},
		{"all-conds-disabled", []InterceptCond{{Enabled: false, Field: CondHost, Value: "nope"}}, true, true, true},
		{"host-hit", []InterceptCond{{Enabled: true, Field: CondHost, Value: "example.com"}}, true, true, true},
		{"host-miss", []InterceptCond{{Enabled: true, Field: CondHost, Value: "other.test"}}, true, true, false},
		{"ip", []InterceptCond{{Enabled: true, Field: CondIP, Value: "10.0.0.5"}}, true, true, true},
		{"method", []InterceptCond{{Enabled: true, Field: CondMethod, Value: "post"}}, true, true, true},
		{"method-miss", []InterceptCond{{Enabled: true, Field: CondMethod, Value: "GET"}}, true, true, false},
		{"url", []InterceptCond{{Enabled: true, Field: CondURL, Value: "/v1"}}, true, true, true},
		{"filetype", []InterceptCond{{Enabled: true, Field: CondFileType, Value: "json"}}, true, true, true},
		{"filetype-dotted", []InterceptCond{{Enabled: true, Field: CondFileType, Value: ".json"}}, true, true, true},
		{"filetype-miss", []InterceptCond{{Enabled: true, Field: CondFileType, Value: "css"}}, true, true, false},
		{"mime", []InterceptCond{{Enabled: true, Field: CondMIME, Value: "application/json"}}, true, true, true},
		{"status", []InterceptCond{{Enabled: true, Field: CondStatus, Value: "404"}}, true, true, true},
		{"status-miss", []InterceptCond{{Enabled: true, Field: CondStatus, Value: "200"}}, true, true, false},
		{"status-nan", []InterceptCond{{Enabled: true, Field: CondStatus, Value: "abc"}}, true, true, false},
		{"param", []InterceptCond{{Enabled: true, Field: CondParam, Value: "token"}}, true, true, true},
		{"header", []InterceptCond{{Enabled: true, Field: CondHeader, Value: "X-Auth"}}, true, true, true},
		{"header-miss", []InterceptCond{{Enabled: true, Field: CondHeader, Value: "X-None"}}, true, true, false},
		{"scope-true", []InterceptCond{{Enabled: true, Field: CondScope}}, true, true, true},
		{"scope-false", []InterceptCond{{Enabled: true, Field: CondScope}}, true, false, false},
		{"unknown-field", []InterceptCond{{Enabled: true, Field: "bogus", Value: "x"}}, true, true, false},
		{"and-both-hit", []InterceptCond{
			{Enabled: true, Field: CondHost, Value: "example"},
			{Enabled: true, Field: CondMethod, Value: "POST"},
		}, true, true, true},
		{"and-one-miss", []InterceptCond{
			{Enabled: true, Field: CondHost, Value: "example"},
			{Enabled: true, Field: CondMethod, Value: "GET"},
		}, true, true, false},
		{"or-one-hit", []InterceptCond{
			{Enabled: true, Field: CondHost, Value: "nope"},
			{Enabled: true, Or: true, Field: CondMethod, Value: "POST"},
		}, true, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ir := NewInterceptRules()
			ir.SetEnabled(HeldRequest, c.enabled)
			for _, cc := range c.conds {
				ir.Add(HeldRequest, cc)
			}
			if got := ir.ShouldIntercept(HeldRequest, f, c.inScope); got != c.want {
				t.Errorf("ShouldIntercept = %v, want %v", got, c.want)
			}
		})
	}
}

func TestInterceptRules_ReqAndRespAreSeparate(t *testing.T) {
	ir := NewInterceptRules()
	ir.Add(HeldRequest, InterceptCond{Enabled: true, Field: CondHost, Value: "req-only"})
	if _, conds := ir.Snapshot(HeldRequest); len(conds) != 1 {
		t.Errorf("request set = %d conds", len(conds))
	}
	if _, conds := ir.Snapshot(HeldResponse); len(conds) != 0 {
		t.Errorf("response set must stay empty, got %d", len(conds))
	}
	if _, conds := ir.Snapshot("anything-else"); len(conds) != 1 {
		t.Error("an unknown kind must fall back to the request set")
	}

	ir.SetEnabled(HeldResponse, false)
	if enabled, _ := ir.Snapshot(HeldResponse); enabled {
		t.Error("SetEnabled(false) not reflected")
	}
	if enabled, _ := ir.Snapshot(HeldRequest); !enabled {
		t.Error("SetEnabled must not leak across kinds")
	}
}

func TestInterceptRules_RemoveUpdate(t *testing.T) {
	ir := NewInterceptRules()
	ir.Add(HeldRequest, InterceptCond{Enabled: true, Field: CondHost, Value: "a"})
	ir.Add(HeldRequest, InterceptCond{Enabled: true, Field: CondHost, Value: "b"})

	ir.Update(HeldRequest, 0, func(c *InterceptCond) { c.Value = "z" })
	if _, conds := ir.Snapshot(HeldRequest); conds[0].Value != "z" {
		t.Errorf("Update failed: %+v", conds[0])
	}
	ir.Update(HeldRequest, 99, func(c *InterceptCond) { c.Value = "boom" })

	ir.Remove(HeldRequest, 0)
	if _, conds := ir.Snapshot(HeldRequest); len(conds) != 1 || conds[0].Value != "b" {
		t.Errorf("Remove failed: %+v", conds)
	}
	ir.Remove(HeldRequest, 99)
	ir.Remove(HeldRequest, -1)
	if _, conds := ir.Snapshot(HeldRequest); len(conds) != 1 {
		t.Error("out-of-range removes must not change the list")
	}
}

func TestPathOnlyAndHeaderVal(t *testing.T) {
	cases := map[string]string{
		"/a/b.json?x=1":  "/a/b.json",
		"/a/b.json#frag": "/a/b.json",
		"/a/b.json":      "/a/b.json",
		"":               "",
		"?only":          "",
	}
	for in, want := range cases {
		if got := pathOnly(in); got != want {
			t.Errorf("pathOnly(%q) = %q, want %q", in, got, want)
		}
	}

	h := [][2]string{{"Content-Type", "text/html"}, {"X-A", "1"}}
	if got := headerVal(h, "content-type"); got != "text/html" {
		t.Errorf("headerVal case-insensitive = %q", got)
	}
	if got := headerVal(h, "missing"); got != "" {
		t.Errorf("headerVal missing = %q", got)
	}
	if got := headerVal(nil, "x"); got != "" {
		t.Errorf("headerVal nil = %q", got)
	}
}

func TestUIEvents_SidebarRuleRowControls(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecMROpen = true
	rig.s.SecScopeOpen = true
	rig.s.SecIRulesOpen = true
	rig.s.Proxy.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "a"})
	rig.s.Proxy.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "b"})
	rig.s.Proxy.ScopeR.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "x"})
	rig.s.Proxy.IRules.Add(HeldRequest, InterceptCond{Enabled: true, Field: CondHost, Value: "y"})
	rig.sidebarFrames(2)

	if len(rig.s.MRRows) < 2 {
		t.Fatalf("MR rows not built: %d", len(rig.s.MRRows))
	}
	rig.s.MRRows[0].Down.Click()
	rig.sidebarFrames(2)
	if got := rig.s.Proxy.MR.Snapshot(); got[0].Pattern != "b" {
		t.Errorf("Down did not reorder: %q first", got[0].Pattern)
	}
	rig.s.MRRows[0].Up.Click()
	rig.sidebarFrames(2)

	rig.s.MRRows[0].Remove.Click()
	rig.sidebarFrames(2)
	if len(rig.s.Proxy.MR.Snapshot()) != 1 {
		t.Errorf("MR Remove failed, len=%d", len(rig.s.Proxy.MR.Snapshot()))
	}

	if len(rig.s.ScopeRows) < 1 {
		t.Fatalf("scope rows not built: %d", len(rig.s.ScopeRows))
	}
	rig.s.ScopeRows[0].Remove.Click()
	rig.sidebarFrames(2)
	if rig.s.Proxy.ScopeR.Len() != 0 {
		t.Errorf("scope Remove failed, len=%d", rig.s.Proxy.ScopeR.Len())
	}

	if len(rig.s.IRuleRows) < 1 {
		t.Fatalf("intercept rows not built: %d", len(rig.s.IRuleRows))
	}
	rig.s.IRuleRows[0].Remove.Click()
	rig.sidebarFrames(2)
	if _, conds := rig.s.Proxy.IRules.Snapshot(HeldRequest); len(conds) != 0 {
		t.Errorf("intercept Remove failed, len=%d", len(conds))
	}
}

func TestUIEvents_IRuleOrToggle(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecIRulesOpen = true
	rig.sidebarFrames(2)

	before := rig.s.IRuleOr
	rig.s.IRuleOrBtn.Click()
	rig.sidebarFrames(2)
	if rig.s.IRuleOr == before {
		t.Error("the AND/OR button must toggle")
	}
	rig.s.IRuleValInput.SetText("x")
	rig.s.IRuleAddBtn.Click()
	rig.sidebarFrames(2)
	if _, conds := rig.s.Proxy.IRules.Snapshot(HeldRequest); len(conds) != 1 || conds[0].Or != rig.s.IRuleOr {
		t.Errorf("the added condition must carry the OR flag: %+v", conds)
	}
}

func TestL23_AddIgnoresEmptyPattern(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecIRulesOpen, rig.s.SecScopeOpen = true, true
	rig.sidebarFrames(2)

	rig.s.IRuleFieldSel = 0
	rig.s.IRuleValInput.SetText("   ")
	rig.s.IRuleAddBtn.Click()
	rig.sidebarFrames(2)
	if _, conds := rig.s.Proxy.IRules.Snapshot(rig.s.IRulesActive); len(conds) != 0 {
		t.Errorf("an intercept condition with an empty value was added: %+v", conds)
	}

	rig.s.ScopePatInput.SetText("")
	rig.s.ScopeAddBtn.Click()
	rig.sidebarFrames(2)
	if n := rig.s.Proxy.ScopeR.Len(); n != 0 {
		t.Errorf("a scope rule with an empty pattern was added (%d rules)", n)
	}

	for i, f := range condFields {
		if f == CondScope {
			rig.s.IRuleFieldSel = i
		}
	}
	rig.s.IRuleValInput.SetText("")
	rig.s.IRuleAddBtn.Click()
	rig.sidebarFrames(2)
	if _, conds := rig.s.Proxy.IRules.Snapshot(rig.s.IRulesActive); len(conds) != 1 {
		t.Errorf("the value-less \"in scope\" condition must still be addable, have %d", len(conds))
	}
}

func TestH10_EnterAddsInSidebarForms(t *testing.T) {
	cases := []struct {
		name  string
		open  func(*UIState)
		field func(*UIState) *widget.Editor
		text  string
		count func(*UIState) int
	}{
		{"target", func(s *UIState) { s.SecTargetsOpen = true }, func(s *UIState) *widget.Editor { return &s.TargetInput }, "shop.example.com",
			func(s *UIState) int { return s.Proxy.Targets.Len() }},
		{"intercept", func(s *UIState) { s.SecIRulesOpen = true }, func(s *UIState) *widget.Editor { return &s.IRuleValInput }, "api.example.com",
			func(s *UIState) int { _, c := s.Proxy.IRules.Snapshot(s.IRulesActive); return len(c) }},
		{"match-replace", func(s *UIState) { s.SecMROpen = true }, func(s *UIState) *widget.Editor { return &s.MRPatInput }, "X-Debug",
			func(s *UIState) int { return len(s.Proxy.MR.Snapshot()) }},
		{"scope", func(s *UIState) { s.SecScopeOpen = true }, func(s *UIState) *widget.Editor { return &s.ScopePatInput }, "example.com",
			func(s *UIState) int { return s.Proxy.ScopeR.Len() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1300, 900))
			rig.pinFont()
			rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, false
			c.open(rig.s)
			rig.sidebarFrames(2)
			ed := c.field(rig.s)
			rig.sidebarFocus(ed)
			ed.SetText(c.text)
			rig.pressEnter(true)
			if got := c.count(rig.s); got != 1 {
				t.Errorf("Enter in the %s form added %d entries, want 1", c.name, got)
			}
		})
	}
}

func TestB1_RuleCheckboxHitAreaIsTheBox(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen, rig.s.SecScopeOpen = false, false, true
	rig.s.Proxy.ScopeR.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "example"})
	rig.sidebarFrames(2)
	row := mustLabel(t, rig.labels(), "host: example")
	y := float32(row.bounds.Min.Y + 6)
	rig.sidebarClick300(40, y)
	if !rig.s.Proxy.ScopeR.Snapshot()[0].Enabled {
		t.Error("a click 12px to the right of the checkbox glyph toggled the rule")
	}
	rig.sidebarClick300(20, y)
	if rig.s.Proxy.ScopeR.Snapshot()[0].Enabled {
		t.Error("a click on the checkbox itself did not toggle the rule")
	}
}
