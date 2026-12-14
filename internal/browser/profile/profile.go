package profile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rete/internal/browser/engine"
	"rete/internal/persist"
	"rete/pkg/debuglog"
	"rete/pkg/forward"
)

type Profile struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Color     string        `json:"color,omitempty"`
	Engine    engine.Kind   `json:"engine"`
	Proxy     forward.Proxy `json:"proxy"`
	Open      bool          `json:"open,omitempty"`
	NoBlocker bool          `json:"no_blocker,omitempty"`
	Plain     bool          `json:"plain,omitempty"`
}

func PlainSupported(kind engine.Kind) bool {
	return kind == engine.Firefox || kind == engine.Chrome || kind == engine.Edge
}

func (p Profile) Unautomated() bool { return p.Plain && PlainSupported(p.Engine) }

func (p Profile) Isolated() bool { return !p.Open }

func (p Profile) Blocker() bool { return !p.NoBlocker }

func DownloadDir(id string) string { return filepath.Join(DirOf(id), "downloads") }

var Colors = []string{
	"#4C9AFF", "#F5A623", "#3FB950", "#E5534B", "#B083F0",
	"#39C5CF", "#F778BA", "#D4A72C", "#8B949E", "#FF8A65",
}

type TabState struct {
	ProfileID string `json:"profile"`
	URL       string `json:"url"`
	Title     string `json:"title,omitempty"`
	Typed     bool   `json:"typed,omitempty"`
}

type State struct {
	Profiles      []Profile  `json:"profiles"`
	Tabs          []TabState `json:"tabs,omitempty"`
	ActiveTab     int        `json:"active_tab"`
	SelectedID    string     `json:"selected_profile,omitempty"`
	NetOpen       bool       `json:"net_open,omitempty"`
	NetRatio      float32    `json:"net_ratio,omitempty"`
	SettingsRatio float32    `json:"settings_ratio,omitempty"`
}

func Dir() string {
	dir := filepath.Join(persist.ConfigDir(), "explorer")
	_ = os.MkdirAll(dir, persist.PrivateDir)
	return dir
}

func statePath() string { return filepath.Join(Dir(), "explorer.json") }

func DirOf(id string) string {
	return filepath.Join(Dir(), "profiles", profileDirName(id))
}

func profileDirName(id string) string {
	if name := strings.TrimRight(persist.SafeFileName(id, "profile"), ". "); name != "" {
		return name
	}
	return "profile"
}

func DataDir(id string, kind engine.Kind) string {
	sub := "chrome"
	switch kind {
	case engine.Firefox:
		sub = "firefox"
	case engine.Edge:
		sub = "edge"
	}
	return filepath.Join(DirOf(id), sub)
}

func JournalPath(id string) string {
	return filepath.Join(DirOf(id), "requests.jsonl")
}

func keepCorruptState(cause error) {
	path := statePath()
	kept := path + ".corrupt"
	_ = os.Remove(kept)
	if err := os.Rename(path, kept); err != nil {
		debuglog.Print(filepath.Base(path), " could not be read (", debuglog.Err(cause), ") and could not be kept aside: ", debuglog.Err(err))
		return
	}
	debuglog.Print(filepath.Base(path), " could not be read (", debuglog.Err(cause), "): it is kept as ", filepath.Base(kept))
}

func LoadState() State {
	var st State
	data, err := os.ReadFile(statePath())
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil {
		keepCorruptState(err)
		return State{}
	}
	seen := make(map[string]bool, len(st.Profiles))
	out := st.Profiles[:0]
	for _, p := range st.Profiles {
		if p.ID == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	st.Profiles = out
	tabs := st.Tabs[:0]
	for _, t := range st.Tabs {
		if seen[t.ProfileID] {
			tabs = append(tabs, t)
		}
	}
	st.Tabs = tabs
	if st.ActiveTab < 0 || st.ActiveTab >= len(st.Tabs) {
		st.ActiveTab = 0
	}
	return st
}

func SaveState(st State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return persist.AtomicWriteFile(statePath(), data)
}

func New(name string, index int) Profile {
	if index < 0 {
		index = 0
	}
	return Profile{
		ID:     persist.NewRandomID(),
		Name:   name,
		Color:  Colors[index%len(Colors)],
		Engine: engine.Default(),
	}
}

func RemoveData(id string) error {
	if id == "" {
		return errors.New("empty profile id")
	}
	return removeAll(DirOf(id))
}

const removeRetryFor = 3 * time.Second

func removeAll(path string) error {
	deadline := time.Now().Add(removeRetryFor)
	for {
		err := os.RemoveAll(path)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func ClearBrowsingData(id string) error {
	if id == "" {
		return errors.New("empty profile id")
	}
	var first error
	for _, k := range engine.All {
		if err := removeAll(DataDir(id, k)); err != nil && first == nil {
			first = err
		}
	}
	return first
}
