package workspace

import (
	"context"
	"net/http"
)

func (t *RequestTab) PrepareHTTPRequest(parent context.Context, env map[string]string) (*http.Request, context.CancelFunc, error) {
	req, _, cancel, err := t.prepareRequest(parent, env)
	if err != nil {
		return nil, nil, err
	}
	return req, cancel, nil
}

func (t *RequestTab) IsRequesting() bool { return t.isRequesting }
