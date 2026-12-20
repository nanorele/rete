package workspace

import (
	"os"
	"sort"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/pkg/ws"
)

func TabFromState(ts persist.TabState) *RequestTab {
	rt := NewRequestTab(ts.Title)
	if rt.Title == "" {
		rt.Title = "New request"
	}
	method := ts.Method
	if ts.Kind == TabKindWebSocket {
		method = MethodWS
	}
	if ts.Kind == TabKindGraphQL {
		method = MethodGraphQL
	}
	if method == "" {
		method = "GET"
	}
	rt.Method = method
	rt.URLInput.SetText(ts.URL)
	rt.ReqEditor.SetText(ts.Body)
	for _, hs := range ts.Headers {
		rt.AddHeader(hs.Key, hs.Value)
	}
	rt.HeadersExpanded = ts.HeadersExpanded
	rt.HeadersAbsHeight = ts.HeadersAbsHeight
	if ts.SplitRatio > 0 {
		rt.SplitRatio = ts.SplitRatio
	}
	if ts.VStackRatio > 0 {
		rt.VStackRatio = ts.VStackRatio
	}
	rt.LayoutMode = ts.LayoutMode
	if ts.HeaderSplitRatio >= 1 {
		rt.HeaderKeyW = ts.HeaderSplitRatio
	}
	rt.ReqBodyCollapsed = ts.ReqCollapsed
	rt.RespBodyCollapsed = ts.RespCollapsed
	rt.reqRatioSaved = ts.ReqRatioSaved
	rt.respRatioSaved = ts.RespRatioSaved
	if ts.ReqWrapEnabled != nil {
		rt.ReqWrapEnabled = *ts.ReqWrapEnabled
	}
	rt.ReqTableEnabled = ts.ReqTable
	rt.TableEnabled = ts.RespTable
	if ts.LastActive > 0 {
		rt.LastActive = time.Unix(ts.LastActive, 0)
	}
	rt.PendingColID = ts.CollectionID
	rt.PendingNodePath = ts.NodePath
	rt.BodyType = model.BodyTypeFromMode(ts.BodyType)
	for _, fp := range ts.FormParts {
		kind := model.FormPartText
		if fp.Kind == "file" {
			kind = model.FormPartFile
		}
		var size int64
		if kind == model.FormPartFile && fp.FilePath != "" {
			if fi, err := os.Stat(fp.FilePath); err == nil {
				size = fi.Size()
			}
		}
		part := NewFormPart(fp.Key, fp.Value, kind, fp.FilePath, size)
		part.Disabled = fp.Disabled
		part.ContentType = fp.ContentType
		part.Description = fp.Description
		rt.FormParts = append(rt.FormParts, part)
	}
	for _, ue := range ts.URLEncoded {
		part := NewURLEncodedPart(ue.Key, ue.Value)
		part.Disabled = ue.Disabled
		part.Description = ue.Description
		rt.URLEncoded = append(rt.URLEncoded, part)
	}
	rt.BinaryFilePath = ts.BinaryPath
	if ts.BinaryPath != "" {
		if fi, err := os.Stat(ts.BinaryPath); err == nil {
			rt.BinaryFileSize = fi.Size()
		}
	}
	if ts.Auth != nil {
		rt.ApplyAuth(model.ParsedAuth{
			Type:     ts.Auth.Type,
			Token:    ts.Auth.Token,
			Username: ts.Auth.Username,
			Password: ts.Auth.Password,
		})
	}
	if len(ts.Cookies) > 0 {
		cookies := make([]model.ParsedKV, 0, len(ts.Cookies))
		for _, c := range ts.Cookies {
			cookies = append(cookies, model.ParsedKV{Key: c.Key, Value: c.Value})
		}
		rt.ApplyCookies(cookies)
	}
	for _, k := range ts.SuppressedAuto {
		rt.suppressAuto(k)
	}
	rt.UpdateSystemHeaders()
	if ts.WS != nil {
		ws := rt.EnsureWS()
		for _, sp := range ts.WS.Subprotocols {
			ws.AddSubprotocol(sp)
		}
		ws.OptionsExpanded = ts.WS.OptionsExpanded
		ws.SubprotosAbsHeight = ts.WS.SubprotosAbsHeight
		ws.OfferDeflate = ts.WS.OfferDeflate
		ws.UseMsgpackProto = ts.WS.UseMsgpackProto
		if ts.WS.ProtoCmd != "" {
			ws.ProtoCmdEditor.SetText(ts.WS.ProtoCmd)
		}
		if ts.WS.ProtoSeq != "" {
			ws.ProtoSeqEditor.SetText(ts.WS.ProtoSeq)
		}
		if ts.WS.ProtoOpcode != "" {
			ws.ProtoOpcodeEditor.SetText(ts.WS.ProtoOpcode)
		}
		ws.InsecureSkipVerify = ts.WS.InsecureSkipVerify
		ws.UseReteCA = ts.WS.UseReteCA
		if ts.WS.SplitRatio > 0 {
			ws.SplitRatio = ts.WS.SplitRatio
		}
		if ts.WS.ComposerRatio > 0 {
			ws.ComposerRatio = ts.WS.ComposerRatio
		}
		ws.HeadersCollapsed = ts.WS.HeadersCollapsed
		ws.ComposeCollapsed = ts.WS.ComposeCollapsed
		ws.MessagesCollapsed = ts.WS.MessagesCollapsed
		if ts.WS.HeadersAbsHeight > 0 {
			ws.HeadersAbsHeight = ts.WS.HeadersAbsHeight
		}
		if ts.WS.Composer != "" {
			ws.ComposerEditor.SetText(ts.WS.Composer)
		}
		ws.OpcodeText = !ts.WS.ComposerBinary
		ws.composeSavedRatio = ts.WS.ComposeSavedRatio
		ws.msgsSavedRatio = ts.WS.MsgsSavedRatio
		for _, s := range ts.WS.SavedSends {
			ws.AppendSavedSend(s.Name, s.Text, opcodeFromString(s.Opcode))
		}
	}
	if ts.GQL != nil {
		g := rt.EnsureGQL()
		g.Query.SetText(ts.GQL.Query)
		g.Variables.SetText(ts.GQL.Variables)
		if ts.GQL.VarsSplitRatio > 0 {
			g.VarsSplitRatio = ts.GQL.VarsSplitRatio
		}
	}
	return rt
}

func StateFromTab(rt *RequestTab) persist.TabState {
	reqWrap := rt.ReqWrapEnabled
	kind := TabKindHTTP
	src := rt.persistedFields()
	method := src.method
	if method == MethodWS {
		kind = TabKindWebSocket
	}
	if method == MethodGraphQL {
		kind = TabKindGraphQL
	}
	ts := persist.TabState{
		Kind:             kind,
		Title:            rt.Title,
		Method:           method,
		URL:              src.url,
		Body:             src.body,
		SplitRatio:       rt.SplitRatio,
		VStackRatio:      rt.VStackRatio,
		LayoutMode:       rt.LayoutMode,
		HeaderSplitRatio: rt.HeaderKeyW,
		HeadersExpanded:  rt.HeadersExpanded,
		HeadersAbsHeight: rt.HeadersAbsHeight,
		ReqCollapsed:     rt.ReqBodyCollapsed,
		RespCollapsed:    rt.RespBodyCollapsed,
		ReqRatioSaved:    rt.reqRatioSaved,
		RespRatioSaved:   rt.respRatioSaved,
		ReqWrapEnabled:   &reqWrap,
		ReqTable:         rt.ReqTableEnabled,
		RespTable:        rt.TableEnabled,
		LastActive:       unixOrZero(rt.LastActive),
		BodyType:         src.bodyType.PostmanMode(),
		BinaryPath:       src.binaryPath,
	}
	for _, p := range src.formParts {
		k := "text"
		if p.Kind == model.FormPartFile {
			k = "file"
		}
		ts.FormParts = append(ts.FormParts, persist.FormPartState{
			Key:         p.Key,
			Kind:        k,
			Value:       p.Value,
			FilePath:    p.FilePath,
			Disabled:    p.Disabled,
			ContentType: p.ContentType,
			Description: p.Description,
		})
	}
	for _, ue := range src.urlEncoded {
		ts.URLEncoded = append(ts.URLEncoded, persist.HeaderState{
			Key:         ue.Key,
			Value:       ue.Value,
			Disabled:    ue.Disabled,
			Description: ue.Description,
		})
	}
	if rt.LinkedNode != nil && rt.LinkedNode.Collection != nil {
		ts.CollectionID = rt.LinkedNode.Collection.ID
		ts.NodePath = collections.NodePathFrom(rt.LinkedNode.Collection.Root, rt.LinkedNode)
	}
	ts.Headers = make([]persist.HeaderState, 0, len(src.headers))
	for _, h := range src.headers {
		if h[0] != "" {
			ts.Headers = append(ts.Headers, persist.HeaderState{Key: h[0], Value: h[1]})
		}
	}
	if am := rt.AuthModel(); am.Type != "" {
		ts.Auth = &persist.AuthState{
			Type:     am.Type,
			Token:    am.Token,
			Username: am.Username,
			Password: am.Password,
		}
	}
	for _, c := range rt.CookieModels() {
		ts.Cookies = append(ts.Cookies, persist.HeaderState{Key: c.Key, Value: c.Value})
	}
	for k := range rt.suppressedAuto {
		ts.SuppressedAuto = append(ts.SuppressedAuto, k)
	}
	sort.Strings(ts.SuppressedAuto)
	if rt.WS != nil {
		wsState := &persist.WSTabState{
			Subprotocols:       rt.WS.SubprotocolList(),
			OptionsExpanded:    rt.WS.OptionsExpanded,
			SubprotosAbsHeight: rt.WS.SubprotosAbsHeight,
			OfferDeflate:       rt.WS.OfferDeflate,
			UseMsgpackProto:    rt.WS.UseMsgpackProto,
			ProtoCmd:           rt.WS.ProtoCmdEditor.Text(),
			ProtoSeq:           rt.WS.ProtoSeqEditor.Text(),
			ProtoOpcode:        rt.WS.ProtoOpcodeEditor.Text(),
			InsecureSkipVerify: rt.WS.InsecureSkipVerify,
			UseReteCA:          rt.WS.UseReteCA,
			SplitRatio:         rt.WS.SplitRatio,
			ComposerRatio:      rt.WS.ComposerRatio,
			HeadersCollapsed:   rt.WS.HeadersCollapsed,
			ComposeCollapsed:   rt.WS.ComposeCollapsed,
			MessagesCollapsed:  rt.WS.MessagesCollapsed,
			HeadersAbsHeight:   rt.WS.HeadersAbsHeight,
			Composer:           rt.WS.ComposerEditor.Text(),
			ComposerBinary:     !rt.WS.OpcodeText,
			ComposeSavedRatio:  rt.WS.composeSavedRatio,
			MsgsSavedRatio:     rt.WS.msgsSavedRatio,
		}
		for _, s := range rt.WS.SavedSends {
			wsState.SavedSends = append(wsState.SavedSends, persist.WSSavedSend{
				Name:   s.Name,
				Opcode: opcodeToString(s.Opcode),
				Text:   s.Text,
			})
		}
		ts.WS = wsState
	}
	if rt.GQL != nil {
		ts.GQL = &persist.GQLTabState{
			Query:          rt.GQL.Query.Text(),
			Variables:      rt.GQL.Variables.Text(),
			VarsSplitRatio: rt.GQL.VarsSplitRatio,
		}
	}
	return ts
}

func opcodeFromString(s string) ws.Opcode {
	if s == "BIN" || s == "binary" {
		return ws.OpBinary
	}
	return ws.OpText
}

func opcodeToString(op ws.Opcode) string {
	if op == ws.OpBinary {
		return "BIN"
	}
	return "TEXT"
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}
