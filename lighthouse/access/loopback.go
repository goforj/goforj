// Package access controls network access to the Lighthouse console and agents.
package access

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/goforj/web"
)

// LoopbackOnly hides Lighthouse unless both ends of the TCP connection are
// loopback addresses. The Host check also excludes external DNS names that
// resolve to loopback. A proxy must opt in to remote access explicitly.
func LoopbackOnly(next web.Handler) web.Handler {
	return func(r web.Context) error {
		if !directLoopback(r.Request()) {
			return r.NoContent(http.StatusNotFound)
		}
		return next(r)
	}
}

// directLoopback checks socket metadata supplied by net/http before any UI,
// login, API, or WebSocket handler can process the request.
func directLoopback(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !peer.Addr().Unmap().IsLoopback() {
		return false
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok || local == nil || !local.IP.IsLoopback() {
		return false
	}
	host := r.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	if len(host) > 1 && host[0] == '[' && host[len(host)-1] == ']' {
		host = host[1 : len(host)-1]
	}
	addr, _ := netip.ParseAddr(host)
	if !strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") && !addr.Unmap().IsLoopback() {
		return false
	}
	for name := range r.Header {
		name = strings.ToLower(name)
		if name == "forwarded" || name == "via" || name == "x-real-ip" || strings.HasPrefix(name, "x-forwarded-") {
			return false
		}
	}
	return true
}
