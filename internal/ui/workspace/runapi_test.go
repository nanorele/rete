package workspace

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nanorele/gio/app"
)

func TestConfigureRun(t *testing.T) {
	tab := NewRequestTab("t")
	zero, two, ten := 0, 2, 10
	yes := true
	if err := tab.ConfigureRun(RunConfig{Workers: &zero}); err == nil {
		t.Error("workers must be positive")
	}
	vars := []RunVar{{Name: " id ", Values: []string{"a", "b"}}}
	if err := tab.ConfigureRun(RunConfig{ByDuration: &yes, DurationSec: &two, Iterations: &ten, DelayMs: &zero, Workers: &two, Variables: &vars}); err != nil {
		t.Fatal(err)
	}
	st := tab.RunStats()
	if !tab.RunOpen || !st.ByDuration || st.DurationSec != 2 || st.Iterations != 10 || st.Workers != 2 || st.DelayMs != 0 || len(st.Variables) != 1 || st.Variables[0].Name != "id" || st.Started {
		t.Fatalf("stats = %+v", st)
	}
	bad := []RunVar{{Name: " "}}
	if err := tab.ConfigureRun(RunConfig{Variables: &bad}); err == nil {
		t.Error("variable without a name")
	}
	ws := NewRequestTab("w")
	ws.Method = MethodWS
	if err := ws.ConfigureRun(RunConfig{}); err != ErrRunWebSocket {
		t.Errorf("ws = %v", err)
	}
	if tab.StopRun() {
		t.Error("nothing to stop")
	}
}

func TestRunStatsAfterRun(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1)%2 == 0 {
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL + "/{{id}}")
	n, one, no := 6, 1, false
	vars := []RunVar{{Name: "id", Values: []string{"a", "b"}}}
	if err := tab.ConfigureRun(RunConfig{ByDuration: &no, Iterations: &n, Workers: &one, Variables: &vars}); err != nil {
		t.Fatal(err)
	}
	tab.StartRun(context.Background(), new(app.Window), nil)
	if err := tab.ConfigureRun(RunConfig{}); err == nil && tab.RunStats().Running {
		t.Error("configure while running is refused")
	}
	deadline := time.Now().Add(10 * time.Second)
	for tab.RunStats().Running {
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := tab.RunStats()
	if !st.Started || st.Stopped || st.Completed != 6 || st.Planned != 6 || len(st.Statuses) != 2 || st.Max < st.Min || st.Avg == 0 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestRunKeepsEveryWorkerBusyOnItsOwnConnection(t *testing.T) {
	const workers = 1500
	var cur, peak, conns atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := cur.Add(1)
		for {
			p := peak.Load()
			if c <= p || peak.CompareAndSwap(p, c) {
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
		cur.Add(-1)
	}))
	srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	r := tab.EnsureRun()
	r.Mode = runByDuration
	r.DurEditor.SetText("4")
	r.WorkEditor.SetText(strconv.Itoa(workers))
	tab.StartRun(context.Background(), new(app.Window), nil)
	deadline := time.Now().Add(60 * time.Second)
	for tab.RunStats().Running && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	st := tab.RunStats()
	if peak.Load() < workers*9/10 {
		t.Errorf("%d workers must really run side by side, the server saw at most %d requests at once", workers, peak.Load())
	}
	if conns.Load() > 2*workers {
		t.Errorf("each worker keeps its connection: %d connections were opened for %d workers and %d requests", conns.Load(), workers, st.Completed)
	}
	if st.Completed == 0 || st.Failed*20 > st.Completed {
		t.Errorf("failed %d of %d requests", st.Failed, st.Completed)
	}
}

func TestRunWorkerLimits(t *testing.T) {
	tab := NewRequestTab("t")
	many, tooMany := 60000, RunMaxWorkers+1
	if err := tab.ConfigureRun(RunConfig{Workers: &many}); err != nil {
		t.Errorf("60000 workers are allowed: %v", err)
	}
	if err := tab.ConfigureRun(RunConfig{Workers: &tooMany}); err == nil {
		t.Error("an absurd worker count is refused")
	}
}
