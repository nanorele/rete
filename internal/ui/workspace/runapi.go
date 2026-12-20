package workspace

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

var ErrRunWebSocket = errors.New("WebSocket requests cannot be load tested")

type RunVar struct {
	Name   string
	Values []string
}

type RunConfig struct {
	ByDuration  *bool
	Iterations  *int
	DurationSec *int
	DelayMs     *int
	Workers     *int
	Variables   *[]RunVar
}

type RunStatusStat struct {
	Code  int
	Count int64
	Avg   time.Duration
	Min   time.Duration
	Max   time.Duration
}

type RunStats struct {
	Started     bool
	Running     bool
	Stopped     bool
	ByDuration  bool
	Planned     int
	Completed   int64
	Success     int64
	Failed      int64
	Elapsed     time.Duration
	Min, Max    time.Duration
	Avg         time.Duration
	P50         time.Duration
	P90         time.Duration
	P99         time.Duration
	Statuses    []RunStatusStat
	Error       string
	Iterations  int
	DurationSec int
	DelayMs     int
	Workers     int
	Variables   []RunVar
}

const (
	RunMaxWorkers     = 1000000
	RunMaxDurationSec = 24 * 60 * 60
	RunMaxDelayMs     = 60 * 60 * 1000
)

func positive(name string, p *int, min int) error {
	if p != nil && *p < min {
		return errors.New(name + " must be at least " + strconv.Itoa(min))
	}
	return nil
}

func atMost(name string, p *int, max int) error {
	if p != nil && *p > max {
		return errors.New(name + " must be at most " + strconv.Itoa(max))
	}
	return nil
}

func checkRunVars(vars *[]RunVar) error {
	if vars == nil {
		return nil
	}
	for _, v := range *vars {
		if strings.TrimSpace(v.Name) == "" {
			return errors.New("a variable needs a name")
		}
		for _, val := range v.Values {
			if strings.Contains(val, ",") || strings.TrimSpace(val) != val || val == "" {
				return errors.New("variable " + strings.TrimSpace(v.Name) + ": a value must not be empty, contain a comma or start or end with a space")
			}
		}
	}
	return nil
}

func (t *RequestTab) ConfigureRun(c RunConfig) error {
	if t.Method == MethodWS {
		return ErrRunWebSocket
	}
	r := t.EnsureRun()
	if r.running.Load() {
		return errors.New("a load test is running; stop it first")
	}
	if err := errors.Join(positive("iterations", c.Iterations, 1), positive("duration_sec", c.DurationSec, 1),
		positive("delay_ms", c.DelayMs, 0), positive("workers", c.Workers, 1),
		atMost("workers", c.Workers, RunMaxWorkers), atMost("duration_sec", c.DurationSec, RunMaxDurationSec),
		atMost("delay_ms", c.DelayMs, RunMaxDelayMs), checkRunVars(c.Variables)); err != nil {
		return err
	}
	if c.ByDuration != nil {
		r.Mode = runByIterations
		if *c.ByDuration {
			r.Mode = runByDuration
		}
	}
	for _, f := range []struct {
		v  *int
		ed interface{ SetText(string) }
	}{{c.Iterations, &r.IterEditor}, {c.DurationSec, &r.DurEditor}, {c.DelayMs, &r.DelayEditor}, {c.Workers, &r.WorkEditor}} {
		if f.v != nil {
			f.ed.SetText(strconv.Itoa(*f.v))
		}
	}
	if c.Variables != nil {
		r.Variables = nil
		for _, v := range *c.Variables {
			r.addVar()
			rv := r.Variables[len(r.Variables)-1]
			rv.Name.SetText(strings.TrimSpace(v.Name))
			rv.Values.SetText(strings.Join(v.Values, ", "))
		}
	}
	t.RunOpen = true
	return nil
}

func (t *RequestTab) StopRun() bool {
	r := t.EnsureRun()
	if !r.running.Load() {
		return false
	}
	r.stop()
	return true
}

func (t *RequestTab) RunStats() RunStats {
	r := t.EnsureRun()
	snap := r.snapshot()
	st := RunStats{
		Started: r.started, Running: r.running.Load(), ByDuration: r.Mode == runByDuration, Planned: r.plannedN,
		Completed: snap.completed, Success: snap.success, Failed: snap.failed, Elapsed: snap.elapsed,
		Min: time.Duration(snap.minLat), Max: time.Duration(snap.maxLat),
		P50: time.Duration(snap.p50), P90: time.Duration(snap.p90), P99: time.Duration(snap.p99),
		Error:      r.errText(),
		Iterations: atoiDefault(r.IterEditor.Text(), 100, 1), DurationSec: atoiDefault(r.DurEditor.Text(), 10, 1),
		DelayMs: atoiDefault(r.DelayEditor.Text(), 0, 0), Workers: atoiDefault(r.WorkEditor.Text(), 4, 1),
	}
	if r.started && !st.Running {
		st.Stopped = r.endedAtStopped()
	}
	if snap.completed > 0 {
		st.Avg = time.Duration(snap.sumLat / snap.completed)
	}
	for _, b := range snap.buckets {
		s := RunStatusStat{Code: b.code, Count: b.count, Min: time.Duration(b.minLat), Max: time.Duration(b.maxLat)}
		if b.count > 0 {
			s.Avg = time.Duration(b.totalLat / b.count)
		}
		st.Statuses = append(st.Statuses, s)
	}
	for _, v := range r.snapshotVariables() {
		st.Variables = append(st.Variables, RunVar{Name: v.name, Values: v.vals})
	}
	return st
}
