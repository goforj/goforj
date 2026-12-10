package access

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestDirectLoopback verifies the HTTP authority and both kernel-provided TCP endpoints.
func TestDirectLoopback(t *testing.T) {
	for _, tc := range []struct {
		name, peer, local, host, proxyHeader string
		want                                 bool
	}{
		{"IPv4", "127.0.0.1:54321", "127.0.0.1", "localhost:3000", "", true},
		{"assigned local IP", "127.1.2.3:54321", "127.1.2.4", "127.1.2.4:3000", "", true},
		{"IPv6", "[::1]:54321", "::1", "[::1]:3000", "", true},
		{"IPv6 default port", "[::1]:54321", "::1", "[::1]", "", true},
		{"absolute local name", "127.0.0.1:54321", "127.0.0.1", "LOCALHOST.", "", true},
		{"mapped peer", "[::ffff:127.0.0.1]:54321", "::1", "localhost", "", true},
		{"remote peer", "192.0.2.1:54321", "127.0.0.1", "localhost", "", false},
		{"missing peer", "", "127.0.0.1", "localhost", "", false},
		{"public interface", "127.0.0.1:54321", "192.0.2.2", "localhost", "", false},
		{"missing listener", "127.0.0.1:54321", "", "localhost", "", false},
		{"external hostname", "127.0.0.1:54321", "127.0.0.1", "console.example", "", false},
		{"external IP", "127.0.0.1:54321", "127.0.0.1", "192.0.2.2", "", false},
		{"forwarded", "127.0.0.1:54321", "127.0.0.1", "localhost", "Forwarded", false},
		{"forwarded address", "127.0.0.1:54321", "127.0.0.1", "localhost", "X-Forwarded-For", false},
		{"forwarded host", "127.0.0.1:54321", "127.0.0.1", "localhost", "X-Forwarded-Host", false},
		{"real IP", "127.0.0.1:54321", "127.0.0.1", "localhost", "X-Real-IP", false},
		{"proxy hop", "127.0.0.1:54321", "127.0.0.1", "localhost", "Via", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/lighthouse", nil)
			req.RemoteAddr, req.Host = tc.peer, tc.host
			if tc.local != "" {
				req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(tc.local)}))
			}
			if tc.proxyHeader != "" {
				req.Header.Set(tc.proxyHeader, "127.0.0.1")
			}
			if directLoopback(req) != tc.want {
				t.Fatalf("loopback access: want %t", tc.want)
			}
		})
	}
}
