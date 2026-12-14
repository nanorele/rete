package forward

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type localGuard struct {
	mu       sync.Mutex
	trusted  map[string]bool
	loopback bool
}

func newLocalGuard() *localGuard {
	return &localGuard{trusted: make(map[string]bool)}
}

var errLocalBlocked = errors.New("a website may not reach this computer or its local network")

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func localIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
		ip.IsMulticast() || cgnat.Contains(ip)
}

func loopbackName(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

func localName(host string) bool {
	return loopbackName(host) || localIP(net.ParseIP(host))
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		hostport = h
	}
	return strings.ToLower(strings.TrimSuffix(strings.Trim(hostport, "[]"), "."))
}

func (g *localGuard) trust(host string) {
	if g == nil || host == "" {
		return
	}
	host = hostOnly(host)
	g.mu.Lock()
	g.trusted[host] = true
	if loopbackName(host) {
		g.loopback = true
	}
	g.mu.Unlock()
}

func (g *localGuard) IsTrusted(host string) bool {
	host = hostOnly(host)
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.trusted[host] || (g.loopback && loopbackName(host))
}

func initiator(h http.Header) string {
	for _, name := range []string{"Origin", "Referer"} {
		v := h.Get(name)
		if v == "" || v == "null" {
			continue
		}
		if u, err := url.Parse(v); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	return ""
}

func (g *localGuard) permits(target string, h http.Header) bool {
	if g == nil {
		return true
	}
	if h != nil {
		if from := initiator(h); from != "" {
			return localName(from) || g.IsTrusted(from)
		}
		if strings.EqualFold(h.Get("Sec-Fetch-Site"), "none") {
			return true
		}
	}
	return g.IsTrusted(target)
}

func (g *localGuard) dialer(permitted bool) *net.Dialer {
	d := &net.Dialer{Timeout: forwardDialTimeout, KeepAlive: 30 * time.Second}
	if g == nil {
		return d
	}
	d.Control = func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			host = address
		}
		if i := strings.IndexByte(host, '%'); i >= 0 {
			host = host[:i]
		}
		if !permitted && localIP(net.ParseIP(host)) {
			return errLocalBlocked
		}
		return nil
	}
	return d
}

type permitKey struct{}

func writeBlocked(c net.Conn, target string) {
	body := `<!doctype html><meta charset="utf-8"><title>Blocked</title>
<body style="font:15px system-ui,sans-serif;margin:3em auto;max-width:34em;line-height:1.5">
<h3>Blocked by profile isolation</h3>
<p>A page tried to reach <b>` + htmlEscape(target) + `</b>, an address on this computer or its local network.</p>
<p>To open it yourself, type the address into the address bar. To let pages of this profile reach local addresses, turn isolation off in the profile settings.</p>
</body>`
	_, _ = io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

func resolvesLocal(ctx context.Context, host string) bool {
	if localName(host) {
		return true
	}
	if net.ParseIP(host) != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if localIP(a.IP) {
			return true
		}
	}
	return false
}
