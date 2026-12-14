package ws

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"testing"
)

func TestIsUpgrade(t *testing.T) {
	tests := []struct {
		name   string
		method string
		header http.Header
		want   bool
	}{
		{
			name:   "valid",
			method: http.MethodGet,
			header: http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Sec-Websocket-Key": {"k"}},
			want:   true,
		},
		{
			name:   "case insensitive",
			method: http.MethodGet,
			header: http.Header{"Upgrade": {"WebSocket"}, "Connection": {"keep-alive, upgrade"}, "Sec-Websocket-Key": {"k"}},
			want:   true,
		},
		{
			name:   "post rejected",
			method: http.MethodPost,
			header: http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Sec-Websocket-Key": {"k"}},
			want:   false,
		},
		{
			name:   "missing upgrade",
			method: http.MethodGet,
			header: http.Header{"Connection": {"Upgrade"}, "Sec-Websocket-Key": {"k"}},
			want:   false,
		},
		{
			name:   "wrong upgrade value",
			method: http.MethodGet,
			header: http.Header{"Upgrade": {"h2c"}, "Connection": {"Upgrade"}, "Sec-Websocket-Key": {"k"}},
			want:   false,
		},
		{
			name:   "missing connection",
			method: http.MethodGet,
			header: http.Header{"Upgrade": {"websocket"}, "Sec-Websocket-Key": {"k"}},
			want:   false,
		},
		{
			name:   "connection without upgrade token",
			method: http.MethodGet,
			header: http.Header{"Upgrade": {"websocket"}, "Connection": {"close"}, "Sec-Websocket-Key": {"k"}},
			want:   false,
		},
		{
			name:   "missing key",
			method: http.MethodGet,
			header: http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}},
			want:   false,
		},
		{
			name:   "empty key",
			method: http.MethodGet,
			header: http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Sec-Websocket-Key": {""}},
			want:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &http.Request{Method: tt.method, Header: tt.header}
			if got := IsUpgrade(req); got != tt.want {
				t.Errorf("IsUpgrade = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUpgradeRejectsNonUpgradeRequest(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	req := &http.Request{Method: http.MethodGet, Header: http.Header{}}
	res, err := Upgrade(a, bufio.NewReader(a), req, UpgradeOptions{})
	if !errors.Is(err, ErrNotUpgrade) {
		t.Fatalf("err = %v, want ErrNotUpgrade", err)
	}
	if res != nil {
		t.Errorf("res = %+v, want nil", res)
	}
}

func TestUpgradeWriteFailure(t *testing.T) {
	a, b := net.Pipe()
	_ = a.Close()
	_ = b.Close()
	req := &http.Request{Method: http.MethodGet, Header: http.Header{
		"Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Sec-Websocket-Key": {"k"},
	}}
	res, err := Upgrade(a, bufio.NewReader(a), req, UpgradeOptions{})
	if err == nil {
		t.Fatal("expected write error on closed conn")
	}
	if res != nil {
		t.Errorf("res = %+v, want nil", res)
	}
}

func TestNegotiateSubprotocol(t *testing.T) {
	tests := []struct {
		name   string
		client string
		server []string
		want   string
	}{
		{"empty client", "", []string{"chat"}, ""},
		{"empty server", "chat", nil, ""},
		{"both empty", "", nil, ""},
		{"exact match", "chat", []string{"chat"}, "chat"},
		{"client order wins", "b, a", []string{"a", "b"}, "b"},
		{"whitespace trimmed", "  chat  ,  x", []string{"chat"}, "chat"},
		{"case insensitive returns server casing", "CHAT", []string{"Chat"}, "Chat"},
		{"no overlap", "x, y", []string{"a", "b"}, ""},
		{"second client entry matches", "x, superchat", []string{"superchat"}, "superchat"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := negotiateSubprotocol(tt.client, tt.server); got != tt.want {
				t.Errorf("negotiateSubprotocol(%q, %v) = %q, want %q", tt.client, tt.server, got, tt.want)
			}
		})
	}
}

func TestResponseExtensions(t *testing.T) {
	tests := []struct {
		name string
		ext  ExtParams
		want string
	}{
		{"plain", ExtParams{Negotiated: true}, "permessage-deflate"},
		{"server no context", ExtParams{Negotiated: true, ServerNoContextTakeover: true},
			"permessage-deflate; server_no_context_takeover"},
		{"client no context", ExtParams{Negotiated: true, ClientNoContextTakeover: true},
			"permessage-deflate; client_no_context_takeover"},
		{"both", ExtParams{Negotiated: true, ServerNoContextTakeover: true, ClientNoContextTakeover: true},
			"permessage-deflate; server_no_context_takeover; client_no_context_takeover"},
		{"window bits dropped", ExtParams{Negotiated: true, ServerMaxWindowBits: 10, ClientMaxWindowBits: 9},
			"permessage-deflate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := responseExtensions(tt.ext); got != tt.want {
				t.Errorf("responseExtensions = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUpgradeResponseContents(t *testing.T) {
	tests := []struct {
		name        string
		reqHeaders  http.Header
		opts        UpgradeOptions
		wantHeaders map[string]string
		absent      []string
		wantSub     string
		wantExt     bool
	}{
		{
			name: "minimal",
			reqHeaders: http.Header{
				"Upgrade": {"websocket"}, "Connection": {"Upgrade"},
				"Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="},
			},
			wantHeaders: map[string]string{
				"Upgrade":              "websocket",
				"Connection":           "Upgrade",
				"Sec-WebSocket-Accept": "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=",
			},
			absent: []string{"Sec-WebSocket-Protocol", "Sec-WebSocket-Extensions"},
		},
		{
			name: "subprotocol selected",
			reqHeaders: http.Header{
				"Upgrade": {"websocket"}, "Connection": {"Upgrade"},
				"Sec-Websocket-Key":      {"dGhlIHNhbXBsZSBub25jZQ=="},
				"Sec-Websocket-Protocol": {"chat, superchat"},
			},
			opts:        UpgradeOptions{Subprotocols: []string{"superchat"}},
			wantHeaders: map[string]string{"Sec-WebSocket-Protocol": "superchat"},
			wantSub:     "superchat",
		},
		{
			name: "subprotocol offered but none match",
			reqHeaders: http.Header{
				"Upgrade": {"websocket"}, "Connection": {"Upgrade"},
				"Sec-Websocket-Key":      {"dGhlIHNhbXBsZSBub25jZQ=="},
				"Sec-Websocket-Protocol": {"mqtt"},
			},
			opts:   UpgradeOptions{Subprotocols: []string{"chat"}},
			absent: []string{"Sec-WebSocket-Protocol"},
		},
		{
			name: "deflate accepted",
			reqHeaders: http.Header{
				"Upgrade": {"websocket"}, "Connection": {"Upgrade"},
				"Sec-Websocket-Key":        {"dGhlIHNhbXBsZSBub25jZQ=="},
				"Sec-Websocket-Extensions": {"permessage-deflate; client_no_context_takeover"},
			},
			opts: UpgradeOptions{AcceptDeflate: true},
			wantHeaders: map[string]string{
				"Sec-WebSocket-Extensions": "permessage-deflate; client_no_context_takeover",
			},
			wantExt: true,
		},
		{
			name: "deflate offered but not accepted",
			reqHeaders: http.Header{
				"Upgrade": {"websocket"}, "Connection": {"Upgrade"},
				"Sec-Websocket-Key":        {"dGhlIHNhbXBsZSBub25jZQ=="},
				"Sec-Websocket-Extensions": {"permessage-deflate"},
			},
			opts:   UpgradeOptions{AcceptDeflate: false},
			absent: []string{"Sec-WebSocket-Extensions"},
		},
		{
			name: "accept deflate but client did not offer",
			reqHeaders: http.Header{
				"Upgrade": {"websocket"}, "Connection": {"Upgrade"},
				"Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="},
			},
			opts:   UpgradeOptions{AcceptDeflate: true},
			absent: []string{"Sec-WebSocket-Extensions"},
		},
		{
			name: "extra headers included and handshake headers filtered",
			reqHeaders: http.Header{
				"Upgrade": {"websocket"}, "Connection": {"Upgrade"},
				"Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="},
			},
			opts: UpgradeOptions{ExtraHeaders: http.Header{
				"X-Server":   {"rete"},
				"Set-Cookie": {"a=b"},
				"Upgrade":    {"bogus"},
				"Connection": {"bogus"},
			}},
			wantHeaders: map[string]string{
				"X-Server":   "rete",
				"Set-Cookie": "a=b",
				"Upgrade":    "websocket",
				"Connection": "Upgrade",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, client := net.Pipe()
			defer server.Close()
			defer client.Close()
			req := &http.Request{Method: http.MethodGet, Header: tt.reqHeaders}

			type result struct {
				res *UpgradeResult
				err error
			}
			resc := make(chan result, 1)
			go func() {
				r, err := Upgrade(server, bufio.NewReader(server), req, tt.opts)
				resc <- result{r, err}
			}()

			resp, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: "GET"})
			if err != nil {
				t.Fatalf("ReadResponse: %v", err)
			}
			got := <-resc
			if got.err != nil {
				t.Fatalf("Upgrade: %v", got.err)
			}
			if resp.StatusCode != http.StatusSwitchingProtocols {
				t.Errorf("status = %d, want 101", resp.StatusCode)
			}
			for k, want := range tt.wantHeaders {
				if v := resp.Header.Get(k); v != want {
					t.Errorf("header %s = %q, want %q", k, v, want)
				}
			}
			for _, k := range tt.absent {
				if v := resp.Header.Get(k); v != "" {
					t.Errorf("header %s = %q, want absent", k, v)
				}
			}
			if got.res.Subprotocol != tt.wantSub {
				t.Errorf("Subprotocol = %q, want %q", got.res.Subprotocol, tt.wantSub)
			}
			if got.res.Extensions.Negotiated != tt.wantExt {
				t.Errorf("Extensions.Negotiated = %v, want %v", got.res.Extensions.Negotiated, tt.wantExt)
			}
			if got.res.Conn == nil {
				t.Error("Conn is nil")
			} else if got.res.Conn.isClient {
				t.Error("server-side Conn has isClient = true")
			}
		})
	}
}
