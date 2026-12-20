package settings

import (
	"net/http"
	"slices"
	"sync/atomic"

	"rete/internal/model"

	"github.com/nanorele/gio/unit"
)

var BodyTextSize = unit.Sp(13)

const BaseUITextSize = 14

func ScaleMetric(m unit.Metric, s model.AppSettings) unit.Metric {
	if s.UITextSize > 0 {
		m.PxPerSp *= float32(s.UITextSize) / BaseUITextSize
	}
	if s.UIScale > 0 {
		m.PxPerDp *= s.UIScale
		m.PxPerSp *= s.UIScale
	}
	return m
}

const fallbackUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type RequestConfig struct {
	UserAgent      string
	DefaultHeaders []model.DefaultHeader
	AcceptEncoding string
	SendConnClose  bool
	Client         *http.Client
}

var requestConfig atomic.Pointer[RequestConfig]

func init() {
	requestConfig.Store(&RequestConfig{
		UserAgent:      fallbackUserAgent,
		AcceptEncoding: "gzip",
		Client:         buildHTTPClient(model.DefaultSettings()),
	})
}

func Request() *RequestConfig {
	return requestConfig.Load()
}

func UpdateRequest(change func(*RequestConfig)) (restore func()) {
	prev := requestConfig.Load()
	next := *prev
	next.DefaultHeaders = slices.Clone(prev.DefaultHeaders)
	change(&next)
	requestConfig.Store(&next)
	return func() { requestConfig.Store(prev) }
}

var (
	JSONIndent            = 2
	PreviewMaxMB          = 100
	LinkPreviewMaxMB      = 100
	SyntaxHighlightMaxMB  = 100
	RespBodyPad           = unit.Dp(4)
	DefaultMethod         = "GET"
	DefaultSplitRatio     = float32(0.5)
	AutoFormatJSON        = true
	AutoFormatJSONRequest = false
	StripJSONComments     = true
	TrimTrailingWS        = false
	BracketColorization   = true
	StackBreakpointDp     = 700
)

var persistentJar http.CookieJar
