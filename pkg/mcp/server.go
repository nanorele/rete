package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	LatestProtocolVersion = "2025-06-18"
	EndpointPath          = "/mcp"
	SessionHeader         = "Mcp-Session-Id"
	maxBodyBytes          = 64 << 20
)

var SupportedProtocolVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

type Handler func(ctx context.Context, args json.RawMessage) (any, error)

type Tool struct {
	Name        string
	Title       string
	Description string
	InputSchema json.RawMessage
	ReadOnly    bool
	Destructive bool
	Handler     Handler
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string { return e.Message }

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type TextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type CallResult struct {
	Content []TextContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type Server struct {
	name         string
	version      string
	instructions string

	mu    sync.RWMutex
	tools []Tool
	index map[string]int

	lnMu    sync.Mutex
	ln      net.Listener
	srv     *http.Server
	done    chan struct{}
	session string
}

func NewServer(name, version string) *Server {
	return &Server{name: name, version: version, index: map[string]int{}}
}

func (s *Server) SetInstructions(text string) {
	s.mu.Lock()
	s.instructions = text
	s.mu.Unlock()
}

func (s *Server) AddTool(t Tool) {
	if t.Name == "" || t.Handler == nil {
		return
	}
	if len(t.InputSchema) == 0 {
		t.InputSchema = json.RawMessage(`{"type":"object","properties":{}}`)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.index[t.Name]; ok {
		s.tools[i] = t
		return
	}
	s.index[t.Name] = len(s.tools)
	s.tools = append(s.tools, t)
}

func (s *Server) Tools() []Tool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Tool, len(s.tools))
	copy(out, s.tools)
	return out
}

func (s *Server) tool(name string) (Tool, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i, ok := s.index[name]
	if !ok {
		return Tool{}, false
	}
	return s.tools[i], true
}

func negotiateVersion(requested string) string {
	for _, v := range SupportedProtocolVersions {
		if v == requested {
			return v
		}
	}
	return LatestProtocolVersion
}

func (s *Server) initializeResult(params json.RawMessage) map[string]any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)
	s.mu.RLock()
	instr := s.instructions
	s.mu.RUnlock()
	res := map[string]any{
		"protocolVersion": negotiateVersion(p.ProtocolVersion),
		"capabilities": map[string]any{
			"tools": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{"name": s.name, "version": s.version},
	}
	if instr != "" {
		res["instructions"] = instr
	}
	return res
}

func toolDescriptor(t Tool) map[string]any {
	d := map[string]any{
		"name":        t.Name,
		"description": t.Description,
		"inputSchema": t.InputSchema,
	}
	if t.Title != "" {
		d["title"] = t.Title
	}
	ann := map[string]any{}
	if t.ReadOnly {
		ann["readOnlyHint"] = true
	}
	if t.Destructive {
		ann["destructiveHint"] = true
	}
	if len(ann) > 0 {
		d["annotations"] = ann
	}
	return d
}

func (s *Server) listTools() map[string]any {
	tools := s.Tools()
	list := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		list = append(list, toolDescriptor(t))
	}
	return map[string]any{"tools": list}
}

func Bind(args json.RawMessage, v any) error {
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage(`{}`)
	}
	if err := json.Unmarshal(args, v); err != nil {
		return errors.New("invalid arguments: " + err.Error())
	}
	return nil
}

func ObjectSchema(props map[string]any, required ...string) json.RawMessage {
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	data, _ := json.Marshal(s)
	return data
}

func TextResult(text string, isError bool) CallResult {
	return CallResult{Content: []TextContent{{Type: "text", Text: text}}, IsError: isError}
}

func encodeValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "ok"
	case string:
		return x
	case []byte:
		return string(x)
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(data)
}

func (s *Server) callTool(ctx context.Context, params json.RawMessage) (any, *Error) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
		return nil, &Error{Code: CodeInvalidParams, Message: "tools/call needs a tool name"}
	}
	t, ok := s.tool(p.Name)
	if !ok {
		return nil, &Error{Code: CodeInvalidParams, Message: "unknown tool: " + p.Name}
	}
	args := p.Arguments
	if len(bytes.TrimSpace(args)) == 0 || string(bytes.TrimSpace(args)) == "null" {
		args = json.RawMessage(`{}`)
	}
	out, err := runHandler(ctx, t.Handler, args)
	if err != nil {
		return TextResult(err.Error(), true), nil
	}
	if cr, ok := out.(CallResult); ok {
		return cr, nil
	}
	return TextResult(encodeValue(out), false), nil
}

func runHandler(ctx context.Context, h Handler, args json.RawMessage) (out any, err error) {
	defer func() {
		if r := recover(); r != nil {
			out = nil
			err = errors.New("tool panicked")
		}
	}()
	return h(ctx, args)
}

func (s *Server) dispatch(ctx context.Context, req request) (any, *Error) {
	switch req.Method {
	case "initialize":
		return s.initializeResult(req.Params), nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return s.listTools(), nil
	case "tools/call":
		return s.callTool(ctx, req.Params)
	case "resources/list":
		return map[string]any{"resources": []any{}}, nil
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{}}, nil
	case "prompts/list":
		return map[string]any{"prompts": []any{}}, nil
	}
	return nil, &Error{Code: CodeMethodNotFound, Message: "method not found: " + req.Method}
}

func isNotification(req request) bool {
	return len(req.ID) == 0 || string(req.ID) == "null"
}

func (s *Server) handleOne(ctx context.Context, raw json.RawMessage) (*response, bool) {
	var req request
	if err := json.Unmarshal(raw, &req); err != nil {
		return &response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &Error{Code: CodeParseError, Message: "parse error"}}, true
	}
	if req.Method == "" {
		if isNotification(req) {
			return nil, false
		}
		return &response{JSONRPC: "2.0", ID: req.ID, Error: &Error{Code: CodeInvalidRequest, Message: "missing method"}}, true
	}
	if isNotification(req) {
		return nil, false
	}
	res, rerr := s.dispatch(ctx, req)
	if rerr != nil {
		return &response{JSONRPC: "2.0", ID: req.ID, Error: rerr}, true
	}
	if res == nil {
		res = map[string]any{}
	}
	return &response{JSONRPC: "2.0", ID: req.ID, Result: res}, true
}

func (s *Server) Handle(ctx context.Context, body []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		data, _ := json.Marshal(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &Error{Code: CodeParseError, Message: "empty body"}})
		return data, true
	}
	if trimmed[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			data, _ := json.Marshal(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &Error{Code: CodeParseError, Message: "parse error"}})
			return data, true
		}
		var out []*response
		for _, raw := range batch {
			if r, ok := s.handleOne(ctx, raw); ok {
				out = append(out, r)
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		data, _ := json.Marshal(out)
		return data, true
	}
	r, ok := s.handleOne(ctx, trimmed)
	if !ok {
		return nil, false
	}
	data, err := json.Marshal(r)
	if err != nil {
		data, _ = json.Marshal(response{JSONRPC: "2.0", ID: r.ID, Error: &Error{Code: CodeInternalError, Message: err.Error()}})
	}
	return data, true
}

func loopbackHost(host string) bool {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	h = strings.Trim(h, "[]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func originAllowed(origin string) bool {
	if origin == "" || origin == "null" {
		return origin == ""
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return loopbackHost(u.Host)
}

func (s *Server) ensureSession() string {
	s.lnMu.Lock()
	defer s.lnMu.Unlock()
	if s.session == "" {
		var b [16]byte
		_, _ = rand.Read(b[:])
		s.session = hex.EncodeToString(b[:])
	}
	return s.session
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !loopbackHost(r.Host) || !originAllowed(r.Header.Get("Origin")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.URL.Path != EndpointPath && r.URL.Path != EndpointPath+"/" {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodPost:
	case http.MethodDelete:
		w.WriteHeader(http.StatusOK)
		return
	case http.MethodGet:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "streaming not supported", http.StatusMethodNotAllowed)
		return
	default:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	if len(body) > maxBodyBytes {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	if bytes.Contains(body, []byte(`"initialize"`)) {
		w.Header().Set(SessionHeader, s.ensureSession())
	}
	out, has := s.Handle(r.Context(), body)
	if !has {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

func (s *Server) Start(addr string) error {
	s.lnMu.Lock()
	defer s.lnMu.Unlock()
	if s.ln != nil {
		return nil
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if !loopbackHost(host) {
		return errors.New("mcp: only loopback addresses are allowed")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan struct{})
	s.ln, s.srv, s.done = ln, srv, done
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()
	return nil
}

func (s *Server) Stop() error {
	s.lnMu.Lock()
	srv, done := s.srv, s.done
	s.ln, s.srv, s.done = nil, nil, nil
	s.session = ""
	s.lnMu.Unlock()
	if srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := srv.Shutdown(ctx)
	if err != nil {
		_ = srv.Close()
	}
	<-done
	return err
}

func (s *Server) Running() bool {
	s.lnMu.Lock()
	defer s.lnMu.Unlock()
	return s.ln != nil
}

func (s *Server) Addr() string {
	s.lnMu.Lock()
	defer s.lnMu.Unlock()
	if s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

func (s *Server) URL() string {
	a := s.Addr()
	if a == "" {
		return ""
	}
	return "http://" + a + EndpointPath
}
