package flow

import (
	"testing"
)

func TestAddRequestNodeFromTab(t *testing.T) {
	setupFlowConfig(t)
	ed := NewEditor()

	n := ed.AddRequestNode(TabRequest{
		Name:      "My WS",
		Kind:      KindWSRequest,
		URL:       "wss://srv/sock",
		Headers:   [][2]string{{"Origin", "http://x"}},
		Cookies:   [][2]string{{"sid", "1"}},
		AuthType:  "bearer",
		AuthToken: "tok",
		Subprotos: []string{"p1", "p2"},
		WSMessage: "hello",
		WSOpcode:  "TEXT",
	})
	if n.Kind != KindWSRequest || n.URLEd.Text() != "wss://srv/sock" {
		t.Fatalf("node = %v %q", n.Kind, n.URLEd.Text())
	}
	if n.SubprotosEd.Text() != "p1, p2" || n.BodyEd.Text() != "hello" {
		t.Errorf("ws data lost: %q %q", n.SubprotosEd.Text(), n.BodyEd.Text())
	}
	if n.HeadersEd.Text() != "Origin: http://x" || n.CookiesEd.Text() != "sid=1" || n.AuthType != "bearer" {
		t.Errorf("headers/cookies/auth lost")
	}
	if ed.Scenario.NodeByID(n.ID) == nil {
		t.Error("node not attached to the scenario")
	}

	h := ed.AddRequestNode(TabRequest{
		Name:      "Form req",
		Kind:      KindRequest,
		Method:    "POST",
		URL:       "http://x/upload",
		BodyType:  "form",
		FormParts: []TabFormPart{{Key: "f", Value: "v"}, {Key: "file", IsFile: true, FilePath: "c:/stub/a.png"}},
	})
	if h.BodyType != "form" || h.BodyEd.Text() != "f=v\nfile=@c:/stub/a.png" {
		t.Errorf("form body = %q (%q)", h.BodyEd.Text(), h.BodyType)
	}

	g := ed.AddRequestNode(TabRequest{
		Kind:     KindGQLRequest,
		URL:      "http://x/graphql",
		GQLQuery: "query { me }",
		GQLVars:  `{"a":2}`,
	})
	if g.BodyEd.Text() != "query { me }" || g.VarsEd.Text() != `{"a":2}` {
		t.Errorf("gql node = %q %q", g.BodyEd.Text(), g.VarsEd.Text())
	}
	if len(ed.Scenario.Nodes) < 4 {
		t.Errorf("scenario has %d nodes", len(ed.Scenario.Nodes))
	}
}
