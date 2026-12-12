package lighthouse

import (
	"encoding/json"
	"io"
	"testing"
	"time"
)

func TestAgentGroupKeyPreservesDefaultAppSource(t *testing.T) {
	if got := agentGroupKey("app", "http"); got != "http" {
		t.Fatalf("agentGroupKey(app, http) = %q, want http", got)
	}
}

func TestAgentGroupKeyIncludesNamedApp(t *testing.T) {
	if got := agentGroupKey("billing", "http"); got != "billing/http" {
		t.Fatalf("agentGroupKey(billing, http) = %q, want billing/http", got)
	}
}

func TestAgentKeyIncludesInstanceIdentity(t *testing.T) {
	if got := agentKey("billing/jobs", "worker-03"); got != "billing/jobs/worker-03" {
		t.Fatalf("agentKey(billing/jobs, worker-03) = %q, want billing/jobs/worker-03", got)
	}
}

func TestHubStoresSameRuntimeSourceAcrossApps(t *testing.T) {
	hub := NewHub()

	hub.RegisterAgent(nil, AgentInfo{Source: "http", App: "app", Host: "api-01"})
	hub.RegisterAgent(nil, AgentInfo{Source: "http", App: "billing", Host: "billing-api-01"})

	agents := hub.Agents()
	if len(agents) != 2 {
		t.Fatalf("Agents() returned %d agents, want 2", len(agents))
	}

	keys := map[string]bool{}
	for _, agent := range agents {
		keys[agent.Key] = true
	}
	if !keys["http/api-01"] || !keys["billing/http/billing-api-01"] {
		t.Fatalf("expected default and billing HTTP agent keys, got %#v", keys)
	}
}

func TestHubStoresReplicasForSameAppRuntime(t *testing.T) {
	hub := NewHub()

	hub.RegisterAgent(nil, AgentInfo{Source: "jobs", App: "billing", Host: "worker-01"})
	hub.RegisterAgent(nil, AgentInfo{Source: "jobs", App: "billing", Host: "worker-02"})

	agents := hub.Agents()
	if len(agents) != 2 {
		t.Fatalf("Agents() returned %d agents, want 2", len(agents))
	}

	keys := map[string]bool{}
	for _, agent := range agents {
		keys[agent.Key] = true
	}
	if !keys["billing/jobs/worker-01"] || !keys["billing/jobs/worker-02"] {
		t.Fatalf("expected separate worker agent keys, got %#v", keys)
	}
}

func TestHubTreatsReplicaGroupRoutingAsAmbiguous(t *testing.T) {
	hub := NewHub()

	hub.RegisterAgent(nil, AgentInfo{Source: "jobs", App: "billing", Host: "worker-01"})
	hub.RegisterAgent(nil, AgentInfo{Source: "jobs", App: "billing", Host: "worker-02"})

	if err := hub.RouteCommand(nil, Message{ID: "cmd-1", Destination: "billing/jobs"}); err == nil {
		t.Fatal("expected ambiguous group command destination to fail")
	}
}

func TestHubResolvesConcreteReplicaKey(t *testing.T) {
	hub := NewHub()
	conn := &captureWSConnection{}

	hub.RegisterAgent(&wsConn{conn: conn}, AgentInfo{Source: "jobs", App: "billing", Host: "worker-01"})
	hub.RegisterAgent(nil, AgentInfo{Source: "jobs", App: "billing", Host: "worker-02"})
	conn.resetWrites()

	if err := hub.RouteCommand(nil, Message{ID: "cmd-1", Destination: "billing/jobs/worker-01"}); err != nil {
		t.Fatalf("route concrete command destination: %v", err)
	}
	if len(conn.capturedWrites()) != 1 {
		t.Fatalf("expected command to route to worker-01 once, got %d writes", len(conn.capturedWrites()))
	}
}

func TestParseAgentInfoBackfillsKeyAndDefaultTarget(t *testing.T) {
	raw, err := json.Marshal(AgentInfo{Source: "jobs"})
	if err != nil {
		t.Fatalf("marshal agent info: %v", err)
	}

	info, err := parseAgentInfo(raw)
	if err != nil {
		t.Fatalf("parseAgentInfo: %v", err)
	}
	if info.App != "app" {
		t.Fatalf("App = %q, want app", info.App)
	}
	if info.GroupKey != "jobs" {
		t.Fatalf("GroupKey = %q, want jobs", info.GroupKey)
	}
	if info.Key != "jobs" {
		t.Fatalf("Key = %q, want jobs", info.Key)
	}
}

// TestPendingCommandLifetime keeps old sockets from replying for replacement agents.
func TestPendingCommandLifetime(t *testing.T) {
	h := &Hub{agents: map[string]*agentConn{}, pending: map[string]pendingCommand{}}
	console := &captureWSConnection{}
	client := newWSConn(console)
	first := newWSConn(&captureWSConnection{})
	second := newWSConn(&captureWSConnection{})
	info := AgentInfo{Source: "jobs", Key: "jobs"}
	h.RegisterAgent(first, info)
	msg := Message{ID: "request", Destination: "jobs"}
	send := func() {
		t.Helper()
		if err := h.RouteCommand(client, msg); err != nil {
			t.Fatal(err)
		}
	}
	send()
	if err := h.RouteCommand(client, msg); err == nil {
		t.Fatal("duplicate request accepted")
	}
	h.RegisterAgent(second, info)
	if len(h.pending) != 0 {
		t.Fatal("replacement retained pending commands")
	}
	h.removeAgent("jobs", first)
	h.updateHeartbeat("jobs", time.Now(), first)
	if !h.Agents()[0].StartedAt.IsZero() {
		t.Fatal("replacement inherited stale heartbeat")
	}
	stamp := h.Agents()[0].ConnectedAt
	stale := stamp.Add(-time.Second)
	if err := h.routeCommand(client, msg, &stale); err == nil {
		t.Fatal("stale session accepted")
	}
	if err := h.routeCommand(client, msg, &stamp); err != nil {
		t.Fatal(err)
	}
	reply := Message{ReplyTo: msg.ID}
	h.handleResponse(reply, first)
	if len(console.capturedWrites()) != 0 || len(h.pending) != 1 {
		t.Fatal("late reply accepted")
	}
	h.handleResponse(reply, second)
	if len(console.capturedWrites()) != 1 || len(h.pending) != 0 {
		t.Fatal("replacement reply lost")
	}
	send()
	h.UnregisterConsole(client)
	if len(h.pending) != 0 {
		t.Fatal("console disconnect retained pending commands")
	}
	send()
	h.removeAgent("jobs", second)
	if len(h.pending) != 0 || len(h.Agents()) != 0 {
		t.Fatal("agent disconnect retained state")
	}
}

type failingCommandConn struct{ captureWSConnection }

// WriteJSON simulates a transport failure between routing and delivery.
func (*failingCommandConn) WriteJSON(any) error { return io.ErrClosedPipe }

// TestFailedCommandWrite releases the console even if the agent has not yet disconnected.
func TestFailedCommandWrite(t *testing.T) {
	h := &Hub{agents: map[string]*agentConn{}, pending: map[string]pendingCommand{}}
	h.RegisterAgent(newWSConn(&failingCommandConn{}), AgentInfo{Source: "jobs", Key: "jobs"})
	err := h.RouteCommand(newWSConn(&captureWSConnection{}), Message{ID: "one", Destination: "jobs"})
	if err != io.ErrClosedPipe || len(h.pending) != 0 {
		t.Fatalf("err=%v pending=%v", err, h.pending)
	}
}
