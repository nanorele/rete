package collections

import (
	"encoding/json"
	"strings"
	"testing"

	"rete/internal/model"
)

func graphqlRequest(t *testing.T, body string) (*ParsedCollection, *model.ParsedRequest) {
	t.Helper()
	src := `{"info": {"name": "g"}, "item": [{"name": "r", "request": {"method": "POST", "url": "http://x.test/graphql", "header": [], "body": ` + body + `}}]}`
	col, err := ParseCollection(strings.NewReader(src), "c-gql")
	if err != nil || len(col.Root.Children) != 1 || col.Root.Children[0].Request == nil {
		t.Fatalf("parse: %v", err)
	}
	return col, col.Root.Children[0].Request
}

func TestGraphQLBodyModeIsParsedAndWrittenBack(t *testing.T) {
	for name, c := range map[string]struct{ body, vars string }{
		"variables as string": {`{"mode": "graphql", "graphql": {"query": "{ me }", "variables": "{\"a\": 1}"}}`, `{"a": 1}`},
		"variables as object": {`{"mode": "graphql", "graphql": {"query": "{ me }", "variables": {"a":1}}}`, `{"a":1}`},
		"no variables":        {`{"mode": "graphql", "graphql": {"query": "{ me }"}}`, ""},
	} {
		col, req := graphqlRequest(t, c.body)
		if req.Method != model.MethodGraphQL || req.GQLQuery != "{ me }" || req.GQLVariables != c.vars {
			t.Errorf("%s: parsed method %q query %q variables %q", name, req.Method, req.GQLQuery, req.GQLVariables)
		}
		var tree map[string]any
		if err := json.Unmarshal(marshalCollection(col), &tree); err != nil {
			t.Fatal(err)
		}
		out := tree["item"].([]any)[0].(map[string]any)["request"].(map[string]any)
		body := out["body"].(map[string]any)
		gql, _ := body["graphql"].(map[string]any)
		if out["method"] != "POST" || body["mode"] != "graphql" || gql["query"] != "{ me }" || gql["variables"] != c.vars {
			t.Errorf("%s: written back as method %v body %v", name, out["method"], body)
		}
	}
}

func TestGraphQLKeyOfAnotherBodyModeIsKept(t *testing.T) {
	col, req := graphqlRequest(t, `{"mode": "raw", "raw": "x", "graphql": {"query": "{ old }"}}`)
	if req.Method != "POST" || req.BodyType != model.BodyRaw || req.Body != "x" || req.GQLQuery != "" {
		t.Fatalf("a raw body with a leftover graphql key was read as method %q type %v body %q query %q", req.Method, req.BodyType, req.Body, req.GQLQuery)
	}
	if !strings.Contains(string(marshalCollection(col)), "{ old }") {
		t.Errorf("the leftover graphql key of a raw body was dropped on save")
	}
}
