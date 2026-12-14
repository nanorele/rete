package mitm

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"sync/atomic"
)

const relayChunk = 32 << 10

type inboundBody struct {
	data  []byte
	tail  io.Reader
	count atomic.Int64
}

func (b *inboundBody) streamed() bool { return b.tail != nil }

func (b *inboundBody) size() int64 { return int64(len(b.data)) + b.count.Load() }

func (b *inboundBody) Read(p []byte) (int, error) {
	n, err := b.tail.Read(p)
	b.count.Add(int64(n))
	return n, err
}

func readForwardBody(r io.Reader) ([]byte, io.Reader, error) {
	if r == nil {
		return nil, nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBodyForward+1))
	if err != nil {
		return data, nil, err
	}
	if int64(len(data)) > maxBodyForward {
		return data, r, nil
	}
	return data, nil, nil
}

func capturePrefix(data []byte) []byte {
	if len(data) > maxCaptureBody {
		return append([]byte(nil), data[:maxCaptureBody]...)
	}
	return data
}

func (p *Proxy) admitRequest(w io.Writer, req *http.Request, flow *Flow) (*inboundBody, bool) {
	data, tail, err := readForwardBody(req.Body)
	flow.ReqBody = capturePrefix(data)
	flow.ReqSize = int64(len(data))
	if err != nil {
		_ = req.Body.Close()
		flow.Error = "request body: " + err.Error()
		flow.StatusCode = http.StatusBadRequest
		flow.Status = "400 Bad Request"
		p.Store.Add(flow)
		p.markEnded(flow)
		writeStatus(w, http.StatusBadRequest, "request body: "+err.Error())
		return nil, false
	}
	if tail == nil {
		_ = req.Body.Close()
	}
	p.Store.Add(flow)
	return &inboundBody{data: data, tail: tail}, true
}

type outboundBody struct {
	reader io.Reader
	length int64
}

func (p *Proxy) shapeRequest(flow *Flow, req *http.Request, in *inboundBody, inScope bool) (method, requestURI string, headers [][2]string, out outboundBody, drop bool) {
	if !in.streamed() {
		var body []byte
		method, requestURI, headers, body, drop = p.processRequest(
			flow, req.Method, req.URL.RequestURI(), req.Proto, collectHeaders(req.Header), in.data, inScope)
		return method, requestURI, headers, outboundBody{reader: bytes.NewReader(body), length: int64(len(body))}, drop
	}
	if p.MR.enabledFor(MRRequest, MRBody) || (p.Manual.On() && inScope) {
		p.Store.Update(flow, func() { flow.BodyRulesSkipped = true })
	}
	method, requestURI, headers, drop = p.processRequestHead(
		flow, req.Method, req.URL.RequestURI(), req.Proto, collectHeaders(req.Header), inScope)
	return method, requestURI, headers, outboundBody{
		reader: io.MultiReader(bytes.NewReader(in.data), in),
		length: req.ContentLength,
	}, drop
}

func (p *Proxy) settleRequest(flow *Flow, in *inboundBody) {
	if !in.streamed() {
		return
	}
	p.Store.Update(flow, func() { flow.ReqSize = in.size() })
}

type clientSide struct {
	w      io.Writer
	http11 bool
	head   bool
	close  bool
}

func clientSideOf(w io.Writer, req *http.Request, forceClose bool) clientSide {
	return clientSide{
		w:      w,
		http11: req.ProtoAtLeast(1, 1),
		head:   req.Method == http.MethodHead,
		close:  forceClose || req.Close,
	}
}

func bodilessStatus(code int) bool {
	return (code >= 100 && code < 200) || code == http.StatusNoContent || code == http.StatusNotModified
}

const droppedResponse = "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"

func writeResponseHead(w io.Writer, status string, h http.Header) error {
	var b bytes.Buffer
	b.WriteString("HTTP/1.1 " + status + "\r\n")
	_ = h.Write(&b)
	b.WriteString("\r\n")
	_, err := w.Write(b.Bytes())
	return err
}

func (p *Proxy) relayResponse(cs clientSide, flow *Flow, resp *http.Response, inScope bool) bool {
	received := collectHeaders(resp.Header)
	headers := p.MR.ApplyHeaders(MRResponse, received)
	status := p.MR.ApplyFirstLine(MRResponse, resp.Status)
	bodiless := cs.head || bodilessStatus(resp.StatusCode)

	var data []byte
	var stream io.Reader = resp.Body
	buffered := bodiless
	if !bodiless && (p.wantsResponseHold(flow, status, headers, inScope) || p.MR.enabledFor(MRResponse, MRBody)) {
		read, tail, err := readForwardBody(resp.Body)
		if err != nil {
			p.Store.Update(flow, func() {
				flow.Status = status
				flow.StatusCode = statusCodeOf(status, resp.StatusCode)
				flow.RespHeaders = headers
				flow.RespBody = capturePrefix(read)
				flow.RespSize = int64(len(read))
				flow.Error = "response body: " + err.Error()
			})
			_, _ = io.WriteString(cs.w, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return false
		}
		if tail == nil {
			buffered, data = true, read
		} else {
			stream = io.MultiReader(bytes.NewReader(read), tail)
			p.Store.Update(flow, func() { flow.BodyRulesSkipped = true })
		}
	}
	if !buffered {
		return p.writeStreamed(cs, flow, resp, status, headers, stream)
	}

	status, headers, body, drop := p.processResponse(flow, resp.Status, resp.Proto, received, data, inScope)
	if drop {
		p.Store.Update(flow, func() { flow.Error = "response dropped" })
		_, _ = io.WriteString(cs.w, droppedResponse)
		return false
	}
	if bodiless {
		body = nil
	}
	return p.writeBuffered(cs, flow, resp, status, headers, body, bodiless)
}

func (p *Proxy) writeBuffered(cs clientSide, flow *Flow, resp *http.Response, status string, headers [][2]string, body []byte, bodiless bool) bool {
	p.Store.Update(flow, func() {
		flow.Status = status
		flow.StatusCode = statusCodeOf(status, resp.StatusCode)
		flow.RespHeaders = headers
		flow.RespBody = capturePrefix(body)
		flow.RespSize = int64(len(body))
	})
	out := pairsToHeader(headers)
	stripHopByHop(out)
	if !bodiless {
		out.Set("Content-Length", strconv.Itoa(len(body)))
	}
	if cs.close {
		out.Set("Connection", "close")
	}
	if err := writeResponseHead(cs.w, status, out); err != nil {
		return false
	}
	if len(body) > 0 {
		if _, err := cs.w.Write(body); err != nil {
			return false
		}
	}
	return !cs.close
}

func (p *Proxy) writeStreamed(cs clientSide, flow *Flow, resp *http.Response, status string, headers [][2]string, src io.Reader) bool {
	p.Store.Update(flow, func() {
		flow.Status = status
		flow.StatusCode = statusCodeOf(status, resp.StatusCode)
		flow.RespHeaders = headers
	})
	out := pairsToHeader(headers)
	stripHopByHop(out)
	chunked := false
	closeAfter := cs.close
	switch {
	case resp.ContentLength >= 0:
		out.Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	case cs.http11:
		out.Del("Content-Length")
		out.Set("Transfer-Encoding", "chunked")
		chunked = true
	default:
		out.Del("Content-Length")
		closeAfter = true
	}
	if closeAfter {
		out.Set("Connection", "close")
	}
	if err := writeResponseHead(cs.w, status, out); err != nil {
		return false
	}

	var captured []byte
	var total int64
	var upstreamErr, clientErr error
	buf := make([]byte, relayChunk)
	frame := make([]byte, 0, relayChunk+16)
	for upstreamErr == nil && clientErr == nil {
		n, err := src.Read(buf)
		if n > 0 {
			total += int64(n)
			if room := maxCaptureBody - len(captured); room > 0 {
				captured = append(captured, buf[:min(n, room)]...)
			}
			piece := buf[:n]
			if chunked {
				frame = strconv.AppendInt(frame[:0], int64(n), 16)
				frame = append(frame, '\r', '\n')
				frame = append(frame, piece...)
				piece = append(frame, '\r', '\n')
			}
			_, clientErr = cs.w.Write(piece)
		}
		if err == io.EOF {
			break
		}
		upstreamErr = err
	}
	if upstreamErr == nil && clientErr == nil && chunked {
		_, clientErr = io.WriteString(cs.w, "0\r\n\r\n")
	}
	p.Store.Update(flow, func() {
		flow.RespBody = captured
		flow.RespSize = total
		if upstreamErr != nil {
			flow.Error = "response body: " + upstreamErr.Error()
		}
	})
	return upstreamErr == nil && clientErr == nil && !closeAfter
}
