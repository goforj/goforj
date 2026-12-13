package forj

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestDevwatchReconnectBackoff keeps the reader, writer and reconnect loop from racing to dial.
func TestDevwatchReconnectBackoff(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var requests atomic.Int32
			started := make(chan struct{})
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 {
					close(started)
					<-release
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			s := &devwatchStreamer{url: "ws" + strings.TrimPrefix(server.URL, "http")}
			result := make(chan bool, 1)
			go func() { result <- s.ensureConn() }()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatal("did not dial")
			}
			concurrent := s.ensureConn()
			before := time.Now()
			close(release)
			if <-result || concurrent || s.ensureConn() || requests.Load() != 1 {
				t.Fatalf("expected a single failed dial, got %d attempts", requests.Load())
			}
			delay := time.Second
			if status == http.StatusUnauthorized {
				delay = 15 * time.Second
			}
			if s.dialing || s.nextDialAllowedAt.Before(before.Add(delay)) || s.nextDialAllowedAt.After(time.Now().Add(delay)) {
				t.Fatalf("unexpected retry state: dialing=%t retry=%v", s.dialing, s.nextDialAllowedAt)
			}
		})
	}
}
