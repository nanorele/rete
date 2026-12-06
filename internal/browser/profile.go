package browser

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rete/internal/persist"
)

const (
	ProxyHTTP   = "http"
	ProxyHTTPS  = "https"
	ProxySOCKS5 = "socks5"
)

// ProxySchemes lists the upstream proxy kinds a profile can use.
var ProxySchemes = []string{ProxyHTTP, ProxyHTTPS, ProxySOCKS5}

// Proxy is the upstream proxy of one session profile. A disabled or empty
// proxy means the profile connects directly.
type Proxy struct {
	Enabled bool   `json:"enabled,omitempty"`
	Scheme  string `json:"scheme,omitempty"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	Pass    string `json:"pass,omitempty"`
}

// Active reports whether traffic should go through the proxy.
func (p Proxy) Active() bool {
	return p.Enabled && strings.TrimSpace(p.Host) != "" && p.Port > 0 && p.Port < 65536
}

func (p Proxy) scheme() string {
	switch strings.ToLower(strings.TrimSpace(p.Scheme)) {
	case ProxyHTTPS:
		return ProxyHTTPS
	case ProxySOCKS5, "socks", "socks5h":
		return ProxySOCKS5
	}
	return ProxyHTTP
}

// Normalized returns the proxy with its scheme spelled out and its host
// trimmed, so two descriptions of the same proxy compare equal.
func (p Proxy) Normalized() Proxy {
	p.Scheme = p.scheme()
	p.Host = strings.TrimSpace(p.Host)
	return p
}

// Addr is the host:port the proxy listens on.
func (p Proxy) Addr() string {
	return net.JoinHostPort(strings.TrimSpace(p.Host), strconv.Itoa(p.Port))
}

// String renders the proxy without its credentials, for status lines.
func (p Proxy) String() string {
	if !p.Active() {
		return "direct"
	}
	return p.scheme() + "://" + p.Addr()
}

// ParseProxyURL fills a proxy from "scheme://user:pass@host:port" or the
// shorthand forms "host:port" and "host:port:user:pass".
func ParseProxyURL(raw string) (Proxy, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Proxy{}, errors.New("empty proxy address")
	}
	if !strings.Contains(raw, "://") {
		if parts := strings.Split(raw, ":"); len(parts) == 4 && !strings.Contains(raw, "@") {
			raw = url.UserPassword(parts[2], parts[3]).String() + "@" + parts[0] + ":" + parts[1]
		}
		raw = ProxyHTTP + "://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Proxy{}, err
	}
	p := Proxy{Enabled: true, Scheme: u.Scheme, Host: u.Hostname()}
	p.Scheme = p.scheme()
	if p.Host == "" {
		return Proxy{}, errors.New("proxy address has no host")
	}
	port := u.Port()
	if port == "" {
		return Proxy{}, errors.New("proxy address has no port")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n <= 0 || n > 65535 {
		return Proxy{}, errors.New("proxy port is out of range")
	}
	p.Port = n
	if u.User != nil {
		p.User = u.User.Username()
		p.Pass, _ = u.User.Password()
	}
	return p, nil
}

// Profile is one browsing identity: its own engine, data directory, proxy and
// request journal.
type Profile struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Color  string     `json:"color,omitempty"`
	Engine EngineKind `json:"engine"`
	Proxy  Proxy      `json:"proxy"`
	// Open lifts the isolation of the profile from the computer it runs on;
	// see Isolated. A profile is isolated unless told otherwise.
	Open bool `json:"open,omitempty"`
	// NoBlocker leaves the content blocker out of the profile.
	NoBlocker bool `json:"no_blocker,omitempty"`
}

// Isolated reports whether pages of the profile are kept away from the
// computer: its devices, its files and the network it is on. Sites cannot
// ask for the camera, the microphone, the location, USB and the like, cannot
// reach addresses of the local network or of the computer itself unless the
// person went there, cannot start other applications, and downloads land in a
// folder of the profile.
func (p Profile) Isolated() bool { return !p.Open }

// Blocker reports whether the profile comes with a content blocker.
func (p Profile) Blocker() bool { return !p.NoBlocker }

// DownloadDir is where an isolated profile keeps what it downloads.
func DownloadDir(id string) string { return filepath.Join(ProfileDir(id), "downloads") }

// ProfileColors is the palette new profiles cycle through.
var ProfileColors = []string{
	"#4C9AFF", "#F5A623", "#3FB950", "#E5534B", "#B083F0",
	"#39C5CF", "#F778BA", "#D4A72C", "#8B949E", "#FF8A65",
}

// TabState is one persisted Explorer tab.
type TabState struct {
	ProfileID string `json:"profile"`
	URL       string `json:"url"`
	Title     string `json:"title,omitempty"`
	Typed     bool   `json:"typed,omitempty"`
}

// State is everything the Explorer section keeps between runs.
type State struct {
	Profiles      []Profile  `json:"profiles"`
	Tabs          []TabState `json:"tabs,omitempty"`
	ActiveTab     int        `json:"active_tab"`
	SelectedID    string     `json:"selected_profile,omitempty"`
	NetOpen       bool       `json:"net_open,omitempty"`
	NetRatio      float32    `json:"net_ratio,omitempty"`
	SettingsRatio float32    `json:"settings_ratio,omitempty"`
}

// Dir is the root of the Explorer data inside the app config directory.
func Dir() string {
	dir := filepath.Join(persist.ConfigDir(), "explorer")
	_ = os.MkdirAll(dir, privateDir)
	return dir
}

func statePath() string { return filepath.Join(Dir(), "explorer.json") }

// ProfileDir is the directory holding everything that belongs to a profile.
func ProfileDir(id string) string {
	return filepath.Join(Dir(), "profiles", profileDirName(id))
}

func profileDirName(id string) string {
	if name := strings.TrimRight(persist.SafeFileName(id, "profile"), ". "); name != "" {
		return name
	}
	return "profile"
}

// DataDir is the browser data directory of a profile and engine. Engines
// cannot share one directory, so each gets its own.
func DataDir(id string, kind EngineKind) string {
	sub := "chrome"
	switch kind {
	case EngineFirefox:
		sub = "firefox"
	case EngineEdge:
		sub = "edge"
	}
	return filepath.Join(ProfileDir(id), sub)
}

// JournalPath is the file a profile's request journal is kept in.
func JournalPath(id string) string {
	return filepath.Join(ProfileDir(id), "requests.jsonl")
}

func keepCorruptState(cause error) {
	path := statePath()
	kept := path + ".corrupt"
	_ = os.Remove(kept)
	if err := os.Rename(path, kept); err != nil {
		Logf("%s could not be read (%v) and could not be kept aside: %v", filepath.Base(path), cause, err)
		return
	}
	Logf("%s could not be read (%v): it is kept as %s", filepath.Base(path), cause, filepath.Base(kept))
}

// LoadState reads the persisted Explorer state. A missing or broken file
// yields an empty state.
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

// SaveState writes the Explorer state atomically.
func SaveState(st State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return persist.AtomicWriteFile(statePath(), data)
}

// NewProfile builds a profile with a fresh ID, the default engine and the
// next palette color.
func NewProfile(name string, index int) Profile {
	if index < 0 {
		index = 0
	}
	return Profile{
		ID:     persist.NewRandomID(),
		Name:   name,
		Color:  ProfileColors[index%len(ProfileColors)],
		Engine: DefaultEngine(),
	}
}

// RemoveProfileData deletes everything a profile stored on disk.
func RemoveProfileData(id string) error {
	if id == "" {
		return errors.New("empty profile id")
	}
	return removeAll(ProfileDir(id))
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

// ClearBrowsingData deletes the browser data directories of a profile and
// keeps its request journal.
func ClearBrowsingData(id string) error {
	if id == "" {
		return errors.New("empty profile id")
	}
	var first error
	for _, k := range AllEngines {
		if err := removeAll(DataDir(id, k)); err != nil && first == nil {
			first = err
		}
	}
	return first
}
