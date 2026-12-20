package ui

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"rete/internal/ui/workspace"
	"rete/pkg/mcp"
	"rete/pkg/ws"
)

const (
	mcpWSWait        = 10 * time.Second
	mcpWSPayloadSize = 64 << 10
)

type mcpWSConnectArgs struct {
	Index         int               `json:"index"`
	EnvironmentID *string           `json:"environment_id"`
	Variables     map[string]string `json:"variables"`
	Headers       map[string]string `json:"headers"`
	WaitMs        int               `json:"wait_ms"`
}

type mcpWSSendArgs struct {
	Index        int     `json:"index"`
	Text         *string `json:"text"`
	BinaryBase64 *string `json:"binary_base64"`
	Hex          *string `json:"hex"`
	ProtoJSON    *string `json:"proto_json"`
	Ping         bool    `json:"ping"`
	Composer     bool    `json:"composer"`
}

type mcpWSMessagesArgs struct {
	Index           int `json:"index"`
	Offset          int `json:"offset"`
	Limit           int `json:"limit"`
	Last            int `json:"last"`
	MaxPayloadBytes int `json:"max_payload_bytes"`
}

type mcpWSOptionsArgs struct {
	Index              int       `json:"index"`
	Subprotocols       *[]string `json:"subprotocols"`
	OfferDeflate       *bool     `json:"offer_deflate"`
	Msgpack            *bool     `json:"msgpack"`
	InsecureSkipVerify *bool     `json:"insecure_skip_verify"`
	UseReteCA          *bool     `json:"use_rete_ca"`
	Composer           *string   `json:"composer"`
	ComposerBinary     *bool     `json:"composer_binary"`
	ProtoCmd           *int      `json:"proto_cmd"`
	ProtoSeq           *int      `json:"proto_seq"`
	ProtoOpcode        *int      `json:"proto_opcode"`
}

func (ui *AppUI) wsTab(i int) (*workspace.RequestTab, error) {
	t, err := ui.tabAt(i)
	if err != nil {
		return nil, err
	}
	if !t.IsWebSocket() {
		return nil, workspace.ErrNotWebSocket
	}
	t.EnsureWS()
	if ui.Window != nil {
		t.AttachWSWindow(ui.Window)
	}
	return t, nil
}

func wsInfo(t *workspace.RequestTab) map[string]any {
	s := t.EnsureWS()
	out := map[string]any{
		"state":    strings.ToLower(s.State().String()),
		"messages": s.MessageCount(),
		"options": map[string]any{
			"subprotocols": s.SubprotocolList(), "offer_deflate": s.OfferDeflate, "msgpack": s.UseMsgpackProto,
			"insecure_skip_verify": s.InsecureSkipVerify, "use_rete_ca": s.UseReteCA,
			"composer_binary": !s.OpcodeText,
		},
	}
	if txt := s.StatusText(); txt != "" {
		out["status"] = txt
		out["status_error"] = s.StatusIsError()
	}
	if sp := s.Subprotocol(); sp != "" {
		out["subprotocol"] = sp
	}
	if s.UseMsgpackProto {
		cmd, seq, opcode, err := s.ProtoHeader()
		if err == nil {
			out["proto_header"] = map[string]any{"cmd": cmd, "seq": seq, "opcode": opcode}
		}
	}
	if len(s.SavedSends) > 0 {
		saved := make([]map[string]any, len(s.SavedSends))
		for i, ss := range s.SavedSends {
			saved[i] = map[string]any{"name": ss.Name, "text": ss.Text, "opcode": ss.Opcode.String()}
		}
		out["saved_sends"] = saved
	}
	return out
}

func wsMessageView(i int, m workspace.WSDisplayMessage, limit int) map[string]any {
	out := map[string]any{"index": i, "time": m.Time.UTC().Format(time.RFC3339Nano), "session": m.Session}
	switch {
	case m.Error != "":
		out["error"] = m.Error
		return out
	case m.Note != "":
		out["note"] = m.Note
		return out
	}
	out["direction"] = strings.ToLower(m.Dir.String())
	out["opcode"] = strings.ToLower(m.Opcode.String())
	data := m.Payload
	out["payload_bytes"] = len(data)
	data, cut := cutBytes(data, limit)
	if cut {
		out["truncated"] = true
	}
	if m.Opcode == ws.OpBinary || !utf8.Valid(data) {
		out["payload"] = base64.StdEncoding.EncodeToString(data)
		out["payload_encoding"] = "base64"
	} else {
		out["payload"] = string(data)
	}
	if p := m.Proto; p != nil {
		pv := map[string]any{"cmd": p.Cmd, "seq": p.Seq, "opcode": p.Opcode, "json": p.JSON}
		if p.DecodeErr != "" {
			pv["decode_error"] = p.DecodeErr
		}
		out["proto"] = pv
	}
	return out
}

func (ui *AppUI) waitWS(ctx context.Context, t *workspace.RequestTab, wait time.Duration, done func(workspace.WSState) bool) (any, error) {
	deadline := time.Now().Add(wait)
	for {
		res, err := ui.onUI(ctx, func() (any, error) {
			i := ui.tabIndexOf(t)
			if i < 0 {
				return nil, errors.New("the tab was closed")
			}
			if st := t.EnsureWS().State(); done(st) || !time.Now().Before(deadline) {
				out := wsInfo(t)
				out["index"] = i
				return out, nil
			}
			return nil, nil
		})
		if err != nil || res != nil {
			return res, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(mcpPollEvery):
		}
	}
}

func wsPayload(a mcpWSSendArgs) (ws.Opcode, []byte, string, error) {
	given := 0
	for _, p := range []*string{a.Text, a.BinaryBase64, a.Hex, a.ProtoJSON} {
		if p != nil {
			given++
		}
	}
	if a.Ping {
		given++
	}
	if a.Composer {
		given++
	}
	if given != 1 {
		return 0, nil, "", errors.New("give exactly one of text, binary_base64, hex, proto_json, ping or composer")
	}
	switch {
	case a.Text != nil:
		return ws.OpText, []byte(*a.Text), "", nil
	case a.BinaryBase64 != nil:
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(*a.BinaryBase64))
		if err != nil {
			return 0, nil, "", errors.New("binary_base64: " + err.Error())
		}
		return ws.OpBinary, b, "", nil
	case a.Hex != nil:
		clean := strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\n', '\r', ',', ':', '-':
				return -1
			}
			return r
		}, *a.Hex)
		b, err := hex.DecodeString(strings.TrimPrefix(clean, "0x"))
		if err != nil {
			return 0, nil, "", errors.New("hex: " + err.Error())
		}
		return ws.OpBinary, b, "", nil
	case a.ProtoJSON != nil:
		return 0, nil, "proto", nil
	case a.Ping:
		return ws.OpPing, nil, "ping", nil
	}
	return 0, nil, "composer", nil
}

func (ui *AppUI) registerMCPWSTools(s *mcp.Server) {
	mcpTool(s, "ws_connect", "Connect a WebSocket tab (method WS) to its URL and wait until it is open or fails. Variables come from the active environment unless environment_id is given; headers are added to the handshake.",
		mcp.ObjectSchema(map[string]any{
			"index":          pInt("Tab index"),
			"environment_id": pStr(`Environment id or name; "" for none`),
			"variables":      map[string]any{"type": "object", "description": "Extra {{variable}} values", "additionalProperties": map[string]any{"type": "string"}},
			"headers":        map[string]any{"type": "object", "description": "Extra handshake headers", "additionalProperties": map[string]any{"type": "string"}},
			"wait_ms":        pInt("How long to wait for the connection, default 10000"),
		}, "index"), false, false,
		func(ctx context.Context, a mcpWSConnectArgs) (any, error) {
			v, err := ui.onUI(ctx, func() (any, error) {
				t, err := ui.wsTab(a.Index)
				if err != nil {
					return nil, err
				}
				env, err := ui.execEnv(a.EnvironmentID, a.Variables)
				if err != nil {
					return nil, err
				}
				var hdr http.Header
				for k, v := range a.Headers {
					if hdr == nil {
						hdr = http.Header{}
					}
					hdr.Set(k, v)
				}
				if st := t.EnsureWS().State(); st != workspace.WSStateOpen && st != workspace.WSStateConnecting {
					if err := t.WSConnectProblem(env); err != nil {
						return nil, err
					}
				}
				ui.wireWSHost(t)
				t.WSConnect(ui.rootCtx, ui.buildWSTLSConfig(t), env, hdr)
				t.LastActive = time.Now()
				ui.saveState()
				return t, nil
			})
			if err != nil {
				return nil, err
			}
			wait := mcpWSWait
			if a.WaitMs > 0 {
				wait = time.Duration(a.WaitMs) * time.Millisecond
			}
			return ui.waitWS(ctx, v.(*workspace.RequestTab), wait, func(st workspace.WSState) bool { return st != workspace.WSStateConnecting })
		})

	mcpTool(s, "ws_disconnect", "Close the WebSocket connection of a tab and wait until it is closed.",
		mcp.ObjectSchema(map[string]any{"index": pInt("Tab index"), "wait_ms": pInt("Default 10000")}, "index"), false, false,
		func(ctx context.Context, a mcpWSConnectArgs) (any, error) {
			v, err := ui.onUI(ctx, func() (any, error) {
				t, err := ui.wsTab(a.Index)
				if err != nil {
					return nil, err
				}
				t.WSDisconnect()
				return t, nil
			})
			if err != nil {
				return nil, err
			}
			wait := mcpWSWait
			if a.WaitMs > 0 {
				wait = time.Duration(a.WaitMs) * time.Millisecond
			}
			return ui.waitWS(ctx, v.(*workspace.RequestTab), wait, func(st workspace.WSState) bool {
				return st != workspace.WSStateClosing && st != workspace.WSStateOpen && st != workspace.WSStateConnecting
			})
		})

	mcpTool(s, "ws_send", "Send one WebSocket message from a connected tab: text, binary (binary_base64 or hex), proto_json (the lz4+msgpack frame format with the tab's proto header, see ws_set_options), a ping, or composer=true to send what the tab's composer holds.",
		mcp.ObjectSchema(map[string]any{
			"index":         pInt("Tab index"),
			"text":          pStr("Text frame"),
			"binary_base64": pStr("Binary frame as base64"),
			"hex":           pStr("Binary frame as hex"),
			"proto_json":    pStr("JSON body for an lz4+msgpack frame"),
			"ping":          pBool("Send a ping"),
			"composer":      pBool("Send the composer content like the Send button"),
		}, "index"), false, false,
		func(ctx context.Context, a mcpWSSendArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.wsTab(a.Index)
				if err != nil {
					return nil, err
				}
				op, payload, kind, err := wsPayload(a)
				if err != nil {
					return nil, err
				}
				switch kind {
				case "proto":
					err = t.WSSendProtoJSON(*a.ProtoJSON)
				case "ping", "composer":
					switch {
					case !t.WSOpen():
						err = workspace.ErrWSNotOpen
					case kind == "ping":
						t.WSSendPing()
					default:
						t.SendFromComposer()
					}
				default:
					err = t.WSSend(op, payload)
				}
				if err != nil {
					return nil, err
				}
				t.LastActive = time.Now()
				ui.Window.Invalidate()
				out := wsInfo(t)
				out["index"] = a.Index
				return out, nil
			})
		})

	mcpTool(s, "ws_get_messages", "Read the message log of a WebSocket tab: sent and received frames, notes and errors in order. last=N returns only the newest N.",
		mcp.ObjectSchema(map[string]any{
			"index":             pInt("Tab index"),
			"offset":            pInt("First message index"),
			"limit":             pInt("Default 100"),
			"last":              pInt("Only the newest N messages"),
			"max_payload_bytes": pInt("Per message, default 64 KiB"),
		}, "index"), true, false,
		func(ctx context.Context, a mcpWSMessagesArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.wsTab(a.Index)
				if err != nil {
					return nil, err
				}
				msgs, dropped := t.WS.MessagesSnapshot()
				offset := a.Offset
				if a.Last > 0 {
					offset = max(len(msgs)-a.Last, 0)
					a.Limit = a.Last
				}
				from, to := pageWindow(len(msgs), offset, a.Limit, mcpHARListLimit)
				limit := a.MaxPayloadBytes
				if limit <= 0 {
					limit = mcpWSPayloadSize
				}
				limit = min(limit, mcpMaxBodyBytes)
				rows := make([]map[string]any, 0, to-from)
				for i := from; i < to; i++ {
					rows = append(rows, wsMessageView(i, msgs[i], limit))
				}
				out := wsInfo(t)
				out["index"] = a.Index
				out["total"] = len(msgs)
				out["offset"] = from
				out["log"] = rows
				if dropped > 0 {
					out["dropped"] = dropped
				}
				return out, nil
			})
		})

	mcpTool(s, "ws_clear_messages", "Clear the message log of a WebSocket tab.",
		mcp.ObjectSchema(map[string]any{"index": pInt("Tab index")}, "index"), false, true,
		func(ctx context.Context, a mcpWSMessagesArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.wsTab(a.Index)
				if err != nil {
					return nil, err
				}
				t.WS.ClearMessages()
				ui.Window.Invalidate()
				return wsInfo(t), nil
			})
		})

	mcpTool(s, "ws_set_options", "Change a WebSocket tab's options: subprotocols offered, permessage-deflate, the lz4+msgpack frame codec and its header (proto_cmd/seq/opcode), TLS checks, and the composer text and frame type. Connection options apply on the next ws_connect.",
		mcp.ObjectSchema(map[string]any{
			"index":                pInt("Tab index"),
			"subprotocols":         pArr("Replaces the offered subprotocols", map[string]any{"type": "string"}),
			"offer_deflate":        pBool("Offer permessage-deflate"),
			"msgpack":              pBool("Use the lz4+msgpack codec for sending and decoding"),
			"insecure_skip_verify": pBool("Skip TLS certificate checks"),
			"use_rete_ca":          pBool("Trust the MITM root CA"),
			"composer":             pStr("Composer text"),
			"composer_binary":      pBool("Composer sends hex as a binary frame instead of text"),
			"proto_cmd":            pInt("0..255"),
			"proto_seq":            pInt("-32768..32767"),
			"proto_opcode":         pInt("-32768..32767"),
		}, "index"), false, false,
		func(ctx context.Context, a mcpWSOptionsArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.wsTab(a.Index)
				if err != nil {
					return nil, err
				}
				if err := t.SetWSOptions(workspace.WSOptions{
					Subprotocols: a.Subprotocols, OfferDeflate: a.OfferDeflate, Msgpack: a.Msgpack,
					InsecureSkipVerify: a.InsecureSkipVerify, UseReteCA: a.UseReteCA, Composer: a.Composer,
					ComposerBinary: a.ComposerBinary, ProtoCmd: a.ProtoCmd, ProtoSeq: a.ProtoSeq, ProtoOpcode: a.ProtoOpcode,
				}); err != nil {
					return nil, err
				}
				ui.tabsChanged()
				out := wsInfo(t)
				out["index"] = a.Index
				return out, nil
			})
		})
}
