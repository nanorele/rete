package har

import (
	"encoding/json"
	"errors"
)

type wireEntry struct {
	StartedDateTime   string          `json:"startedDateTime"`
	Time              float64         `json:"time"`
	PageRef           string          `json:"pageref,omitempty"`
	ServerIPAddress   string          `json:"serverIPAddress,omitempty"`
	Request           wireRequest     `json:"request"`
	Response          wireResponse    `json:"response"`
	Cache             struct{}        `json:"cache"`
	Timings           wireTimings     `json:"timings"`
	WebSocketMessages []wireWSMessage `json:"_webSocketMessages,omitempty"`
}

type wireRequest struct {
	Method      string        `json:"method"`
	URL         string        `json:"url"`
	HTTPVersion string        `json:"httpVersion"`
	Cookies     []struct{}    `json:"cookies"`
	Headers     []wireHeader  `json:"headers"`
	QueryString []wireHeader  `json:"queryString"`
	PostData    *wirePostData `json:"postData,omitempty"`
	HeadersSize int64         `json:"headersSize"`
	BodySize    int64         `json:"bodySize"`
}

type wirePostData struct {
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
}

type wireResponse struct {
	Status      int          `json:"status"`
	StatusText  string       `json:"statusText"`
	HTTPVersion string       `json:"httpVersion"`
	Cookies     []struct{}   `json:"cookies"`
	Headers     []wireHeader `json:"headers"`
	Content     wireContent  `json:"content"`
	RedirectURL string       `json:"redirectURL"`
	HeadersSize int64        `json:"headersSize"`
	BodySize    int64        `json:"bodySize"`
}

type wireContent struct {
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text,omitempty"`
	Encoding string `json:"encoding,omitempty"`
}

type wireTimings struct {
	Send    float64 `json:"send"`
	Wait    float64 `json:"wait"`
	Receive float64 `json:"receive"`
}

type wireWSMessage struct {
	Type   string  `json:"type"`
	Time   float64 `json:"time"`
	Opcode int     `json:"opcode"`
	Data   string  `json:"data"`
}

type wirePage struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	StartedDateTime string   `json:"startedDateTime"`
	PageTimings     struct{} `json:"pageTimings"`
}

type wireCreator struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type wireLog struct {
	Version string       `json:"version"`
	Creator wireCreator  `json:"creator"`
	Browser *wireCreator `json:"browser,omitempty"`
	Pages   []wirePage   `json:"pages"`
	Entries []wireEntry  `json:"entries"`
}

func fromHeaders(in []Header) []wireHeader {
	out := make([]wireHeader, len(in))
	for i, h := range in {
		out[i] = wireHeader(h)
	}
	return out
}

func toWireEntry(e *Entry) wireEntry {
	w := wireEntry{
		StartedDateTime: e.StartedDateTime,
		Time:            e.Time,
		PageRef:         e.PageRef,
		ServerIPAddress: e.ServerIPAddress,
		Request: wireRequest{
			Method:      e.Request.Method,
			URL:         e.Request.URL,
			HTTPVersion: e.Request.HTTPVersion,
			Cookies:     []struct{}{},
			Headers:     fromHeaders(e.Request.Headers),
			QueryString: fromHeaders(e.Request.QueryString),
			HeadersSize: -1,
			BodySize:    e.Request.BodySize,
		},
		Response: wireResponse{
			Status:      e.Response.Status,
			StatusText:  e.Response.StatusText,
			HTTPVersion: e.Response.HTTPVersion,
			Cookies:     []struct{}{},
			Headers:     fromHeaders(e.Response.Headers),
			Content: wireContent{
				Size:     e.Response.Content.Size,
				MimeType: e.Response.Content.MimeType,
				Text:     e.Response.Content.Text,
				Encoding: e.Response.Content.Encoding,
			},
			RedirectURL: e.Response.RedirectURL,
			HeadersSize: -1,
			BodySize:    e.Response.BodySize,
		},
		Timings: wireTimings{Wait: e.Time},
	}
	if e.Request.PostData.Text != "" || e.Request.PostData.MimeType != "" {
		w.Request.PostData = &wirePostData{MimeType: e.Request.PostData.MimeType, Text: e.Request.PostData.Text}
	}
	for _, m := range e.WebSocketMessages {
		w.WebSocketMessages = append(w.WebSocketMessages, wireWSMessage(m))
	}
	return w
}

func fromWireEntry(w *wireEntry) Entry {
	e := Entry{
		StartedDateTime: w.StartedDateTime,
		Time:            w.Time,
		PageRef:         w.PageRef,
		ServerIPAddress: w.ServerIPAddress,
		Request: Request{
			Method:      w.Request.Method,
			URL:         w.Request.URL,
			HTTPVersion: w.Request.HTTPVersion,
			Headers:     toHeaders(w.Request.Headers),
			QueryString: toHeaders(w.Request.QueryString),
			BodySize:    w.Request.BodySize,
		},
		Response: Response{
			Status:      w.Response.Status,
			StatusText:  w.Response.StatusText,
			HTTPVersion: w.Response.HTTPVersion,
			Headers:     toHeaders(w.Response.Headers),
			RedirectURL: w.Response.RedirectURL,
			BodySize:    w.Response.BodySize,
			Content: Content{
				Size:     w.Response.Content.Size,
				MimeType: w.Response.Content.MimeType,
				Text:     w.Response.Content.Text,
				Encoding: w.Response.Content.Encoding,
			},
		},
	}
	if w.Request.PostData != nil {
		e.Request.PostData = PostData{MimeType: w.Request.PostData.MimeType, Text: w.Request.PostData.Text}
	}
	for _, m := range w.WebSocketMessages {
		e.WebSocketMessages = append(e.WebSocketMessages, WSMessage(m))
	}
	return e
}

// Marshal renders h as a HAR 1.2 document that Parse reads back.
func Marshal(h *HAR) ([]byte, error) {
	if h == nil {
		return nil, errors.New("har: nil document")
	}
	log := wireLog{
		Version: h.Version,
		Creator: wireCreator(h.Creator),
		Pages:   make([]wirePage, 0, len(h.Pages)),
		Entries: make([]wireEntry, 0, len(h.Entries)),
	}
	if log.Version == "" {
		log.Version = "1.2"
	}
	if h.Browser.Name != "" || h.Browser.Version != "" {
		b := wireCreator(h.Browser)
		log.Browser = &b
	}
	for _, p := range h.Pages {
		log.Pages = append(log.Pages, wirePage{ID: p.ID, Title: p.Title, StartedDateTime: p.StartedDateTime})
	}
	for i := range h.Entries {
		log.Entries = append(log.Entries, toWireEntry(&h.Entries[i]))
	}
	return json.MarshalIndent(struct {
		Log wireLog `json:"log"`
	}{log}, "", "  ")
}

// MarshalEntry renders one entry as a single-line JSON object, the record
// format of an append-only request journal.
func MarshalEntry(e *Entry) ([]byte, error) {
	if e == nil {
		return nil, errors.New("har: nil entry")
	}
	return json.Marshal(toWireEntry(e))
}

// ParseEntry reads back a record written by MarshalEntry.
func ParseEntry(data []byte) (Entry, error) {
	var w wireEntry
	if err := json.Unmarshal(data, &w); err != nil {
		return Entry{}, err
	}
	return fromWireEntry(&w), nil
}
