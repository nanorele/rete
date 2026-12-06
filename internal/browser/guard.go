package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// localGuard keeps the pages of an isolated profile away from the computer
// the browser runs on and from the network around it.
//
// A website has no business talking to a router's admin page, a database on
// localhost or a development server, yet a browser lets any page send them
// requests. Browsers have a defence of their own, but it judges a page by the
// address it was loaded from, and with the profile's forwarder in between
// every page appears to come from this very computer. The forwarder sees all
// traffic of the profile, so the line is drawn here instead.
//
// A request for a local address is let through when it is the person's own:
// they typed the address, or it comes from a page that is local itself.
// Everything else is refused, whatever name the address hides behind.
type localGuard struct {
	mu      sync.Mutex
	trusted map[string]bool
	// loopback is set once the person went to this computer under any of its
	// names. A tunnel says nothing about where it comes from, and a local
	// site and its own services are routinely spelled differently
	// (localhost, 127.0.0.1), so from then on they are all theirs to use.
	loopback bool
}

func newLocalGuard() *localGuard {
	return &localGuard{trusted: make(map[string]bool)}
}

var errLocalBlocked = errors.New("a website may not reach this computer or its local network")

// cgnat is the range providers hand out behind their own address translation:
// not routable from outside either.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// localIP reports whether an address belongs to this computer or to a network
// that cannot be reached from the internet.
func localIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
		ip.IsMulticast() || cgnat.Contains(ip)
}

// loopbackName reports whether a host is this computer by its very spelling.
func loopbackName(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// localName reports whether a host is local by its spelling alone: a local
// address written out, or a name that always means this computer.
func localName(host string) bool {
	return loopbackName(host) || localIP(net.ParseIP(host))
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		hostport = h
	}
	return strings.ToLower(strings.TrimSuffix(strings.Trim(hostport, "[]"), "."))
}

// trust records that the person went to a local host themselves.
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

func (g *localGuard) isTrusted(host string) bool {
	host = hostOnly(host)
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.trusted[host] || (g.loopback && loopbackName(host))
}

// initiator is the host of the page a request comes from, as far as the
// request tells.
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

// permits reports whether a request may reach target if target turns out to
// be a local address. The headers are those of the request, when it is one
// the forwarder can read; a tunnel has none.
func (g *localGuard) permits(target string, h http.Header) bool {
	if g == nil {
		return true
	}
	if h != nil {
		if from := initiator(h); from != "" {
			// A local page talks to local addresses as it pleases; any
			// other page does not.
			return localName(from) || g.isTrusted(from)
		}
		// The browser marks what the person asked for themselves: an
		// address typed in, a bookmark. A page cannot forge the mark.
		if strings.EqualFold(h.Get("Sec-Fetch-Site"), "none") {
			return true
		}
	}
	return g.isTrusted(target)
}

// dialer returns a dialer that connects to local addresses only when
// permitted. The check is made on the address actually connected to, so a
// name that resolves to a local address is treated as that address, whenever
// and however it starts doing so.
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

// writeBlocked answers a request the guard refused.
func writeBlocked(c net.Conn, target string) {
	body := fmt.Sprintf(`<!doctype html><meta charset="utf-8"><title>Blocked</title>
<body style="font:15px system-ui,sans-serif;margin:3em auto;max-width:34em;line-height:1.5">
<h3>Blocked by profile isolation</h3>
<p>A page tried to reach <b>%s</b>, an address on this computer or its local network.</p>
<p>To open it yourself, type the address into the address bar. To let pages of this profile reach local addresses, turn isolation off in the profile settings.</p>
</body>`, htmlEscape(target))
	_, _ = fmt.Fprintf(c, "HTTP/1.1 403 Forbidden\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// resolvesLocal reports whether a host name currently points at a local
// address.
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
