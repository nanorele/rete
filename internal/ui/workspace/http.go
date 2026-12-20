package workspace

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"rete/internal/model"
	"rete/internal/ui/binview"
	"rete/internal/ui/settings"
	"rete/pkg/charset"
	"rete/pkg/httpbody"
	"rete/pkg/syntax"
	"rete/pkg/textutil"

	"github.com/nanorele/gio/app"
)

type Timings struct {
	DNS      time.Duration
	Connect  time.Duration
	TLS      time.Duration
	TTFB     time.Duration
	Transfer time.Duration
}

type requestTrace struct {
	mu         sync.Mutex
	timings    Timings
	dnsStart   time.Time
	tlsStart   time.Time
	firstByte  time.Time
	connStarts map[string]time.Time
	connected  bool
}

func newRequestTrace() *requestTrace {
	return &requestTrace{connStarts: map[string]time.Time{}}
}

func (tr *requestTrace) attach(ctx context.Context) context.Context {
	trace := &httptrace.ClientTrace{
		GetConn: func(string) {
			tr.mu.Lock()
			tr.connected = false
			clear(tr.connStarts)
			tr.dnsStart = time.Time{}
			tr.tlsStart = time.Time{}
			tr.mu.Unlock()
		},
		DNSStart: func(httptrace.DNSStartInfo) {
			tr.mu.Lock()
			tr.dnsStart = time.Now()
			tr.mu.Unlock()
		},
		DNSDone: func(httptrace.DNSDoneInfo) {
			tr.mu.Lock()
			if !tr.dnsStart.IsZero() {
				tr.timings.DNS += time.Since(tr.dnsStart)
				tr.dnsStart = time.Time{}
			}
			tr.mu.Unlock()
		},
		ConnectStart: func(network, addr string) {
			tr.mu.Lock()
			tr.connStarts[network+" "+addr] = time.Now()
			tr.mu.Unlock()
		},
		ConnectDone: func(network, addr string, err error) {
			tr.mu.Lock()
			started, ok := tr.connStarts[network+" "+addr]
			if ok && err == nil && !tr.connected {
				tr.connected = true
				tr.timings.Connect += time.Since(started)
			}
			tr.mu.Unlock()
		},
		TLSHandshakeStart: func() {
			tr.mu.Lock()
			tr.tlsStart = time.Now()
			tr.mu.Unlock()
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			tr.mu.Lock()
			if !tr.tlsStart.IsZero() && err == nil {
				tr.timings.TLS += time.Since(tr.tlsStart)
			}
			tr.tlsStart = time.Time{}
			tr.mu.Unlock()
		},
		GotFirstResponseByte: func() {
			tr.mu.Lock()
			tr.firstByte = time.Now()
			tr.mu.Unlock()
		},
	}
	return httptrace.WithClientTrace(ctx, trace)
}

func (tr *requestTrace) snapshot(start time.Time) Timings {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	t := tr.timings
	if !tr.firstByte.IsZero() {
		t.TTFB = tr.firstByte.Sub(start)
		t.Transfer = time.Since(tr.firstByte)
	}
	return t
}

func formatTimings(t Timings) string {
	parts := make([]string, 0, 5)
	add := func(label string, d time.Duration) {
		if d > 0 {
			parts = append(parts, label+" "+d.Round(time.Millisecond).String())
		}
	}
	add("DNS", t.DNS)
	add("Connect", t.Connect)
	add("TLS", t.TLS)
	add("TTFB", t.TTFB)
	add("Transfer", t.Transfer)
	return strings.Join(parts, " | ")
}

func decompressBody(resp *http.Response) io.ReadCloser {
	return httpbody.DecompressBody(resp)
}

func (t *RequestTab) CancelRequest() {
	if t.cancelFn != nil {
		t.cancelFn()
		t.cancelFn = nil
	}
	if t.Method == MethodWS && t.WS != nil && t.WS.State() == WSStateConnecting {
		t.WSDisconnect()
	}
}

func CleanupOrphanRespTmp() {
	dir := os.TempDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "rete-resp-") || !strings.HasSuffix(name, ".tmp") {
			continue
		}
		full := filepath.Join(dir, name)
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if fi.ModTime().Before(cutoff) {
			_ = os.Remove(full)
		}
	}
}

func (t *RequestTab) cleanupRespFile() {
	t.FileSaveMu.Lock()
	select {
	case w := <-t.FileSaveChan:
		if w != nil {
			_ = w.Close()
		}
	default:
	}
	t.FileSaveMu.Unlock()

	select {
	case resp := <-t.responseChan:
		if resp.respFile != "" {
			_ = os.Remove(resp.respFile)
		}
	default:
	}

	if t.respFile != "" {
		_ = os.Remove(t.respFile)
		t.respFile = ""
	}
	if t.reqWidthTimer != nil {
		t.reqWidthTimer.Stop()
		t.reqWidthTimer = nil
	}
	if t.respWidthTimer != nil {
		t.respWidthTimer.Stop()
		t.respWidthTimer = nil
	}
	if t.reqHeightTimer != nil {
		t.reqHeightTimer.Stop()
		t.reqHeightTimer = nil
	}
	if t.respHeightTimer != nil {
		t.respHeightTimer.Stop()
		t.respHeightTimer = nil
	}
}

func (t *RequestTab) MarkClosed() {
	t.FileSaveMu.Lock()
	t.Closed.Store(true)
	t.FileSaveMu.Unlock()
	t.cleanupRespFile()
	if t.BaseState.valid && t.BaseState.respFile != "" {
		_ = os.Remove(t.BaseState.respFile)
		t.BaseState.respFile = ""
	}
	if t.WS != nil {
		t.WS.markClosed()
	}
	if t.Run != nil {
		t.Run.stop()
	}
}

func (t *RequestTab) buildBody(ctx context.Context, env map[string]string) (io.Reader, string, error) {
	if t.Method == MethodGraphQL {
		return t.buildGraphQLBody(env)
	}
	switch t.BodyType {
	case model.BodyNone:
		return nil, "", nil

	case model.BodyURLEncoded:
		return strings.NewReader(urlEncodedBody(t.urlEncodedSnapshot(), env)), "application/x-www-form-urlencoded", nil

	case model.BodyFormData:
		snap := t.formSnapshot()
		for i := range snap {
			snap[i].key = strings.TrimSpace(processTemplate(snap[i].key, env))
			snap[i].value = processTemplate(snap[i].value, env)
		}
		pr, pw := io.Pipe()
		mw := multipart.NewWriter(pw)
		go func() {
			defer func() {
				if err := mw.Close(); err != nil {
					pw.CloseWithError(err)
					return
				}
				_ = pw.Close()
			}()
			for _, p := range snap {
				select {
				case <-ctx.Done():
					pw.CloseWithError(ctx.Err())
					return
				default:
				}
				if p.key == "" {
					continue
				}
				if p.kind == model.FormPartFile {
					if p.filePath == "" {
						continue
					}
					f, err := os.Open(p.filePath)
					if err != nil {
						pw.CloseWithError(err)
						return
					}
					w, err := mw.CreateFormFile(p.key, filepath.Base(p.filePath))
					if err != nil {
						_ = f.Close()
						pw.CloseWithError(err)
						return
					}
					if _, err := io.Copy(w, f); err != nil {
						_ = f.Close()
						pw.CloseWithError(err)
						return
					}
					_ = f.Close()
					continue
				}
				if err := writeFormField(mw, p.key, p.value, p.contentType); err != nil {
					pw.CloseWithError(err)
					return
				}
			}
		}()
		return pr, mw.FormDataContentType(), nil

	case model.BodyBinary:
		if t.BinaryFilePath == "" {
			return nil, "", errors.New("binary body: no file selected")
		}
		f, err := os.Open(t.BinaryFilePath)
		if err != nil {
			return nil, "", err
		}
		return f, binaryContentType(t.BinaryFilePath), nil
	}

	return strings.NewReader(renderRawBody(t.ReqEditor.Text(), env, currentRawBodyOpts())), "", nil
}

type formPartSnap struct {
	kind     model.FormPartKind
	key      string
	value    string
	filePath string
	data     []byte

	contentType string
}

func (t *RequestTab) formSnapshot() []formPartSnap {
	snap := make([]formPartSnap, 0, len(t.FormParts))
	for _, p := range t.FormParts {
		if p.Disabled {
			continue
		}
		snap = append(snap, formPartSnap{
			kind:        p.Kind,
			key:         p.Key.Text(),
			value:       p.Value.Text(),
			filePath:    p.FilePath,
			contentType: p.ContentType,
		})
	}
	return snap
}

func (t *RequestTab) urlEncodedSnapshot() [][2]string {
	out := make([][2]string, 0, len(t.URLEncoded))
	for _, p := range t.URLEncoded {
		if p.Disabled {
			continue
		}
		out = append(out, [2]string{p.Key.Text(), p.Value.Text()})
	}
	return out
}

func urlEncodedBody(pairs [][2]string, env map[string]string) string {
	vals := url.Values{}
	for _, p := range pairs {
		k := strings.TrimSpace(processTemplate(p[0], env))
		if k == "" {
			continue
		}
		vals.Add(k, processTemplate(p[1], env))
	}
	return vals.Encode()
}

func binaryContentType(path string) string {
	if ct := mime.TypeByExtension(filepath.Ext(path)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

const multipartAutoContentType = "multipart/form-data; boundary=<generated>"

func (t *RequestTab) contentTypeForced() bool {
	return t.Method != MethodGraphQL && t.BodyType == model.BodyFormData
}

func (t *RequestTab) forcedContentType(ct string) string {
	if t.contentTypeForced() {
		return ct
	}
	return ""
}

func (t *RequestTab) headerOverridden(h *HeaderItem) bool {
	return t.contentTypeForced() && !h.IsGenerated && strings.EqualFold(strings.TrimSpace(h.Key.Text()), "Content-Type")
}

func (t *RequestTab) pinnedAutoHeader(h *HeaderItem) bool {
	return t.contentTypeForced() && strings.EqualFold(h.LastAutoKey, "Content-Type")
}

type rawBodyOpts struct {
	trimWS        bool
	stripComments bool
	autoFormat    bool
	indent        int
}

func currentRawBodyOpts() rawBodyOpts {
	return rawBodyOpts{
		trimWS:        settings.TrimTrailingWS,
		stripComments: settings.StripJSONComments,
		autoFormat:    settings.AutoFormatJSONRequest,
		indent:        settings.JSONIndent,
	}
}

func renderRawBody(raw string, env map[string]string, o rawBodyOpts) string {
	reqBody := bodyReplacer.Replace(raw)
	reqBody = processTemplate(reqBody, env)
	if o.trimWS {
		reqBody = trimTrailingWhitespace(reqBody)
	}
	if o.stripComments {
		strippedBody := textutil.StripJSONComments(reqBody)
		if json.Valid([]byte(strippedBody)) {
			reqBody = strippedBody
		}
	}
	if o.autoFormat && json.Valid([]byte(reqBody)) {
		var v interface{}
		if err := json.Unmarshal([]byte(reqBody), &v); err == nil {
			indent := o.indent
			if indent < 0 {
				indent = 2
			}
			pad := strings.Repeat(" ", indent)
			if formatted, err := json.MarshalIndent(v, "", pad); err == nil {
				reqBody = string(formatted)
			}
		}
	}
	return reqBody
}

func (t *RequestTab) hasRawBody() bool {
	if t.Method == MethodGraphQL {
		return false
	}
	switch t.BodyType {
	case model.BodyNone, model.BodyURLEncoded, model.BodyFormData, model.BodyBinary:
		return false
	}
	return true
}

type requestPlan struct {
	req     *http.Request
	ctx     context.Context
	cancel  context.CancelFunc
	rawBody func() string
}

func (p *requestPlan) attachBody() {
	if p.rawBody == nil {
		return
	}
	body := p.rawBody()
	p.rawBody = nil
	if body == "" {
		p.req.ContentLength = 0
		p.req.Body = http.NoBody
		p.req.GetBody = func() (io.ReadCloser, error) { return http.NoBody, nil }
		return
	}
	p.req.ContentLength = int64(len(body))
	p.req.Body = io.NopCloser(strings.NewReader(body))
	p.req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(body)), nil }
}

func trimTrailingWhitespace(s string) string {
	return textutil.TrimTrailingWhitespace(s)
}

func (t *RequestTab) prepareRequest(parent context.Context, env map[string]string) (*http.Request, context.Context, context.CancelFunc, error) {
	p, err := t.planRequest(parent, env)
	if err != nil {
		return nil, nil, nil, err
	}
	p.attachBody()
	return p.req, p.ctx, p.cancel, nil
}

func (t *RequestTab) planRequest(parent context.Context, env map[string]string) (*requestPlan, error) {
	urlRaw := strings.ReplaceAll(t.URLInput.Text(), "\n", "")
	urlRaw = strings.ReplaceAll(urlRaw, "\t", "")
	urlRaw = strings.TrimSpace(textutil.SanitizeText(urlRaw))
	rawURL := processTemplate(urlRaw, env)

	if rawURL == "" {
		return nil, errors.New("empty URL")
	}
	rawURL = withHTTPScheme(rawURL)
	rawURL = strings.ReplaceAll(rawURL, " ", "%20")

	if parent == nil {
		parent = context.Background()
	}
	if _, err := http.NewRequestWithContext(parent, t.httpMethod(), rawURL, nil); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)

	plan := &requestPlan{ctx: ctx, cancel: cancel}
	var bodyReader io.Reader
	var explicitContentType string
	if t.hasRawBody() {
		raw, opts := t.ReqEditor.Text(), currentRawBodyOpts()
		plan.rawBody = func() string { return renderRawBody(raw, env, opts) }
	} else {
		var buildErr error
		bodyReader, explicitContentType, buildErr = t.buildBody(ctx, env)
		if buildErr != nil {
			cancel()
			return nil, buildErr
		}
	}
	req, err := http.NewRequestWithContext(ctx, t.httpMethod(), rawURL, bodyReader)
	if err != nil {
		closeBodyReader(bodyReader)
		cancel()
		return nil, err
	}
	plan.req = req

	t.UpdateSystemHeaders()
	for _, h := range t.Headers {
		k := strings.TrimSpace(processTemplate(h.Key.Text(), env))
		v := strings.TrimSpace(processTemplate(h.Value.Text(), env))
		if k != "" {
			addRequestHeader(req, k, v)
		}
	}
	if av := t.authHeaderValue(env); av != "" {
		req.Header.Set("Authorization", av)
	}
	if cv := t.cookieHeaderValue(env); cv != "" {
		req.Header.Set("Cookie", cv)
	}
	applyDefaultHeaders(req, env)
	if ct := t.forcedContentType(explicitContentType); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if t.suppressedAuto["user-agent"] && req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "")
	}
	applyTransportSettings(req)
	return plan, nil
}

func addRequestHeader(req *http.Request, k, v string) {
	if strings.EqualFold(k, "Host") {
		if v != "" {
			req.Host = v
		}
		return
	}
	req.Header.Add(k, v)
}

func applyDefaultHeaders(req *http.Request, env map[string]string) {
	for _, dh := range settings.Request().DefaultHeaders {
		k := strings.TrimSpace(dh.Key)
		if k == "" {
			continue
		}
		if strings.EqualFold(k, "Host") {
			if v := strings.TrimSpace(processTemplate(dh.Value, env)); v != "" && req.URL != nil && req.Host == req.URL.Host {
				req.Host = v
			}
			continue
		}
		if req.Header.Get(k) != "" {
			continue
		}
		req.Header.Set(k, processTemplate(dh.Value, env))
	}
}

func closeBodyReader(r io.Reader) {
	if c, ok := r.(io.Closer); ok {
		_ = c.Close()
	}
}

func applyTransportSettings(req *http.Request) {
	if ae := strings.TrimSpace(settings.Request().AcceptEncoding); ae != "" && req.Header.Get("Accept-Encoding") == "" {
		req.Header.Set("Accept-Encoding", ae)
	}
	if settings.Request().SendConnClose {
		req.Close = true
		if req.Header.Get("Connection") == "" {
			req.Header.Set("Connection", "close")
		}
	}
}

func (t *RequestTab) drainAppendChan() {
	for {
		select {
		case <-t.appendChan:
		default:
			return
		}
	}
}

func (t *RequestTab) advanceRequestID() (tabResponse, bool) {
	t.respMu.Lock()
	defer t.respMu.Unlock()
	t.requestID.Add(1)
	select {
	case prev := <-t.responseChan:
		return prev, true
	default:
	}
	return tabResponse{}, false
}

func (t *RequestTab) beginRequest() {
	t.CancelRequest()
	if prev, ok := t.advanceRequestID(); ok && prev.respFile != "" {
		_ = os.Remove(prev.respFile)
	}
	t.drainAppendChan()
	select {
	case <-t.previewChan:
	default:
	}
	t.previewLoading.Store(false)
	t.resetCopy()
	t.jsonFmtState = &JSONFormatterState{}
	t.Status = "Sending..."
	t.ErrDetailsOpen = false
	t.RespEditor.SetText("")
	t.invalidateSearchCache()
	t.isRequesting = true
	t.respSize = 0
	t.respIsJSON = false
	t.respBinary = false
	t.respContentType = ""
	t.downloadedBytes.Store(0)
	t.cleanupRespFile()
	t.PreviewEnabled = true
	t.SaveToFilePath = ""
	t.SuggestedFile = ""
	t.previewLoaded.Store(0)
}

func (t *RequestTab) sendResponse(_ context.Context, resp tabResponse) bool {
	t.respMu.Lock()
	defer t.respMu.Unlock()
	if resp.requestID != t.requestID.Load() {
		return false
	}
	if t.Closed.Load() {
		return false
	}
	select {
	case prev := <-t.responseChan:
		if prev.respFile != "" && prev.respFile != resp.respFile {
			_ = os.Remove(prev.respFile)
		}
	default:
	}
	select {
	case t.responseChan <- resp:
		return true
	default:
		return false
	}
}

const maxStreamPreview = 512 * 1024

const charsetSniffWindow = 4096

func (t *RequestTab) streamResponse(ctx context.Context, reqID uint64, body io.Reader, dest io.Writer, win *app.Window, livePreview bool, contentType string) (int64, error) {
	bufp := streamBufPool.Get().(*[]byte)
	buf := *bufp
	defer streamBufPool.Put(bufp)
	var total int64
	var previewSent int64
	var previewTail []byte

	decoder := charset.CharsetDecoder(contentType)
	var decodeBuf []byte
	if decoder != nil {
		decodeBuf = make([]byte, 0, maxStreamPreview)
	}

	sniffPending := decoder == nil && charset.CharsetFromContentType(contentType) == ""
	var sniffBuf []byte
	isBinary := false

	var liveFmtState *JSONFormatterState
	liveFmtChecked := false
	formatLive := func(chunk string) string {
		if !liveFmtChecked {
			if chunk == "" {
				return chunk
			}
			liveFmtChecked = true
			if settings.AutoFormatJSON &&
				(looksLikeJSON([]byte(chunk)) || syntax.Detect(contentType, nil) == syntax.LangJSON) {
				liveFmtState = &JSONFormatterState{}
			}
		}
		if liveFmtState == nil || chunk == "" {
			return chunk
		}
		return formatJSON([]byte(chunk), liveFmtState)
	}

	flushUTF8 := func(data []byte, isLast bool) {
		if len(previewTail) > 0 {
			merged := make([]byte, 0, len(previewTail)+len(data))
			merged = append(merged, previewTail...)
			merged = append(merged, data...)
			data = merged
			previewTail = previewTail[:0]
		}
		end := len(data)
		if !isLast {
			for end > 0 && len(data)-end < 4 {
				r, size := utf8.DecodeLastRune(data[:end])
				if r != utf8.RuneError || size > 1 {
					break
				}
				if size == 0 {
					break
				}
				end--
			}
			if end < len(data) {
				previewTail = append(previewTail[:0], data[end:]...)
			}
		}
		chunk := formatLive(textutil.SanitizeBytes(data[:end]))
		select {
		case t.appendChan <- appendChunk{requestID: reqID, text: chunk}:
		default:
		}
	}

	commitSniff := func(isLast bool) {
		sniffPending = false
		if len(sniffBuf) == 0 {
			return
		}
		dec := charset.CharsetDecoderForBody(sniffBuf, contentType)
		if dec == nil && binview.IsBinary(sniffBuf, contentType) {
			isBinary = true
			sniffBuf = nil
			return
		}
		if dec != nil {
			decoder = dec
			decodeBuf = make([]byte, 0, maxStreamPreview)
			decodeBuf = append(decodeBuf, sniffBuf...)
		} else {
			flushUTF8(sniffBuf, isLast)
		}
		sniffBuf = nil
	}

	lastUpdate := time.Now()
	for {
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}
		n, readErr := body.Read(buf)
		if n > 0 {
			if _, wErr := dest.Write(buf[:n]); wErr != nil {
				return total, wErr
			}
			total += int64(n)
			t.downloadedBytes.Store(total)

			if livePreview && !isBinary && previewSent < maxStreamPreview {
				sendN := int64(n)
				if previewSent+sendN > maxStreamPreview {
					sendN = maxStreamPreview - previewSent
				}
				switch {
				case sniffPending:
					sniffBuf = append(sniffBuf, buf[:sendN]...)
					previewSent += sendN
					done := len(sniffBuf) >= charsetSniffWindow || readErr != nil || previewSent >= maxStreamPreview
					if done {
						commitSniff(previewSent >= maxStreamPreview || readErr != nil)
					}
				case decoder != nil:
					decodeBuf = append(decodeBuf, buf[:sendN]...)
					previewSent += sendN
				default:
					isLast := previewSent+sendN >= maxStreamPreview || readErr != nil
					flushUTF8(buf[:sendN], isLast)
					previewSent += sendN
				}
			}

			if time.Since(lastUpdate) > 250*time.Millisecond {
				lastUpdate = time.Now()
				win.Invalidate()
			}
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return total, ctx.Err()
			}
			break
		}
	}

	if sniffPending {
		commitSniff(true)
	}

	if decoder != nil && len(decodeBuf) > 0 {
		decoded, _ := decoder.Bytes(decodeBuf)
		chunk := formatLive(textutil.SanitizeBytes(decoded))
		select {
		case t.appendChan <- appendChunk{requestID: reqID, text: chunk}:
		default:
		}
	}
	return total, nil
}

func (t *RequestTab) ExecuteRequest(parent context.Context, win *app.Window, env map[string]string) {
	t.beginRequest()

	plan, err := t.planRequest(parent, env)
	if err != nil {
		t.Status = "Error: " + err.Error()
		t.isRequesting = false
		win.Invalidate()
		return
	}
	ctx, cancel := plan.ctx, plan.cancel
	trace := newRequestTrace()
	plan.req = plan.req.WithContext(trace.attach(plan.req.Context()))
	t.cancelFn = cancel
	reqID := t.requestID.Load()
	fmtState := t.jsonFmtState
	binMode := t.RespBin.Mode

	go func() {
		var tmpPath string
		cleanup := true
		defer func() {
			if cleanup && tmpPath != "" {
				_ = os.Remove(tmpPath)
			}
			win.Invalidate()
		}()

		plan.attachBody()
		req := plan.req
		start := time.Now()
		resp, err := settings.Request().Client.Do(req)
		if err != nil {
			status := "Error: " + err.Error()
			if ctx.Err() == context.Canceled {
				status = "Cancelled"
			}
			t.sendResponse(ctx, tabResponse{requestID: reqID, status: status})
			return
		}
		body := decompressBody(resp)
		defer func() { _ = body.Close() }()

		tmpFile, err := os.CreateTemp("", "rete-resp-*.tmp")
		if err != nil {
			t.sendResponse(ctx, tabResponse{requestID: reqID, status: "Error: " + err.Error()})
			return
		}
		tmpPath = tmpFile.Name()

		contentType := resp.Header.Get("Content-Type")
		total, sErr := t.streamResponse(ctx, reqID, body, tmpFile, win, true, contentType)
		_ = tmpFile.Close()
		timings := trace.snapshot(start)

		if sErr != nil {
			status := "Error: " + sErr.Error()
			if ctx.Err() == context.Canceled {
				status = "Cancelled"
			}
			t.sendResponse(ctx, tabResponse{requestID: reqID, status: status})
			return
		}

		duration := time.Since(start)
		display, loaded, isJSON, isBin := loadPreviewFromFile(tmpPath, total, fmtState, contentType, binMode)
		statusText := resp.Status + "  " + duration.Round(time.Millisecond).String() + "  " + formatSize(total)
		filename := httpbody.ParseContentDispositionFilename(resp.Header.Get("Content-Disposition"))

		if t.sendResponse(ctx, tabResponse{
			requestID:     reqID,
			status:        statusText,
			body:          display,
			respSize:      total,
			respFile:      tmpPath,
			previewLoaded: loaded,
			isJSON:        isJSON,
			binary:        isBin,
			contentType:   contentType,
			filename:      filename,
			timings:       timings,
		}) {
			cleanup = false
		}
	}()
}

func (t *RequestTab) ExecuteRequestToFile(parent context.Context, win *app.Window, env map[string]string, dest io.WriteCloser) {
	t.beginRequest()
	t.PreviewEnabled = false

	plan, err := t.planRequest(parent, env)
	if err != nil {
		t.Status = "Error: " + err.Error()
		t.isRequesting = false
		_ = dest.Close()
		win.Invalidate()
		return
	}
	if f, ok := dest.(*os.File); ok {
		t.SaveToFilePath = f.Name()
	}
	ctx, cancel := plan.ctx, plan.cancel
	trace := newRequestTrace()
	plan.req = plan.req.WithContext(trace.attach(plan.req.Context()))
	t.cancelFn = cancel
	reqID := t.requestID.Load()

	go func() {
		var tmpPath string
		cleanup := true
		defer func() {
			if cleanup && tmpPath != "" {
				_ = os.Remove(tmpPath)
			}
			_ = dest.Close()
			win.Invalidate()
		}()

		plan.attachBody()
		req := plan.req
		start := time.Now()
		resp, err := settings.Request().Client.Do(req)
		if err != nil {
			status := "Error: " + err.Error()
			if ctx.Err() == context.Canceled {
				status = "Cancelled"
			}
			t.sendResponse(ctx, tabResponse{requestID: reqID, status: status})
			return
		}
		body := decompressBody(resp)
		defer func() { _ = body.Close() }()

		tmpFile, tmpErr := os.CreateTemp("", "rete-resp-*.tmp")
		var writer io.Writer = dest
		if tmpErr == nil {
			writer = io.MultiWriter(dest, tmpFile)
		}

		total, sErr := t.streamResponse(ctx, reqID, body, writer, win, false, resp.Header.Get("Content-Type"))
		timings := trace.snapshot(start)

		if tmpFile != nil {
			_ = tmpFile.Close()
			if sErr == nil {
				tmpPath = tmpFile.Name()
			} else {
				_ = os.Remove(tmpFile.Name())
			}
		}

		if sErr != nil {
			status := "Error: " + sErr.Error()
			if ctx.Err() == context.Canceled {
				status = "Cancelled"
			}
			t.sendResponse(ctx, tabResponse{requestID: reqID, status: status})
			return
		}

		duration := time.Since(start)
		statusText := resp.Status + "  " + duration.Round(time.Millisecond).String() + "  " + formatSize(total) + "  Saved to file"
		filename := httpbody.ParseContentDispositionFilename(resp.Header.Get("Content-Disposition"))
		if t.sendResponse(ctx, tabResponse{
			requestID:   reqID,
			status:      statusText,
			respSize:    total,
			filename:    filename,
			timings:     timings,
			respFile:    tmpPath,
			contentType: resp.Header.Get("Content-Type"),
		}) {
			cleanup = false
		}
	}()
}

func (t *RequestTab) loadPreviewForSavedFile() {
	if t.respFile == "" || t.respSize == 0 {
		return
	}
	if !t.previewLoading.CompareAndSwap(false, true) {
		return
	}
	t.PreviewEnabled = true
	t.jsonFmtState = &JSONFormatterState{}

	filePath := t.respFile
	totalSize := t.respSize
	state := t.jsonFmtState
	win := t.window
	contentType := t.respContentType
	reqID := t.requestID.Load()
	binMode := t.RespBin.Mode

	go func() {
		display, loaded, isJSON, isBin := loadPreviewFromFile(filePath, totalSize, state, contentType, binMode)
		select {
		case <-t.previewChan:
		default:
		}
		t.previewChan <- previewResult{requestID: reqID, body: display, previewLoaded: loaded, isJSON: isJSON, binary: isBin}
		if win != nil {
			win.Invalidate()
		}
	}()
}

func withHTTPScheme(raw string) string {
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		return raw
	case strings.HasPrefix(lower, "ws://"):
		return "http://" + raw[len("ws://"):]
	case strings.HasPrefix(lower, "wss://"):
		return "https://" + raw[len("wss://"):]
	}
	return "http://" + raw
}
