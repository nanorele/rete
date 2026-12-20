package mitm

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

var (
	ErrNeedsAdmin   = errors.New("starting the proxy needs administrator rights; start it from the app once (it asks for elevation)")
	ErrNoCA         = errors.New("HTTPS decryption needs a root certificate; generate the CA in the MITM section first")
	ErrBadHighlight = errors.New("unknown highlight colour")
)

var IsAdminHook = func() bool { return isAdminFn() }

func HighlightKeys() []string { return slices.Clone(annotateColorKeys()) }

func FlowCurl(f *Flow) string { return asCurl(f) }

func FilterFlows(flows []*Flow, query string, hideNoise bool) []*Flow {
	return matchFlows(flows, strings.ToLower(strings.TrimSpace(query)), hideNoise, nil)
}

func ConditionFields() []string { return slices.Clone(condFields) }

func ScopeFields() []string { return slices.Clone(scopeFields) }

func (s *UIState) SaveNow() error {
	s.dirty = false
	s.savePending = false
	return SaveConfig(s.SnapshotConfig())
}

func (s *UIState) StartProxy(addr string) error {
	s.Ensure()
	if s.Proxy.Running() {
		return nil
	}
	if !IsAdminHook() {
		return ErrNeedsAdmin
	}
	addr = strings.TrimSpace(addr)
	given := addr != ""
	if !given {
		addr = strings.TrimSpace(s.BindAddr.Text())
	}
	if err := s.Proxy.Start(addr); err != nil {
		s.StatusBanner = "Start failed: " + err.Error()
		return err
	}
	if given {
		s.BindAddr.SetText(addr)
	}
	s.StatusBanner = "Proxy listening on " + s.Proxy.Addr()
	return s.SaveNow()
}

func (s *UIState) StopProxy() {
	s.Ensure()
	if s.Proxy.Running() {
		s.Proxy.Stop()
		s.StatusBanner = "Proxy stopped"
	}
}

func (s *UIState) SetDecrypt(on bool) error {
	s.Ensure()
	if on && s.Proxy.CA() == nil {
		return ErrNoCA
	}
	s.DecryptHint = ""
	s.Proxy.SetIntercept(on)
	s.DecryptSwitch.Value = on
	return s.SaveNow()
}

func (s *UIState) SetManualIntercept(on, responses *bool) error {
	s.Ensure()
	if on != nil {
		s.Proxy.Manual.SetOn(*on)
		s.InterceptSwitch.Value = *on
		if *on {
			s.View = ViewIntercept
		}
	}
	if responses != nil {
		s.Proxy.Manual.SetInterceptResponses(*responses)
		s.InterceptRespSw.Value = *responses
	}
	return s.SaveNow()
}

func (s *UIState) ClearHistory() {
	s.Ensure()
	s.clearAll()
}

func (s *UIState) SelectFlow(id uint64) bool {
	s.Ensure()
	if s.Store.FindByID(id) == nil {
		return false
	}
	s.Selected = id
	s.View = ViewHistory
	return true
}

func (s *UIState) SetView(view string) bool {
	switch view {
	case ViewHistory, ViewIntercept, ViewWebSockets:
		s.View = view
		return true
	}
	return false
}

func ValidHighlight(key string) error {
	if slices.Contains(annotateColorKeys(), key) {
		return nil
	}
	return ErrBadHighlight
}

func NormalizeDomain(d string) string { return normalizeDomain(d) }

func (s *UIState) SyncTargetRow(domain string) {
	row := s.TargetRows[domain]
	if row == nil {
		return
	}
	for _, t := range s.Proxy.Targets.Snapshot() {
		if t.Domain != domain {
			continue
		}
		row.AddrInput.SetText(t.UpstreamAddr)
		delay := ""
		if t.Delay > 0 {
			delay = strconv.FormatInt(t.Delay.Milliseconds(), 10)
		}
		row.DelayInput.SetText(delay)
	}
}

func HeldEditable(raw []byte) (text string, keptBody int, note string) {
	text, tail, note := heldEditable(raw)
	return text, len(tail), note
}

func HeldEdited(raw []byte, text string) []byte {
	loaded, tail, _ := heldEditable(raw)
	return heldEdited(text, loaded, tail)
}
