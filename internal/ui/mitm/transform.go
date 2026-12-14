package mitm

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	MRRequest  = "request"
	MRResponse = "response"

	MRFirstLine = "firstline"
	MRHeader    = "header"
	MRBody      = "body"
)

type MatchReplaceRule struct {
	Enabled     bool
	Type        string
	Area        string
	Pattern     string
	IsRegex     bool
	Replacement string
	Comment     string

	re *regexp.Regexp
}

func (r *MatchReplaceRule) compileLocked() {
	r.re = nil
	if !r.IsRegex {
		return
	}
	if re, err := regexp.Compile(r.Pattern); err == nil {
		r.re = re
	}
}

type MatchReplace struct {
	mu    sync.RWMutex
	rules []*MatchReplaceRule
}

func NewMatchReplace() *MatchReplace { return &MatchReplace{} }

func (m *MatchReplace) Snapshot() []MatchReplaceRule {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]MatchReplaceRule, len(m.rules))
	for i, r := range m.rules {
		out[i] = *r
	}
	return out
}

func (m *MatchReplace) Add(r MatchReplaceRule) {
	m.mu.Lock()
	nr := r
	nr.compileLocked()
	m.rules = append(m.rules, &nr)
	m.mu.Unlock()
}

func (m *MatchReplace) Remove(i int) {
	m.mu.Lock()
	if i >= 0 && i < len(m.rules) {
		m.rules = append(m.rules[:i], m.rules[i+1:]...)
	}
	m.mu.Unlock()
}

func (m *MatchReplace) Update(i int, edit func(*MatchReplaceRule)) {
	m.mu.Lock()
	if i >= 0 && i < len(m.rules) {
		edit(m.rules[i])
		m.rules[i].compileLocked()
	}
	m.mu.Unlock()
}

func (m *MatchReplace) Move(i, delta int) {
	m.mu.Lock()
	j := i + delta
	if i >= 0 && i < len(m.rules) && j >= 0 && j < len(m.rules) {
		m.rules[i], m.rules[j] = m.rules[j], m.rules[i]
	}
	m.mu.Unlock()
}

func (r *MatchReplaceRule) applyString(s string) string {
	if r.IsRegex {
		if r.re == nil {
			return s
		}
		return r.re.ReplaceAllString(s, r.Replacement)
	}
	if r.Pattern == "" {
		return s
	}
	return strings.ReplaceAll(s, r.Pattern, r.Replacement)
}

func (m *MatchReplace) ApplyHeaders(typ string, headers [][2]string) [][2]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := headers
	for _, r := range m.rules {
		if !r.Enabled || r.Type != typ || r.Area != MRHeader || r.Pattern == "" {
			continue
		}
		next := make([][2]string, 0, len(out)+1)
		matched := false
		for _, h := range out {
			if !strings.EqualFold(h[0], r.Pattern) {
				next = append(next, h)
				continue
			}
			if matched || r.Replacement == "" {
				matched = true
				continue
			}
			matched = true
			next = append(next, [2]string{h[0], r.Replacement})
		}
		if !matched && r.Replacement != "" {
			next = append(next, [2]string{r.Pattern, r.Replacement})
		}
		out = next
	}
	return out
}

func (m *MatchReplace) ApplyBody(typ string, body []byte) []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	changed := false
	s := string(body)
	for _, r := range m.rules {
		if !r.Enabled || r.Type != typ || r.Area != MRBody {
			continue
		}
		ns := r.applyString(s)
		if ns != s {
			s = ns
			changed = true
		}
	}
	if !changed {
		return body
	}
	return []byte(s)
}

func (m *MatchReplace) ApplyFirstLine(typ, line string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.rules {
		if !r.Enabled || r.Type != typ || r.Area != MRFirstLine {
			continue
		}
		line = r.applyString(line)
	}
	return line
}

func (m *MatchReplace) enabledFor(typ, area string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.rules {
		if r.Enabled && r.Type == typ && r.Area == area {
			return true
		}
	}
	return false
}

const (
	ScopeInclude = "include"
	ScopeExclude = "exclude"
)

type ScopeRule struct {
	Enabled bool
	Kind    string
	Field   string
	Pattern string
	IsRegex bool

	re *regexp.Regexp
}

func (r *ScopeRule) compileLocked() {
	r.re = nil
	if !r.IsRegex {
		return
	}
	if re, err := regexp.Compile(r.Pattern); err == nil {
		r.re = re
	}
}

func (r *ScopeRule) match(f *Flow) bool {
	var v string
	switch r.Field {
	case "host":
		v = f.Host
	case "protocol":
		v = f.Scheme
	case "port":
		v = f.Port
	case "path":
		v = f.Path
	default:
		v = f.Host
	}
	if r.IsRegex {
		if r.re == nil {
			return false
		}
		return r.re.MatchString(v)
	}
	return strings.Contains(strings.ToLower(v), strings.ToLower(r.Pattern))
}

type Scope struct {
	mu    sync.RWMutex
	rules []*ScopeRule
}

func NewScope() *Scope { return &Scope{} }

func (s *Scope) Snapshot() []ScopeRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ScopeRule, len(s.rules))
	for i, r := range s.rules {
		out[i] = *r
	}
	return out
}

func (s *Scope) Add(r ScopeRule) {
	s.mu.Lock()
	nr := r
	nr.compileLocked()
	s.rules = append(s.rules, &nr)
	s.mu.Unlock()
}

func (s *Scope) Remove(i int) {
	s.mu.Lock()
	if i >= 0 && i < len(s.rules) {
		s.rules = append(s.rules[:i], s.rules[i+1:]...)
	}
	s.mu.Unlock()
}

func (s *Scope) Update(i int, edit func(*ScopeRule)) {
	s.mu.Lock()
	if i >= 0 && i < len(s.rules) {
		edit(s.rules[i])
		s.rules[i].compileLocked()
	}
	s.mu.Unlock()
}

func (s *Scope) InScope(f *Flow) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	hasInclude := false
	included := false
	for _, r := range s.rules {
		if !r.Enabled {
			continue
		}
		switch r.Kind {
		case ScopeInclude:
			hasInclude = true
			if r.match(f) {
				included = true
			}
		case ScopeExclude:
			if r.match(f) {
				return false
			}
		}
	}
	if hasInclude {
		return included
	}
	return true
}

func (s *Scope) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.rules)
}

const (
	CondHost     = "host"
	CondIP       = "ip"
	CondMethod   = "method"
	CondURL      = "url"
	CondFileType = "filetype"
	CondMIME     = "mime"
	CondStatus   = "status"
	CondParam    = "param"
	CondHeader   = "header"
	CondScope    = "scope"
)

type InterceptCond struct {
	Enabled bool
	Or      bool
	Not     bool
	Field   string
	Value   string
}

type InterceptRuleSet struct {
	Enabled bool
	rules   []*InterceptCond
}

type InterceptRules struct {
	mu   sync.RWMutex
	req  InterceptRuleSet
	resp InterceptRuleSet
}

func NewInterceptRules() *InterceptRules {
	return &InterceptRules{
		req:  InterceptRuleSet{Enabled: true},
		resp: InterceptRuleSet{Enabled: true},
	}
}

func (ir *InterceptRules) set(kind string) *InterceptRuleSet {
	if kind == HeldResponse {
		return &ir.resp
	}
	return &ir.req
}

func (ir *InterceptRules) Snapshot(kind string) (bool, []InterceptCond) {
	ir.mu.RLock()
	defer ir.mu.RUnlock()
	s := ir.set(kind)
	out := make([]InterceptCond, len(s.rules))
	for i, r := range s.rules {
		out[i] = *r
	}
	return s.Enabled, out
}

func (ir *InterceptRules) SetEnabled(kind string, on bool) {
	ir.mu.Lock()
	ir.set(kind).Enabled = on
	ir.mu.Unlock()
}

func (ir *InterceptRules) Add(kind string, c InterceptCond) {
	ir.mu.Lock()
	nc := c
	s := ir.set(kind)
	s.rules = append(s.rules, &nc)
	ir.mu.Unlock()
}

func (ir *InterceptRules) Remove(kind string, i int) {
	ir.mu.Lock()
	s := ir.set(kind)
	if i >= 0 && i < len(s.rules) {
		s.rules = append(s.rules[:i], s.rules[i+1:]...)
	}
	ir.mu.Unlock()
}

func (ir *InterceptRules) Update(kind string, i int, edit func(*InterceptCond)) {
	ir.mu.Lock()
	s := ir.set(kind)
	if i >= 0 && i < len(s.rules) {
		edit(s.rules[i])
	}
	ir.mu.Unlock()
}

type condSubject struct {
	host        string
	clientAddr  string
	method      string
	url         string
	path        string
	reqHeaders  [][2]string
	respHeaders [][2]string
	statusCode  int
}

func flowSubject(f *Flow) condSubject {
	return condSubject{
		host:        f.Host,
		clientAddr:  f.ClientAddr,
		method:      f.Method,
		url:         f.URL,
		path:        f.Path,
		reqHeaders:  f.ReqHeaders,
		respHeaders: f.RespHeaders,
		statusCode:  f.StatusCode,
	}
}

func statusCodeOf(status string, fallback int) int {
	first, _, _ := strings.Cut(strings.TrimSpace(status), " ")
	if n, err := strconv.Atoi(first); err == nil && n >= 100 && n <= 999 {
		return n
	}
	return fallback
}

func (ir *InterceptRules) ShouldIntercept(kind string, f *Flow, inScope bool) bool {
	return ir.shouldIntercept(kind, flowSubject(f), inScope)
}

func (ir *InterceptRules) ShouldInterceptResponse(f *Flow, status string, headers [][2]string, inScope bool) bool {
	sub := flowSubject(f)
	sub.statusCode = statusCodeOf(status, sub.statusCode)
	sub.respHeaders = headers
	return ir.shouldIntercept(HeldResponse, sub, inScope)
}

func (ir *InterceptRules) shouldIntercept(kind string, sub condSubject, inScope bool) bool {
	ir.mu.RLock()
	defer ir.mu.RUnlock()
	s := ir.set(kind)
	if !s.Enabled || len(s.rules) == 0 {
		return true
	}
	result := false
	first := true
	for _, r := range s.rules {
		if !r.Enabled {
			continue
		}
		m := condMatch(r, sub, inScope) != r.Not
		if first {
			result = m
			first = false
			continue
		}
		if r.Or {
			result = result || m
		} else {
			result = result && m
		}
	}
	if first {
		return true
	}
	return result
}

func condMatch(c *InterceptCond, f condSubject, inScope bool) bool {
	val := strings.ToLower(c.Value)
	switch c.Field {
	case CondHost:
		return strings.Contains(strings.ToLower(f.host), val)
	case CondIP:
		return strings.Contains(strings.ToLower(f.clientAddr), val)
	case CondMethod:
		return strings.EqualFold(f.method, c.Value)
	case CondURL:
		return strings.Contains(strings.ToLower(f.url+f.path), val)
	case CondFileType:
		return strings.HasSuffix(strings.ToLower(pathOnly(f.path)), "."+strings.TrimPrefix(val, "."))
	case CondMIME:
		return strings.Contains(strings.ToLower(headerVal(f.respHeaders, "Content-Type")), val)
	case CondStatus:
		if n, err := strconv.Atoi(c.Value); err == nil {
			return f.statusCode == n
		}
		return false
	case CondParam:
		return strings.Contains(strings.ToLower(f.path), val+"=") || strings.Contains(strings.ToLower(f.path), "?"+val) || strings.Contains(strings.ToLower(f.path), "&"+val)
	case CondHeader:
		return headerVal(f.reqHeaders, c.Value) != "" || headerVal(f.respHeaders, c.Value) != ""
	case CondScope:
		return inScope
	}
	return false
}

func pathOnly(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		return p[:i]
	}
	return p
}

func headerVal(headers [][2]string, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h[0], name) {
			return h[1]
		}
	}
	return ""
}
