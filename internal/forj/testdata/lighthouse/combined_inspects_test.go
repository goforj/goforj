// Package inspects verifies the generated manager against real Lighthouse agents.
package inspects

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/combined/internal/runtime"
	"github.com/goforj/goforj/lighthouse"
	"github.com/goforj/web"
	"github.com/goforj/web/adapter/echoweb"
	"github.com/gorilla/websocket"
)

type discardLogs struct{}

// AddLighthouseSink leaves log traffic out of the inspect-only fixture.
func (discardLogs) AddLighthouseSink(func(lighthouse.LogEntry)) {}

// TestCombinedInspectRouting verifies the persisted identity for each independently started runtime.
func TestCombinedInspectRouting(t *testing.T) {
	for _, order := range [][]string{{"http", "jobs", "scheduler"}, {"scheduler", "jobs", "http"}} {
		t.Run(strings.Join(order, "-"), func(t *testing.T) {
			t.Setenv("FORJ_APP", "demo")
			t.Setenv("LIGHTHOUSE_SECRET", "inspect-fixture")
			t.Setenv("LIGHTHOUSE_INSPECT_FLUSH_INTERVAL", "10ms")
			t.Setenv("LIGHTHOUSE_INSPECT_SAMPLE_RATE", "1")
			manager := newTestManager(t)
			hub := lighthouse.NewHub()
			router, err := echoweb.NewServer(echoweb.ServerConfig{Mounts: []web.RouterMount{func(r web.Router) error {
				lighthouse.Attach(r, hub, lighthouse.ServerConfig{Secret: "inspect-fixture", Inspects: lighthouse.NewInspectStore(manager)})
				return nil
			}}})
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(router)
			defer server.Close()
			base := "ws" + strings.TrimPrefix(server.URL, "http") + "/lighthouse/ws/"
			t.Setenv("LIGHTHOUSE_URL", base+"agent")
			console, _, err := websocket.DefaultDialer.Dial(base+"console", http.Header{"Authorization": {"Bearer inspect-fixture"}})
			if err != nil {
				t.Fatal(err)
			}
			defer console.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			agents := lighthouse.NewAgents(manager, nil)
			start := map[string]func(context.Context, lighthouse.LogSource){
				"http": agents.HTTP().Start, "jobs": agents.Jobs().Start, "scheduler": agents.Schedules().Start,
			}
			for _, source := range order {
				start[source](ctx, discardLogs{})
			}
			for _, source := range order {
				waitForInspect(t, "capture gate for "+source, func() bool { return manager.captureAllowed(source) })
				capture := manager.Begin(ctx, runtime.Source(source), "combined inspect", nil)
				id := InspectIDFromContext(capture)
				manager.Finish(capture, statusOK, nil)
				waitForInspect(t, "stored record for "+source, func() bool {
					record, ok, err := manager.ByID(ctx, id)
					if err != nil {
						t.Fatal(err)
					}
					if ok && (record.Summary.GroupKey != "demo/"+source || record.Summary.Source != source) {
						t.Fatalf("%s record arrived from %s", source, record.Summary.GroupKey)
					}
					return ok
				})
			}
		})
	}
}

// TestRuntimeInspectReconnect follows a disconnected HTTP capture through delivery after reconnect.
func TestRuntimeInspectReconnect(t *testing.T) {
	t.Setenv("FORJ_APP", "demo")
	t.Setenv("LIGHTHOUSE_SECRET", "inspect-fixture")
	t.Setenv("LIGHTHOUSE_INSPECT_SAMPLE_RATE", "1")
	t.Setenv("LIGHTHOUSE_INSPECT_FLUSH_INTERVAL", "10ms")
	manager := newTestManager(t)
	hub := lighthouse.NewHub()
	router, err := echoweb.NewServer(echoweb.ServerConfig{Mounts: []web.RouterMount{func(r web.Router) error {
		lighthouse.Attach(r, hub, lighthouse.ServerConfig{Secret: "inspect-fixture", Inspects: lighthouse.NewInspectStore(manager)})
		return nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(router)
	upgraded := make(chan net.Conn, 4)
	server.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		if state == http.StateHijacked {
			upgraded <- conn
		}
	}
	server.Start()
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http") + "/lighthouse/ws/"
	t.Setenv("LIGHTHOUSE_URL", base+"agent")
	console, _, err := websocket.DefaultDialer.Dial(base+"console", http.Header{"Authorization": {"Bearer inspect-fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	defer console.Close()
	<-upgraded
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lighthouse.NewAgents(manager, nil).HTTP().Start(ctx, discardLogs{})
	waitForInspect(t, "subscription", manager.CaptureAllowed)
	agentConn := <-upgraded
	if err := agentConn.Close(); err != nil {
		t.Fatal(err)
	}
	waitForInspect(t, "disconnect", func() bool { return !manager.CaptureAllowed() })
	capture := manager.BeginHTTP(ctx, "GET /during-reconnect")
	id := InspectIDFromContext(capture)
	if id == "" {
		t.Fatal("disconnected HTTP request lost its capture")
	}
	manager.Finish(capture, statusOK, nil)
	waitForInspect(t, "reconnected HTTP record", func() bool {
		record, found, err := manager.ByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return found && record.Summary.GroupKey == "demo/http"
	})
}

// waitForInspect polls asynchronous agent registration and delivery with a bounded deadline.
func waitForInspect(t *testing.T, target string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if ready() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", target)
}
