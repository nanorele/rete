package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"rete/internal/model"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/widget"
)

const MethodGraphQL = model.MethodGraphQL

type GQLSession struct {
	Query     widget.Editor
	Variables widget.Editor

	QueryCopyBtn widget.Clickable
	VarsCopyBtn  widget.Clickable

	VarsSplitRatio float32
	VarsSplitDrag  gesture.Drag
	VarsSplitDragX float32
	varsPaneRec    int
	varsSecRec     int
	varsPanePx     float32
	varsDrawn      int

	QueryBox editorBox
	VarsBox  editorBox
}

func newGQLSession() *GQLSession {
	g := &GQLSession{
		VarsSplitRatio: 0.6,
	}
	g.Query.Submit = false
	g.Variables.Submit = false
	return g
}

func (t *RequestTab) EnsureGQL() *GQLSession {
	if t.GQL == nil {
		t.GQL = newGQLSession()
		if t.LinkedNode != nil && t.LinkedNode.Request != nil && t.LinkedNode.Request.Method == MethodGraphQL {
			t.GQL.Query.SetText(t.LinkedNode.Request.GQLQuery)
			t.GQL.Variables.SetText(t.LinkedNode.Request.GQLVariables)
		}
	}
	return t.GQL
}

func (t *RequestTab) gqlDirty(req *model.ParsedRequest) bool {
	g := t.EnsureGQL()
	return g.Query.Text() != req.GQLQuery || g.Variables.Text() != req.GQLVariables
}

func (t *RequestTab) httpMethod() string {
	if t.Method == MethodGraphQL {
		return "POST"
	}
	return t.Method
}

type gqlPayload struct {
	Query     string          `json:"query"`
	Variables json.RawMessage `json:"variables,omitempty"`
}

type gqlSnapshot struct {
	query     string
	variables string
}

func (g gqlSnapshot) payload(env map[string]string) ([]byte, error) {
	p := gqlPayload{Query: processTemplate(g.query, env)}
	varsText := strings.TrimSpace(processTemplate(g.variables, env))
	if varsText != "" {
		if !json.Valid([]byte(varsText)) {
			return nil, errors.New("GraphQL variables: invalid JSON")
		}
		p.Variables = json.RawMessage(varsText)
	}
	return json.Marshal(p)
}

func (t *RequestTab) gqlSnapshot() gqlSnapshot {
	g := t.EnsureGQL()
	return gqlSnapshot{query: g.Query.Text(), variables: g.Variables.Text()}
}

func (t *RequestTab) graphQLPayload(env map[string]string) ([]byte, error) {
	return t.gqlSnapshot().payload(env)
}

func (t *RequestTab) buildGraphQLBody(env map[string]string) (io.Reader, string, error) {
	data, err := t.graphQLPayload(env)
	if err != nil {
		return nil, "", err
	}
	return bytes.NewReader(data), "application/json", nil
}
