//go:build integration && lighthouse

package forj

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"goforj.dev/internal/testkit"
	"goforj.dev/internal/testkit/services"
	"goforj.dev/project"
)

type testAgentInfo struct {
	Key    string `json:"key"`
	Source string `json:"source"`
}

type encryptedWSMessage struct {
	Nonce string `json:"nonce"`
	Data  string `json:"data"`
}

// configureWebsocketDialer centralizes configure websocket dialer behavior so callers follow the same contract.
func configureWebsocketDialer(t *testing.T) {
	t.Helper()
	origHandshake := websocket.DefaultDialer.HandshakeTimeout
	origNetDial := websocket.DefaultDialer.NetDialContext
	websocket.DefaultDialer.HandshakeTimeout = 200 * time.Millisecond
	websocket.DefaultDialer.NetDialContext = (&net.Dialer{
		Timeout:   200 * time.Millisecond,
		KeepAlive: 200 * time.Millisecond,
	}).DialContext
	t.Cleanup(func() {
		websocket.DefaultDialer.HandshakeTimeout = origHandshake
		websocket.DefaultDialer.NetDialContext = origNetDial
	})
}

// startAppServer centralizes start app server behavior so callers follow the same contract.
func startAppServer(t *testing.T, projectDir, binPath, port, token string) (*procHandle, string) {
	t.Helper()

	if _, err := os.Stat(binPath); err != nil {
		t.Fatalf("missing app binary: %v", err)
	}
	writeLighthouseEnv(t, projectDir, token, port)

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, binPath, "http:serve", "--port", port)
	cmd.Dir = projectDir
	cmd.Env = testkit.WithEnvOverrides(
		testkit.IntegrationProcessEnv(t, nil),
		map[string]string{
			"LIGHTHOUSE_ENABLED":        "true",
			"LIGHTHOUSE_SECRET":         token,
			"LIGHTHOUSE_URL":            "ws://127.0.0.1:" + port + "/lighthouse/ws/agent",
			"LIGHTHOUSE_AGENT_RETRY_MS": "100",
		},
	)
	handle := &procHandle{
		name:   "http",
		cmd:    cmd,
		cancel: cancel,
	}
	cmd.Stdout = &handle.stdout
	cmd.Stderr = &handle.stderr
	if err := handle.Start(); err != nil {
		cancel()
		t.Fatalf("failed to start api server: %v", err)
	}

	baseURL := "http://127.0.0.1:" + port
	return handle, baseURL
}

// buildAgentEnv keeps the build agent env representation consistent.
func buildAgentEnv(t *testing.T, baseURL, token string) []string {
	t.Helper()
	agentURL := "ws://" + strings.TrimPrefix(baseURL, "http://") + "/lighthouse/ws/agent"
	return testkit.WithEnvOverrides(
		testkit.IntegrationProcessEnv(t, nil),
		map[string]string{
			"LIGHTHOUSE_ENABLED":        "true",
			"LIGHTHOUSE_SECRET":         token,
			"LIGHTHOUSE_URL":            agentURL,
			"LIGHTHOUSE_AGENT_RETRY_MS": "50",
		},
	)
}

// startProcess centralizes start process behavior so callers follow the same contract.
func startProcess(t *testing.T, name, projectDir, binPath string, env []string, args ...string) *procHandle {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = projectDir
	cmd.Env = env
	handle := &procHandle{
		name:   name,
		cmd:    cmd,
		cancel: cancel,
	}
	cmd.Stdout = &handle.stdout
	cmd.Stderr = &handle.stderr
	if err := handle.Start(); err != nil {
		cancel()
		t.Fatalf("failed to start %s: %v", name, err)
	}
	return handle
}

// sendConsoleCommand centralizes send console command behavior so callers follow the same contract.
func sendConsoleCommand(t *testing.T, conn *websocket.Conn, target, name string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	t.Helper()
	id := fmt.Sprintf("cmd-%d", time.Now().UnixNano())
	payload, _ := json.Marshal(map[string]any{
		"name":   name,
		"params": params,
	})
	if err := conn.WriteJSON(map[string]any{
		"type":        "command",
		"id":          id,
		"destination": target,
		"payload":     json.RawMessage(payload),
	}); err != nil {
		return nil, fmt.Errorf("send command: %w", err)
	}

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn.SetReadDeadline(deadline)
		var msg struct {
			Type    string          `json:"type"`
			ReplyTo string          `json:"reply_to"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			return nil, fmt.Errorf("read response: %w", err)
		}
		if msg.Type != "response" || msg.ReplyTo != id {
			continue
		}
		var resp struct {
			Ok   bool                   `json:"ok"`
			Data map[string]interface{} `json:"data"`
		}
		if err := json.Unmarshal(msg.Payload, &resp); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
		if !resp.Ok {
			return nil, fmt.Errorf("response not ok: %s", string(msg.Payload))
		}
		return resp.Data, nil
	}
	return nil, fmt.Errorf("response timeout for %s", name)
}

// waitForConsoleCommand centralizes wait for console command behavior so callers follow the same contract.
func waitForConsoleCommand(t *testing.T, conn *websocket.Conn, target, name string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := sendConsoleCommand(t, conn, target, name, params, time.Second)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		time.Sleep(150 * time.Millisecond)
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("response timeout for %s", name)
}

// findQueueSnapshot centralizes find queue snapshot behavior so callers follow the same contract.
func findQueueSnapshot(t *testing.T, resp map[string]any, queueName string) map[string]any {
	t.Helper()
	queues, ok := resp["queues"].([]interface{})
	if !ok {
		t.Fatalf("unexpected queues payload: %v", resp)
	}
	for _, entry := range queues {
		queue, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		if queue["name"] == queueName {
			return queue
		}
	}
	t.Fatalf("queue %q not found in payload: %v", queueName, resp)
	return nil
}

// optionalQueueSnapshot centralizes optional queue snapshot behavior so callers follow the same contract.
func optionalQueueSnapshot(resp map[string]any, queueName string) map[string]any {
	queues, ok := resp["queues"].([]interface{})
	if !ok {
		return nil
	}
	for _, entry := range queues {
		queue, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		if queue["name"] == queueName {
			return queue
		}
	}
	return nil
}

type testLighthouseServer struct {
	token  string
	ln     net.Listener
	server *http.Server

	mu               sync.Mutex
	agents           map[string]testAgentInfo
	conns            map[*websocket.Conn]struct{}
	agentConnSources map[*websocket.Conn]string
}

// newTestLighthouseServer centralizes new test lighthouse server behavior so callers follow the same contract.
func newTestLighthouseServer(t *testing.T, addr, token string) *testLighthouseServer {
	t.Helper()

	ln, err := listenWithRetry(addr, 20, 50*time.Millisecond)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	s := &testLighthouseServer{
		token:            token,
		ln:               ln,
		agents:           map[string]testAgentInfo{},
		conns:            map[*websocket.Conn]struct{}{},
		agentConnSources: map[*websocket.Conn]string{},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/lighthouse/api/agents", s.handleAgents)
	mux.HandleFunc("/lighthouse/ws/devwatch", s.handleDevwatch)
	mux.HandleFunc("/lighthouse/ws/agent", s.handleAgent)

	s.server = &http.Server{Handler: mux}
	go func() {
		_ = s.server.Serve(ln)
	}()

	return s
}

// listenWithRetry centralizes listen with retry behavior so callers follow the same contract.
func listenWithRetry(addr string, attempts int, delay time.Duration) (net.Listener, error) {
	var lastErr error
	for i := 0; i < attempts; i++ {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			return ln, nil
		}
		lastErr = err
		if !isAddrInUse(err) {
			return nil, err
		}
		time.Sleep(delay)
	}
	return nil, lastErr
}

// isAddrInUse centralizes the is addr in use decision for its callers.
func isAddrInUse(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "address already in use")
}

// dialWS centralizes dial ws behavior so callers follow the same contract.
func dialWS(t *testing.T, baseURL, path, token string) *websocket.Conn {
	t.Helper()
	wsURL := "ws://" + strings.TrimPrefix(baseURL, "http://") + path
	header := http.Header{}
	if token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, header)
	if err != nil {
		t.Fatalf("dial websocket %s: %v", wsURL, err)
	}
	return conn
}

// writeEncryptedAgentJSON centralizes write encrypted agent json persistence for the surrounding workflow.
func writeEncryptedAgentJSON(t *testing.T, conn *websocket.Conn, secret string, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal encrypted payload: %v", err)
	}
	nonce, ciphertext, err := encryptWSWithSecret(secret, raw)
	if err != nil {
		t.Fatalf("encrypt websocket payload: %v", err)
	}
	if err := conn.WriteJSON(encryptedWSMessage{Nonce: nonce, Data: ciphertext}); err != nil {
		t.Fatalf("write encrypted websocket payload: %v", err)
	}
}

// readEncryptedAgentJSON centralizes read encrypted agent json lookup for the surrounding workflow.
func readEncryptedAgentJSON(t *testing.T, conn *websocket.Conn, secret string, target any) {
	t.Helper()
	var envelope encryptedWSMessage
	if err := conn.ReadJSON(&envelope); err != nil {
		t.Fatalf("read encrypted websocket payload: %v", err)
	}
	raw, err := decryptWSWithSecret(secret, envelope.Nonce, envelope.Data)
	if err != nil {
		t.Fatalf("decrypt websocket payload: %v", err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("decode encrypted websocket payload: %v", err)
	}
}

// encryptWSWithSecret centralizes encrypt wswith secret behavior so callers follow the same contract.
func encryptWSWithSecret(secret string, payload []byte) (string, string, error) {
	if strings.TrimSpace(secret) == "" {
		return "", "", errors.New("missing lighthouse secret")
	}
	key := sha256.Sum256([]byte(secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(cryptorand.Reader, nonce); err != nil {
		return "", "", err
	}
	ciphertext := gcm.Seal(nil, nonce, payload, nil)
	return base64.StdEncoding.EncodeToString(nonce), base64.StdEncoding.EncodeToString(ciphertext), nil
}

// decryptWSWithSecret centralizes decrypt wswith secret behavior so callers follow the same contract.
func decryptWSWithSecret(secret, nonceB64, ciphertextB64 string) ([]byte, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("missing lighthouse secret")
	}
	nonce, err := base64.StdEncoding.DecodeString(nonceB64)
	if err != nil {
		return nil, err
	}
	ciphertext, err := base64.StdEncoding.DecodeString(ciphertextB64)
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ciphertext, nil)
}

// waitForAgentMissing centralizes wait for agent missing behavior so callers follow the same contract.
func waitForAgentMissing(ctx context.Context, baseURL, token, source string, timeout time.Duration) error {
	client := &http.Client{Timeout: 200 * time.Millisecond}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		req, err := http.NewRequest(http.MethodGet, baseURL+"/lighthouse/api/agents", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err == nil && resp.Body != nil {
			var agents []testAgentInfo
			_ = json.NewDecoder(resp.Body).Decode(&agents)
			_ = resp.Body.Close()
			found := false
			for _, agent := range agents {
				if agent.Source == source {
					found = true
					break
				}
			}
			if !found {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("agent %s still present after %s", source, timeout)
}

// Close releases resources owned by the receiver.
func (s *testLighthouseServer) Close() {
	if s == nil || s.server == nil {
		return
	}
	s.mu.Lock()
	for conn := range s.conns {
		_ = conn.Close()
	}
	s.conns = map[*websocket.Conn]struct{}{}
	s.agents = map[string]testAgentInfo{}
	s.agentConnSources = map[*websocket.Conn]string{}
	s.mu.Unlock()
	_ = s.server.Close()
}

// Addr centralizes addr behavior so callers follow the same contract.
func (s *testLighthouseServer) Addr() string {
	return s.ln.Addr().String()
}

// handleAgents centralizes handle agents behavior so callers follow the same contract.
func (s *testLighthouseServer) handleAgents(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+s.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	list := make([]testAgentInfo, 0, len(s.agents))
	for _, agent := range s.agents {
		list = append(list, agent)
	}
	s.mu.Unlock()
	_ = json.NewEncoder(w).Encode(list)
}

// handleDevwatch centralizes handle devwatch behavior so callers follow the same contract.
func (s *testLighthouseServer) handleDevwatch(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+s.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	upgrader := websocket.Upgrader{}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	isSource := r.URL.Query().Get("role") == "source"
	if isSource {
		s.mu.Lock()
		s.agents["dev"] = testAgentInfo{Source: "dev"}
		s.mu.Unlock()
	}
	s.mu.Lock()
	s.conns[conn] = struct{}{}
	s.mu.Unlock()

	go func() {
		defer func() {
			if isSource {
				s.mu.Lock()
				delete(s.agents, "dev")
				s.mu.Unlock()
			}
			s.mu.Lock()
			delete(s.conns, conn)
			s.mu.Unlock()
			_ = conn.Close()
		}()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
}

// handleAgent centralizes handle agent behavior so callers follow the same contract.
func (s *testLighthouseServer) handleAgent(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+s.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	upgrader := websocket.Upgrader{}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.conns[conn] = struct{}{}
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			if source, ok := s.agentConnSources[conn]; ok {
				delete(s.agents, source)
				delete(s.agentConnSources, conn)
			}
			delete(s.conns, conn)
			s.mu.Unlock()
			_ = conn.Close()
		}()
		for {
			var msg struct {
				Type    string          `json:"type"`
				Source  string          `json:"source"`
				Payload json.RawMessage `json:"payload"`
			}
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Type != "register" {
				continue
			}
			if msg.Source == "" {
				continue
			}
			s.mu.Lock()
			s.agents[msg.Source] = testAgentInfo{Source: msg.Source}
			s.agentConnSources[conn] = msg.Source
			s.mu.Unlock()
		}
	}()
}

// waitForDevAgent centralizes wait for dev agent behavior so callers follow the same contract.
func waitForDevAgent(ctx context.Context, baseURL, token string, timeout time.Duration) error {
	client := &http.Client{Timeout: 200 * time.Millisecond}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		req, err := http.NewRequest(http.MethodGet, baseURL+"/lighthouse/api/agents", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err == nil && resp.Body != nil {
			var agents []testAgentInfo
			_ = json.NewDecoder(resp.Body).Decode(&agents)
			_ = resp.Body.Close()
			for _, agent := range agents {
				if agent.Source == "dev" {
					return nil
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("dev agent not observed within %s", timeout)
}

// waitForServerReady centralizes wait for server ready behavior so callers follow the same contract.
func waitForServerReady(ctx context.Context, baseURL, token string, timeout time.Duration) error {
	client := &http.Client{Timeout: 200 * time.Millisecond}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		req, err := http.NewRequest(http.MethodGet, baseURL+"/lighthouse/api/agents", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err == nil && resp != nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("server not ready within %s", timeout)
}

// waitForAgents waits for each requested source or exact agent key to appear in the registry.
func waitForAgents(ctx context.Context, baseURL, token string, sources []string, timeout time.Duration) error {
	if len(sources) == 0 {
		return nil
	}
	client := &http.Client{Timeout: 200 * time.Millisecond}
	deadline := time.Now().Add(timeout)
	required := map[string]struct{}{}
	for _, source := range sources {
		required[source] = struct{}{}
	}
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		req, err := http.NewRequest(http.MethodGet, baseURL+"/lighthouse/api/agents", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err == nil && resp.Body != nil {
			var agents []testAgentInfo
			_ = json.NewDecoder(resp.Body).Decode(&agents)
			_ = resp.Body.Close()
			seen := map[string]struct{}{}
			for _, agent := range agents {
				seen[agent.Source] = struct{}{}
				seen[agent.Key] = struct{}{}
			}
			missing := false
			for source := range required {
				if _, ok := seen[source]; !ok {
					missing = true
					break
				}
			}
			if !missing {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("agents not observed within %s: %v", timeout, sources)
}

// getSharedApp centralizes get shared app behavior so callers follow the same contract.
func getSharedApp(t *testing.T) (string, string) {
	t.Helper()
	sharedAppOnce.Do(func() {
		projectDir, err := os.MkdirTemp("", "forj-lighthouse-app-*")
		if err != nil {
			sharedAppErr = fmt.Errorf("create temp app dir: %w", err)
			return
		}
		renderAppAtDir(t, projectDir)
		binDir, err := os.MkdirTemp("", "forj-lighthouse-bin-*")
		if err != nil {
			sharedAppErr = fmt.Errorf("create temp bin dir: %w", err)
			_ = os.RemoveAll(projectDir)
			return
		}
		binPath := filepath.Join(binDir, "app")
		modCache, buildCache := testkit.GoCachePaths()
		cmd := exec.Command("go", "build", "-o", binPath, "./cmd/app")
		cmd.Dir = projectDir
		cmd.Env = append(os.Environ(),
			"GOMODCACHE="+modCache,
			"GOCACHE="+buildCache,
		)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			sharedAppErr = fmt.Errorf("failed to build temp binary: %w", err)
			_ = os.RemoveAll(projectDir)
			_ = os.RemoveAll(binDir)
			return
		}
		sharedProjectDir = projectDir
		sharedBinPath = binPath
		sharedCleanup = func() {
			_ = os.RemoveAll(projectDir)
			_ = os.RemoveAll(binDir)
		}
	})
	if sharedAppErr != nil {
		t.Fatalf("shared app setup failed: %v", sharedAppErr)
	}
	return sharedProjectDir, sharedBinPath
}

// verifyBinaryHasCommand centralizes verify binary has command behavior so callers follow the same contract.
func verifyBinaryHasCommand(t *testing.T, projectDir, binPath, command string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, "--help")
	cmd.Dir = projectDir
	cmd.Env = testkit.IntegrationProcessEnv(t, nil)
	out, err := cmd.CombinedOutput()
	if err != nil && ctx.Err() != nil {
		t.Fatalf("timed out running %s --help", binPath)
	}
	if !strings.Contains(string(out), command) {
		t.Fatalf("binary %s does not expose %q command; output:\n%s", binPath, command, string(out))
	}
}

// writeLighthouseEnv centralizes write lighthouse env persistence for the surrounding workflow.
func writeLighthouseEnv(t *testing.T, projectDir, token, port string) {
	t.Helper()
	updates := []struct {
		key   string
		value string
	}{
		{"APP_ENV", "local"},
		{"APP_NAME", "TestApp"},
		{"LIGHTHOUSE_ENABLED", "true"},
		{"LIGHTHOUSE_SECRET", token},
		{"LIGHTHOUSE_URL", fmt.Sprintf("ws://127.0.0.1:%s/lighthouse/ws/agent", port)},
	}
	if redisHost := strings.TrimSpace(os.Getenv("REDIS_HOST")); redisHost != "" {
		updates = append(updates, struct {
			key   string
			value string
		}{key: "REDIS_HOST", value: redisHost})
	}
	if redisPort := strings.TrimSpace(os.Getenv("REDIS_PORT")); redisPort != "" {
		updates = append(updates, struct {
			key   string
			value string
		}{key: "REDIS_PORT", value: redisPort})
	}
	for _, kv := range updates {
		for _, envFile := range []string{".env", ".env.host"} {
			if err := testkit.ReplaceOrAppendEnvValue(filepath.Join(projectDir, envFile), kv.key, kv.value); err != nil {
				t.Fatalf("set %s in %s: %v", kv.key, envFile, err)
			}
		}
	}
}

// startRealProcesses centralizes start real processes behavior so callers follow the same contract.
func startRealProcesses(t *testing.T, baseURL, token, projectDir, binPath string, components project.Components) ([]*procHandle, []string) {
	t.Helper()

	env := buildAgentEnv(t, baseURL, token)

	var procs []*procHandle
	var sources []string

	startProc := func(name string, args ...string) {
		handle := startProcess(t, name, projectDir, binPath, env, args...)
		procs = append(procs, handle)
		sources = append(sources, strings.ToLower(name))
	}

	if components.Scheduler {
		startProc("scheduler", "schedule:run")
	}
	if components.Jobs {
		startProc("jobs", "queue:work")
	}

	return procs, sources
}

// forceReconnect centralizes force reconnect behavior so callers follow the same contract.
func forceReconnect(streamer *devwatchStreamer, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		streamer.mu.Lock()
		streamer.lastAttempt = time.Time{}
		streamer.mu.Unlock()
		resultCh := make(chan bool, 1)
		go func() {
			resultCh <- streamer.ensureConn()
		}()
		select {
		case ok := <-resultCh:
			if ok {
				return nil
			}
		case <-time.After(100 * time.Millisecond):
			return fmt.Errorf("ensureConn timed out")
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("force reconnect timed out after %s", timeout)
}

// streamerConnected centralizes streamer connected behavior so callers follow the same contract.
func streamerConnected(streamer *devwatchStreamer) bool {
	streamer.mu.Lock()
	defer streamer.mu.Unlock()
	return streamer.conn != nil
}

func TestLighthouseReconnectIntegration(t *testing.T) {
	configureWebsocketDialer(t)

	token := "test-token"
	envs := map[string]string{
		"LIGHTHOUSE_ENABLED": "true",
		"LIGHTHOUSE_SECRET":  token,
	}
	for key, value := range envs {
		t.Setenv(key, value)
	}

	addr := os.Getenv("LIGHTHOUSE_TEST_ADDR")
	if addr == "" {
		addr = findFreeAddr(t)
	}
	projectDir, binPath := getSharedApp(t)
	realMode := true

	components := project.Components{
		WebAPI:    true,
		WebUI:     true,
		Scheduler: true,
		Jobs:      true,
	}

	t.Log("using shared temp binary")
	verifyBinaryHasCommand(t, projectDir, binPath, "http:serve")

	ctxTimeout := 1500 * time.Millisecond
	serverReadyWait := 800 * time.Millisecond
	initialWait := 800 * time.Millisecond
	reconnectWait := 800 * time.Millisecond
	if realMode {
		ctxTimeout = 4 * time.Second
		serverReadyWait = 1 * time.Second
		initialWait = 1 * time.Second
		reconnectWait = 1 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), ctxTimeout)
	defer cancel()

	var serverProc *procHandle
	var baseURL string
	var controlPort string

	if realMode {
		_, port, _ := net.SplitHostPort(addr)
		controlPort = port
		serverProc, baseURL = startAppServer(t, projectDir, binPath, controlPort, token)
		defer stopProcAsync(t, "server", serverProc, 1*time.Second)
	} else {
		t.Fatalf("realMode is required; refusing to use fallback server")
	}

	wsURL := url.URL{Scheme: "ws", Host: "127.0.0.1:" + controlPort, Path: "/lighthouse/ws/devwatch"}
	t.Setenv("LIGHTHOUSE_URL", wsURL.String())

	streamer := newDevwatchStreamer(wsURL.String(), token)
	if streamer == nil {
		t.Fatal("expected devwatch streamer to be initialized")
	}
	streamer.mu.Lock()
	streamer.startDelay = 0
	streamer.startAt = time.Now().Add(-time.Second)
	streamer.waitForServer = false
	streamer.lastAttempt = time.Time{}
	streamer.mu.Unlock()
	defer streamer.Close()
	t.Logf("assertion: control plane responds to /lighthouse/api/agents")
	if err := waitForServerReady(ctx, baseURL, token, serverReadyWait); err != nil {
		if exitErr := serverProc.ExitError(); exitErr != nil {
			t.Fatalf("control plane failed to start: %v", exitErr)
		}
		t.Fatalf("control plane not ready: %v\n%s", err, serverProc.Output())
	}
	t.Log("assertion: devwatch source registers dev agent after startup")
	t.Logf("waiting for initial dev agent at %s", baseURL)
	if err := waitForDevAgent(ctx, baseURL, token, initialWait); err != nil {
		if exitErr := serverProc.ExitError(); exitErr != nil {
			t.Fatalf("control plane exited while waiting for dev agent: %v", exitErr)
		}
		t.Fatalf("initial dev agent missing: %v\n%s", err, serverProc.Output())
	}

	var processes []*procHandle
	var expectedSources []string
	if realMode {
		processes, expectedSources = startRealProcesses(t, baseURL, token, projectDir, binPath, components)
		if components.WebAPI || components.WebUI {
			expectedSources = append(expectedSources, "http")
		}
	}
	for _, proc := range processes {
		defer stopProcAsync(t, proc.name, proc, 1*time.Second)
	}
	if len(expectedSources) > 0 {
		t.Logf("assertion: agents register: %v", expectedSources)
		if err := waitForAgents(context.Background(), baseURL, token, expectedSources, 3*time.Second); err != nil {
			for _, proc := range processes {
				if exitErr := proc.ExitError(); exitErr != nil {
					t.Fatalf("agents did not register: %v", exitErr)
				}
			}
			t.Fatalf("agents did not register: %v", err)
		}
	}

	if realMode {
		stopProcAsync(t, "server", serverProc, 1*time.Second)
		for _, proc := range processes {
			stopProcAsync(t, proc.name, proc, 1*time.Second)
		}
	} else {
		t.Fatalf("realMode is required; refusing to use fallback server")
	}

	time.Sleep(200 * time.Millisecond)

	if realMode {
		serverProc, baseURL = startAppServer(t, projectDir, binPath, controlPort, token)
		defer stopProcAsync(t, "server", serverProc, 1*time.Second)
		processes, expectedSources = startRealProcesses(t, baseURL, token, projectDir, binPath, components)
		if components.WebAPI || components.WebUI {
			expectedSources = append(expectedSources, "http")
		}
		for _, proc := range processes {
			defer stopProcAsync(t, proc.name, proc, 1*time.Second)
		}
	} else {
		t.Fatalf("realMode is required; refusing to use fallback server")
	}

	t.Log("restarting lighthouse server")
	t.Logf("streamer connected before reconnect: %v", streamerConnected(streamer))
	if err := forceReconnect(streamer, 2*time.Second); err != nil {
		t.Fatalf("force reconnect failed: %v", err)
	}
	t.Logf("streamer connected after reconnect: %v", streamerConnected(streamer))
	t.Log("assertion: dev agent reconnects after server restart")
	ready := make(chan error, 1)
	go func() {
		ready <- waitForDevAgent(ctx, baseURL, token, reconnectWait)
	}()
	select {
	case <-ctx.Done():
		t.Fatal("dev agent did not reconnect after server restart")
	case err := <-ready:
		if err != nil {
			t.Fatalf("dev agent did not reconnect after server restart: %v", err)
		}
	}

	if len(expectedSources) > 0 {
		t.Logf("assertion: agents reconnect after server restart: %v", expectedSources)
		if err := waitForAgents(context.Background(), baseURL, token, expectedSources, 3*time.Second); err != nil {
			for _, proc := range processes {
				if exitErr := proc.ExitError(); exitErr != nil {
					t.Fatalf("agents did not reconnect after server restart: %v", exitErr)
				}
			}
			t.Fatalf("agents did not reconnect after server restart: %v", err)
		}
	}
}

func TestLighthouseAuthBootIntegration(t *testing.T) {
	configureWebsocketDialer(t)

	token := "auth-token"
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_SECRET", token)

	projectDir, binPath := getSharedApp(t)

	addr := findFreeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	serverProc, baseURL := startAppServer(t, projectDir, binPath, port, token)
	defer stopProcAsync(t, "server", serverProc, 1*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	if err := waitForServerReady(ctx, baseURL, token, 2*time.Second); err != nil {
		t.Fatalf("control plane not ready: %v", err)
	}

	t.Log("assertion: control plane responds with 401 for invalid token")
	req, err := http.NewRequest(http.MethodGet, baseURL+"/lighthouse/api/agents", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer bad-token")
	resp, err := (&http.Client{Timeout: 200 * time.Millisecond}).Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	t.Log("assertion: query-string token does not authorize control plane requests")
	queryResp, err := (&http.Client{Timeout: 200 * time.Millisecond}).Get(baseURL + "/lighthouse/api/agents?token=" + token)
	if err != nil {
		t.Fatalf("query-token request failed: %v", err)
	}
	_ = queryResp.Body.Close()
	if queryResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for query-token auth, got %d", queryResp.StatusCode)
	}

	t.Log("assertion: devwatch source registers dev agent after startup")
	wsURL := url.URL{Scheme: "ws", Host: "127.0.0.1:" + port, Path: "/lighthouse/ws/devwatch"}
	t.Setenv("LIGHTHOUSE_URL", wsURL.String())
	streamer := newDevwatchStreamer(wsURL.String(), token)
	if streamer == nil {
		t.Fatal("expected devwatch streamer to be initialized")
	}
	streamer.mu.Lock()
	streamer.startDelay = 0
	streamer.startAt = time.Now().Add(-time.Second)
	streamer.waitForServer = false
	streamer.lastAttempt = time.Time{}
	streamer.mu.Unlock()
	defer streamer.Close()

	if err := forceReconnect(streamer, 300*time.Millisecond); err != nil {
		t.Fatalf("devwatch connect failed: %v", err)
	}
	if err := waitForDevAgent(ctx, baseURL, token, 1*time.Second); err != nil {
		t.Fatalf("dev agent missing: %v", err)
	}

	t.Log("assertion: agents register")
	processes, expectedSources := startRealProcesses(t, baseURL, token, projectDir, binPath, project.Components{
		WebAPI:    true,
		WebUI:     true,
		Scheduler: true,
		Jobs:      true,
	})
	expectedSources = append(expectedSources, "http")
	for _, proc := range processes {
		defer stopProcAsync(t, proc.name, proc, 1*time.Second)
	}
	if err := waitForAgents(ctx, baseURL, token, expectedSources, 5*time.Second); err != nil {
		for _, proc := range processes {
			if exitErr := proc.ExitError(); exitErr != nil {
				t.Fatalf("agents did not register: %v", exitErr)
			}
		}
		t.Fatalf("agents did not register: %v", err)
	}
}

func TestLighthouseStorageDownloadAuthIntegration(t *testing.T) {
	token := "storage-download-token"
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_SECRET", token)

	projectDir, binPath := getSharedApp(t)
	filePath := filepath.Join(projectDir, "storage", "app", "private", "lighthouse-download-test.txt")
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		t.Fatalf("mkdir storage root: %v", err)
	}
	if err := os.WriteFile(filePath, []byte("alpha-download"), 0o644); err != nil {
		t.Fatalf("write storage file: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(filePath) })

	addr := findFreeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	serverProc, baseURL := startAppServer(t, projectDir, binPath, port, token)
	defer stopProcAsync(t, "server", serverProc, 1*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := waitForServerReady(ctx, baseURL, token, 2*time.Second); err != nil {
		t.Fatalf("control plane not ready: %v", err)
	}

	downloadURL := baseURL + "/lighthouse/api/storage/download?disk=default&path=" + url.QueryEscape("lighthouse-download-test.txt")

	resp, err := (&http.Client{Timeout: 300 * time.Millisecond}).Get(downloadURL)
	if err != nil {
		t.Fatalf("unauthorized request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
	}

	req, err := http.NewRequest(http.MethodGet, downloadURL, nil)
	if err != nil {
		t.Fatalf("build authorized request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = (&http.Client{Timeout: 300 * time.Millisecond}).Do(req)
	if err != nil {
		t.Fatalf("authorized request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("authorized status = %d, want %d\nbody:\n%s", resp.StatusCode, http.StatusOK, string(body))
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "alpha-download" {
		t.Fatalf("download body = %q", string(body))
	}
}

// TestLighthouseStorageCursorIntegration checks that each cursor command reaches S3 exactly once.
func TestLighthouseStorageCursorIntegration(t *testing.T) {
	const (
		token  = "storage-cursor-token"
		cursor = "next+/opaque="
	)
	requests := make(chan url.Values, 8)
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && r.URL.Path == "/test/reports/note.txt" {
			w.Header().Set("Content-Length", "1")
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/test/reports/note.txt" {
			// The object can grow after Stat. The body must still be bounded.
			_, _ = w.Write(bytes.Repeat([]byte("x"), (32<<20)+1))
			return
		}
		query := r.URL.Query()
		if query.Get("list-type") != "2" {
			http.Error(w, "expected ListObjectsV2", http.StatusBadRequest)
			return
		}
		select {
		case requests <- query:
		default:
			t.Error("too many S3 list requests")
		}
		w.Header().Set("Content-Type", "application/xml")
		switch query.Get("continuation-token") {
		case "":
			// The provider may spend an entire page on the current folder's marker.
			fmt.Fprintf(w, "<ListBucketResult><Contents><Key>reports/</Key><Size>0</Size></Contents><IsTruncated>true</IsTruncated><NextContinuationToken>%s</NextContinuationToken></ListBucketResult>", cursor)
		case cursor:
			fmt.Fprint(w, "<ListBucketResult><Contents><Key>reports/note.txt</Key><Size>4</Size></Contents><IsTruncated>false</IsTruncated></ListBucketResult>")
		default:
			http.Error(w, "<Error><Code>InvalidArgument</Code></Error>", http.StatusBadRequest)
		}
	}))
	t.Cleanup(s3.Close)

	projectDir := t.TempDir()
	renderAppAtDir(t, projectDir)
	if err := os.MkdirAll(filepath.Join(projectDir, "storage", "app", "private", "reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(projectDir, "storage", "app", "private", "reports", name), []byte("note"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	envFiles := []string{filepath.Join(projectDir, ".env"), filepath.Join(projectDir, ".env.host")}
	if err := testkit.ReplaceOrAppendEnvValues(envFiles, map[string]string{
		"STORAGE_SUPPORTED_DRIVERS":         "local,s3",
		"STORAGE_ARCHIVE_DRIVER":            "s3",
		"STORAGE_ARCHIVE_BUCKET":            "test",
		"STORAGE_ARCHIVE_REGION":            "us-east-1",
		"STORAGE_ARCHIVE_ENDPOINT":          s3.URL,
		"STORAGE_ARCHIVE_ACCESS_KEY_ID":     "test",
		"STORAGE_ARCHIVE_SECRET_ACCESS_KEY": "test",
		"STORAGE_ARCHIVE_USE_PATH_STYLE":    "true",
	}); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(testkit.EnsureIntegrationForjBinary(t), "generate", "--storage")
	cmd.Dir = projectDir
	cmd.Env = testkit.IntegrationGoProcessEnv(t, nil)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate S3 storage: %v\n%s", err, out)
	}
	binPath := buildRenderedDefaultApp(t, projectDir, nil, "build app with S3 storage")
	_, port, _ := net.SplitHostPort(findFreeAddr(t))
	server, baseURL := startAppServer(t, projectDir, binPath, port, token)
	defer func() {
		stopProcAsync(t, "server", server, time.Second)
		if t.Failed() {
			t.Log(server.Output())
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := waitForServerReady(ctx, baseURL, token, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := waitForAgents(ctx, baseURL, token, []string{"http"}, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	conn := dialWS(t, baseURL, "/lighthouse/ws/console", token)
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		id, disk, cursor, wantCursor string
		offset, limit                int
		wantPath                     string
		wantError                    string
		command                      string
	}{
		{id: "first", disk: "archive", limit: 0, wantCursor: cursor},
		{id: "next", disk: "archive", cursor: cursor, limit: 2000, wantPath: "reports/note.txt"},
		{id: "expired", disk: "archive", cursor: "expired", limit: 100, wantError: "InvalidArgument"},
		{id: "local", disk: "default", offset: 1, limit: 1, wantPath: "reports/b.txt"},
		{id: "preview-grew-after-stat", disk: "archive", command: "storage:get", wantError: "file exceeds byte limit"},
		{id: "local-token", disk: "default", cursor: cursor, limit: 100, wantError: "does not support cursor pagination"},
		{id: "rename-folder-with-matching-file", disk: "archive", command: "storage:move", wantError: "resolves to a different entry type"},
		{id: "delete-folder-with-matching-file", disk: "archive", command: "storage:delete", wantError: "resolves to a different entry type"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			command := tc.command
			params := map[string]any{"disk": tc.disk}
			if command == "" {
				command = "storage:list"
				params["path"] = "reports"
				params["cursor"] = tc.cursor
				params["limit"] = tc.limit
				params["offset"] = tc.offset
			} else {
				params["is_dir"] = true
				if command == "storage:move" {
					params["from"] = "reports/note.txt"
					params["to"] = "reports/renamed"
				} else {
					params["path"] = "reports/note.txt"
				}
			}
			if err := conn.WriteJSON(map[string]any{
				"type": "command", "id": tc.id, "destination": "http",
				"payload": map[string]any{"name": command, "params": params},
			}); err != nil {
				t.Fatal(err)
			}
			var msg struct {
				ReplyTo string `json:"reply_to"`
				Payload struct {
					OK    bool   `json:"ok"`
					Error string `json:"error"`
					Data  struct {
						NextCursor *string `json:"next_cursor"`
						HasMore    bool    `json:"has_more"`
						Entries    []struct {
							Path string `json:"path"`
						} `json:"entries"`
					} `json:"data"`
				} `json:"payload"`
			}
			for msg.ReplyTo != tc.id {
				if err := conn.ReadJSON(&msg); err != nil {
					t.Fatal(err)
				}
			}
			switch {
			case tc.wantError != "":
				if msg.Payload.OK || !strings.Contains(msg.Payload.Error, tc.wantError) {
					t.Fatalf("expected %q, got %+v", tc.wantError, msg.Payload)
				}
			case !msg.Payload.OK:
				t.Fatalf("list failed: %s", msg.Payload.Error)
			case tc.disk == "default":
				if msg.Payload.Data.NextCursor != nil {
					t.Fatal("local disk advertised cursor paging")
				}
				data := msg.Payload.Data
				if !data.HasMore || len(data.Entries) != 1 || data.Entries[0].Path != tc.wantPath {
					t.Fatalf("expected offset page containing %q with more results, got %+v", tc.wantPath, data)
				}
			default:
				data := msg.Payload.Data
				if data.NextCursor == nil || *data.NextCursor != tc.wantCursor {
					t.Fatalf("unexpected next cursor: %v", data.NextCursor)
				}
				if tc.wantPath == "" {
					if len(data.Entries) != 0 {
						t.Fatalf("folder marker appeared in results: %+v", data.Entries)
					}
				} else if len(data.Entries) != 1 || data.Entries[0].Path != tc.wantPath {
					t.Fatalf("expected %q, got %+v", tc.wantPath, data.Entries)
				}
			}
			if tc.disk == "archive" && command == "storage:list" {
				select {
				case query := <-requests:
					wantLimit := "100"
					if tc.limit > 1000 {
						wantLimit = "1000"
					}
					if query.Get("prefix") != "reports/" || query.Get("delimiter") != "/" ||
						query.Get("continuation-token") != tc.cursor || query.Get("max-keys") != wantLimit {
						t.Fatalf("unexpected S3 list query: %v", query)
					}
				default:
					t.Fatal("S3 did not receive a list request")
				}
			}
			select {
			case query := <-requests:
				t.Fatalf("unexpected extra S3 list request: %v", query)
			default:
			}
		})
	}

	t.Run("download grew after stat", func(t *testing.T) {
		endpoint := baseURL + "/lighthouse/api/storage/download?disk=archive&path=" + url.QueryEscape("reports/note.txt")
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("download status = %d, want 413", resp.StatusCode)
		}
	})
}

func TestLighthouseStorageDownloadSizeLimitIntegration(t *testing.T) {
	token := "storage-limit-token"
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_SECRET", token)

	projectDir, binPath := getSharedApp(t)
	filePath := filepath.Join(projectDir, "storage", "app", "private", "lighthouse-download-too-large.bin")
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		t.Fatalf("mkdir storage root: %v", err)
	}
	oversized := bytes.Repeat([]byte("a"), (32<<20)+(1<<20))
	if err := os.WriteFile(filePath, oversized, 0o644); err != nil {
		t.Fatalf("write oversized storage file: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(filePath) })

	addr := findFreeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	serverProc, baseURL := startAppServer(t, projectDir, binPath, port, token)
	defer stopProcAsync(t, "server", serverProc, 1*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := waitForServerReady(ctx, baseURL, token, 2*time.Second); err != nil {
		t.Fatalf("control plane not ready: %v", err)
	}

	downloadURL := baseURL + "/lighthouse/api/storage/download?disk=default&path=" + url.QueryEscape("lighthouse-download-too-large.bin")
	req, err := http.NewRequest(http.MethodGet, downloadURL, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want %d\nbody:\n%s", resp.StatusCode, http.StatusRequestEntityTooLarge, string(body))
	}
}

func TestLighthouseOutOfOrderIntegration(t *testing.T) {
	configureWebsocketDialer(t)

	token := "retry-token"
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_SECRET", token)

	projectDir, binPath := getSharedApp(t)

	addr := findFreeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	baseURL := "http://127.0.0.1:" + port

	t.Log("assertion: devwatch reconnects when server comes up")
	wsURL := url.URL{Scheme: "ws", Host: "127.0.0.1:" + port, Path: "/lighthouse/ws/devwatch"}
	t.Setenv("LIGHTHOUSE_URL", wsURL.String())
	streamer := newDevwatchStreamer(wsURL.String(), token)
	if streamer == nil {
		t.Fatal("expected devwatch streamer to be initialized")
	}
	streamer.mu.Lock()
	streamer.startDelay = 0
	streamer.startAt = time.Now().Add(-time.Second)
	streamer.waitForServer = false
	streamer.lastAttempt = time.Time{}
	streamer.mu.Unlock()
	defer streamer.Close()

	serverProc, _ := startAppServer(t, projectDir, binPath, port, token)
	defer stopProcAsync(t, "server", serverProc, 1*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := waitForServerReady(ctx, baseURL, token, 2*time.Second); err != nil {
		t.Fatalf("control plane not ready: %v", err)
	}
	if err := waitForDevAgent(ctx, baseURL, token, 5*time.Second); err != nil {
		t.Fatalf("dev agent did not register after server start: %v", err)
	}
}

func TestLighthousePartialRestartIntegration(t *testing.T) {
	configureWebsocketDialer(t)

	token := "partial-token"
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_SECRET", token)

	projectDir, binPath := getSharedApp(t)

	addr := findFreeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	serverProc, baseURL := startAppServer(t, projectDir, binPath, port, token)
	defer stopProcAsync(t, "server", serverProc, 1*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := waitForServerReady(ctx, baseURL, token, 2*time.Second); err != nil {
		t.Fatalf("control plane not ready: %v", err)
	}

	processes, expectedSources := startRealProcesses(t, baseURL, token, projectDir, binPath, project.Components{
		Scheduler: true,
		Jobs:      true,
	})
	for _, proc := range processes {
		defer stopProcAsync(t, proc.name, proc, 1*time.Second)
	}
	if err := waitForAgents(ctx, baseURL, token, expectedSources, 3*time.Second); err != nil {
		t.Fatalf("agents did not register: %v", err)
	}

	var schedulerProc *procHandle
	for _, proc := range processes {
		if proc.name == "scheduler" {
			schedulerProc = proc
			break
		}
	}
	if schedulerProc == nil {
		t.Fatal("scheduler process not started")
	}
	stopProcAsync(t, "scheduler", schedulerProc, 1*time.Second)

	t.Log("assertion: scheduler agent disappears while others remain")
	if err := waitForAgentMissing(ctx, baseURL, token, "scheduler", 1*time.Second); err != nil {
		t.Fatalf("scheduler did not disappear: %v", err)
	}

	env := buildAgentEnv(t, baseURL, token)
	restarted := startProcess(t, "scheduler", projectDir, binPath, env, "schedule:run")
	defer stopProcAsync(t, "scheduler-restart", restarted, 1*time.Second)

	t.Log("assertion: scheduler agent reconnects")
	if err := waitForAgents(ctx, baseURL, token, []string{"scheduler"}, 3*time.Second); err != nil {
		t.Fatalf("scheduler did not reconnect: %v", err)
	}

	consoleConn := dialWS(t, baseURL, "/lighthouse/ws/console", token)
	defer consoleConn.Close()
	t.Log("assertion: schedule:list command works after restart")
	resp, err := sendConsoleCommand(t, consoleConn, "scheduler", "schedule:list", map[string]any{}, 1*time.Second)
	if err != nil {
		t.Fatalf("schedule:list command failed: %v", err)
	}
	if _, ok := resp["schedules"]; !ok {
		t.Fatalf("expected schedules payload, got %v", resp)
	}
}

func TestDevwatchStreamIntegration(t *testing.T) {
	configureWebsocketDialer(t)

	token := "devwatch-token"
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_SECRET", token)

	projectDir, binPath := getSharedApp(t)

	addr := findFreeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	serverProc, baseURL := startAppServer(t, projectDir, binPath, port, token)
	defer stopProcAsync(t, "server", serverProc, 1*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := waitForServerReady(ctx, baseURL, token, 1*time.Second); err != nil {
		t.Fatalf("control plane not ready: %v", err)
	}

	wsURL := url.URL{Scheme: "ws", Host: "127.0.0.1:" + port, Path: "/lighthouse/ws/devwatch"}
	t.Setenv("LIGHTHOUSE_URL", wsURL.String())
	streamer := newDevwatchStreamer(wsURL.String(), token)
	if streamer == nil {
		t.Fatal("expected devwatch streamer to be initialized")
	}
	streamer.mu.Lock()
	streamer.startDelay = 0
	streamer.startAt = time.Now().Add(-time.Second)
	streamer.waitForServer = false
	streamer.lastAttempt = time.Time{}
	streamer.mu.Unlock()
	defer streamer.Close()

	if err := forceReconnect(streamer, 300*time.Millisecond); err != nil {
		t.Fatalf("devwatch connect failed: %v", err)
	}

	consoleConn := dialWS(t, baseURL, "/lighthouse/ws/devwatch", token)
	defer consoleConn.Close()

	writer := newDevwatchWriter(io.Discard, streamer, "stdout", "API", nil)
	if _, err := writer.Write([]byte("Test > API > Hello\n")); err != nil {
		t.Fatalf("write devwatch line: %v", err)
	}

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		consoleConn.SetReadDeadline(deadline)
		var msg struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := consoleConn.ReadJSON(&msg); err != nil {
			t.Fatalf("read devwatch message: %v", err)
		}
		if msg.Type != "devwatch" {
			continue
		}
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Fatalf("decode devwatch payload: %v", err)
		}
		linePayload, ok := payload["line"]
		if !ok {
			continue
		}
		var line devwatchLine
		if err := json.Unmarshal(linePayload, &line); err != nil {
			t.Fatalf("decode devwatch line: %v", err)
		}
		if !strings.Contains(line.Line, "Test") {
			continue
		}
		if line.Watcher != "API" {
			t.Fatalf("expected watcher API, got %q", line.Watcher)
		}
		return
	}
	t.Fatal("devwatch message not received")
}

// TestLighthouseCommandRoutingIntegration targets a specific agent while the real HTTP agent shares its source.
func TestLighthouseCommandRoutingIntegration(t *testing.T) {
	configureWebsocketDialer(t)

	token := "command-token"
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_SECRET", token)

	projectDir, binPath := getSharedApp(t)

	addr := findFreeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	serverProc, baseURL := startAppServer(t, projectDir, binPath, port, token)
	defer stopProcAsync(t, "server", serverProc, 1*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := waitForServerReady(ctx, baseURL, token, 1*time.Second); err != nil {
		t.Fatalf("control plane not ready: %v", err)
	}

	if err := waitForAgents(ctx, baseURL, token, []string{"http"}, 3*time.Second); err != nil {
		t.Fatalf("app HTTP agent did not register: %v", err)
	}

	const agentKey = "TestApp/http/command-routing-test"
	agentConn := dialWS(t, baseURL, "/lighthouse/ws/agent", token)
	defer agentConn.Close()
	registerPayload, _ := json.Marshal(map[string]any{
		"id":            "agent-1",
		"key":           agentKey,
		"source":        "http",
		"app":           "TestApp",
		"version":       "test",
		"env":           "local",
		"capabilities":  []string{"routes"},
		"instance_id":   "instance-1",
		"instance_kind": "test",
		"host":          "localhost",
		"started_at":    time.Now(),
	})
	writeEncryptedAgentJSON(t, agentConn, token, map[string]any{
		"type":    "register",
		"id":      "reg-1",
		"source":  "http",
		"payload": json.RawMessage(registerPayload),
	})
	if err := waitForAgents(ctx, baseURL, token, []string{agentKey}, 3*time.Second); err != nil {
		t.Fatalf("test agent did not register: %v", err)
	}

	consoleConn := dialWS(t, baseURL, "/lighthouse/ws/console", token)
	defer consoleConn.Close()

	var inventory struct {
		Payload struct {
			Agents []struct {
				Key         string `json:"key"`
				ConnectedAt string `json:"connected_at"`
			} `json:"agents"`
		} `json:"payload"`
	}
	if err := consoleConn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := consoleConn.ReadJSON(&inventory); err != nil {
		t.Fatal(err)
	}
	var connectedAt string
	for _, agent := range inventory.Payload.Agents {
		if agent.Key == agentKey {
			connectedAt = agent.ConnectedAt
		}
	}
	if connectedAt == "" {
		t.Fatal("missing agent connection timestamp")
	}
	commandPayload, _ := json.Marshal(map[string]any{
		"connected_at": connectedAt,
		"name":         "routes:list",
		"params":       map[string]any{},
	})
	if err := consoleConn.WriteJSON(map[string]any{
		"type":        "command",
		"id":          "cmd-1",
		"destination": agentKey,
		"payload":     json.RawMessage(commandPayload),
	}); err != nil {
		t.Fatalf("send command: %v", err)
	}

	readDeadline := time.Now().Add(10 * time.Second)
	var gotCommand bool
	for time.Now().Before(readDeadline) {
		agentConn.SetReadDeadline(readDeadline)
		var msg struct {
			Type        string          `json:"type"`
			ID          string          `json:"id"`
			Destination string          `json:"destination"`
			Payload     json.RawMessage `json:"payload"`
		}
		readEncryptedAgentJSON(t, agentConn, token, &msg)
		if msg.Type != "command" || msg.Destination != agentKey {
			continue
		}
		gotCommand = true
		responsePayload, _ := json.Marshal(map[string]any{
			"ok":   true,
			"data": map[string]any{"value": "ok"},
		})
		writeEncryptedAgentJSON(t, agentConn, token, map[string]any{
			"type":     "response",
			"id":       "resp-1",
			"reply_to": msg.ID,
			"source":   "http",
			"payload":  json.RawMessage(responsePayload),
		})
		break
	}
	if !gotCommand {
		t.Fatal("agent did not receive command")
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		consoleConn.SetReadDeadline(deadline)
		var msg struct {
			Type    string          `json:"type"`
			ReplyTo string          `json:"reply_to"`
			Source  string          `json:"source"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := consoleConn.ReadJSON(&msg); err != nil {
			t.Fatalf("console read: %v", err)
		}
		if msg.Type != "response" || msg.ReplyTo != "cmd-1" {
			continue
		}
		if msg.Source != agentKey {
			t.Fatalf("response source = %q, want %q", msg.Source, agentKey)
		}
		var resp struct {
			Ok   bool            `json:"ok"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(msg.Payload, &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if !resp.Ok {
			t.Fatalf("response not ok: %s", string(msg.Payload))
		}
		return
	}
	t.Fatal("console did not receive response")
}

func TestLighthouseJobsQueueHealthIntegration(t *testing.T) {
	configureWebsocketDialer(t)

	redisHost := os.Getenv("REDIS_HOST")
	if redisHost == "" {
		redisHost = "127.0.0.1"
	}
	redisPort := os.Getenv("REDIS_PORT")
	if redisPort == "" {
		redisPort = "6379"
	}
	redisAddr := net.JoinHostPort(redisHost, redisPort)
	if !waitForTCP(t, redisAddr, 1*time.Second) {
		redisHost, redisPort = testkit.EnsureIntegrationRedis(t, services.StartRedisTestcontainer)
		redisAddr = net.JoinHostPort(redisHost, redisPort)
		if !waitForTCP(t, redisAddr, 5*time.Second) {
			t.Fatalf("redis not reachable at %s after provisioning testcontainer", redisAddr)
		}
	}

	token := "jobs-token"
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_SECRET", token)
	t.Setenv("REDIS_HOST", redisHost)
	t.Setenv("REDIS_PORT", redisPort)

	projectDir, binPath := getSharedApp(t)
	addr := findFreeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	serverProc, baseURL := startAppServer(t, projectDir, binPath, port, token)
	defer stopProcAsync(t, "server", serverProc, 1*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := waitForServerReady(ctx, baseURL, token, 1*time.Second); err != nil {
		t.Fatalf("control plane not ready: %v", err)
	}

	processes, _ := startRealProcesses(t, baseURL, token, projectDir, binPath, project.Components{Jobs: true})
	for _, proc := range processes {
		defer stopProcAsync(t, proc.name, proc, 1*time.Second)
	}
	if err := waitForAgents(ctx, baseURL, token, []string{"jobs"}, 2*time.Second); err != nil {
		t.Fatalf("jobs agent did not register: %v", err)
	}

	consoleConn := dialWS(t, baseURL, "/lighthouse/ws/console", token)
	defer consoleConn.Close()

	if _, err := waitForConsoleCommand(t, consoleConn, "jobs", "queue:queues", map[string]any{}, 3*time.Second); err != nil {
		for _, proc := range processes {
			t.Logf("%s output:\n%s", proc.name, proc.Output())
		}
		t.Fatalf("fetch initial queues failed: %v", err)
	}
	inventory, err := waitForConsoleCommand(t, consoleConn, "jobs", "queue:resources", map[string]any{}, 3*time.Second)
	if err != nil {
		t.Fatalf("fetch connections: %v", err)
	}
	entries, ok := inventory["resources"].([]any)
	if !ok || len(entries) == 0 {
		t.Fatalf("no queue connections: %v", inventory)
	}
	entry := entries[0].(map[string]any)
	if entry["name"] != "default" || entry["driver"] == "" || entry["default"] != true {
		t.Fatalf("bad default connection: %v", entry)
	}
	if _, err := sendConsoleCommand(t, consoleConn, "jobs", "queue:resource", map[string]any{
		"resource": "default", "driver": entry["driver"], "operation": "queue:queues",
	}, 2*time.Second); err != nil {
		t.Fatalf("resource inventory: %v", err)
	}
	if _, err := sendConsoleCommand(t, consoleConn, "jobs", "queue:pause", map[string]any{"queue": "default"}, 1*time.Second); err != nil {
		if !strings.Contains(err.Error(), `already paused`) {
			t.Fatalf("pause queue failed: %v", err)
		}
	}
	pausedResp, err := waitForConsoleCommand(t, consoleConn, "jobs", "queue:queues", map[string]any{}, 2*time.Second)
	if err != nil {
		t.Fatalf("fetch queues after pause failed: %v", err)
	}
	if pausedQueue := optionalQueueSnapshot(pausedResp, "default"); pausedQueue != nil {
		if paused, _ := pausedQueue["paused"].(bool); !paused {
			t.Fatal("expected queue to report paused=true after pause command")
		}
	}

	if _, err := sendConsoleCommand(t, consoleConn, "jobs", "queue:resume", map[string]any{"queue": "default"}, 1*time.Second); err != nil {
		t.Fatalf("resume queue failed: %v", err)
	}
	resumedResp, err := waitForConsoleCommand(t, consoleConn, "jobs", "queue:queues", map[string]any{}, 2*time.Second)
	if err != nil {
		t.Fatalf("fetch queues after resume failed: %v", err)
	}
	if resumedQueue := optionalQueueSnapshot(resumedResp, "default"); resumedQueue != nil {
		if paused, _ := resumedQueue["paused"].(bool); paused {
			t.Fatal("expected queue to report paused=false after resume command")
		}
	}
}

// TestLighthouseNamedRedisIntegration routes a live Redis operation alongside the App's local queue.
func TestLighthouseNamedRedisIntegration(t *testing.T) {
	configureWebsocketDialer(t)
	host, port := testkit.EnsureIntegrationRedis(t, services.StartRedisTestcontainer)
	lane := fmt.Sprintf("lighthouse-%d", time.Now().UnixNano())
	env := map[string]string{
		"QUEUE_DRIVER": "workerpool", "QUEUE_SUPPORTED_DRIVERS": "workerpool,redis",
		"QUEUE_OUTBOX_DRIVER": "redis", "QUEUE_OUTBOX_NAME": lane,
		"QUEUE_OUTBOX_ADDR": net.JoinHostPort(host, port), "QUEUE_OUTBOX_WORKERS": "1",
	}
	dir := t.TempDir()
	testkit.RenderProjectWithForj(t, dir, testkit.RenderProjectRequest{
		Config: project.Config{ProjectName: "TestApp", GoModuleName: "example.com/testapp",
			Render: project.RenderConfig{Components: project.Components{Jobs: true, WebAPI: true}}},
		EnvOverrides: env,
	})
	if err := testkit.ReplaceOrAppendEnvValues([]string{filepath.Join(dir, ".env"), filepath.Join(dir, ".env.host")}, env); err != nil {
		t.Fatal(err)
	}
	generateRenderedProject(t, dir, env)
	bin := buildRenderedDefaultApp(t, dir, env, "build Redis agent")
	const token = "named-jobs-test"
	_, httpPort, _ := net.SplitHostPort(findFreeAddr(t))
	server, url := startAppServer(t, dir, bin, httpPort, token)
	defer stopProcAsync(t, "server", server, time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := waitForServerReady(ctx, url, token, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	procs, _ := startRealProcesses(t, url, token, dir, bin, project.Components{Jobs: true})
	defer stopProcAsync(t, "jobs", procs[0], time.Second)
	if err := waitForAgents(ctx, url, token, []string{"jobs"}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	conn := dialWS(t, url, "/lighthouse/ws/console", token)
	defer conn.Close()
	run := func(op string) map[string]any {
		t.Helper()
		data, err := sendConsoleCommand(t, conn, "jobs", "queue:resource", map[string]any{
			"resource": "outbox", "driver": "redis", "operation": op, "queue": lane, "state": "pending",
		}, 3*time.Second)
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		return data
	}
	run("queue:pause")
	defer run("queue:resume")
	// Redis does not create a queue until the first dispatch. Hold the private
	// lane paused so the real worker cannot consume the fixture before inspection.
	const seed = `package queues

import (
	"testing"

	"goforj.dev/queue"
)

// TestSeedOutbox exercises the generated manager's named dispatch path.
func TestSeedOutbox(t *testing.T) {
	manager, err := NewManager()
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Outbox().Shutdown(t.Context())
	if _, err := manager.Dispatch(t.Context(), queue.NewJob("jobs:receipt").OnQueue("outbox")); err != nil {
		t.Fatal(err)
	}
}
`
	writeProjectRendererTestFile(t, filepath.Join(dir, "internal/resources/queues/outbox_test.go"), seed)
	cmd := exec.CommandContext(t.Context(), "go", "test", "./internal/resources/queues", "-run", "^TestSeedOutbox$", "-count=1")
	cmd.Dir = dir
	cmd.Env = testkit.IntegrationGoProcessEnv(t, env)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dispatch Redis job: %v\n%s", err, out)
	}
	defer run("queue:clear")
	jobs := run("queue:jobs")
	rows, ok := jobs["jobs"].([]any)
	if !ok || len(rows) != 1 || jobs["total"] != float64(1) {
		t.Fatalf("expected one pending Redis job, got %v", jobs)
	}
	row, ok := rows[0].(map[string]any)
	if !ok || row["application_type"] != "jobs:receipt" {
		t.Fatalf("wrong Redis job: %v", row)
	}
	if _, err := sendConsoleCommand(t, conn, "jobs", "queue:resource", map[string]any{
		"resource": "outbox", "driver": "workerpool", "operation": "queue:queues",
	}, 3*time.Second); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("expected stale driver rejection, got %v", err)
	}
}
