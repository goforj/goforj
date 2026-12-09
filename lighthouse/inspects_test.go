package lighthouse

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// captureWSConnection synchronizes test observations with background inspect publishers.
type captureWSConnection struct {
	mu     sync.Mutex
	writes []any
}

// ReadJSON completes the test connection without reading from a network.
func (c *captureWSConnection) ReadJSON(target any) error {
	return io.EOF
}

// WriteJSON records one complete publication before readers can observe it.
func (c *captureWSConnection) WriteJSON(payload any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = append(c.writes, payload)
	return nil
}

// Close satisfies the test transport without owning a socket.
func (c *captureWSConnection) Close() error {
	return nil
}

// capturedWrites returns a stable snapshot while the publisher continues in the background.
func (c *captureWSConnection) capturedWrites() []any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]any(nil), c.writes...)
}

// resetWrites isolates the next test operation from initial connection-control messages.
func (c *captureWSConnection) resetWrites() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = nil
}

// sampleRecord is a concrete App payload used to verify type-preserving transport.
type sampleRecord struct {
	Source   string
	ID       string
	AgentKey string
}

// LighthouseRecord stamps the agent identity onto the outbound snapshot.
func (r sampleRecord) LighthouseRecord(info AgentInfo) sampleRecord { r.AgentKey = info.Key; return r }

// TestInspectDelivery exercises the same encrypted publication and ingestion path used by a connected agent.
func TestInspectDelivery(t *testing.T) {
	agent := NewAgent(AgentConfig{Source: "http", App: "billing", InstanceID: "api-01", Secret: "test-secret"})
	p := NewInspectPublisher[sampleRecord](agent, nil)
	record := sampleRecord{ID: "request-1"}
	p.Publish(record)
	if len(p.buffer) != 0 {
		t.Fatal("inactive agent buffered an inspect")
	}
	agent.inspectSubscription.Store(inspectSubscribed)
	p.Publish(record)
	batch := []*sampleRecord{<-p.buffer}
	if p.flush(batch) {
		t.Fatal("disconnected agent discarded retryable batch")
	}
	conn := &captureWSConnection{}
	agent.setConn(&wsConn{conn: conn, secret: agent.config.Secret})
	if !p.flush(batch) {
		t.Fatal("connected agent failed to flush")
	}
	writes := conn.capturedWrites()
	if len(writes) != 1 {
		t.Fatalf("got %d writes", len(writes))
	}
	wire := writes[0].(EncryptedMessage)
	raw, err := decryptWithSecret(agent.config.Secret, wire.Nonce, wire.Data)
	if err != nil {
		t.Fatal(err)
	}
	var msg Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Type != "inspect-batch" {
		t.Fatalf("message type %q", msg.Type)
	}
	history := new(sampleHistory)
	if err := NewInspectStore(history).ingestBatch(msg.Payload); err != nil {
		t.Fatal(err)
	}
	if history.record != (sampleRecord{ID: record.ID, AgentKey: "billing/http/api-01"}) {
		t.Fatalf("stored %+v", history.record)
	}
}

// sampleHistory retains one document so the test can observe the decoded batch.
type sampleHistory struct{ record sampleRecord }

// RecentInspects satisfies the typed history contract for the delivery fixture.
func (s *sampleHistory) RecentInspects(context.Context, string, int) ([]string, error) {
	return []string{s.record.ID}, nil
}

// ByID looks up the record retained by the fixture.
func (s *sampleHistory) ByID(_ context.Context, id string) (sampleRecord, bool, error) {
	return s.record, s.record.ID == id, nil
}

// Ingest captures the document delivered to the App.
func (s *sampleHistory) Ingest(_ context.Context, r sampleRecord) error { s.record = r; return nil }

// TestInspectWireCompatibility keeps existing JSON agents working and rejects incompatible batch versions.
func TestInspectWireCompatibility(t *testing.T) {
	history := new(sampleHistory)
	store := NewInspectStore(history)
	if err := store.ingestBatch([]byte(`{"version":1,"records":[{"ID":"old"}]}`)); err != nil || history.record.ID != "old" {
		t.Fatalf("legacy batch: %+v, %v", history.record, err)
	}
	for _, payload := range []string{`{"version":2,"records":[{"ID":"bad"}]}`, `{"encoding":"msgpack","data":"!"}`, `{"encoding":"msgpack","data":"wQ=="}`, `{`} {
		if err := store.ingestBatch([]byte(payload)); err == nil || history.record.ID != "old" {
			t.Fatalf("invalid batch accepted: %q, %+v", payload, history.record)
		}
	}
}

// TestInspectPublisherDropsWhenBufferFull verifies that a full queue preserves the earlier record.
func TestInspectPublisherDropsWhenBufferFull(t *testing.T) {
	t.Setenv("LIGHTHOUSE_INSPECT_BUFFER_SIZE", "1")
	agent := NewAgent(AgentConfig{Source: "jobs"})
	agent.inspectSubscription.Store(inspectSubscribed)
	p := NewInspectPublisher[sampleRecord](agent, nil)
	p.Publish(sampleRecord{ID: "first"})
	p.Publish(sampleRecord{ID: "second"})
	if got := (<-p.buffer).ID; got != "first" || p.dropped.Load() != 1 {
		t.Fatalf("retained %q, dropped %d", got, p.dropped.Load())
	}
}

func TestHubBroadcastsInspectControl(t *testing.T) {
	secret := "test-secret"
	hub := NewHub()
	agentConn := &captureWSConnection{}
	ws := &wsConn{conn: agentConn, secret: secret}

	hub.RegisterAgent(ws, AgentInfo{Source: "http"})
	if len(agentConn.capturedWrites()) != 1 {
		t.Fatalf("expected initial inspect-control write, got %d", len(agentConn.capturedWrites()))
	}
	// assertInspectControlMessage checks the capture gate after decrypting an agent frame.
	assertInspectControlMessage(t, secret, agentConn.capturedWrites()[0], false)

	consoleConn := &captureWSConnection{}
	consoleWS := &wsConn{conn: consoleConn}
	hub.RegisterConsole(consoleWS)
	if len(agentConn.capturedWrites()) != 2 {
		t.Fatalf("expected active inspect-control write after console register, got %d", len(agentConn.capturedWrites()))
	}
	// assertInspectControlMessage checks the capture gate after decrypting an agent frame.
	assertInspectControlMessage(t, secret, agentConn.capturedWrites()[1], true)

	hub.UnregisterConsole(consoleWS)
	if len(agentConn.capturedWrites()) != 3 {
		t.Fatalf("expected inactive inspect-control write after console unregister, got %d", len(agentConn.capturedWrites()))
	}
	// assertInspectControlMessage checks the capture gate after decrypting an agent frame.
	assertInspectControlMessage(t, secret, agentConn.capturedWrites()[2], false)
}

// assertInspectControlMessage checks the capture gate after decrypting an agent frame.
func assertInspectControlMessage(t *testing.T, secret string, payload any, wantActive bool) {
	t.Helper()
	wire, ok := payload.(EncryptedMessage)
	if !ok {
		t.Fatalf("expected EncryptedMessage payload, got %T", payload)
	}
	decrypted, err := decryptWithSecret(secret, wire.Nonce, wire.Data)
	if err != nil {
		t.Fatalf("decrypt inspect-control message: %v", err)
	}
	var msg Message
	if err := json.Unmarshal(decrypted, &msg); err != nil {
		t.Fatalf("unmarshal inspect-control message: %v", err)
	}
	if msg.Type != "inspect-control" {
		t.Fatalf("expected inspect-control message, got %q", msg.Type)
	}
	var control InspectControl
	if err := json.Unmarshal(msg.Payload, &control); err != nil {
		t.Fatalf("unmarshal inspect control payload: %v", err)
	}
	if control.Active != wantActive {
		t.Fatalf("inspect active = %v, want %v", control.Active, wantActive)
	}
}

// TestEventInspectMaintenanceRoute keeps the event capture view available alongside other framework diagnostics.
func TestEventInspectMaintenanceRoute(t *testing.T) {
	path := strings.TrimRight(RouteBase(), "/") + "/inspect/events"
	if !MaintenanceRouteAllowed(http.MethodGet, path) {
		t.Fatal("event inspect route unavailable during maintenance")
	}
	if MaintenanceRouteAllowed(http.MethodPost, path) {
		t.Fatal("event inspect route unexpectedly accepts writes")
	}
}

// TestInspectReconnectDrainsPendingBatch keeps retries bounded and preserves publication order across a disconnect.
func TestInspectReconnectDrainsPendingBatch(t *testing.T) {
	t.Setenv("LIGHTHOUSE_INSPECT_BUFFER_SIZE", "1")
	t.Setenv("LIGHTHOUSE_INSPECT_FLUSH_BATCH_SIZE", "1")
	t.Setenv("LIGHTHOUSE_INSPECT_FLUSH_INTERVAL", "5ms")
	agent := NewAgent(AgentConfig{Source: "http", Secret: "test-secret"})
	agent.inspectSubscription.Store(inspectSubscribed)
	publisher := NewInspectPublisher[sampleRecord](agent, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); publisher.Start(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	publisher.Publish(sampleRecord{ID: "pending"})
	limit := time.Now().Add(time.Second)
	for len(publisher.buffer) > 0 && time.Now().Before(limit) {
		time.Sleep(time.Millisecond)
	}
	publisher.Publish(sampleRecord{ID: "queued"})
	publisher.Publish(sampleRecord{ID: "overflow"})
	if got := publisher.dropped.Load(); got != 1 {
		t.Fatalf("dropped %d records", got)
	}
	socket := new(captureWSConnection)
	agent.setConn(&wsConn{conn: socket, secret: agent.config.Secret})
	limit = time.Now().Add(time.Second)
	for len(socket.capturedWrites()) < 2 && time.Now().Before(limit) {
		time.Sleep(time.Millisecond)
	}
	writes := socket.capturedWrites()
	if len(writes) != 2 {
		t.Fatalf("delivered %d batches, want 2", len(writes))
	}
	for i, want := range []string{"pending", "queued"} {
		frame := writes[i].(EncryptedMessage)
		raw, err := decryptWithSecret(agent.config.Secret, frame.Nonce, frame.Data)
		if err != nil {
			t.Fatal(err)
		}
		var msg Message
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatal(err)
		}
		batch, err := decodeInspectBatchPayload[sampleRecord](msg.Payload)
		if err != nil || len(batch.Records) != 1 || batch.Records[0].ID != want {
			t.Fatalf("batch %d: %+v, %v", i, batch, err)
		}
	}
}

// LighthouseSource supplies the source used by the combined-runtime test.
func (r sampleRecord) LighthouseSource() string { return r.Source }

// TestInspectRouterGatesEachSource keeps unrelated subscribers from enabling another runtime's capture.
func TestInspectRouterGatesEachSource(t *testing.T) {
	var router InspectRouter[sampleRecord]
	httpAgent := NewAgent(AgentConfig{Source: "http"})
	jobsAgent := NewAgent(AgentConfig{Source: "jobs"})
	router.start(t.Context(), httpAgent, nil)
	router.start(t.Context(), jobsAgent, nil)
	subscribe := func(agent *Agent) {
		t.Helper()
		agent.setConn(&wsConn{conn: new(captureWSConnection)})
		if err := agent.handleInspectControl(Message{Payload: json.RawMessage(`{"active":true}`)}); err != nil {
			t.Fatal(err)
		}
	}
	subscribe(jobsAgent)
	if router.Active("http") || router.Active("scheduler") || !router.Active("jobs") || !router.Active("") || !router.Active("events") {
		t.Fatal("capture gate ignored its source")
	}
	subscribe(httpAgent)
	if router.publisher("events").agent != httpAgent {
		t.Fatal("App-wide records should consistently prefer a subscribed HTTP agent")
	}
	httpAgent.clearConn()
	if got := router.publisher("events"); got == nil || got.agent != jobsAgent {
		t.Fatal("App-wide records should fall back to the connected jobs agent")
	}
	if !router.Active("http") || router.publisher("http").agent != httpAgent {
		t.Fatal("HTTP should buffer its own records until reconnect")
	}
	jobsAgent.clearConn()
	httpAgent.setConn(&wsConn{conn: new(captureWSConnection)})
	if router.Active("events") {
		t.Fatal("a new connection must receive inspect control before taking App-wide records")
	}
	if err := httpAgent.handleInspectControl(Message{Payload: json.RawMessage(`{"active":true}`)}); err != nil {
		t.Fatal(err)
	}
	if !router.Active("events") {
		t.Fatal("App-wide capture should resume after resubscribing")
	}
	if err := httpAgent.handleInspectControl(Message{Payload: json.RawMessage(`{"active":false}`)}); err != nil {
		t.Fatal(err)
	}
	httpAgent.clearConn()
	if router.Active("events") || router.Active("http") {
		t.Fatal("an unsubscribed runtime should stay inactive across disconnect")
	}
}
