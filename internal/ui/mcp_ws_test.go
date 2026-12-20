package ui

import (
	"bufio"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"rete/internal/ui/workspace"
	"rete/pkg/ws"
)

func mcpWSEcho(t *testing.T) (string, *sync.Map) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	seen := &sync.Map{}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer func() { _ = c.Close() }()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				seen.Store("X-Stub", req.Header.Get("X-Stub"))
				seen.Store("path", req.URL.Path)
				res, err := ws.Upgrade(c, br, req, ws.UpgradeOptions{Subprotocols: []string{"stub"}})
				if err != nil {
					return
				}
				defer func() { _ = res.Conn.Close() }()
				for {
					op, payload, err := res.Conn.ReadMessage()
					if err != nil {
						return
					}
					switch op {
					case ws.OpText, ws.OpBinary:
						if res.Conn.WriteMessage(op, payload) != nil {
							return
						}
					case ws.OpClose:
						_ = res.Conn.WriteClose(ws.CloseNormal, "")
						return
					}
				}
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		wg.Wait()
	})
	return "ws://" + l.Addr().String(), seen
}

func TestMCPWebSocket(t *testing.T) {
	base, seen := mcpWSEcho(t)
	ui := mcpTabsUI(t, "http")
	toolErr(t, ui, "ws_connect", map[string]any{"index": 0})
	toolErr(t, ui, "ws_connect", map[string]any{"index": 5})

	tab := obj(mustTool(t, ui, "new_tab", map[string]any{"method": "WS", "url": base + "/{{p}}"}))
	idx := tab["index"]
	if obj(tab["websocket"])["state"] != "idle" {
		t.Fatalf("new ws tab = %v", tab)
	}
	if msg := toolErr(t, ui, "ws_send", map[string]any{"index": idx, "text": "x"}); !strings.Contains(msg, "not connected") {
		t.Errorf("send before connect = %s", msg)
	}
	toolErr(t, ui, "ws_connect", map[string]any{"index": idx, "environment_id": "missing"})
	opts := obj(mustTool(t, ui, "ws_set_options", map[string]any{"index": idx, "subprotocols": []string{"stub"}, "composer": "from composer"}))
	if len(arr(obj(opts["options"])["subprotocols"])) != 1 {
		t.Errorf("options = %v", opts)
	}
	toolErr(t, ui, "ws_set_options", map[string]any{"index": idx, "proto_cmd": 999})

	st := obj(mustTool(t, ui, "ws_connect", map[string]any{
		"index": idx, "environment_id": "", "variables": map[string]string{"p": "socket"}, "headers": map[string]string{"X-Stub": "yes"},
	}))
	if st["state"] != "open" || st["subprotocol"] != "stub" {
		t.Fatalf("connect = %v", st)
	}
	if v, _ := seen.Load("X-Stub"); v != "yes" {
		t.Errorf("handshake header = %v", v)
	}
	if v, _ := seen.Load("path"); v != "/socket" {
		t.Errorf("variables resolve in the URL: %v", v)
	}

	for _, bad := range []map[string]any{{}, {"text": "a", "hex": "00"}, {"binary_base64": "!!"}, {"hex": "zz"}, {"proto_json": "{"}} {
		bad["index"] = idx
		toolErr(t, ui, "ws_send", bad)
	}
	mustTool(t, ui, "ws_send", map[string]any{"index": idx, "text": "hello"})
	mustTool(t, ui, "ws_send", map[string]any{"index": idx, "hex": "0x01 02"})
	mustTool(t, ui, "ws_send", map[string]any{"index": idx, "binary_base64": "AwQ="})
	mustTool(t, ui, "ws_send", map[string]any{"index": idx, "ping": true})
	mustTool(t, ui, "ws_send", map[string]any{"index": idx, "composer": true})

	var log []any
	waitFor(t, func() bool {
		res := obj(mustTool(t, ui, "ws_get_messages", map[string]any{"index": idx}))
		log = arr(res["log"])
		in := 0
		for _, m := range log {
			if obj(m)["direction"] == "in" {
				in++
			}
		}
		return in >= 4
	})
	var texts, bins []string
	for _, m := range log {
		mm := obj(m)
		if mm["direction"] != "in" {
			continue
		}
		if mm["payload_encoding"] == "base64" {
			bins = append(bins, mm["payload"].(string))
		} else {
			texts = append(texts, mm["payload"].(string))
		}
	}
	if strings.Join(texts, "|") != "hello|from composer" || strings.Join(bins, "|") != "AQI=|AwQ=" {
		t.Errorf("echoed texts=%v bins=%v", texts, bins)
	}
	last := obj(mustTool(t, ui, "ws_get_messages", map[string]any{"index": idx, "last": 1, "max_payload_bytes": 2}))
	if len(arr(last["log"])) != 1 || last["total"].(float64) < 5 {
		t.Errorf("last = %v", last)
	}
	info := obj(mustTool(t, ui, "get_tab", map[string]any{"index": idx}))
	if obj(info["websocket"])["state"] != "open" {
		t.Errorf("get_tab websocket = %v", info["websocket"])
	}

	st = obj(mustTool(t, ui, "ws_disconnect", map[string]any{"index": idx}))
	if st["state"] == "open" || st["state"] == "closing" {
		t.Errorf("disconnect = %v", st)
	}
	st = obj(mustTool(t, ui, "ws_clear_messages", map[string]any{"index": idx}))
	if st["messages"].(float64) != 0 {
		t.Errorf("clear = %v", st)
	}
	if ui.Tabs[int(idx.(float64))].WS.State() == workspace.WSStateOpen {
		t.Error("still open")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMCPWSConnectReportsAnUnusableURL(t *testing.T) {
	ui := mcpTabsUI(t, "first")
	i := obj(mustTool(t, ui, "new_tab", map[string]any{"method": "WS"}))["index"]
	if msg := toolErr(t, ui, "ws_connect", map[string]any{"index": i}); !strings.Contains(msg, "URL is empty") {
		t.Errorf("empty URL = %s", msg)
	}
	mustTool(t, ui, "update_tab", map[string]any{"index": i, "url": "ws://{{missing_host}}/socket"})
	if msg := toolErr(t, ui, "ws_connect", map[string]any{"index": i, "environment_id": ""}); !strings.Contains(msg, "unresolved") || !strings.Contains(msg, "missing_host") {
		t.Errorf("unresolved variable = %s", msg)
	}
}
