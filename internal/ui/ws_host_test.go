package ui

import (
	"crypto/tls"
	"image"
	"testing"
	"time"

	"rete/internal/ui/workspace"
)

func TestBuildWSTLSConfig(t *testing.T) {
	cases := []struct {
		name         string
		insecure     bool
		reteCA       bool
		wantInsecure bool
	}{
		{"default", false, false, false},
		{"insecure", true, false, true},
		{"rete ca", false, true, false},
		{"insecure wins over ca", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(800, 600))
			rt := workspace.NewRequestTab("ws")
			s := rt.EnsureWS()
			s.InsecureSkipVerify = tc.insecure
			s.UseReteCA = tc.reteCA

			cfg := rig.ui.buildWSTLSConfig(rt)

			if cfg == nil {
				t.Fatal("buildWSTLSConfig returned nil")
			}
			if cfg.MinVersion != tls.VersionTLS12 {
				t.Errorf("MinVersion = %d, want TLS 1.2", cfg.MinVersion)
			}
			if cfg.InsecureSkipVerify != tc.wantInsecure {
				t.Errorf("InsecureSkipVerify = %v, want %v", cfg.InsecureSkipVerify, tc.wantInsecure)
			}
			if tc.wantInsecure && cfg.RootCAs != nil {
				t.Error("insecure config should short-circuit before installing a root pool")
			}
		})
	}
}

func TestTriggerWSAction_ConnectsWhenIdle(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	rt := workspace.NewRequestTab("ws")
	rt.URLInput.SetText("ws://127.0.0.1:1/never")
	s := rt.EnsureWS()

	if s.State() != workspace.WSStateIdle {
		t.Fatalf("precondition: state = %v, want Idle", s.State())
	}
	ui.triggerWSAction(rt)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := s.State(); st != workspace.WSStateIdle {
			rt.WSDisconnect()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("triggerWSAction never moved the session out of Idle")
}

func TestTriggerWSAction_EmptyURLRecordsError(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	rt := workspace.NewRequestTab("ws")
	s := rt.EnsureWS()

	ui.triggerWSAction(rt)

	if s.State() != workspace.WSStateIdle {
		t.Errorf("state = %v, want Idle after an empty-URL connect", s.State())
	}
}

func TestWireWSHost_InstallsCallbacks(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	rt := workspace.NewRequestTab("ws")

	rig.ui.wireWSHost(rt)

	if rt.WSHost.OnConnect == nil {
		t.Error("wireWSHost left OnConnect nil")
	}
	if rt.WSHost.OnDisconnect == nil {
		t.Error("wireWSHost left OnDisconnect nil")
	}
	rt.WSHost.OnDisconnect(rt)
}
