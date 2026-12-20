package workspace

import (
	"encoding/json"
	"maps"
	"strings"

	"rete/internal/model"
)

func (t *RequestTab) RequestModel() *model.ParsedRequest {
	req := &model.ParsedRequest{}
	if t.LinkedNode != nil && t.LinkedNode.Request != nil {
		c := *t.LinkedNode.Request
		c.FormParts, c.URLEncoded, c.Cookies = nil, nil, nil
		c.RawHeaders = append(json.RawMessage(nil), c.RawHeaders...)
		c.RawURL = append(json.RawMessage(nil), c.RawURL...)
		c.Extras = maps.Clone(c.Extras)
		c.BodyExtras = maps.Clone(c.BodyExtras)
		req = &c
	}
	t.fillRequest(req)
	return req
}

func (t *RequestTab) LoadRequest(req *model.ParsedRequest) {
	t.Method = req.Method
	t.URLInput.SetText(req.URL)
	t.ReqEditor.SetText(req.Body)
	kept := make([]*HeaderItem, 0, len(t.Headers))
	for _, h := range t.Headers {
		if h.IsGenerated {
			kept = append(kept, h)
		}
	}
	t.Headers = kept
	for _, kv := range RequestHeaderRows(req) {
		t.AddHeader(kv.Key, kv.Value)
	}
	t.BodyType = req.BodyType
	t.FormParts = nil
	for _, fp := range req.FormParts {
		part := NewFormPart(fp.Key, fp.Value, fp.Kind, fp.FilePath, 0)
		part.ApplyMeta(fp)
		t.FormParts = append(t.FormParts, part)
	}
	t.URLEncoded = nil
	for _, kv := range req.URLEncoded {
		part := NewURLEncodedPart(kv.Key, kv.Value)
		part.ApplyMeta(kv)
		t.URLEncoded = append(t.URLEncoded, part)
	}
	t.BinaryFilePath = req.BinaryPath
	t.BinaryFileSize = 0
	t.ApplyAuth(req.Auth)
	t.ApplyCookies(req.Cookies)
	if req.Method == MethodGraphQL {
		g := t.EnsureGQL()
		g.Query.SetText(req.GQLQuery)
		g.Variables.SetText(req.GQLVariables)
	}
	t.UpdateSystemHeaders()
	t.dirtyCheckNeeded = true
}

func (t *RequestTab) ViewingExample() bool { return t.viewingExample() }

func (t *RequestTab) HasContent() bool {
	if strings.TrimSpace(t.URLInput.Text()) != "" || t.ReqEditor.Len() > 0 || t.BinaryFilePath != "" {
		return true
	}
	for _, h := range t.Headers {
		if !h.IsGenerated && h.Key.Len() > 0 {
			return true
		}
	}
	for _, p := range t.FormParts {
		if p.Key.Len() > 0 || p.Value.Len() > 0 || p.FilePath != "" {
			return true
		}
	}
	for _, p := range t.URLEncoded {
		if p.Key.Len() > 0 || p.Value.Len() > 0 {
			return true
		}
	}
	return t.GQL != nil && (t.GQL.Query.Len() > 0 || t.GQL.Variables.Len() > 0)
}

func (t *RequestTab) Unsaved() bool {
	if t.LinkedNode != nil {
		t.RefreshDirty()
		return t.IsDirty
	}
	return t.HasContent()
}

func (t *RequestTab) Busy() bool {
	if t.isRequesting {
		return true
	}
	if t.WS != nil {
		st := t.WS.State()
		return st == WSStateOpen || st == WSStateConnecting
	}
	return false
}
