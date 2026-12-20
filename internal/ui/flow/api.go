package flow

import (
	"errors"
	"strings"
	"time"

	"rete/internal/persist"
)

type (
	ScenarioData = scenarioDTO
	NodeData     = nodeDTO
	EdgeData     = edgeDTO
)

var ErrScenarioRunning = errors.New("flow: the scenario is running")

var kindNames = map[NodeKind]string{
	KindStart:      "start",
	KindRequest:    "http",
	KindCondition:  "condition",
	KindLoop:       "loop",
	KindDelay:      "delay",
	KindSetVar:     "set_var",
	KindNote:       "note",
	KindWSRequest:  "websocket",
	KindGQLRequest: "graphql",
	KindWSSend:     "ws_send",
}

var condNames = map[CondKind]string{
	CondAlways:      "always",
	CondStatus:      "status",
	CondHasResponse: "has_response",
	CondNoResponse:  "no_response",
	CondBodyField:   "body_field",
	CondArrayCount:  "array_count",
	CondBodyValue:   "body_value",
}

func KindNames() []string {
	out := make([]string, 0, len(kindNames))
	for k := KindStart; k <= KindWSSend; k++ {
		out = append(out, kindNames[k])
	}
	return out
}

func (k NodeKind) Key() string {
	if n, ok := kindNames[k]; ok {
		return n
	}
	return ""
}

func KindByKey(name string) (NodeKind, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for k, n := range kindNames {
		if n == name {
			return k, true
		}
	}
	return 0, false
}

func CondNames() []string {
	out := make([]string, 0, len(CondKinds))
	for _, c := range CondKinds {
		out = append(out, condNames[c])
	}
	return out
}

func (c CondKind) Key() string {
	if n, ok := condNames[c]; ok {
		return n
	}
	return "always"
}

func CondByKey(name string) (CondKind, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for c, n := range condNames {
		if n == name {
			return c, true
		}
	}
	return 0, false
}

func NewNodeData(kind NodeKind, x, y float32) NodeData {
	return nodeToDTO(NewNode(kind, x, y))
}

func NewEdgeData(from, to string) EdgeData {
	return edgeToDTO(NewEdge(from, to))
}

func NewScenarioData(name string) ScenarioData {
	s := NewScenario()
	s.NameEd.SetText(strings.TrimSpace(name))
	return s.toDTO()
}

func NormalizeScenario(dto ScenarioData) ScenarioData {
	view := dto.View
	out := scenarioFromDTO(dto).toDTO()
	if view != nil {
		v := *view
		out.View = &v
	}
	return out
}

func (ed *Editor) SyncDisk() { ed.syncDisk() }

func OpenScenarioID() string {
	if ed := openEditor; ed != nil && ed.Scenario != nil {
		return ed.Scenario.ID
	}
	return ""
}

func ReadScenarioData(id string) (ScenarioData, error) {
	if ed := openEditor; ed != nil && ed.Scenario != nil && ed.Scenario.ID == id {
		return ed.Scenario.toDTO(), nil
	}
	if persist.IsSeparatorID(id) {
		return ScenarioData{}, errors.New("flow: a separator has no content")
	}
	return readScenarioDTO(id)
}

func WriteScenarioData(dto ScenarioData) (ScenarioData, error) {
	if strings.TrimSpace(dto.ID) == "" {
		dto.ID = persist.NewRandomID()
	}
	if persist.IsSeparatorID(dto.ID) {
		return ScenarioData{}, errors.New("flow: a separator has no content")
	}
	if ed := openEditor; ed != nil && ed.Scenario != nil && ed.Scenario.ID == dto.ID {
		if err := ed.ReplaceScenario(dto); err != nil {
			return ScenarioData{}, err
		}
		return ed.Scenario.toDTO(), nil
	}
	exists, _ := scenarioFileState(dto.ID)
	if dto.View == nil && exists {
		if old, err := readScenarioDTO(dto.ID); err == nil && old.View != nil {
			v := *old.View
			dto.View = &v
		}
	}
	norm := NormalizeScenario(dto)
	if err := writeScenarioDTO(norm); err != nil {
		return ScenarioData{}, err
	}
	return norm, nil
}

func (ed *Editor) ReplaceScenario(dto ScenarioData) error {
	if ed.Scenario == nil || ed.Scenario.ID != dto.ID {
		return errors.New("flow: the scenario is not open")
	}
	if ed.Runner.Running() {
		return ErrScenarioRunning
	}
	if dto.View == nil && ed.Scenario.View != nil {
		v := *ed.Scenario.View
		dto.View = &v
	}
	ed.pushHistory()
	ed.dropGesture()
	ed.Scenario = scenarioFromDTO(dto)
	ed.pruneSelection()
	ed.touch()
	if err := ed.Scenario.Save(); err != nil {
		ed.retrySave = true
		return err
	}
	ed.markSaved(ed.encode())
	return nil
}

func (ed *Editor) StartRun(host *Host) bool {
	if ed.Runner.Running() {
		return false
	}
	before := ed.Runner.LatestRun()
	ed.ToggleRun(host)
	return ed.Runner.Running() || ed.Runner.LatestRun() != before
}

func (ed *Editor) StartRunUnattended(host *Host) bool {
	r := ed.Runner
	r.mu.Lock()
	r.skipStep = true
	r.mu.Unlock()
	started := ed.StartRun(host)
	r.mu.Lock()
	r.skipStep = false
	r.mu.Unlock()
	return started
}

func (ed *Editor) Note() string { return ed.note }

func (r *Runner) RecordState(rec *RunRecord) (done, failed, stopped bool, dur time.Duration) {
	if rec == nil {
		return false, false, false, 0
	}
	st := r.runState(rec)
	return st.done, st.failed, st.stopped, st.dur
}
