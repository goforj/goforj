package lighthouse

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestAgentCancellationClosesIdleSession verifies shutdown without another message from the console.
func TestAgentCancellationClosesIdleSession(t *testing.T) {
	registered := make(chan struct{})
	peerClosed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var upgrader websocket.Upgrader
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		var frame EncryptedMessage
		if err := conn.ReadJSON(&frame); err != nil {
			t.Error(err)
			return
		}
		close(registered)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				close(peerClosed)
				return
			}
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	agent := NewAgent(AgentConfig{URL: "ws" + strings.TrimPrefix(server.URL, "http"), Source: "jobs", Secret: "test"})
	done := make(chan error, 1)
	go func() { done <- agent.Start(ctx) }()
	select {
	case <-registered:
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not register")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("agent stayed connected after cancellation")
	}
	select {
	case <-peerClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not see the session close")
	}
}
