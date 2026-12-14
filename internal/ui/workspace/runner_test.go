package workspace

import (
	"context"
	"encoding/json"
	"image"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/settings"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func TestP8RunnerHasWayBackToConfigAndRerunReruns(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(200)
	}))
	defer srv.Close()

	rig := newRunnerRig()
	rig.tab.URLInput.SetText(srv.URL)
	r := rig.tab.EnsureRun()
	r.IterEditor.SetText("2")
	r.WorkEditor.SetText("1")
	rig.frames(2)
	rig.tab.RunnerAction(context.Background(), rig.win, nil)
	waitRunFinished(t, r, 15*time.Second)
	rig.frames(3)

	area := image.Rect(0, rig.paneTop(), rig.size.X, rig.size.Y)
	cfg, ok := rig.hoverBox(&r.ConfigBtn, area, 6, 4)
	if !ok {
		t.Fatalf("finished run: no reachable Configure button in the results view")
	}
	rig.clickXY((cfg.Min.X+cfg.Max.X)/2, (cfg.Min.Y+cfg.Max.Y)/2)
	rig.frames(2)
	if !r.showConfig {
		t.Fatalf("Configure did not bring the configuration form back")
	}
	if r.completed != 2 {
		t.Errorf("going back to the configuration lost the results (completed=%d, want 2)", r.completed)
	}
	if label, _ := rig.tab.runnerSendLabel(); label != "START" {
		t.Errorf("with the configuration shown the action button reads %q, want START", label)
	}
	res, ok := rig.hoverBox(&r.ResultsBtn, area, 6, 4)
	if !ok {
		t.Fatalf("configuration form after a run: no reachable Results button")
	}
	rig.clickXY((res.Min.X+res.Max.X)/2, (res.Min.Y+res.Max.Y)/2)
	rig.frames(2)
	if r.showConfig {
		t.Errorf("Results did not return to the results view")
	}
	if label, _ := rig.tab.runnerSendLabel(); label != "RERUN" {
		t.Errorf("with results shown the action button reads %q, want RERUN", label)
	}
	before := hits
	rig.tab.RunnerAction(context.Background(), rig.win, nil)
	waitRunFinished(t, r, 15*time.Second)
	if hits != before+2 {
		t.Errorf("RERUN sent %d requests, want 2: it must start a new run", hits-before)
	}
}

func TestL7SelectingExampleCancelsRunningRequest(t *testing.T) {
	tab, _ := p3ExampleTab(t)
	cancelled := false
	tab.isRequesting = true
	tab.cancelFn = func() { cancelled = true }
	id := tab.requestID.Load()
	tab.applyExample(nil, 0)
	if !cancelled {
		t.Errorf("selecting an example did not cancel the request in flight")
	}
	if tab.requestID.Load() == id {
		t.Errorf("selecting an example kept the request id: the late response would overwrite the example view")
	}
	cancelled = false
	tab.isRequesting = true
	tab.cancelFn = func() { cancelled = true }
	id = tab.requestID.Load()
	tab.applyExample(nil, -1)
	if !cancelled || tab.requestID.Load() == id {
		t.Errorf("returning to the base request did not cancel/ignore the request in flight (cancelled=%v)", cancelled)
	}
}

func TestL12HeaderRowsKeepOrderAndDuplicates(t *testing.T) {
	req := &model.ParsedRequest{
		Headers:    map[string]string{"Zeta": "1", "Alpha": "2", "Set-Thing": "b", "Mid": "3"},
		RawHeaders: json.RawMessage(`[{"key":"Zeta","value":"1"},{"key":"Off","value":"x","disabled":true},{"key":"Alpha","value":"2"},{"key":"Set-Thing","value":"a"},{"key":"Mid","value":"3"},{"key":"Set-Thing","value":"b"}]`),
	}
	want := "Zeta=1,Alpha=2,Set-Thing=a,Mid=3,Set-Thing=b"
	for i := 0; i < 20; i++ {
		var got []string
		for _, kv := range RequestHeaderRows(req) {
			got = append(got, kv.Key+"="+kv.Value)
		}
		if strings.Join(got, ",") != want {
			t.Fatalf("header rows = %v, want %s", got, want)
		}
	}
	noRaw := &model.ParsedRequest{Headers: map[string]string{"b": "2", "a": "1", "c": "3"}}
	var got []string
	for _, kv := range RequestHeaderRows(noRaw) {
		got = append(got, kv.Key)
	}
	if strings.Join(got, ",") != "a,b,c" {
		t.Errorf("without raw headers the rows are %v, want sorted keys", got)
	}

	tab := NewRequestTab("t")
	tab.Examples = []model.ParsedExample{{URL: "http://x", Headers: map[string]string{"h5": "", "h1": "", "h4": "", "h2": "", "h3": "", "h0": "", "h6": "", "h7": ""}}}
	tab.applyExample(nil, 0)
	var keys []string
	for _, h := range tab.Headers {
		if !h.IsGenerated {
			keys = append(keys, h.Key.Text())
		}
	}
	if strings.Join(keys, ",") != "h0,h1,h2,h3,h4,h5,h6,h7" {
		t.Errorf("example header rows = %v, want a stable sorted order", keys)
	}
}

func TestC3SendGroupHasNoDeadColumnAndKeepsItsWidth(t *testing.T) {
	rig := newVStackRig()
	rig.frames(3)
	band := image.Rect(rig.size.X-140, 2, rig.size.X, 30)
	send, ok1 := rig.hoverBox(&rig.tab.SendBtn, band, 1, 4)
	arrow, ok2 := rig.hoverBox(&rig.tab.SendMenuBtn, band, 1, 4)
	if !ok1 || !ok2 {
		t.Fatalf("send group not found")
	}
	if dead := rig.hoverCovers(t, 15, send.Min.X, arrow.Max.X, &rig.tab.SendBtn, &rig.tab.SendMenuBtn); dead > 0 {
		t.Errorf("%d px inside the SEND group react to neither SEND nor the arrow", dead)
	}
	group := arrow.Max.X - send.Min.X
	rig.tab.RunOpen = true
	rig.tab.EnsureRun()
	rig.frames(3)
	run, ok := rig.hoverBox(&rig.tab.SendBtn, band, 1, 4)
	if !ok {
		t.Fatalf("START button not found")
	}
	if run.Dx() < group-2 || run.Dx() > group+2 {
		t.Errorf("the action button is %dpx wide in Multiple mode and %dpx in Single mode: the URL field jumps when switching", run.Dx(), group)
	}
}

func TestP4P8RunnerButtonsWorkByPointer(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	for _, c := range []struct {
		name string
		mode int
		size image.Point
	}{
		{"stacked", LayoutModeVert, image.Pt(1100, 700)},
		{"side by side", LayoutModeHoriz, image.Pt(1300, 700)},
		{"narrow stacked", LayoutModeVert, image.Pt(420, 640)},
	} {
		t.Run(c.name, func(t *testing.T) {
			rig := newRunnerRig()
			rig.size = c.size
			rig.tab.LayoutMode = c.mode
			rig.tab.URLInput.SetText(srv.URL)
			r := rig.tab.EnsureRun()
			r.IterEditor.SetText("2")
			r.WorkEditor.SetText("1")
			rig.frames(3)
			area := image.Rect(0, rig.paneTop()+rig.tab.splitPaneRec, rig.size.X, rig.size.Y)
			if c.mode == LayoutModeHoriz {
				area = image.Rect(rig.tab.splitPaneRec, rig.paneTop(), rig.size.X, rig.size.Y)
			}
			area.Max.Y = min(area.Max.Y, area.Min.Y+120)

			click := func(name string, btn *widget.Clickable) {
				t.Helper()
				box, ok := rig.hoverBox(btn, area, 12, 6)
				if !ok {
					t.Fatalf("%s button is not reachable by the pointer", name)
				}
				rig.clickXY((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
				rig.frames(2)
			}
			run := func() {
				t.Helper()
				before := hits.Load()
				send, ok := rig.hoverBox(&rig.tab.SendBtn, image.Rect(rig.size.X-140, 2, rig.size.X, 30), 3, 4)
				if !ok {
					t.Fatalf("action button not found")
				}
				x, y := (send.Min.X+send.Max.X)/2, (send.Min.Y+send.Max.Y)/2
				rig.hoverAt(x, y)
				rig.r.Queue(pointerPress(x, y))
				rig.frame()
				rig.r.Queue(pointerRelease(x, y))
				if !rig.hostFrame() {
					t.Fatalf("the action button did not take the click")
				}
				rig.tab.RunnerAction(context.Background(), rig.win, nil)
				waitRunFinished(t, r, 15*time.Second)
				rig.frames(3)
				if got := hits.Load() - before; got != 2 {
					t.Fatalf("run sent %d requests, want 2", got)
				}
			}

			if _, ok := rig.hoverBox(&r.ResultsBtn, area, 12, 6); ok {
				t.Errorf("Results is offered before any run")
			}
			run()
			for round := 1; round <= 2; round++ {
				if r.showConfig {
					t.Fatalf("round %d: after a run the results must be shown", round)
				}
				click("Configure", &r.ConfigBtn)
				if !r.showConfig {
					t.Fatalf("round %d: a pointer click on Configure did not show the configuration", round)
				}
				if label, _ := rig.tab.runnerSendLabel(); label != "START" {
					t.Errorf("round %d: with the configuration shown the action reads %q, want START", round, label)
				}
				if round == 1 {
					if _, ok := rig.hoverBox(&r.ConfigBtn, area, 12, 6); ok {
						t.Errorf("Configure is still reachable while the configuration is shown")
					}
				}
				click("Results", &r.ResultsBtn)
				if r.showConfig {
					t.Fatalf("round %d: a pointer click on Results did not return to the results", round)
				}
				if label, _ := rig.tab.runnerSendLabel(); label != "RERUN" {
					t.Errorf("round %d: with results shown the action reads %q, want RERUN", round, label)
				}
				click("Configure", &r.ConfigBtn)
				if !r.showConfig {
					t.Fatalf("round %d: second pointer click on Configure did nothing", round)
				}
				run()
			}
		})
	}
}

func TestP5W1GraphQLBearerTypedInAuthPanelIsSent(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	rig.frames(3)
	rig.p5PickBearer(t)
	rig.typeText("tok-123")
	if got := rig.tab.AuthToken.Text(); got != "tok-123" {
		t.Fatalf("typing into the GraphQL Auth panel put %q into the token, want tok-123", got)
	}
	if got := p5Request(t, rig.tab).Header.Get("Authorization"); got != "Bearer tok-123" {
		t.Errorf("the GraphQL request is sent with Authorization %q, want Bearer tok-123", got)
	}
	spec, err := rig.tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	rreq, err := spec.newRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := rreq.Header.Get("Authorization"); got != "Bearer tok-123" {
		t.Errorf("the runner sends Authorization %q, want Bearer tok-123", got)
	}
	if cmd := BuildCurlCommand(rig.tab, nil); !strings.Contains(cmd, "Authorization: Bearer tok-123") {
		t.Errorf("Copy as cURL lost the bearer token:\n%s", cmd)
	}
}

func TestReview5ProtocolSwitchStopsTheRunner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Millisecond)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	rig := newRunnerRig()
	rig.tab.URLInput.SetText(srv.URL)
	r := rig.tab.EnsureRun()
	r.IterEditor.SetText("100000")
	r.WorkEditor.SetText("1")
	rig.frames(2)
	rig.tab.StartRun(context.Background(), rig.win, nil)
	t.Cleanup(r.stop)
	if !r.running.Load() {
		t.Fatalf("setup: run not started")
	}
	rig.tab.ProtocolClickables[1].Click()
	rig.frames(2)
	if rig.tab.Method != MethodWS {
		t.Fatalf("setup: protocol not switched (%q)", rig.tab.Method)
	}
	deadline := time.Now().Add(2 * time.Second)
	for r.running.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if r.running.Load() {
		t.Errorf("the tab is a WebSocket tab now (no Multiple tab, the action button reads CONNECT) but the load run keeps sending requests with nothing on screen to stop it")
	}
}

func TestReview5RunnerAppliesTheSameTransportSettingsAsSend(t *testing.T) {
	defer settings.UpdateRequest(func(r *settings.RequestConfig) {
		r.AcceptEncoding = "gzip, br"
		r.SendConnClose = true
	})()

	tab := review5RawTab("x")
	single, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("prepareRequest: %v", err)
	}
	defer cancel()
	if single.Header.Get("Accept-Encoding") != "gzip, br" || !single.Close {
		t.Fatalf("setup: Send ignores the settings (Accept-Encoding=%q close=%v)", single.Header.Get("Accept-Encoding"), single.Close)
	}
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	run, err := spec.newRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	if got := run.Header.Get("Accept-Encoding"); got != "gzip, br" {
		t.Errorf("runner request has Accept-Encoding %q, Send has %q (setting Accept-Encoding is ignored by Multiple)", got, "gzip, br")
	}
	if !run.Close || run.Header.Get("Connection") != "close" {
		t.Errorf("runner request keeps the connection alive (Close=%v, Connection=%q) while the setting \"send Connection: close\" is on and Send honours it", run.Close, run.Header.Get("Connection"))
	}
}

func TestFixRunnerStartReportsSpecError(t *testing.T) {
	tab := NewRequestTab("run")
	tab.URLInput.SetText("http://127.0.0.1:1/x")
	tab.BodyType = model.BodyBinary
	tab.RunOpen = true
	tab.StartRun(context.Background(), new(app.Window), nil)
	if got := tab.runnerStatusText(); !strings.Contains(got, "no file selected") {
		t.Errorf("START with a binary body and no file: status = %q, want it to say why nothing started", got)
	}
}

func TestFixRunnerClosesBinaryBodyFile(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("an open handle only blocks removal on Windows")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(200)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "body.bin")
	if err := os.WriteFile(path, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("run")
	tab.Method = "POST"
	tab.URLInput.SetText(srv.URL)
	tab.BodyType = model.BodyBinary
	tab.BinaryFilePath = path
	tab.RunOpen = true
	r := tab.EnsureRun()
	r.IterEditor.SetText("1")
	r.WorkEditor.SetText("1")
	tab.StartRun(context.Background(), new(app.Window), nil)
	deadline := time.Now().Add(10 * time.Second)
	for r.running.Load() && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if r.running.Load() {
		t.Fatalf("the run did not finish")
	}
	if err := os.Remove(path); err != nil {
		t.Errorf("the body file is still held open after the run: %v", err)
	}
}

func TestExampleSelLabel(t *testing.T) {
	tab := NewRequestTab("ex")
	if got := tab.exampleSelLabel(); got != "Examples" {
		t.Errorf("with no selection want %q, got %q", "Examples", got)
	}
	tab.Examples = []model.ParsedExample{{Name: "one"}, {Name: "two"}}
	tab.ExampleSel = 1
	if got := tab.exampleSelLabel(); got != exampleMenuLabel(1) {
		t.Errorf("selected label = %q", got)
	}
	tab.ExampleSel = 9
	if got := tab.exampleSelLabel(); got != "Examples" {
		t.Errorf("an out-of-range selection must fall back, got %q", got)
	}
	tab.ExampleSel = -1
	if got := tab.exampleSelLabel(); got != "Examples" {
		t.Errorf("a negative selection must fall back, got %q", got)
	}
}

func TestRecordMinLatAcceptsZeroSample(t *testing.T) {
	r := NewRequestTab("t").EnsureRun()
	r.resetCounters()
	r.record(200, 0, true)
	r.record(200, 5*time.Millisecond, true)

	snap := r.snapshot()
	if snap.minLat != 0 {
		t.Errorf("minLat = %d, want 0: a genuine sub-tick sample must not be treated as unset", snap.minLat)
	}
	if snap.maxLat != int64(5*time.Millisecond) {
		t.Errorf("maxLat = %d, want %d", snap.maxLat, int64(5*time.Millisecond))
	}
}

func TestRecordMinLatMatchesStatusBucket(t *testing.T) {
	cases := [][]time.Duration{
		{0, 5 * time.Millisecond},
		{0},
		{3 * time.Millisecond, 0, 7 * time.Millisecond},
		{9 * time.Millisecond, 2 * time.Millisecond},
	}
	for _, lats := range cases {
		r := NewRequestTab("t").EnsureRun()
		r.resetCounters()
		for _, l := range lats {
			r.record(200, l, true)
		}
		snap := r.snapshot()
		var bucketMin int64 = -1
		for _, b := range snap.buckets {
			if b.code == 200 {
				bucketMin = b.minLat
			}
		}
		if bucketMin < 0 {
			t.Fatalf("no bucket for 200 with lats %v", lats)
		}
		if snap.minLat != bucketMin {
			t.Errorf("lats %v: global minLat = %d but the 200 bucket reports %d; they must agree",
				lats, snap.minLat, bucketMin)
		}
	}
}

func TestRecordMinLatOrdinarySamples(t *testing.T) {
	r := NewRequestTab("t").EnsureRun()
	r.resetCounters()
	for _, l := range []time.Duration{8 * time.Millisecond, 3 * time.Millisecond, 11 * time.Millisecond} {
		r.record(200, l, true)
	}
	snap := r.snapshot()
	if snap.minLat != int64(3*time.Millisecond) {
		t.Errorf("minLat = %d, want %d", snap.minLat, int64(3*time.Millisecond))
	}
	if snap.maxLat != int64(11*time.Millisecond) {
		t.Errorf("maxLat = %d, want %d", snap.maxLat, int64(11*time.Millisecond))
	}
}

func TestResetCountersClearsMinLat(t *testing.T) {
	r := NewRequestTab("t").EnsureRun()
	r.resetCounters()
	r.record(200, 4*time.Millisecond, true)
	r.resetCounters()
	r.record(200, 9*time.Millisecond, true)
	if got := r.snapshot().minLat; got != int64(9*time.Millisecond) {
		t.Errorf("minLat = %d after reset, want %d", got, int64(9*time.Millisecond))
	}
}

func drainSpecBody(t *testing.T, s *runSpec, env map[string]string) (*http.Request, string) {
	t.Helper()
	req, err := s.newRequest(context.Background(), env)
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	if req.Body == nil {
		return req, ""
	}
	b, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	return req, string(b)
}

func TestBuildRunSpec_RawBodyStaysTemplated(t *testing.T) {
	tab := NewRequestTab("t")
	tab.Method = "POST"
	tab.BodyType = model.BodyRaw
	tab.URLInput.SetText("http://example.com/{{path}}")
	tab.ReqEditor.SetText(`{"n":"{{who}}"}`)
	tab.AddHeader("X-Fixed", "1")
	tab.AddHeader("", "ignored")

	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	if !spec.useTmplBody {
		t.Error("raw bodies must stay templated so each iteration re-renders them")
	}
	if spec.bodyTmpl != `{"n":"{{who}}"}` {
		t.Errorf("bodyTmpl = %q, want the unrendered template", spec.bodyTmpl)
	}
	if spec.urlTmpl != "http://example.com/{{path}}" {
		t.Errorf("urlTmpl = %q, want the unrendered template", spec.urlTmpl)
	}
	for _, h := range spec.headers {
		if strings.TrimSpace(h[0]) == "" {
			t.Errorf("blank header keys must be dropped: %+v", spec.headers)
		}
	}

	env := map[string]string{"path": "v1", "who": "ann"}
	req, body := drainSpecBody(t, spec, env)
	if req.URL.String() != "http://example.com/v1" {
		t.Errorf("URL = %q, want http://example.com/v1", req.URL.String())
	}
	if body != `{"n":"ann"}` {
		t.Errorf("body = %q, want the rendered template", body)
	}
	if req.Header.Get("X-Fixed") != "1" {
		t.Errorf("X-Fixed header = %q", req.Header.Get("X-Fixed"))
	}
}

func TestBuildRunSpec_StripsNewlinesAndTabsFromURL(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("  http://exa\nmple.com/a\tb  ")
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	if spec.urlTmpl != "http://example.com/ab" {
		t.Errorf("urlTmpl = %q, want newlines/tabs stripped and trimmed", spec.urlTmpl)
	}
}

func TestBuildRunSpec_URLEncodedBodyRendersPerIteration(t *testing.T) {
	tab := NewRequestTab("t")
	tab.Method = "POST"
	tab.BodyType = model.BodyURLEncoded
	tab.URLInput.SetText("http://example.com")
	tab.URLEncoded = append(tab.URLEncoded, NewURLEncodedPart("a", "{{v}}"))

	spec, err := tab.buildRunSpec(context.Background(), map[string]string{"v": "1"})
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	if spec.useTmplBody {
		t.Error("url-encoded bodies are not raw templates")
	}
	if spec.explicitCT != "" {
		t.Errorf("explicitCT = %q, the url-encoded type must come from the Headers list", spec.explicitCT)
	}
	req, body := drainSpecBody(t, spec, map[string]string{"v": "1"})
	if body != "a=1" {
		t.Errorf("request body = %q", body)
	}
	if req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q", req.Header.Get("Content-Type"))
	}
	if _, body := drainSpecBody(t, spec, map[string]string{"v": "2"}); body != "a=2" {
		t.Errorf("second iteration body = %q, want a=2", body)
	}
}

func TestBuildRunSpec_GraphQLAlwaysBuildsJSONBody(t *testing.T) {
	tab := NewRequestTab("t")
	tab.Method = MethodGraphQL
	tab.BodyType = model.BodyNone
	tab.URLInput.SetText("http://example.com/graphql")
	tab.EnsureGQL().Query.SetText("{ me }")

	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	if spec.method != "POST" {
		t.Errorf("method = %q, want POST for GraphQL", spec.method)
	}
	req, body := drainSpecBody(t, spec, nil)
	if !strings.Contains(body, `"query"`) {
		t.Errorf("body = %q, want a GraphQL payload", body)
	}
	if got := req.Header.Values("Content-Type"); len(got) != 1 || got[0] != "application/json" {
		t.Errorf("Content-Type = %v, want the auto application/json row of the Headers list", got)
	}
}

func TestBuildRunSpec_GraphQLPropagatesBodyError(t *testing.T) {
	tab := NewRequestTab("t")
	tab.Method = MethodGraphQL
	tab.URLInput.SetText("http://example.com/graphql")
	g := tab.EnsureGQL()
	g.Query.SetText("{ me }")
	g.Variables.SetText(`{"bad":}`)
	if _, err := tab.buildRunSpec(context.Background(), nil); err == nil {
		t.Error("buildRunSpec must surface an invalid-variables error")
	}
}

func TestBuildRunSpec_BodyNoneHasNoBody(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyNone
	tab.ReqEditor.SetText("ignored")
	tab.URLInput.SetText("http://example.com")
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	if spec.useTmplBody || spec.bodyBytes != nil {
		t.Errorf("BodyNone must produce no body: tmpl=%v bytes=%q", spec.useTmplBody, spec.bodyBytes)
	}
	req, body := drainSpecBody(t, spec, nil)
	if body != "" {
		t.Errorf("request body = %q, want empty", body)
	}
	if req.Body != nil {
		t.Error("request must carry a nil body when there is nothing to send")
	}
}

func TestBuildRunSpec_CarriesAuthAndCookies(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://example.com")
	tab.AuthType = authBearer
	tab.AuthToken.SetText("{{tok}}")
	tab.ApplyCookies([]model.ParsedKV{{Key: "sid", Value: "{{sid}}"}})

	env := map[string]string{"tok": "abc", "sid": "42"}
	spec, err := tab.buildRunSpec(context.Background(), env)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	req, _ := drainSpecBody(t, spec, env)
	if req.Header.Get("Authorization") != "Bearer abc" {
		t.Errorf("Authorization = %q", req.Header.Get("Authorization"))
	}
	if req.Header.Get("Cookie") != "sid=42" {
		t.Errorf("Cookie = %q", req.Header.Get("Cookie"))
	}
}

func TestNewRequest_EmptyURLFails(t *testing.T) {
	s := &runSpec{method: "GET", urlTmpl: "{{missing}}"}
	if _, err := s.newRequest(context.Background(), map[string]string{"missing": ""}); err == nil {
		t.Error("a URL that renders empty must be rejected")
	}
	s2 := &runSpec{method: "GET", urlTmpl: ""}
	if _, err := s2.newRequest(context.Background(), nil); err == nil {
		t.Error("an empty URL template must be rejected")
	}
}

func TestNewRequest_AddsSchemeAndEscapesSpaces(t *testing.T) {
	s := &runSpec{method: "GET", urlTmpl: "example.com/a b"}
	req, err := s.newRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	if got := req.URL.String(); got != "http://example.com/a%20b" {
		t.Errorf("URL = %q, want scheme added and space escaped", got)
	}

	for _, raw := range []string{"http://x.test/p", "https://x.test/p"} {
		s := &runSpec{method: "GET", urlTmpl: raw}
		req, err := s.newRequest(context.Background(), nil)
		if err != nil {
			t.Fatalf("newRequest(%q): %v", raw, err)
		}
		if req.URL.String() != raw {
			t.Errorf("URL = %q, want %q untouched", req.URL.String(), raw)
		}
	}
}

func TestNewRequest_RejectsBadMethod(t *testing.T) {
	s := &runSpec{method: "BAD METHOD", urlTmpl: "http://x.test"}
	if _, err := s.newRequest(context.Background(), nil); err == nil {
		t.Error("an invalid HTTP method must be rejected")
	}
}

func TestNewRequest_DropsHeadersThatRenderEmpty(t *testing.T) {
	defer settings.UpdateRequest(func(r *settings.RequestConfig) {
		r.AcceptEncoding, r.SendConnClose = "", false
	})()
	s := &runSpec{
		method:  "GET",
		urlTmpl: "http://x.test",
		headers: [][2]string{{"{{hk}}", "v"}, {"X-Ok", "  {{hv}}  "}},
	}
	req, err := s.newRequest(context.Background(), map[string]string{"hk": "", "hv": "yes"})
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	if len(req.Header) != 1 {
		t.Errorf("header count = %d, want only X-Ok: %+v", len(req.Header), req.Header)
	}
	if req.Header.Get("X-Ok") != "yes" {
		t.Errorf("X-Ok = %q, want trimmed and rendered", req.Header.Get("X-Ok"))
	}
}

func TestRunOnceSpec_AgainstTestServer(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(200)
			_, _ = w.Write([]byte("hello"))
		case "/redirlike":
			w.WriteHeader(304)
		case "/boom":
			w.WriteHeader(500)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	cases := []struct {
		path   string
		code   int
		wantOK bool
	}{
		{"/ok", 200, true},
		{"/redirlike", 304, true},
		{"/boom", 500, false},
		{"/nope", 404, false},
	}
	for _, c := range cases {
		s := &runSpec{method: "GET", urlTmpl: srv.URL + c.path}
		code, lat, ok := runOnceSpec(context.Background(), s, nil)
		if code != c.code || ok != c.wantOK {
			t.Errorf("%s: code=%d ok=%v, want %d/%v", c.path, code, ok, c.code, c.wantOK)
		}
		if lat < 0 {
			t.Errorf("%s: latency must not be negative, got %v", c.path, lat)
		}
	}
	if atomic.LoadInt32(&hits) != int32(len(cases)) {
		t.Errorf("server saw %d hits, want %d", hits, len(cases))
	}
}

func TestRunOnceSpec_FailuresReportZeroCode(t *testing.T) {
	badSpec := &runSpec{method: "GET", urlTmpl: ""}
	if code, _, ok := runOnceSpec(context.Background(), badSpec, nil); code != 0 || ok {
		t.Errorf("build failure: code=%d ok=%v, want 0/false", code, ok)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	dialSpec := &runSpec{method: "GET", urlTmpl: url}
	if code, _, ok := runOnceSpec(context.Background(), dialSpec, nil); code != 0 || ok {
		t.Errorf("transport failure: code=%d ok=%v, want 0/false", code, ok)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer live.Close()
	if code, _, ok := runOnceSpec(ctx, &runSpec{method: "GET", urlTmpl: live.URL}, nil); code != 0 || ok {
		t.Errorf("cancelled context: code=%d ok=%v, want 0/false", code, ok)
	}
}

func TestRunnerRecordAndSnapshot(t *testing.T) {
	r := newRequestRunner()
	r.record(200, 5*time.Millisecond, true)
	r.record(200, 15*time.Millisecond, true)
	r.record(500, 1*time.Millisecond, false)

	snap := r.snapshot()
	if snap.completed != 3 || snap.success != 2 || snap.failed != 1 {
		t.Errorf("completed/success/failed = %d/%d/%d, want 3/2/1", snap.completed, snap.success, snap.failed)
	}
	if snap.minLat != int64(time.Millisecond) {
		t.Errorf("minLat = %d, want %d", snap.minLat, int64(time.Millisecond))
	}
	if snap.maxLat != int64(15*time.Millisecond) {
		t.Errorf("maxLat = %d, want %d", snap.maxLat, int64(15*time.Millisecond))
	}
	if snap.sumLat != int64(21*time.Millisecond) {
		t.Errorf("sumLat = %d, want %d", snap.sumLat, int64(21*time.Millisecond))
	}
	if len(snap.buckets) != 2 {
		t.Fatalf("bucket count = %d, want 2", len(snap.buckets))
	}
	var b200 statusBucket
	for _, b := range snap.buckets {
		if b.code == 200 {
			b200 = b
		}
	}
	if b200.count != 2 {
		t.Errorf("200 bucket count = %d, want 2", b200.count)
	}
	if b200.minLat != int64(5*time.Millisecond) || b200.maxLat != int64(15*time.Millisecond) {
		t.Errorf("200 bucket min/max = %d/%d", b200.minLat, b200.maxLat)
	}
	if snap.p50 <= 0 || snap.p99 <= 0 {
		t.Errorf("percentiles must be computed once samples exist: %+v", snap)
	}
}

func TestRunnerSnapshotSortOrder(t *testing.T) {
	mk := func() *RequestRunner {
		r := newRequestRunner()
		r.record(500, 30*time.Millisecond, false)
		r.record(500, 40*time.Millisecond, false)
		r.record(200, 10*time.Millisecond, true)
		r.record(200, 20*time.Millisecond, true)
		r.record(200, 12*time.Millisecond, true)
		r.record(404, 1*time.Millisecond, false)
		return r
	}
	cases := []struct {
		name string
		col  int
		asc  bool
		want []int
	}{
		{"code-asc", 0, true, []int{200, 404, 500}},
		{"code-desc", 0, false, []int{500, 404, 200}},
		{"count-desc", 1, false, []int{200, 500, 404}},
		{"share-desc", 2, false, []int{200, 500, 404}},
		{"avg-asc", 3, true, []int{404, 200, 500}},
		{"min-desc", 4, false, []int{500, 200, 404}},
		{"max-desc", 5, false, []int{500, 200, 404}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := mk()
			r.SortCol = c.col
			r.SortAsc = c.asc
			snap := r.snapshot()
			got := make([]int, len(snap.buckets))
			for i, b := range snap.buckets {
				got[i] = b.code
			}
			if len(got) != len(c.want) {
				t.Fatalf("bucket count = %d, want %d", len(got), len(c.want))
			}
			for i := range c.want {
				if got[i] != c.want[i] {
					t.Fatalf("order = %v, want %v", got, c.want)
				}
			}
		})
	}
}

func TestRunnerSnapshotEmptyIsZeroed(t *testing.T) {
	r := newRequestRunner()
	snap := r.snapshot()
	if snap.completed != 0 || len(snap.buckets) != 0 {
		t.Errorf("fresh runner snapshot = %+v, want zeroed", snap)
	}
	if snap.elapsed != 0 {
		t.Errorf("elapsed = %v, want 0 before the run starts", snap.elapsed)
	}
}

func TestRunnerSnapshotElapsedFreezesAfterEnd(t *testing.T) {
	r := newRequestRunner()
	r.mu.Lock()
	r.startedAt = time.Now().Add(-2 * time.Second)
	r.mu.Unlock()
	live := r.snapshot().elapsed
	if live < 2*time.Second {
		t.Errorf("running elapsed = %v, want >= 2s", live)
	}

	r.mu.Lock()
	r.endedAt = r.startedAt.Add(1500 * time.Millisecond)
	r.mu.Unlock()
	frozen := r.snapshot().elapsed
	if frozen != 1500*time.Millisecond {
		t.Errorf("finished elapsed = %v, want exactly 1.5s", frozen)
	}
	if again := r.snapshot().elapsed; again != frozen {
		t.Errorf("finished elapsed drifted: %v -> %v", frozen, again)
	}
}

func TestRunnerResetCounters(t *testing.T) {
	r := newRequestRunner()
	r.record(200, time.Millisecond, true)
	r.record(500, time.Second, false)
	r.sent.Store(9)
	r.inFlight.Store(3)
	_ = r.snapshot()

	r.resetCounters()
	snap := r.snapshot()
	if snap.completed != 0 || snap.success != 0 || snap.failed != 0 {
		t.Errorf("counters not cleared: %+v", snap)
	}
	if snap.minLat != 0 || snap.maxLat != 0 || snap.sumLat != 0 {
		t.Errorf("latency accumulators not cleared: %+v", snap)
	}
	if len(snap.buckets) != 0 {
		t.Errorf("buckets not cleared: %+v", snap.buckets)
	}
	if snap.p50 != 0 || snap.p90 != 0 || snap.p99 != 0 {
		t.Errorf("percentiles not cleared: %+v", snap)
	}
	if r.sent.Load() != 0 || r.inFlight.Load() != 0 {
		t.Errorf("sent/inFlight = %d/%d, want 0/0", r.sent.Load(), r.inFlight.Load())
	}

	r.record(404, 2*time.Millisecond, false)
	if snap := r.snapshot(); snap.completed != 1 || snap.p50 != int64(2*time.Millisecond) {
		t.Errorf("recording after reset: %+v", snap)
	}
}

func TestRunnerRecordCapsLatencySamples(t *testing.T) {
	r := newRequestRunner()
	for i := 0; i < 50002; i++ {
		r.record(200, time.Millisecond, true)
	}
	r.mu.Lock()
	n := len(r.lat)
	r.mu.Unlock()
	if n != 50000 {
		t.Errorf("latency sample buffer = %d, want capped at 50000", n)
	}
	if snap := r.snapshot(); snap.completed != 50002 {
		t.Errorf("completed = %d, want every request counted even past the sample cap", snap.completed)
	}
}

func TestPercentile(t *testing.T) {
	cases := []struct {
		name   string
		sorted []int64
		p      float64
		want   int64
	}{
		{"empty", nil, 0.5, 0},
		{"single", []int64{7}, 0.99, 7},
		{"median", []int64{1, 2, 3, 4, 5}, 0.5, 3},
		{"p90", []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 0.9, 9},
		{"p0", []int64{4, 5, 6}, 0, 4},
		{"p1", []int64{4, 5, 6}, 1, 6},
		{"over-one-clamps", []int64{4, 5, 6}, 2, 6},
		{"negative-clamps", []int64{4, 5, 6}, -1, 4},
	}
	for _, c := range cases {
		if got := percentile(c.sorted, c.p); got != c.want {
			t.Errorf("%s: percentile(%v, %v) = %d, want %d", c.name, c.sorted, c.p, got, c.want)
		}
	}
}

func TestFmtMs(t *testing.T) {
	cases := []struct {
		ns   int64
		want string
	}{
		{0, "0"},
		{-5, "0"},
		{1_500_000, "1.5"},
		{9_940_000, "9.9"},
		{10_000_000, "10"},
		{10_600_000, "11"},
		{1_000_000_000, "1000"},
	}
	for _, c := range cases {
		if got := fmtMs(c.ns); got != c.want {
			t.Errorf("fmtMs(%d) = %q, want %q", c.ns, got, c.want)
		}
	}
}

func TestStatusLabelAndFailColor(t *testing.T) {
	if got := statusLabel(0); got != "ERR" {
		t.Errorf("statusLabel(0) = %q, want ERR", got)
	}
	if got := statusLabel(503); got != "503" {
		t.Errorf("statusLabel(503) = %q", got)
	}
	if failColor(0) != nil {
		t.Error("failColor(0) must be nil so the cell keeps the default colour")
	}
	c := failColor(3)
	if c == nil {
		t.Fatal("failColor(3) must return a colour")
	}
	if other := failColor(9); other == c {
		t.Error("failColor must hand out independent copies, not a shared pointer")
	}
}

func TestSplitValuesAndEnvForIteration(t *testing.T) {
	if got := splitValues(" a , b ,, c "); len(got) != 3 || got[0] != "a" || got[2] != "c" {
		t.Errorf("splitValues = %#v", got)
	}
	if got := splitValues("  ,  "); len(got) != 0 {
		t.Errorf("splitValues(blank) = %#v, want empty", got)
	}

	base := map[string]string{"host": "x"}
	if got := envForIteration(base, nil, 3); len(got) != 1 {
		t.Errorf("no variables must reuse the base env, got %#v", got)
	}
	vars := []runVarSnapshot{{name: "id", vals: []string{"1", "2"}}}
	e0 := envForIteration(base, vars, 0)
	e3 := envForIteration(base, vars, 3)
	if e0["id"] != "1" || e3["id"] != "2" {
		t.Errorf("values must cycle by index: %q / %q", e0["id"], e3["id"])
	}
	if e0["host"] != "x" {
		t.Error("base env keys must survive")
	}
	if base["id"] != "" {
		t.Error("envForIteration must not mutate the base env")
	}
}

func TestSnapshotVariablesSkipsIncomplete(t *testing.T) {
	r := newRequestRunner()
	r.addVar()
	r.addVar()
	r.addVar()
	r.Variables[0].Name.SetText("  ")
	r.Variables[0].Values.SetText("1,2")
	r.Variables[1].Name.SetText("empty")
	r.Variables[1].Values.SetText("  ,  ")
	r.Variables[2].Name.SetText("  ok  ")
	r.Variables[2].Values.SetText("a, b")

	got := r.snapshotVariables()
	if len(got) != 1 {
		t.Fatalf("snapshotVariables = %#v, want only the complete row", got)
	}
	if got[0].name != "ok" {
		t.Errorf("name = %q, want trimmed 'ok'", got[0].name)
	}
	if len(got[0].vals) != 2 {
		t.Errorf("vals = %#v, want 2", got[0].vals)
	}
}

func TestEndedAtStopped(t *testing.T) {
	r := newRequestRunner()
	r.plannedN = 0
	if r.endedAtStopped() {
		t.Error("a duration run (plannedN=0) must never report 'stopped'")
	}
	r.plannedN = 5
	r.record(200, time.Millisecond, true)
	if !r.endedAtStopped() {
		t.Error("1 of 5 completed must report 'stopped'")
	}
	for i := 0; i < 4; i++ {
		r.record(200, time.Millisecond, true)
	}
	if r.endedAtStopped() {
		t.Error("5 of 5 completed must not report 'stopped'")
	}
}

func TestRunnerStatusText(t *testing.T) {
	tab := NewRequestTab("t")
	if got := tab.runnerStatusText(); got != "Multiple · ready to start" {
		t.Errorf("fresh status = %q", got)
	}
	r := tab.EnsureRun()
	r.started = true
	r.plannedN = 4
	r.record(200, time.Millisecond, true)

	r.running.Store(true)
	if got := tab.runnerStatusText(); !strings.Contains(got, "running 1/4") {
		t.Errorf("running status = %q, want the planned count", got)
	}
	r.plannedN = 0
	if got := tab.runnerStatusText(); !strings.Contains(got, "1 done") {
		t.Errorf("duration-mode running status = %q", got)
	}

	r.running.Store(false)
	r.plannedN = 4
	if got := tab.runnerStatusText(); !strings.Contains(got, "stopped at 1") {
		t.Errorf("stopped status = %q", got)
	}
	r.plannedN = 1
	if got := tab.runnerStatusText(); !strings.Contains(got, "finished 1") {
		t.Errorf("finished status = %q", got)
	}
}

func TestRunnerSendLabel(t *testing.T) {
	tab := NewRequestTab("t")
	if got, _ := tab.runnerSendLabel(); got != "START" {
		t.Errorf("label = %q, want START", got)
	}
	r := tab.EnsureRun()
	r.started = true
	if got, _ := tab.runnerSendLabel(); got != "RERUN" {
		t.Errorf("label = %q, want RERUN", got)
	}
	r.running.Store(true)
	if got, _ := tab.runnerSendLabel(); got != "STOP" {
		t.Errorf("label = %q, want STOP", got)
	}
}

func TestRunnerBackToConfigRefusesWhileRunning(t *testing.T) {
	r := newRequestRunner()
	r.started = true
	r.running.Store(true)
	r.backToConfig()
	if !r.started {
		t.Error("backToConfig must be a no-op while the run is in flight")
	}
	r.running.Store(false)
	r.backToConfig()
	if r.started {
		t.Error("backToConfig must clear started once the run is over")
	}
}

func TestRunnerStopWithoutCancelIsSafe(t *testing.T) {
	r := newRequestRunner()
	r.stop()
}

func waitRunFinished(t *testing.T, r *RequestRunner, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if r.started && !r.running.Load() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("run did not finish within %v (completed=%d)", d, r.snapshot().completed)
}

func TestStartRun_IterationsCompleteAndRecord(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.Header.Get("X-Run") != "1" {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	tab.AddHeader("X-Run", "1")
	r := tab.EnsureRun()
	r.IterEditor.SetText("6")
	r.WorkEditor.SetText("2")
	r.DelayEditor.SetText("0")

	tab.StartRun(context.Background(), new(app.Window), nil)
	waitRunFinished(t, r, 15*time.Second)

	snap := r.snapshot()
	if snap.completed != 6 {
		t.Errorf("completed = %d, want 6", snap.completed)
	}
	if snap.success != 6 || snap.failed != 0 {
		t.Errorf("success/failed = %d/%d, want 6/0", snap.success, snap.failed)
	}
	if atomic.LoadInt32(&hits) != 6 {
		t.Errorf("server saw %d requests, want 6", hits)
	}
	if r.plannedN != 6 {
		t.Errorf("plannedN = %d, want 6", r.plannedN)
	}
	if r.endedAtStopped() {
		t.Error("a fully completed run must not report 'stopped'")
	}
	if snap.elapsed < 0 {
		t.Errorf("elapsed = %v, want a non-negative duration", snap.elapsed)
	}
	if r.sent.Load() != 6 {
		t.Errorf("sent = %d, want 6", r.sent.Load())
	}
	if r.inFlight.Load() != 0 {
		t.Errorf("inFlight = %d, want 0 after the run drains", r.inFlight.Load())
	}
}

func TestStartRun_VariablesCycleAcrossIterations(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Query().Get("id")]++
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL + "/?id={{id}}")
	r := tab.EnsureRun()
	r.IterEditor.SetText("4")
	r.WorkEditor.SetText("1")
	r.addVar()
	r.Variables[0].Name.SetText("id")
	r.Variables[0].Values.SetText("a,b")

	tab.StartRun(context.Background(), new(app.Window), nil)
	waitRunFinished(t, r, 15*time.Second)

	mu.Lock()
	defer mu.Unlock()
	if seen["a"] != 2 || seen["b"] != 2 {
		t.Errorf("variable cycling produced %#v, want a=2 b=2", seen)
	}
}

func TestStartRun_StopCancelsEarly(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	defer close(release)

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	r := tab.EnsureRun()
	r.IterEditor.SetText("500")
	r.WorkEditor.SetText("2")

	tab.StartRun(context.Background(), new(app.Window), nil)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && r.inFlight.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	tab.EnsureRun().stop()
	waitRunFinished(t, r, 15*time.Second)

	if snap := r.snapshot(); snap.completed >= 500 {
		t.Errorf("completed = %d, want the run cut short", snap.completed)
	}
	if r.running.Load() {
		t.Error("running must be false after the run unwinds")
	}
}

func TestStartRun_DurationModeStopsOnDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	r := tab.EnsureRun()
	r.Mode = runByDuration
	r.DurEditor.SetText("1")
	r.WorkEditor.SetText("2")

	start := time.Now()
	tab.StartRun(context.Background(), new(app.Window), nil)
	waitRunFinished(t, r, 30*time.Second)
	elapsed := time.Since(start)

	if r.plannedN != 0 {
		t.Errorf("plannedN = %d, want 0 in duration mode", r.plannedN)
	}
	if elapsed < 900*time.Millisecond {
		t.Errorf("duration run ended after %v, want ~1s", elapsed)
	}
	if elapsed > 20*time.Second {
		t.Errorf("duration run overran: %v", elapsed)
	}
	if snap := r.snapshot(); snap.completed == 0 {
		t.Error("duration run recorded nothing")
	}
}

func TestStartRun_RejectsSecondConcurrentRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	r := tab.EnsureRun()
	r.running.Store(true)
	tab.StartRun(context.Background(), new(app.Window), nil)
	if r.started {
		t.Error("StartRun must bail out while another run is in flight")
	}
	r.running.Store(false)
}

func TestStartRun_BuildFailureLeavesRunnerIdle(t *testing.T) {
	tab := NewRequestTab("t")
	tab.Method = MethodGraphQL
	tab.URLInput.SetText("http://127.0.0.1:1/graphql")
	g := tab.EnsureGQL()
	g.Query.SetText("{ me }")
	g.Variables.SetText(`{"bad":}`)

	r := tab.EnsureRun()
	tab.StartRun(context.Background(), new(app.Window), nil)
	if r.started || r.running.Load() {
		t.Errorf("a spec build failure must leave the runner idle: started=%v running=%v", r.started, r.running.Load())
	}
}

func TestRunnerAction_DispatchesByState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	r := tab.EnsureRun()
	r.IterEditor.SetText("2")
	r.WorkEditor.SetText("1")

	win := new(app.Window)
	tab.RunnerAction(context.Background(), win, nil)
	waitRunFinished(t, r, 15*time.Second)
	if !r.started {
		t.Fatal("first action must start the run")
	}

	tab.RunnerAction(context.Background(), win, nil)
	waitRunFinished(t, r, 15*time.Second)
	if !r.started || r.showConfig || r.sent.Load() != 2 {
		t.Errorf("the action on a finished run must run again (started=%v showConfig=%v sent=%d)", r.started, r.showConfig, r.sent.Load())
	}
}

func TestApplyFormPartsAndURLEncoded(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "payload.bin")
	if err := os.WriteFile(file, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}

	tab := NewRequestTab("t")
	tab.applyFormParts([]model.ParsedFormPart{
		{Key: "text", Value: "v", Kind: model.FormPartText},
		{Key: "file", Kind: model.FormPartFile, FilePath: file},
		{Key: "gone", Kind: model.FormPartFile, FilePath: filepath.Join(dir, "missing")},
		{Key: "off", Value: "x", Kind: model.FormPartText, Disabled: true},
	})
	if len(tab.FormParts) != 4 {
		t.Fatalf("FormParts len = %d, want 4", len(tab.FormParts))
	}
	if tab.FormParts[1].FileSize != 10 {
		t.Errorf("file part size = %d, want 10", tab.FormParts[1].FileSize)
	}
	if tab.FormParts[2].FileSize != 0 {
		t.Errorf("missing file size = %d, want 0", tab.FormParts[2].FileSize)
	}
	if !tab.FormParts[3].Disabled {
		t.Error("Disabled flag must carry over")
	}

	tab.applyFormParts(nil)
	if len(tab.FormParts) != 0 {
		t.Errorf("applyFormParts(nil) must clear, got %d", len(tab.FormParts))
	}

	tab.applyURLEncoded([]model.ParsedKV{{Key: "a", Value: "1"}, {Key: "b", Value: "2", Disabled: true}})
	if len(tab.URLEncoded) != 2 || tab.URLEncoded[0].Key.Text() != "a" || !tab.URLEncoded[1].Disabled {
		t.Errorf("applyURLEncoded produced %#v", tab.URLEncoded)
	}
	tab.applyURLEncoded(nil)
	if len(tab.URLEncoded) != 0 {
		t.Errorf("applyURLEncoded(nil) must clear, got %d", len(tab.URLEncoded))
	}
}

func TestExampleMenuLabel(t *testing.T) {
	if got := exampleMenuLabel(0); got != "Example #1" {
		t.Errorf("exampleMenuLabel(0) = %q", got)
	}
	if got := exampleMenuLabel(11); got != "Example #12" {
		t.Errorf("exampleMenuLabel(11) = %q", got)
	}
}

func exampleTab(t *testing.T) *RequestTab {
	t.Helper()
	tab := NewRequestTab("t")
	tab.Method = "PUT"
	tab.LastHTTPMethod = "PUT"
	tab.URLInput.SetText("http://base.test/orig")
	tab.ReqEditor.SetText("original body")
	tab.BodyType = model.BodyRaw
	tab.AddHeader("X-Base", "1")
	tab.applyURLEncoded([]model.ParsedKV{{Key: "b", Value: "2"}})
	tab.Status = "200 OK"
	tab.RespEditor.SetText("original response")
	tab.Examples = []model.ParsedExample{{
		Name:     "sample",
		Method:   "POST",
		URL:      "http://example.test/e",
		Body:     "example body",
		Headers:  map[string]string{"X-Ex": "9"},
		BodyType: model.BodyRaw,
		Code:     201,
		Status:   "Created",
		RespBody: `{"ok":true}`,
	}}
	return tab
}

func TestApplyExampleCapturesAndRestoresBaseState(t *testing.T) {
	th := material.NewTheme()
	tab := exampleTab(t)

	tab.applyExample(th, 0)
	if tab.ExampleSel != 0 {
		t.Fatalf("ExampleSel = %d, want 0", tab.ExampleSel)
	}
	if !tab.BaseState.valid {
		t.Fatal("applying an example must capture the base state first")
	}
	if tab.Method != "POST" || tab.LastHTTPMethod != "POST" {
		t.Errorf("method = %q / last = %q, want POST", tab.Method, tab.LastHTTPMethod)
	}
	if tab.URLInput.Text() != "http://example.test/e" {
		t.Errorf("URL = %q", tab.URLInput.Text())
	}
	if tab.ReqEditor.Text() != "example body" {
		t.Errorf("body = %q", tab.ReqEditor.Text())
	}
	if tab.RespEditor.Text() != `{"ok":true}` {
		t.Errorf("response = %q", tab.RespEditor.Text())
	}
	if !tab.respIsJSON {
		t.Error("a JSON example response must be flagged as JSON")
	}
	if !strings.HasPrefix(tab.Status, "201 Created") {
		t.Errorf("status = %q", tab.Status)
	}
	found := false
	for _, h := range tab.Headers {
		if h.Key.Text() == "X-Ex" {
			found = true
		}
		if h.Key.Text() == "X-Base" && !h.IsGenerated {
			t.Error("the example must replace the base headers")
		}
	}
	if !found {
		t.Error("example headers were not applied")
	}

	tab.applyExample(th, -1)
	if tab.ExampleSel != -1 {
		t.Errorf("ExampleSel = %d, want -1", tab.ExampleSel)
	}
	if tab.Method != "PUT" || tab.URLInput.Text() != "http://base.test/orig" {
		t.Errorf("base state not restored: method=%q url=%q", tab.Method, tab.URLInput.Text())
	}
	if tab.ReqEditor.Text() != "original body" {
		t.Errorf("request body not restored: %q", tab.ReqEditor.Text())
	}
	if tab.RespEditor.Text() != "original response" {
		t.Errorf("response not restored: %q", tab.RespEditor.Text())
	}
	if tab.Status != "200 OK" {
		t.Errorf("status not restored: %q", tab.Status)
	}
	if len(tab.URLEncoded) != 1 || tab.URLEncoded[0].Key.Text() != "b" {
		t.Errorf("url-encoded parts not restored: %#v", tab.URLEncoded)
	}
	if tab.BaseState.valid {
		t.Error("restoring must consume the captured base state")
	}
	restoredBase := false
	for _, h := range tab.Headers {
		if h.Key.Text() == "X-Base" {
			restoredBase = true
		}
	}
	if !restoredBase {
		t.Error("base headers were not restored")
	}
}

func TestApplyExampleOutOfRangeWithoutBaseStateIsSafe(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://keep.test")
	tab.applyExample(nil, 5)
	if tab.ExampleSel != -1 {
		t.Errorf("ExampleSel = %d, want -1", tab.ExampleSel)
	}
	if tab.URLInput.Text() != "http://keep.test" {
		t.Errorf("URL must be untouched when there is nothing to restore: %q", tab.URLInput.Text())
	}
}

func TestApplyExampleSwitchingExamplesKeepsOriginalBase(t *testing.T) {
	th := material.NewTheme()
	tab := exampleTab(t)
	tab.Examples = append(tab.Examples, model.ParsedExample{
		Method: "DELETE", URL: "http://example.test/second", Code: 204,
	})

	tab.applyExample(th, 0)
	tab.applyExample(th, 1)
	if tab.URLInput.Text() != "http://example.test/second" {
		t.Errorf("URL = %q", tab.URLInput.Text())
	}
	tab.applyExample(th, -1)
	if tab.URLInput.Text() != "http://base.test/orig" {
		t.Errorf("switching examples must not overwrite the original base: %q", tab.URLInput.Text())
	}
}

func TestApplyExampleWSMethodDoesNotBecomeLastHTTPMethod(t *testing.T) {
	tab := NewRequestTab("t")
	tab.LastHTTPMethod = "GET"
	tab.Examples = []model.ParsedExample{{Method: MethodWS, URL: "ws://x.test"}}
	tab.applyExample(nil, 0)
	if tab.Method != MethodWS {
		t.Errorf("Method = %q, want WS", tab.Method)
	}
	if tab.LastHTTPMethod != "GET" {
		t.Errorf("LastHTTPMethod = %q, want the previous HTTP method preserved", tab.LastHTTPMethod)
	}
}

func TestApplyExampleBinarySizeFromDisk(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "up.bin")
	if err := os.WriteFile(file, []byte("abcd"), 0o600); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("t")
	tab.Examples = []model.ParsedExample{
		{URL: "http://x.test", BinaryPath: file},
		{URL: "http://x.test", BinaryPath: filepath.Join(dir, "missing")},
	}
	tab.applyExample(nil, 0)
	if tab.BinaryFileSize != 4 {
		t.Errorf("BinaryFileSize = %d, want 4", tab.BinaryFileSize)
	}
	tab.applyExample(nil, 1)
	if tab.BinaryFileSize != 0 {
		t.Errorf("BinaryFileSize = %d, want 0 for a missing file", tab.BinaryFileSize)
	}
}

func TestAtoiDefault(t *testing.T) {
	cases := []struct {
		in       string
		def, min int
		want     int
	}{
		{"5", 1, 0, 5},
		{"  7  ", 1, 0, 7},
		{"", 3, 0, 3},
		{"abc", 3, 0, 3},
		{"0", 3, 1, 3},
		{"1", 3, 1, 1},
		{"-4", 9, 0, 9},
		{"-4", 9, -10, -4},
		{"2.5", 8, 0, 8},
		{"999999999999999999999", 8, 0, 8},
	}
	for _, c := range cases {
		if got := atoiDefault(c.in, c.def, c.min); got != c.want {
			t.Errorf("atoiDefault(%q, %d, %d) = %d, want %d", c.in, c.def, c.min, got, c.want)
		}
	}
}

func newRunnerRig() *vstackRig {
	rig := newVStackRig()
	rig.size = image.Pt(1100, 700)
	rig.tab.RunOpen = true
	rig.tab.EnsureRun()
	return rig
}

func TestRunnerConfigPanelRenders(t *testing.T) {
	cases := []struct {
		name string
		mode runnerMode
		vars int
		size image.Point
	}{
		{"iterations no vars", runByIterations, 0, image.Pt(1100, 700)},
		{"duration no vars", runByDuration, 0, image.Pt(1100, 700)},
		{"iterations with vars", runByIterations, 3, image.Pt(1100, 700)},
		{"narrow", runByIterations, 2, image.Pt(420, 320)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newRunnerRig()
			rig.size = c.size
			r := rig.tab.EnsureRun()
			r.Mode = c.mode
			for i := 0; i < c.vars; i++ {
				r.addVar()
				r.Variables[i].Name.SetText("v")
				r.Variables[i].Values.SetText("1,2,3")
			}
			for i := 0; i < 3; i++ {
				rig.frame()
			}
			if r.started {
				t.Error("rendering the config panel must not start a run")
			}
		})
	}
}

func TestRunnerModeToggleButtons(t *testing.T) {
	rig := newRunnerRig()
	r := rig.tab.EnsureRun()
	rig.frame()

	r.ModeTimeBtn.Click()
	rig.frame()
	rig.frame()
	if r.Mode != runByDuration {
		t.Errorf("Mode = %v, want duration", r.Mode)
	}
	r.ModeIterBtn.Click()
	rig.frame()
	rig.frame()
	if r.Mode != runByIterations {
		t.Errorf("Mode = %v, want iterations", r.Mode)
	}
}

func TestRunnerAddAndDeleteVariableRows(t *testing.T) {
	rig := newRunnerRig()
	r := rig.tab.EnsureRun()
	rig.frame()

	r.AddVarBtn.Click()
	rig.frame()
	rig.frame()
	r.AddVarBtn.Click()
	rig.frame()
	rig.frame()
	if len(r.Variables) != 2 {
		t.Fatalf("Variables = %d, want 2", len(r.Variables))
	}
	r.Variables[0].Name.SetText("first")
	r.Variables[1].Name.SetText("second")
	rig.frame()

	r.Variables[0].DelBtn.Click()
	rig.frame()
	rig.frame()
	if len(r.Variables) != 1 {
		t.Fatalf("Variables = %d, want 1 after delete", len(r.Variables))
	}
	if r.Variables[0].Name.Text() != "second" {
		t.Errorf("remaining variable = %q, want second", r.Variables[0].Name.Text())
	}
}

func TestRunnerSingleMultipleTabs(t *testing.T) {
	rig := newRunnerRig()
	rig.tab.RunOpen = false
	rig.frame()

	rig.tab.MultipleBtn.Click()
	rig.frame()
	rig.frame()
	if !rig.tab.RunOpen {
		t.Error("Multiple must open the runner panel")
	}
	rig.tab.SingleBtn.Click()
	rig.frame()
	rig.frame()
	if rig.tab.RunOpen {
		t.Error("Single must close the runner panel")
	}
}

func TestRunnerStatsPanelRenders(t *testing.T) {
	cases := []struct {
		name    string
		running bool
		planned int
		records func(*RequestRunner)
		size    image.Point
	}{
		{"no data", false, 0, func(*RequestRunner) {}, image.Pt(1100, 700)},
		{
			name: "mixed statuses", planned: 4, size: image.Pt(1100, 700),
			records: func(r *RequestRunner) {
				r.record(200, 5*time.Millisecond, true)
				r.record(204, 6*time.Millisecond, true)
				r.record(404, 7*time.Millisecond, false)
				r.record(503, 8*time.Millisecond, false)
				r.record(0, 9*time.Millisecond, false)
			},
		},
		{
			name: "running", running: true, planned: 100, size: image.Pt(1100, 700),
			records: func(r *RequestRunner) { r.record(200, time.Millisecond, true) },
		},
		{
			name: "narrow", planned: 1, size: image.Pt(400, 300),
			records: func(r *RequestRunner) { r.record(301, time.Millisecond, true) },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newRunnerRig()
			rig.size = c.size
			r := rig.tab.EnsureRun()
			r.started = true
			r.plannedN = c.planned
			r.mu.Lock()
			r.startedAt = time.Now().Add(-time.Second)
			if !c.running {
				r.endedAt = time.Now()
			}
			r.mu.Unlock()
			r.running.Store(c.running)
			c.records(r)
			for i := 0; i < 3; i++ {
				rig.frame()
			}
			r.running.Store(false)
		})
	}
}

func TestRunnerStatsSortButtonsCycle(t *testing.T) {
	rig := newRunnerRig()
	r := rig.tab.EnsureRun()
	r.started = true
	r.record(200, 5*time.Millisecond, true)
	r.record(500, 9*time.Millisecond, false)
	rig.frame()

	for col := range r.SortBtns {
		r.SortBtns[col].Click()
		rig.frame()
		rig.frame()
		if r.SortCol != col {
			t.Fatalf("clicking column %d set SortCol=%d", col, r.SortCol)
		}
		if r.SortAsc {
			t.Errorf("a fresh column must start descending, got ascending for column %d", col)
		}

		r.SortBtns[col].Click()
		rig.frame()
		rig.frame()
		if !r.SortAsc {
			t.Errorf("clicking column %d twice must flip to ascending", col)
		}
	}
}

func TestRunnerStatusTextThroughLayout(t *testing.T) {
	rig := newRunnerRig()
	r := rig.tab.EnsureRun()
	rig.frame()
	if got := rig.tab.runnerStatusText(); got == "" {
		t.Error("runnerStatusText must never be empty")
	}
	r.started = true
	r.plannedN = 10
	r.record(200, time.Millisecond, true)
	rig.frame()
	rig.frame()
	if got := rig.tab.runnerStatusText(); got == "" {
		t.Error("runnerStatusText must never be empty once started")
	}
}

func TestExampleNameRowRendersOnlyForSelectedNamedExample(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1100, 700)
	rig.frame()

	cases := []struct {
		name    string
		runOpen bool
		sel     int
		exName  string
		wantRow bool
	}{
		{"nothing selected", false, -1, "", false},
		{"out of range", false, 5, "", false},
		{"selected but unnamed", false, 0, "", false},
		{"selected and named", false, 0, "Happy path", true},
		{"runner open hides it", true, 0, "Happy path", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig.tab.RunOpen = c.runOpen
			rig.tab.ExampleSel = c.sel
			rig.tab.Examples = []model.ParsedExample{{Name: c.exName, URL: "http://x.test"}}
			d := rig.tab.layoutExampleNameRow(rig.gtx(), rig.th)
			if got := d.Size.Y > 0; got != c.wantRow {
				t.Errorf("rendered=%v, want %v", got, c.wantRow)
			}
		})
	}
}

func TestEnvForIterationCyclesValues(t *testing.T) {
	vars := []runVarSnapshot{
		{name: "id", vals: []string{"1", "2", "3"}},
		{name: "tok", vals: []string{"a", "b"}},
	}
	base := map[string]string{"host": "example.com"}

	cases := []struct {
		idx     int
		wantID  string
		wantTok string
	}{
		{0, "1", "a"},
		{1, "2", "b"},
		{2, "3", "a"},
		{3, "1", "b"},
	}
	for _, c := range cases {
		env := envForIteration(base, vars, c.idx)
		if env["id"] != c.wantID || env["tok"] != c.wantTok {
			t.Errorf("idx=%d got id=%q tok=%q want id=%q tok=%q", c.idx, env["id"], env["tok"], c.wantID, c.wantTok)
		}
		if env["host"] != "example.com" {
			t.Errorf("idx=%d base var lost: %q", c.idx, env["host"])
		}
	}
}

func TestEnvForIterationDoesNotMutateBase(t *testing.T) {
	base := map[string]string{"host": "example.com"}
	vars := []runVarSnapshot{{name: "id", vals: []string{"1"}}}
	env := envForIteration(base, vars, 0)
	env["id"] = "changed"
	if _, ok := base["id"]; ok {
		t.Error("base map was mutated by envForIteration")
	}
}

func TestEnvForIterationNoVarsReturnsBase(t *testing.T) {
	base := map[string]string{"host": "example.com"}
	env := envForIteration(base, nil, 5)
	if len(env) != 1 || env["host"] != "example.com" {
		t.Errorf("unexpected env: %v", env)
	}
}

func TestSnapshotVariablesSkipsEmpty(t *testing.T) {
	r := newRequestRunner()
	r.addVar()
	r.addVar()
	r.addVar()
	r.Variables[0].Name.SetText("a")
	r.Variables[0].Values.SetText("1, 2")
	r.Variables[1].Name.SetText("   ")
	r.Variables[1].Values.SetText("x")
	r.Variables[2].Name.SetText("b")
	r.Variables[2].Values.SetText("   ")

	snap := r.snapshotVariables()
	if len(snap) != 1 {
		t.Fatalf("expected 1 valid var, got %d: %+v", len(snap), snap)
	}
	if snap[0].name != "a" || len(snap[0].vals) != 2 {
		t.Errorf("unexpected snapshot: %+v", snap[0])
	}
}

func TestRunSpecNewRequestHonoursHostHeader(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://127.0.0.1:8080/")
	tab.AddHeader("Host", "{{vhost}}")
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	req, err := spec.newRequest(context.Background(), map[string]string{"vhost": "api.example.com"})
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	if req.Host != "api.example.com" {
		t.Errorf("req.Host = %q, want api.example.com", req.Host)
	}
	if got := req.Header.Values("Host"); len(got) != 0 {
		t.Errorf("Host must not stay in req.Header, got %q", got)
	}
}

func runSpecRequest(t *testing.T, tab *RequestTab, base map[string]string, vars []runVarSnapshot, idx int) (*http.Request, string) {
	t.Helper()
	spec, err := tab.buildRunSpec(context.Background(), envForIteration(base, vars, 0))
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	if err := spec.loadBody(); err != nil {
		t.Fatalf("loadBody: %v", err)
	}
	return drainSpecBody(t, spec, envForIteration(base, vars, idx))
}

func TestRunnerSubstitutesIterationVarsInAuthCookiesAndForms(t *testing.T) {
	vars := []runVarSnapshot{{name: "user", vals: []string{"alice", "bob"}}}
	base := map[string]string{"host": "example.com"}

	t.Run("basic auth", func(t *testing.T) {
		tab := NewRequestTab("t")
		tab.URLInput.SetText("http://{{host}}/")
		tab.AuthType = authBasic
		tab.AuthUser.SetText("{{user}}")
		tab.AuthPass.SetText("pw")
		for idx, want := range []string{"alice", "bob"} {
			req, _ := runSpecRequest(t, tab, base, vars, idx)
			u, _, ok := req.BasicAuth()
			if !ok || u != want {
				t.Errorf("iteration %d: basic user = %q (ok=%v), want %q", idx, u, ok, want)
			}
		}
	})

	t.Run("bearer auth", func(t *testing.T) {
		tab := NewRequestTab("t")
		tab.URLInput.SetText("http://{{host}}/")
		tab.AuthType = authBearer
		tab.AuthToken.SetText("tok-{{user}}")
		for idx, want := range []string{"Bearer tok-alice", "Bearer tok-bob"} {
			req, _ := runSpecRequest(t, tab, base, vars, idx)
			if got := req.Header.Get("Authorization"); got != want {
				t.Errorf("iteration %d: Authorization = %q, want %q", idx, got, want)
			}
		}
	})

	t.Run("cookies", func(t *testing.T) {
		tab := NewRequestTab("t")
		tab.URLInput.SetText("http://{{host}}/")
		tab.ApplyCookies([]model.ParsedKV{{Key: "who", Value: "{{user}}"}})
		for idx, want := range []string{"who=alice", "who=bob"} {
			req, _ := runSpecRequest(t, tab, base, vars, idx)
			if got := req.Header.Get("Cookie"); got != want {
				t.Errorf("iteration %d: Cookie = %q, want %q", idx, got, want)
			}
		}
	})

	t.Run("urlencoded", func(t *testing.T) {
		tab := NewRequestTab("t")
		tab.Method = "POST"
		tab.URLInput.SetText("http://{{host}}/")
		tab.BodyType = model.BodyURLEncoded
		tab.URLEncoded = []*URLEncodedPart{NewURLEncodedPart("name", "{{user}}")}
		for idx, want := range []string{"name=alice", "name=bob"} {
			req, body := runSpecRequest(t, tab, base, vars, idx)
			if body != want {
				t.Errorf("iteration %d: body = %q, want %q", idx, body, want)
			}
			if req.ContentLength != int64(len(want)) {
				t.Errorf("iteration %d: ContentLength = %d, want %d", idx, req.ContentLength, len(want))
			}
		}
	})

	t.Run("form-data", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "up.bin")
		if err := os.WriteFile(path, []byte("FILE-DATA"), 0o644); err != nil {
			t.Fatal(err)
		}
		tab := NewRequestTab("t")
		tab.Method = "POST"
		tab.URLInput.SetText("http://{{host}}/")
		tab.BodyType = model.BodyFormData
		tab.FormParts = []*FormDataPart{
			NewFormPart("name", "{{user}}", model.FormPartText, "", 0),
			NewFormPart("upload", "", model.FormPartFile, path, 9),
		}
		for idx, want := range []string{"alice", "bob"} {
			req, body := runSpecRequest(t, tab, base, vars, idx)
			if req.ContentLength != int64(len(body)) {
				t.Errorf("iteration %d: ContentLength = %d, body is %d bytes", idx, req.ContentLength, len(body))
			}
			_, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
			if err != nil {
				t.Fatalf("iteration %d: Content-Type %q: %v", idx, req.Header.Get("Content-Type"), err)
			}
			form, err := multipart.NewReader(strings.NewReader(body), params["boundary"]).ReadForm(1 << 20)
			if err != nil {
				t.Fatalf("iteration %d: body is not valid multipart: %v", idx, err)
			}
			if got := form.Value["name"]; len(got) != 1 || got[0] != want {
				t.Errorf("iteration %d: form field name = %q, want %q", idx, got, want)
			}
			files := form.File["upload"]
			if len(files) != 1 || files[0].Filename != "up.bin" {
				t.Fatalf("iteration %d: file part missing: %+v", idx, files)
			}
			f, err := files[0].Open()
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(f)
			_ = f.Close()
			if string(data) != "FILE-DATA" {
				t.Errorf("iteration %d: file content = %q", idx, data)
			}
		}
	})

	t.Run("graphql", func(t *testing.T) {
		tab := NewRequestTab("t")
		tab.Method = MethodGraphQL
		tab.URLInput.SetText("http://{{host}}/graphql")
		g := tab.EnsureGQL()
		g.Query.SetText("query($n: String){ user(name: $n) { id } }")
		g.Variables.SetText(`{"n":"{{user}}"}`)
		for idx, want := range []string{`"n":"alice"`, `"n":"bob"`} {
			_, body := runSpecRequest(t, tab, base, vars, idx)
			if !strings.Contains(body, want) {
				t.Errorf("iteration %d: body = %q, want it to contain %s", idx, body, want)
			}
		}
	})
}

func TestRunnerGraphQLVariablesMayDependOnIterationVars(t *testing.T) {
	vars := []runVarSnapshot{{name: "n", vals: []string{"1", "2"}}}
	tab := NewRequestTab("t")
	tab.Method = MethodGraphQL
	tab.URLInput.SetText("http://example.com/graphql")
	g := tab.EnsureGQL()
	g.Query.SetText("query($n: Int){ item(n: $n) { id } }")
	g.Variables.SetText(`{"n":{{n}}}`)
	for idx, want := range []string{`"n":1`, `"n":2`} {
		_, body := runSpecRequest(t, tab, nil, vars, idx)
		if !strings.Contains(body, want) {
			t.Errorf("iteration %d: body = %q, want it to contain %s", idx, body, want)
		}
	}
}

func TestStartRunSendsIterationVarsInFormAndAuth(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _, _ := r.BasicAuth()
		_ = r.ParseForm()
		mu.Lock()
		seen[u+"/"+r.PostForm.Get("name")] = true
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.Method = "POST"
	tab.URLInput.SetText(srv.URL)
	tab.AuthType = authBasic
	tab.AuthUser.SetText("{{user}}")
	tab.BodyType = model.BodyURLEncoded
	tab.URLEncoded = []*URLEncodedPart{NewURLEncodedPart("name", "{{user}}")}
	r := tab.EnsureRun()
	r.IterEditor.SetText("2")
	r.WorkEditor.SetText("1")
	r.addVar()
	r.Variables[0].Name.SetText("user")
	r.Variables[0].Values.SetText("alice,bob")
	tab.StartRun(context.Background(), new(app.Window), nil)
	t.Cleanup(r.stop)
	deadline := time.Now().Add(5 * time.Second)
	for r.running.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if !seen["alice/alice"] || !seen["bob/bob"] || len(seen) != 2 {
		t.Errorf("server saw %v, want alice/alice and bob/bob", seen)
	}
}

func twoExampleTab(t *testing.T, base string) *RequestTab {
	t.Helper()
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://example.com/base")
	tab.Examples = []model.ParsedExample{
		{Name: "one", URL: "http://example.com/1", RespBody: `{"n":1}`, Code: 200},
		{Name: "two", URL: "http://example.com/2", RespBody: `{"n":2}`, Code: 200},
	}
	tab.respFile = base
	tab.respSize = 4
	tab.Status = "200 OK"
	tab.RespEditor.SetText("base")
	return tab
}

func TestExampleSwitchRemovesLiveResponseFile(t *testing.T) {
	dir := t.TempDir()
	base := tempRespFile(t, dir, "base.tmp", "base")
	live := tempRespFile(t, dir, "live.tmp", "live")
	tab := twoExampleTab(t, base)

	tab.applyExample(nil, 0)
	if !fileExists(base) {
		t.Fatal("selecting the first example must keep the base response file")
	}
	tab.respFile = live
	tab.applyExample(nil, 1)
	if fileExists(live) {
		t.Error("the response received while an example was shown leaked when another example was selected")
	}
	if !fileExists(base) {
		t.Error("the base response file must survive example switches")
	}

	live2 := tempRespFile(t, dir, "live2.tmp", "live2")
	tab.respFile = live2
	tab.applyExample(nil, -1)
	if fileExists(live2) {
		t.Error("the response received while an example was shown leaked when the base state was restored")
	}
	if tab.respFile != base || !fileExists(base) {
		t.Errorf("restored respFile = %q (exists=%v), want the base file", tab.respFile, fileExists(base))
	}
}

func TestCloseWhileViewingExampleRemovesBaseRespFile(t *testing.T) {
	dir := t.TempDir()
	base := tempRespFile(t, dir, "base.tmp", "base")
	tab := twoExampleTab(t, base)
	tab.applyExample(nil, 0)
	tab.MarkClosed()
	if fileExists(base) {
		t.Error("closing a tab that shows an example left the base response file on disk")
	}
}

func TestSendWhileViewingExampleKeepsBaseRespFile(t *testing.T) {
	dir := t.TempDir()
	base := tempRespFile(t, dir, "base.tmp", "base")
	tab := twoExampleTab(t, base)
	tab.applyExample(nil, 0)
	tab.beginRequest()
	if !fileExists(base) {
		t.Fatal("sending from the example view deleted the base response file")
	}
	tab.applyExample(nil, -1)
	if tab.respFile != base {
		t.Errorf("restored respFile = %q, want the base file", tab.respFile)
	}
}

func TestExampleResponseResetsBinaryFlag(t *testing.T) {
	tab := twoExampleTab(t, "")
	tab.respBinary = true
	tab.SuggestedFile = "image.png"
	tab.LastTimings = Timings{TTFB: time.Second}
	tab.applyExample(nil, 0)
	if tab.respBinary {
		t.Error("a text example is shown as binary after a binary base response")
	}
	if tab.SuggestedFile != "" {
		t.Errorf("SuggestedFile = %q while an example is shown", tab.SuggestedFile)
	}
	if tab.LastTimings != (Timings{}) {
		t.Errorf("LastTimings = %+v while an example is shown", tab.LastTimings)
	}
	tab.applyExample(nil, -1)
	if !tab.respBinary {
		t.Error("the binary flag of the base response was not restored")
	}
	if tab.SuggestedFile != "image.png" || tab.LastTimings.TTFB != time.Second {
		t.Errorf("base SuggestedFile/LastTimings not restored: %q %+v", tab.SuggestedFile, tab.LastTimings)
	}

	text := twoExampleTab(t, "")
	text.applyExample(nil, 0)
	text.respBinary = true
	text.applyExample(nil, -1)
	if text.respBinary {
		t.Error("a binary response received in the example view marked the restored text base response as binary")
	}
}

func runnerTickerGoroutines() int {
	buf := make([]byte, 4<<20)
	n := runtime.Stack(buf, true)
	return strings.Count(string(buf[:n]), "(*RequestTab).StartRun.func1(")
}

func TestRunnerRerunDoesNotInheritOldEndedAt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	r := tab.EnsureRun()
	r.IterEditor.SetText("1")
	r.WorkEditor.SetText("1")
	win := new(app.Window)
	t.Cleanup(r.stop)

	var stop, active atomic.Bool
	var violations atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			if !active.Load() {
				runtime.Gosched()
				continue
			}
			r.mu.Lock()
			running := r.running.Load()
			ended := !r.endedAt.IsZero()
			r.mu.Unlock()
			if running == ended {
				violations.Add(1)
			}
		}
	}()

	for i := 0; i < 400 && violations.Load() == 0; i++ {
		tab.StartRun(context.Background(), win, nil)
		active.Store(true)
		deadline := time.Now().Add(5 * time.Second)
		for r.running.Load() && time.Now().Before(deadline) {
			runtime.Gosched()
		}
		if r.running.Load() {
			stop.Store(true)
			<-done
			t.Fatalf("run %d never finished", i)
		}
	}
	stop.Store(true)
	<-done
	if n := violations.Load(); n != 0 {
		t.Errorf("observed %d moments where running and endedAt disagree (a rerun in that window inherits the old endedAt)", n)
	}
}

func TestRunnerRerunLeavesOneTicker(t *testing.T) {
	release := make(chan struct{})
	var hold atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hold.Load() {
			<-release
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	defer close(release)

	deadline := time.Now().Add(3 * time.Second)
	for runnerTickerGoroutines() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := runnerTickerGoroutines(); n != 0 {
		t.Fatalf("setup: %d runner tickers left by other tests", n)
	}

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	r := tab.EnsureRun()
	r.IterEditor.SetText("1")
	r.WorkEditor.SetText("1")
	win := new(app.Window)
	t.Cleanup(r.stop)

	for i := 0; i < 5; i++ {
		tab.StartRun(context.Background(), win, nil)
		stopAt := time.Now().Add(5 * time.Second)
		for r.running.Load() && time.Now().Before(stopAt) {
			runtime.Gosched()
		}
	}
	hold.Store(true)
	tab.StartRun(context.Background(), win, nil)
	if !r.running.Load() {
		t.Fatal("setup: the held run did not start")
	}
	time.Sleep(250 * time.Millisecond)
	if n := runnerTickerGoroutines(); n != 1 {
		t.Errorf("%d ticker goroutines alive during one run, want 1", n)
	}
}
