package mitm

import (
	"bytes"
	"image"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
)

func TestAudit04_ForwardUneditedIsByteIdentical(t *testing.T) {
	body := []byte{0x1f, 0x8b, 0x08, 0x00, '\n', 0xff, 0xfe, '\r', 'a', '\n', '\n', 0x00, '\r', '\n', 'z'}
	for _, edited := range []string{"nil", "same-bytes"} {
		t.Run("response/"+edited, func(t *testing.T) {
			p := NewProxy(NewStore())
			p.Manual.SetOn(true)
			p.Manual.SetInterceptResponses(true)
			defer p.Manual.SetOn(false)
			res := make(chan []byte, 1)
			go func() {
				_, _, b, _ := p.processResponse(&Flow{ID: 3, Host: "x"}, "200 OK", "HTTP/1.1",
					[][2]string{{"Content-Type", "application/octet-stream"}, {"Content-Length", "15"}}, body, true)
				res <- b
			}()
			waitQueue(t, p.Manual, 1)
			h := p.Manual.Queue()[0]
			if edited == "nil" {
				p.Manual.Forward(h.ID, nil)
			} else {
				p.Manual.Forward(h.ID, append([]byte(nil), h.Raw...))
			}
			if got := <-res; !bytes.Equal(got, body) {
				t.Errorf("unedited response body was altered on Forward:\n got %q\nwant %q", got, body)
			}
		})
		t.Run("request/"+edited, func(t *testing.T) {
			p := NewProxy(NewStore())
			p.Manual.SetOn(true)
			defer p.Manual.SetOn(false)
			res := make(chan []byte, 1)
			go func() {
				_, _, _, b, _ := p.processRequest(&Flow{ID: 4, Host: "x"}, "POST", "/up", "HTTP/1.1",
					[][2]string{{"Host", "x"}, {"Content-Length", "15"}}, body, true)
				res <- b
			}()
			waitQueue(t, p.Manual, 1)
			h := p.Manual.Queue()[0]
			if edited == "nil" {
				p.Manual.Forward(h.ID, nil)
			} else {
				p.Manual.Forward(h.ID, append([]byte(nil), h.Raw...))
			}
			if got := <-res; !bytes.Equal(got, body) {
				t.Errorf("unedited request body was altered on Forward:\n got %q\nwant %q", got, body)
			}
		})
	}
}

func TestAudit04_EditedBodyIgnoresStaleContentLength(t *testing.T) {
	p := NewProxy(NewStore())
	p.Manual.SetOn(true)
	p.Manual.SetInterceptResponses(true)
	defer p.Manual.SetOn(false)
	type result struct {
		status string
		body   []byte
	}
	res := make(chan result, 1)
	go func() {
		st, _, b, _ := p.processResponse(&Flow{ID: 3, Host: "x"}, "200 OK", "HTTP/1.1",
			[][2]string{{"Content-Type", "text/plain"}, {"Content-Length", "4"}}, []byte("orig"), true)
		res <- result{st, b}
	}()
	waitQueue(t, p.Manual, 1)
	h := p.Manual.Queue()[0]
	edited := strings.Replace(string(h.Raw), "orig", "a much longer body\nwith a bare newline", 1)
	p.Manual.Forward(h.ID, []byte(edited))
	got := <-res
	if string(got.body) != "a much longer body\nwith a bare newline" {
		t.Errorf("edited body was truncated or rewritten: %q", got.body)
	}
}

func heldRig(t *testing.T, raw []byte) (*uiRig, chan []byte) {
	t.Helper()
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	rig.s.Proxy.Manual.SetOn(true)
	t.Cleanup(func() { rig.s.Proxy.Manual.SetOn(false) })
	out := make(chan []byte, 1)
	go func() {
		edited, _ := rig.s.Proxy.Manual.Hold(&Held{Kind: HeldResponse, Method: "GET", URL: "https://x/y", Raw: raw})
		out <- edited
	}()
	waitQueue(t, rig.s.Proxy.Manual, 1)
	rig.s.View = ViewIntercept
	rig.frames(3)
	return rig, out
}

func TestAudit04_HeldEditorIsCapped(t *testing.T) {
	head := "HTTP/1.1 200 OK\r\nContent-Type: application/javascript\r\n\r\n"
	raw := append([]byte(head), bytes.Repeat([]byte("var a = 1;\n"), 200000)...)
	rig, out := heldRig(t, raw)
	if n := len(rig.s.HeldEditor.Text()); n > 600*1024 {
		t.Errorf("held message of %d bytes was loaded into the editor in full (%d bytes); it must be capped", len(raw), n)
	}
	rig.s.ForwardBtn.Click()
	rig.frames(2)
	select {
	case got := <-out:
		if !bytes.Equal(got, raw) {
			t.Errorf("forwarding an oversized message without edits changed it: %d bytes -> %d bytes", len(raw), len(got))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Forward did not release the held message")
	}
}

func TestAudit04_HeldBinaryBodyStaysOutOfTheEditor(t *testing.T) {
	head := "HTTP/1.1 200 OK\r\nContent-Type: image/png\r\n\r\n"
	body := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0xff, '\n', 0xfe}
	raw := append([]byte(head), body...)
	rig, out := heldRig(t, raw)
	if txt := rig.s.HeldEditor.Text(); strings.Contains(txt, "PNG") {
		t.Errorf("binary body was put into the text editor: %q", txt)
	}
	rig.s.ForwardBtn.Click()
	rig.frames(2)
	select {
	case got := <-out:
		if !bytes.Equal(got, raw) {
			t.Errorf("forwarding a binary message without edits changed it:\n got %q\nwant %q", got, raw)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Forward did not release the held message")
	}
}

func TestAudit04_HeldHeaderEditKeepsBinaryBody(t *testing.T) {
	head := "HTTP/1.1 200 OK\r\nContent-Type: image/png\r\n\r\n"
	body := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0xff, '\n', 0xfe}
	raw := append([]byte(head), body...)
	rig, out := heldRig(t, raw)
	rig.s.HeldEditor.SetText(strings.Replace(rig.s.HeldEditor.Text(), "200 OK", "404 Not Found", 1))
	rig.s.ForwardBtn.Click()
	rig.frames(2)
	select {
	case got := <-out:
		er, ok := parseResponseRaw(got)
		if !ok {
			t.Fatalf("edited message does not parse: %q", got)
		}
		if er.Status != "404 Not Found" {
			t.Errorf("header edit lost: status %q", er.Status)
		}
		if !bytes.Equal(er.Body, body) {
			t.Errorf("binary body changed after a header-only edit:\n got %q\nwant %q", er.Body, body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Forward did not release the held message")
	}
}

func TestManualInterceptForwardDrop(t *testing.T) {
	in := NewInterceptor()
	in.SetOn(true)

	done := make(chan struct{})
	var gotEdited []byte
	var gotDrop bool
	go func() {
		gotEdited, gotDrop = in.Hold(&Held{Kind: HeldRequest, Raw: []byte("original")})
		close(done)
	}()
	waitQueue(t, in, 1)
	q := in.Queue()
	in.Forward(q[0].ID, []byte("edited"))
	<-done
	if gotDrop || string(gotEdited) != "edited" {
		t.Fatalf("forward: drop=%v edited=%q", gotDrop, gotEdited)
	}

	done2 := make(chan struct{})
	var dropRes bool
	go func() {
		_, dropRes = in.Hold(&Held{Kind: HeldRequest, Raw: []byte("x")})
		close(done2)
	}()
	waitQueue(t, in, 1)
	q = in.Queue()
	in.Drop(q[0].ID)
	<-done2
	if !dropRes {
		t.Fatal("drop: expected drop=true")
	}

	in.SetOn(false)
	edited, drop := in.Hold(&Held{Kind: HeldRequest, Raw: []byte("passthrough")})
	if drop || string(edited) != "passthrough" {
		t.Fatalf("off passthrough failed: drop=%v edited=%q", drop, edited)
	}
}

func waitQueue(t *testing.T, in *Interceptor, n int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if in.Len() >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("queue did not reach %d", n)
}

func TestReverseHTTP_ManualInterceptDropsRequest(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("upstream must not be reached for a dropped request")
		w.WriteHeader(200)
	}))
	defer up.Close()

	p := NewProxy(NewStore())
	tg := reverseTarget(strings.TrimPrefix(up.URL, "http://"))
	p.Targets.Add(tg)
	p.Manual.SetOn(true)

	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if q := p.Manual.Queue(); len(q) > 0 {
				p.Manual.Drop(q[0].ID)
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()

	resp := runReverse(t, p, tg, newReverseRequest(t, "GET", "/secret", ""))
	if resp.StatusCode != 403 {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	flows := p.Store.Snapshot()
	if len(flows) != 1 || flows[0].Status != "dropped" {
		t.Errorf("flow should be marked dropped: %+v", flows)
	}
}

func TestProcessRequest_ManualForwardEdit(t *testing.T) {
	p := NewProxy(NewStore())
	p.Manual.SetOn(true)
	defer p.Manual.SetOn(false)

	f := &Flow{ID: 7, Host: "example.com", URL: "https://example.com/a"}
	type result struct {
		method, uri string
		body        []byte
		drop        bool
	}
	res := make(chan result, 1)
	go func() {
		m, u, _, b, d := p.processRequest(f, "GET", "/a", "HTTP/1.1",
			[][2]string{{"Host", "example.com"}}, nil, true)
		res <- result{m, u, b, d}
	}()

	waitQueue(t, p.Manual, 1)
	q := p.Manual.Queue()
	if q[0].FlowID != 7 || q[0].Kind != HeldRequest {
		t.Fatalf("held message wrong: %+v", q[0])
	}
	if !strings.HasPrefix(string(q[0].Raw), "GET /a HTTP/1.1\r\n") {
		t.Errorf("held raw = %q", q[0].Raw)
	}
	p.Manual.Forward(q[0].ID, []byte("PUT /edited HTTP/1.1\r\nHost: example.com\r\nContent-Length: 8\r\n\r\nnew body"))

	got := <-res
	if got.drop {
		t.Fatal("forward must not drop")
	}
	if got.method != "PUT" || got.uri != "/edited" || string(got.body) != "new body" {
		t.Errorf("edits not applied: %+v", got)
	}
}

func TestProcessRequest_ManualDrop(t *testing.T) {
	p := NewProxy(NewStore())
	p.Manual.SetOn(true)
	defer p.Manual.SetOn(false)

	dropped := make(chan bool, 1)
	go func() {
		_, _, _, _, d := p.processRequest(&Flow{ID: 1, Host: "x"}, "GET", "/", "HTTP/1.1", nil, nil, true)
		dropped <- d
	}()
	waitQueue(t, p.Manual, 1)
	p.Manual.Drop(p.Manual.Queue()[0].ID)
	if !<-dropped {
		t.Error("Drop must propagate to processRequest")
	}
}

func TestProcessResponse_ManualForward(t *testing.T) {
	p := NewProxy(NewStore())
	p.Manual.SetOn(true)
	p.Manual.SetInterceptResponses(true)
	defer p.Manual.SetOn(false)

	type result struct {
		status string
		body   []byte
	}
	res := make(chan result, 1)
	go func() {
		st, _, b, _ := p.processResponse(&Flow{ID: 3, Host: "x"}, "200 OK", "HTTP/1.1",
			[][2]string{{"Content-Type", "text/plain"}}, []byte("orig"), true)
		res <- result{st, b}
	}()
	waitQueue(t, p.Manual, 1)
	q := p.Manual.Queue()
	if q[0].Kind != HeldResponse {
		t.Fatalf("kind = %q", q[0].Kind)
	}
	p.Manual.Forward(q[0].ID, []byte("HTTP/1.1 404 Not Found\r\nContent-Length: 5\r\n\r\nedits"))

	got := <-res
	if got.status != "404 Not Found" || string(got.body) != "edits" {
		t.Errorf("edits not applied: %+v", got)
	}
}

func TestInterceptor_DrainAllOnOff(t *testing.T) {
	in := NewInterceptor()
	in.SetOn(true)
	done := make(chan bool, 1)
	go func() {
		_, drop := in.Hold(&Held{Kind: HeldRequest, Raw: []byte("keep")})
		done <- drop
	}()
	waitQueue(t, in, 1)
	in.SetOn(false)
	select {
	case drop := <-done:
		if drop {
			t.Error("draining on shutdown must forward, not drop")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SetOn(false) did not release the held message")
	}
	if in.Len() != 0 {
		t.Errorf("queue must be empty after draining, len=%d", in.Len())
	}
}

func TestHoldContextRaceWithSetOffNeverStrands(t *testing.T) {
	const rounds = 4000
	const holders = 8
	for round := 0; round < rounds; round++ {
		in := NewInterceptor()
		in.SetOn(true)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < holders; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				in.Hold(&Held{Kind: HeldRequest, Raw: []byte("x")})
			}()
		}
		close(start)
		runtime.Gosched()
		in.SetOn(false)
		released := make(chan struct{})
		go func() {
			wg.Wait()
			close(released)
		}()
		select {
		case <-released:
		case <-time.After(2 * time.Second):
			n := in.Len()
			in.dropAll()
			t.Fatalf("round %d: %d message(s) stranded in the queue after SetOn(false)", round, n)
		}
		if n := in.Len(); n != 0 {
			t.Fatalf("round %d: queue must be empty with interception off, len=%d", round, n)
		}
	}
}

func TestInterceptor_ResolveUnknownIDIsNoop(t *testing.T) {
	in := NewInterceptor()
	in.Forward(9999, []byte("x"))
	in.Drop(9999)
	if in.Len() != 0 {
		t.Error("resolving an unknown ID must not change the queue")
	}
}

func TestInterceptor_ForwardNilKeepsOriginal(t *testing.T) {
	in := NewInterceptor()
	in.SetOn(true)
	defer in.SetOn(false)
	res := make(chan []byte, 1)
	go func() {
		edited, _ := in.Hold(&Held{Kind: HeldRequest, Raw: []byte("original")})
		res <- edited
	}()
	waitQueue(t, in, 1)
	in.Forward(in.Queue()[0].ID, nil)
	if got := string(<-res); got != "original" {
		t.Errorf("a nil edit must forward the original, got %q", got)
	}
}

func TestUILayout_InterceptView(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.View = ViewIntercept
	rig.frames(2)

	rig.s.Proxy.Manual.SetOn(true)
	rig.frames(2)
	if !rig.s.Proxy.Manual.On() {
		t.Fatal("manual interception must be on")
	}

	done := make(chan struct{})
	go func() {
		rig.s.Proxy.Manual.Hold(&Held{
			Kind: HeldRequest, Method: "GET", URL: "https://x/y", Host: "x",
			Raw: []byte("GET /y HTTP/1.1\r\nHost: x\r\n\r\n"),
		})
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && rig.s.Proxy.Manual.Len() == 0 {
		rig.frame()
		time.Sleep(2 * time.Millisecond)
	}
	if rig.s.Proxy.Manual.Len() == 0 {
		t.Fatal("held message never reached the queue")
	}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("intercept view with a held message produced no dimensions")
	}

	rig.s.ForwardBtn.Click()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rig.frame()
		select {
		case <-done:
			rig.s.Proxy.Manual.SetOn(false)
			rig.frames(2)
			if rig.s.Proxy.Manual.On() {
				t.Error("SetOn(false) must disable manual interception")
			}
			return
		default:
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("Forward never released the held message")
}

func holdTwo(t *testing.T, rig *uiRig) (a, b *Held, done chan string) {
	t.Helper()
	rig.s.Proxy.Manual.SetOn(true)
	t.Cleanup(func() { rig.s.Proxy.Manual.SetOn(false) })
	done = make(chan string, 2)
	hold := func(name string) {
		go func() {
			_, drop := rig.s.Proxy.Manual.Hold(&Held{Kind: HeldRequest, Method: "GET", URL: "https://x/" + name, Raw: []byte("GET /" + name + " HTTP/1.1\r\nHost: x\r\n\r\n")})
			if drop {
				done <- name + ":drop"
			} else {
				done <- name + ":forward"
			}
		}()
	}
	hold("a")
	waitQueue(t, rig.s.Proxy.Manual, 1)
	hold("b")
	waitQueue(t, rig.s.Proxy.Manual, 2)
	q := rig.s.Proxy.Manual.Queue()
	return q[0], q[1], done
}

func TestL15_ForwardAndDropOnlyHitTheRenderedMessage(t *testing.T) {
	for _, action := range []string{"forward", "drop"} {
		t.Run(action, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1200, 800))
			rig.pinFont()
			a, _, done := holdTwo(t, rig)
			rig.s.View = ViewIntercept
			rig.frames(3)
			if rig.s.HeldEditorFor != a.ID {
				t.Fatalf("precondition: editor shows %d, want %d", rig.s.HeldEditorFor, a.ID)
			}
			rig.s.Proxy.Manual.Forward(a.ID, nil)
			<-done
			if action == "forward" {
				rig.s.ForwardBtn.Click()
			} else {
				rig.s.DropBtn.Click()
			}
			rig.frame()
			if n := rig.s.Proxy.Manual.Len(); n != 1 {
				select {
				case got := <-done:
					t.Errorf("the click was meant for message a, but it resolved %s, which was never shown", got)
				case <-time.After(time.Second):
					t.Errorf("queue length %d, want 1", n)
				}
			}
		})
	}
}

func TestL16_InspectorFollowsTheVisibleView(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	flows := rig.s.Store.Snapshot()
	rig.s.Selected = flows[0].ID
	rig.frames(2)
	mustLabel(t, rig.labels(), flows[0].URL)

	rig.s.View = ViewWebSockets
	rig.s.WSSelected = 0
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), flows[0].URL); ok {
		t.Error("WebSockets view: the inspector still shows the History selection")
	}
	rig.s.StatusBanner = ""
	rig.s.InspCopy.Click()
	rig.frames(2)
	if rig.s.StatusBanner != "" {
		t.Errorf("WebSockets view with nothing selected: Copy copied the hidden History flow (%q)", rig.s.StatusBanner)
	}

	rig.s.WSSelected = rig.s.Proxy.WS.Snapshot()[0].ID
	rig.frames(2)
	mustLabel(t, rig.labels(), "https://ws.example.com/socket")

	rig.s.Proxy.Manual.SetOn(true)
	t.Cleanup(func() { rig.s.Proxy.Manual.SetOn(false) })
	go rig.s.Proxy.Manual.Hold(&Held{FlowID: flows[1].ID, Kind: HeldRequest, Method: "POST", URL: "held", Raw: []byte("POST /checkout HTTP/1.1\r\nHost: shop.example.com\r\n\r\n")})
	waitQueue(t, rig.s.Proxy.Manual, 1)
	rig.s.View = ViewIntercept
	rig.frames(3)
	ls := rig.labels()
	mustLabel(t, ls, flows[1].URL)
	if _, ok := findLabel(ls, flows[0].URL); ok {
		t.Error("Intercept view: the inspector still shows the History selection")
	}
}

func queueTab(r *input.Router) {
	press := key.Event{Name: key.NameTab, State: key.Press}
	r.WakeupTime()
	r.Queue(input.SystemEvent{Event: press})
	if _, handled := r.WakeupTime(); !handled {
		r.MoveFocus(key.FocusForward)
	}
}

func TestP4H22_TabTypesATabInTheHeldMessageEditor(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.s.Proxy.Manual.SetOn(true)
	t.Cleanup(func() { rig.s.Proxy.Manual.SetOn(false) })
	go rig.s.Proxy.Manual.Hold(&Held{Kind: HeldRequest, Method: "POST", URL: "https://x/a", Raw: []byte("POST /a HTTP/1.1\r\nHost: x\r\n\r\nbody")})
	waitQueue(t, rig.s.Proxy.Manual, 1)
	rig.s.View = ViewIntercept
	rig.frames(3)
	if rig.s.HeldEditorFor == 0 {
		t.Fatal("precondition: the held message is not in the editor")
	}
	rig.focus(&rig.s.HeldEditor)
	if !rig.gtx().Focused(&rig.s.HeldEditor) {
		t.Fatal("precondition: the editor did not take the focus")
	}
	n := rig.s.HeldEditor.Len()
	rig.s.HeldEditor.SetCaret(n, n)
	queueTab(&rig.r)
	rig.frames(2)
	if got := rig.s.HeldEditor.Text(); !strings.HasSuffix(got, "body\t") {
		t.Errorf("Tab in the held-message editor typed nothing: %q", got)
	}
	if !rig.gtx().Focused(&rig.s.HeldEditor) {
		t.Error("Tab moved the focus out of the held-message editor")
	}
}

func TestP5M1_HeldMessageEditorShowsTheTextCursor(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		rig, out := heldRig(t, []byte("HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\n\r\nhello"))
		frame := func() { rig.frame() }
		if hosted {
			frame = rig.hostedFrame
		}
		for i := 0; i < 3; i++ {
			frame()
		}
		note := mustLabel(t, rig.labels(), "edit the message above, then Forward")
		fwd := mustLabel(t, rig.labels(), "Forward")
		for _, y := range []int{140, 300, note.bounds.Min.Y - 40} {
			if got := rig.cursorAt(frame, 200, y); got != pointer.CursorText {
				t.Errorf("hosted=%v: cursor is %v inside the held message editor at y=%d, want the text I-beam", hosted, got, y)
			}
		}
		if got := rig.cursorAt(frame, fwd.bounds.Min.X+3, fwd.bounds.Min.Y+5); got != pointer.CursorPointer {
			t.Errorf("hosted=%v: cursor is %v over Forward, want the hand", hosted, got)
		}
		rig.s.ForwardBtn.Click()
		rig.frames(2)
		<-out
	}
}
