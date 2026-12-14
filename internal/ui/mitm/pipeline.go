package mitm

import (
	"bufio"
	"bytes"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

func pairsToHeader(pairs [][2]string) http.Header {
	h := make(http.Header, len(pairs))
	for _, kv := range pairs {
		h.Add(kv[0], kv[1])
	}
	return h
}

func serializeRequest(method, requestURI, proto string, headers [][2]string, body []byte) []byte {
	var b bytes.Buffer
	if proto == "" {
		proto = "HTTP/1.1"
	}
	b.WriteString(method + " " + requestURI + " " + proto + "\r\n")
	writeHeaderPairs(&b, headers)
	b.WriteString("\r\n")
	b.Write(body)
	return b.Bytes()
}

func serializeResponse(status, proto string, headers [][2]string, body []byte) []byte {
	var b bytes.Buffer
	if proto == "" {
		proto = "HTTP/1.1"
	}
	b.WriteString(proto + " " + status + "\r\n")
	writeHeaderPairs(&b, headers)
	b.WriteString("\r\n")
	b.Write(body)
	return b.Bytes()
}

func writeHeaderPairs(b *bytes.Buffer, headers [][2]string) {
	sorted := append([][2]string(nil), headers...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i][0] < sorted[j][0] })
	for _, h := range sorted {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
}

type editedRequest struct {
	Method     string
	RequestURI string
	Headers    [][2]string
	Body       []byte
}

func splitRawMessage(raw []byte) (head, body []byte) {
	pos := 0
	for pos < len(raw) {
		nl := bytes.IndexByte(raw[pos:], '\n')
		if nl < 0 {
			break
		}
		line := raw[pos : pos+nl]
		if len(line) == 0 || (len(line) == 1 && line[0] == '\r') {
			return raw[:pos], raw[pos+nl+1:]
		}
		pos += nl + 1
	}
	return raw, nil
}

func rawHeadReader(head []byte) *bufio.Reader {
	norm := normalizeCRLF(head)
	norm = bytes.TrimRight(norm, "\r\n")
	norm = append(norm, "\r\n\r\n"...)
	return bufio.NewReader(bytes.NewReader(norm))
}

func parseRequestRaw(raw []byte) (editedRequest, bool) {
	var er editedRequest
	head, body := splitRawMessage(raw)
	req, err := http.ReadRequest(rawHeadReader(head))
	if err != nil {
		return er, false
	}
	er.Method = req.Method
	er.RequestURI = req.RequestURI
	er.Headers = collectHeaders(req.Header)
	er.Body = body
	return er, true
}

type editedResponse struct {
	Status  string
	Headers [][2]string
	Body    []byte
}

func parseResponseRaw(raw []byte) (editedResponse, bool) {
	var er editedResponse
	head, body := splitRawMessage(raw)
	resp, err := http.ReadResponse(rawHeadReader(head), nil)
	if err != nil {
		return er, false
	}
	_ = resp.Body.Close()
	er.Status = resp.Status
	if er.Status == "" {
		er.Status = strconv.Itoa(resp.StatusCode)
	}
	er.Headers = collectHeaders(resp.Header)
	er.Body = body
	return er, true
}

func normalizeCRLF(raw []byte) []byte {
	s := string(raw)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\n", "\r\n")
	return []byte(s)
}

func isWebSocketUpgrade(h http.Header) bool {
	return strings.EqualFold(h.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(h.Get("Connection")), "upgrade")
}

func (p *Proxy) processRequest(flow *Flow, method, requestURI, proto string, headers [][2]string, body []byte, inScope bool) (string, string, [][2]string, []byte, bool) {
	headers = p.MR.ApplyHeaders(MRRequest, headers)
	body = p.MR.ApplyBody(MRRequest, body)
	requestURI = p.MR.ApplyFirstLine(MRRequest, requestURI)
	return p.holdRequest(flow, method, requestURI, proto, headers, body, inScope)
}

func (p *Proxy) processRequestHead(flow *Flow, method, requestURI, proto string, headers [][2]string, inScope bool) (string, string, [][2]string, bool) {
	headers = p.MR.ApplyHeaders(MRRequest, headers)
	requestURI = p.MR.ApplyFirstLine(MRRequest, requestURI)
	method, requestURI, headers, _, drop := p.holdRequest(flow, method, requestURI, proto, headers, nil, inScope)
	return method, requestURI, headers, drop
}

func (p *Proxy) holdRequest(flow *Flow, method, requestURI, proto string, headers [][2]string, body []byte, inScope bool) (string, string, [][2]string, []byte, bool) {
	if p.Manual.On() && inScope && p.IRules.ShouldIntercept(HeldRequest, flow, inScope) {
		raw := serializeRequest(method, requestURI, proto, headers, body)
		edited, drop := p.Manual.HoldContext(p.ctx(), &Held{
			FlowID: flow.ID, Kind: HeldRequest,
			Method: method, URL: flow.URL, Host: flow.Host, Src: flow.Src,
			Raw: raw,
		})
		if drop {
			return method, requestURI, headers, body, true
		}
		if !bytes.Equal(edited, raw) {
			if er, ok := parseRequestRaw(edited); ok {
				method, requestURI, headers, body = er.Method, er.RequestURI, er.Headers, er.Body
			}
		}
	}
	return method, requestURI, headers, body, false
}

func (p *Proxy) processResponse(flow *Flow, status, proto string, headers [][2]string, body []byte, inScope bool) (string, [][2]string, []byte, bool) {
	headers = p.MR.ApplyHeaders(MRResponse, headers)
	body = p.MR.ApplyBody(MRResponse, body)
	status = p.MR.ApplyFirstLine(MRResponse, status)

	if p.wantsResponseHold(flow, status, headers, inScope) {
		raw := serializeResponse(status, proto, headers, body)
		edited, drop := p.Manual.HoldContext(p.ctx(), &Held{
			FlowID: flow.ID, Kind: HeldResponse,
			Method: flow.Method, URL: flow.URL, Host: flow.Host, Src: flow.Src,
			Raw: raw,
		})
		if drop {
			return status, headers, body, true
		}
		if !bytes.Equal(edited, raw) {
			if er, ok := parseResponseRaw(edited); ok {
				status, headers, body = er.Status, er.Headers, er.Body
			}
		}
	}
	return status, headers, body, false
}

func (p *Proxy) wantsResponseHold(flow *Flow, status string, headers [][2]string, inScope bool) bool {
	return p.Manual.On() && p.Manual.InterceptResponses() && inScope &&
		p.IRules.ShouldInterceptResponse(flow, status, headers, inScope)
}
