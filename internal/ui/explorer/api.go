package explorer

import (
	"errors"
	"strings"

	"rete/pkg/har"
	"rete/pkg/urlbar"
)

var (
	ErrNotLoaded     = errors.New("the browser section has not been opened yet")
	ErrNoProfile     = errors.New("profile not found")
	ErrTabRange      = errors.New("browser tab index out of range")
	ErrNotLive       = errors.New("the tab's page is not open yet")
	ErrUnknownAction = errors.New("action must be back, forward, reload, stop, activate or close")
)

type ProfileInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Engine    string `json:"engine"`
	Plain     bool   `json:"plain,omitempty"`
	Isolated  bool   `json:"isolated"`
	Proxy     string `json:"proxy,omitempty"`
	Running   bool   `json:"running"`
	Tabs      int    `json:"tabs"`
	Recording bool   `json:"recording"`
	Requests  int    `json:"recorded_requests"`
	Selected  bool   `json:"selected"`
}

type TabInfo struct {
	Index      int    `json:"index"`
	ProfileID  string `json:"profile_id"`
	URL        string `json:"url"`
	Title      string `json:"title"`
	Active     bool   `json:"active"`
	Open       bool   `json:"open"`
	Opening    bool   `json:"opening,omitempty"`
	Loading    bool   `json:"loading,omitempty"`
	CanBack    bool   `json:"can_back,omitempty"`
	CanForward bool   `json:"can_forward,omitempty"`
	Error      string `json:"error,omitempty"`
}

func (s *Section) Ensure(host *Host) { s.ensure(host) }

func (s *Section) Loaded() bool { return s.loaded }

func (s *Section) ProfileByRef(ref string) (string, error) {
	if !s.loaded {
		return "", ErrNotLoaded
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		if t := s.activeTab(); t != nil && s.profile(t.ProfileID) != nil {
			return t.ProfileID, nil
		}
		if s.selected() != nil {
			return s.SelectedID, nil
		}
		return "", ErrNoProfile
	}
	for _, p := range s.Profiles {
		if p.Data.ID == ref || strings.EqualFold(p.Data.Name, ref) {
			return p.Data.ID, nil
		}
	}
	return "", ErrNoProfile
}

func (s *Section) ProfileInfos() []ProfileInfo {
	out := make([]ProfileInfo, 0, len(s.Profiles))
	for _, p := range s.Profiles {
		d := p.Data
		info := ProfileInfo{
			ID: d.ID, Name: d.Name, Engine: d.Engine.Label(), Plain: d.Unautomated(), Isolated: d.Isolated(),
			Proxy: d.Proxy.String(), Tabs: s.tabCount(d.ID), Selected: d.ID == s.SelectedID, Recording: true,
		}
		if rt := s.runtimes[d.ID]; rt != nil {
			info.Running = rt.running()
			info.Recording = rt.log.Recording()
			info.Requests = rt.log.Len()
		}
		out = append(out, info)
	}
	return out
}

func (s *Section) TabInfos() []TabInfo {
	out := make([]TabInfo, 0, len(s.Tabs))
	for i, t := range s.Tabs {
		info := TabInfo{
			Index: i, ProfileID: t.ProfileID, URL: t.URL, Title: t.label(), Active: i == s.Active,
			Open: t.page != nil && t.sess != nil, Opening: t.opening, Error: t.errText,
		}
		if info.Open {
			info.Loading, info.CanBack, info.CanForward = t.info.Loading, t.info.CanBack, t.info.CanForward
			if t.info.URL != "" {
				info.URL = t.info.URL
			}
		}
		out = append(out, info)
	}
	return out
}

func (s *Section) Open(profileID, target string, newTab bool) (int, error) {
	if !s.loaded {
		return -1, ErrNotLoaded
	}
	if s.profile(profileID) == nil {
		return -1, ErrNoProfile
	}
	target = strings.TrimSpace(target)
	if !newTab {
		if t := s.activeTab(); t != nil && t.ProfileID == profileID {
			s.navigate(t, target)
			return s.Active, nil
		}
	}
	norm := urlbar.Normalize(target)
	if target == "" {
		norm = ""
	}
	t := s.newTabFor(profileID, norm)
	if t != nil && norm != "" {
		t.typed = true
	}
	for i, x := range s.Tabs {
		if x == t {
			return i, nil
		}
	}
	return -1, ErrTabRange
}

func (s *Section) Navigate(i int, target string) error {
	if !s.loaded {
		return ErrNotLoaded
	}
	if i < 0 || i >= len(s.Tabs) {
		return ErrTabRange
	}
	s.setActive(i)
	s.navigate(s.Tabs[i], target)
	return nil
}

func (s *Section) TabAction(i int, action string) error {
	if !s.loaded {
		return ErrNotLoaded
	}
	if i < 0 || i >= len(s.Tabs) {
		return ErrTabRange
	}
	t := s.Tabs[i]
	sess, page := t.sess, t.page
	live := sess != nil && page != nil
	switch action {
	case "activate":
		s.setActive(i)
	case "close":
		s.closeTab(i)
	case "reload":
		s.reload(t)
	case "back", "forward", "stop":
		if !live {
			return ErrNotLive
		}
		go func() {
			switch action {
			case "back":
				_ = sess.Back(page)
			case "forward":
				_ = sess.Forward(page)
			default:
				_ = sess.StopLoading(page)
			}
		}()
	default:
		return ErrUnknownAction
	}
	return nil
}

func (s *Section) profileLog(profileID string) (*runtime, error) {
	if !s.loaded {
		return nil, ErrNotLoaded
	}
	if s.profile(profileID) == nil {
		return nil, ErrNoProfile
	}
	rt := s.runtime(profileID)
	rt.log.WaitLoaded()
	return rt, nil
}

func (s *Section) Requests(profileID string) (*har.HAR, error) {
	rt, err := s.profileLog(profileID)
	if err != nil {
		return nil, err
	}
	return rt.log.Snapshot(), nil
}

func (s *Section) SetRecording(profileID string, on bool) error {
	rt, err := s.profileLog(profileID)
	if err != nil {
		return err
	}
	rt.log.SetRecording(on)
	s.invalidate()
	return nil
}

func (s *Section) ClearRequests(profileID string) error {
	rt, err := s.profileLog(profileID)
	if err != nil {
		return err
	}
	rt.log.Clear()
	s.invalidate()
	return nil
}

func (s *Section) SetNetOpen(open bool) {
	if s.NetOpen != open {
		s.NetOpen = open
		s.markDirty()
	}
}
