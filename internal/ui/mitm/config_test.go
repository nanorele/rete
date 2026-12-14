package mitm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"rete/internal/persist"
)

func TestSaveConfig_MkdirFailure(t *testing.T) {
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	persist.SetConfigOverride(blocker)
	t.Cleanup(func() { persist.SetConfigOverride("") })
	if err := SaveConfig(Config{BindAddr: "x"}); err == nil {
		t.Fatal("SaveConfig must report a failure when its directory cannot be created")
	}
}

func TestConfig_LoadMissingIsZero(t *testing.T) {
	setupTestConfigDir(t)
	c := LoadConfig()
	if c.BindAddr != "" || len(c.Targets) != 0 {
		t.Errorf("a missing config file must load as zero, got %+v", c)
	}
}

func TestConfig_ApplyToIgnoresInvalidTargets(t *testing.T) {
	p := NewProxy(NewStore())
	p.Rules = NewRules()
	c := Config{Targets: []TargetConfig{{Domain: "good.example.com"}, {Domain: "nodot"}}}
	c.ApplyTo(p)
	if p.Targets.Len() != 1 {
		t.Errorf("invalid targets must be skipped, len=%d", p.Targets.Len())
	}
}

func TestSnapshotConfigDoesNotAliasPreviousSnapshot(t *testing.T) {
	p := NewProxy(NewStore())
	p.Targets.Add(&Target{Domain: "a.example.com"})
	p.Targets.Add(&Target{Domain: "b.example.com"})
	p.Rules.Set("a.example.com", HostRule{UseDoH: true})
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRHeader, Pattern: "first"})
	p.ScopeR.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "first"})
	p.IRules.Add(HeldRequest, InterceptCond{Enabled: true, Field: CondHost, Value: "first"})
	p.IRules.Add(HeldResponse, InterceptCond{Enabled: true, Field: CondHost, Value: "first"})

	var c Config
	c.CaptureFrom(p)
	first := c

	p.Targets.Remove("a.example.com")
	p.Targets.Add(&Target{Domain: "z.example.com"})
	p.Rules.Remove("a.example.com")
	p.Rules.Set("z.example.com", HostRule{})
	p.MR.Update(0, func(r *MatchReplaceRule) { r.Pattern = "second" })
	p.ScopeR.Update(0, func(r *ScopeRule) { r.Pattern = "second" })
	p.IRules.Update(HeldRequest, 0, func(c *InterceptCond) { c.Value = "second" })
	p.IRules.Update(HeldResponse, 0, func(c *InterceptCond) { c.Value = "second" })
	c.CaptureFrom(p)

	if first.Targets[0].Domain != "a.example.com" {
		t.Errorf("earlier snapshot targets were overwritten: %+v", first.Targets)
	}
	if first.Rules[0].Host != "a.example.com" {
		t.Errorf("earlier snapshot rules were overwritten: %+v", first.Rules)
	}
	if first.MatchReplace[0].Pattern != "first" {
		t.Errorf("earlier snapshot match&replace was overwritten: %+v", first.MatchReplace)
	}
	if first.Scope[0].Pattern != "first" {
		t.Errorf("earlier snapshot scope was overwritten: %+v", first.Scope)
	}
	if first.InterceptReq[0].Value != "first" || first.InterceptResp[0].Value != "first" {
		t.Errorf("earlier snapshot intercept rules were overwritten: %+v %+v", first.InterceptReq, first.InterceptResp)
	}
	if c.Targets[0].Domain != "b.example.com" || c.MatchReplace[0].Pattern != "second" {
		t.Errorf("the new snapshot must hold the new state: %+v", c)
	}
}

func TestSaveConfigConcurrentWritesProduceValidJSON(t *testing.T) {
	setupTestConfigDir(t)
	const writers = 16
	const rounds = 8
	targets := make([]TargetConfig, 400)
	for i := range targets {
		targets[i] = TargetConfig{Domain: "host" + strconv.Itoa(i) + ".example.com", Upstream: UpstreamAuto, TLS: TLSDecrypt}
	}
	for round := 0; round < rounds; round++ {
		var wg sync.WaitGroup
		errsCh := make(chan error, writers)
		for i := 0; i < writers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errsCh <- SaveConfig(Config{BindAddr: "127.0.0.1:" + strconv.Itoa(9000+i), Targets: targets})
			}(i)
		}
		wg.Wait()
		close(errsCh)
		for err := range errsCh {
			if err != nil {
				t.Fatalf("round %d: concurrent SaveConfig failed: %v", round, err)
			}
		}
		data, err := os.ReadFile(ConfigPath())
		if err != nil {
			t.Fatalf("round %d: read config: %v", round, err)
		}
		var got Config
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("round %d: config.json is not valid JSON: %v", round, err)
		}
		if len(got.Targets) != len(targets) {
			t.Fatalf("round %d: config.json lost data: %d targets", round, len(got.Targets))
		}
	}
	entries, err := os.ReadDir(MITMDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != filepath.Base(ConfigPath()) {
			t.Errorf("stray file left next to config.json: %s", e.Name())
		}
	}
}

func configSaveIdle() bool {
	configSaver.mu.Lock()
	defer configSaver.mu.Unlock()
	return !configSaver.busy
}

func TestSaveConfigAsyncLastSnapshotWins(t *testing.T) {
	setupTestConfigDir(t)
	const saves = 200
	for i := 0; i < saves; i++ {
		saveConfigAsync(Config{BindAddr: "127.0.0.1:" + strconv.Itoa(10000+i)})
	}
	deadline := time.Now().Add(10 * time.Second)
	for !configSaveIdle() {
		if time.Now().After(deadline) {
			t.Fatal("queued config saves never finished")
		}
		time.Sleep(5 * time.Millisecond)
	}
	want := "127.0.0.1:" + strconv.Itoa(10000+saves-1)
	if got := LoadConfig().BindAddr; got != want {
		t.Fatalf("the last queued snapshot must be the one on disk: got %q, want %q", got, want)
	}
}
