package lighthouse

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"goforj.dev/lighthouse/telemetry"
	"goforj.dev/str/v3"
)

// AgentInfo represents a connected agent.
type AgentInfo = telemetry.AgentInfo

type agentConn struct {
	info AgentInfo
	conn *wsConn
}

type pendingCommand struct {
	conn     *wsConn
	agentKey string
	agent    *wsConn
}

// Hub is the control-plane registry for agents and console connections.
type Hub struct {
	mu                sync.RWMutex
	agents            map[string]*agentConn
	pending           map[string]pendingCommand
	consoles          map[*wsConn]struct{}
	devwatch          map[*wsConn]struct{}
	sources           map[*wsConn]struct{}
	devwatchAgent     *AgentInfo
	logs              []LogEntry
	watchLog          []DevwatchLine
	watchLogByWatcher map[string][]DevwatchLine
	watcherOrder      []string
	watcherSet        map[string]struct{}
	logCap            int
	watchCap          int
}

// ClearDevwatchLog resets all cached dev watcher output.
func (h *Hub) ClearDevwatchLog() {
	h.mu.Lock()
	h.watchLog = nil
	if h.watchLogByWatcher == nil {
		h.watchLogByWatcher = map[string][]DevwatchLine{}
	} else {
		for k := range h.watchLogByWatcher {
			delete(h.watchLogByWatcher, k)
		}
	}
	h.watcherOrder = nil
	h.watcherSet = map[string]struct{}{}
	h.mu.Unlock()
}

// NewHub creates a new Hub instance.
func NewHub() *Hub {
	hub := &Hub{
		agents:            map[string]*agentConn{},
		pending:           map[string]pendingCommand{},
		consoles:          map[*wsConn]struct{}{},
		devwatch:          map[*wsConn]struct{}{},
		sources:           map[*wsConn]struct{}{},
		logCap:            5000,
		watchCap:          5000,
		watchLogByWatcher: map[string][]DevwatchLine{},
		watcherSet:        map[string]struct{}{},
	}
	hub.startPresenceTicker()
	return hub
}

// startPresenceTicker keeps devwatch presence fresh and pushes agent updates.
func (h *Hub) startPresenceTicker() {
	ticker := time.NewTicker(5 * time.Second)
	go func() {
		for range ticker.C {
			h.mu.Lock()
			if h.devwatchAgent != nil && len(h.sources) > 0 {
				h.devwatchAgent.LastSeen = time.Now()
			}
			hasConsoles := len(h.consoles) > 0
			h.mu.Unlock()
			if hasConsoles {
				h.BroadcastAgents()
			}
		}
	}()
}

// Agents returns a snapshot of connected agents.
func (h *Hub) Agents() []AgentInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()

	list := make([]AgentInfo, 0, len(h.agents))
	for _, agent := range h.agents {
		list = append(list, agent.info)
	}
	if h.devwatchAgent != nil {
		found := false
		for _, agent := range list {
			if agent.Key == h.devwatchAgent.Key {
				found = true
				break
			}
		}
		if !found {
			list = append(list, *h.devwatchAgent)
		}
	}
	return list
}

// LogSnapshot returns the most recent log entries up to limit.
func (h *Hub) LogSnapshot(limit int) []LogEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if limit <= 0 || limit > h.logCap {
		limit = h.logCap
	}
	if len(h.logs) == 0 {
		return []LogEntry{}
	}
	if limit > len(h.logs) {
		limit = len(h.logs)
	}
	start := len(h.logs) - limit
	snapshot := make([]LogEntry, 0, limit)
	for i := len(h.logs) - 1; i >= start; i-- {
		snapshot = append(snapshot, h.logs[i])
	}
	return snapshot
}

// RegisterConsole adds a console connection.
func (h *Hub) RegisterConsole(conn *wsConn) {
	h.mu.Lock()
	h.consoles[conn] = struct{}{}
	h.mu.Unlock()
	h.sendAgentsTo(conn)
	h.broadcastInspectControl()
}

// RegisterDevwatch adds a devwatch console connection.
func (h *Hub) RegisterDevwatch(conn *wsConn) {
	h.mu.Lock()
	h.devwatch[conn] = struct{}{}
	h.mu.Unlock()
	h.sendDevwatchTo(conn)
}

// RegisterDevwatchSource adds a devwatch source connection.
func (h *Hub) RegisterDevwatchSource(conn *wsConn) {
	h.mu.Lock()
	h.sources[conn] = struct{}{}
	h.mu.Unlock()
}

// RegisterDevwatchAgent tracks the dev watcher as an agent so the UI can display its status.
func (h *Hub) RegisterDevwatchAgent(conn *wsConn, info AgentInfo) {
	h.mu.Lock()
	info.LastSeen = time.Now()
	info.ConnectedAt = time.Now()
	info = normalizeAgentInfo(info)
	if old := h.agents[info.Key]; old != nil && old.conn != conn {
		h.dropCommandsLocked(info.Key)
	}
	h.agents[info.Key] = &agentConn{info: info, conn: conn}
	copyInfo := info
	h.devwatchAgent = &copyInfo
	h.mu.Unlock()
	h.BroadcastAgents()
}

// UnregisterConsole removes a console connection.
func (h *Hub) UnregisterConsole(conn *wsConn) {
	h.mu.Lock()
	delete(h.consoles, conn)
	for id, cmd := range h.pending {
		if cmd.conn == conn {
			delete(h.pending, id)
		}
	}
	h.mu.Unlock()
	h.broadcastInspectControl()
}

// UnregisterDevwatch removes a devwatch console connection.
func (h *Hub) UnregisterDevwatch(conn *wsConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.devwatch, conn)
}

// UnregisterDevwatchSource removes a devwatch source connection.
func (h *Hub) UnregisterDevwatchSource(conn *wsConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.sources, conn)
}

// RegisterAgent stores a new agent connection.
func (h *Hub) RegisterAgent(conn *wsConn, info AgentInfo) {
	h.mu.Lock()
	info.LastSeen = time.Now()
	info.ConnectedAt = time.Now()
	info = normalizeAgentInfo(info)
	if old := h.agents[info.Key]; old != nil && old.conn != conn {
		h.dropCommandsLocked(info.Key)
	}
	h.agents[info.Key] = &agentConn{info: info, conn: conn}
	h.mu.Unlock()
	h.BroadcastAgents()
	h.broadcastInspectControl()
}

// UpdateHeartbeat updates the last seen timestamp for an agent.
func (h *Hub) UpdateHeartbeat(source string, startedAt time.Time) {
	h.updateHeartbeat(source, startedAt, nil)
}

// updateHeartbeat ignores late heartbeats from a replaced connection.
func (h *Hub) updateHeartbeat(source string, startedAt time.Time, conn *wsConn) {
	h.mu.Lock()
	agent := h.agents[source]
	if agent == nil || (conn != nil && agent.conn != conn) {
		h.mu.Unlock()
		return
	}
	agent.info.LastSeen = time.Now()
	if !startedAt.IsZero() {
		agent.info.StartedAt = startedAt
	}
	h.mu.Unlock()
	h.BroadcastAgents()
}

// RemoveAgent removes a disconnected agent.
func (h *Hub) RemoveAgent(source string) {
	h.removeAgent(source, nil)
}

// dropCommandsLocked releases console references when a worker can no longer answer.
func (h *Hub) dropCommandsLocked(source string) {
	for id, command := range h.pending {
		if command.agentKey == source {
			delete(h.pending, id)
		}
	}
}

// removeAgent prevents a late disconnect from removing a replacement with the same key.
func (h *Hub) removeAgent(source string, conn *wsConn) {
	h.mu.Lock()
	if current := h.agents[source]; conn != nil && (current == nil || current.conn != conn) {
		h.mu.Unlock()
		return
	}
	h.dropCommandsLocked(source)
	delete(h.agents, source)
	if h.devwatchAgent != nil && h.devwatchAgent.Key == source {
		h.devwatchAgent = nil
	}
	h.mu.Unlock()
	h.BroadcastAgents()
}

// RouteCommand sends a command to the destination agent and tracks the response.
func (h *Hub) RouteCommand(conn *wsConn, msg Message) error {
	return h.routeCommand(conn, msg, nil)
}

// routeCommand checks the selected session under the same lock used to resolve its socket.
func (h *Hub) routeCommand(conn *wsConn, msg Message, connectedAt *time.Time) error {
	h.mu.Lock()
	agent := h.agents[msg.Destination]
	if agent == nil {
		var ambiguous bool
		agent, ambiguous = h.resolveAgentLocked(msg.Destination)
		if ambiguous {
			h.mu.Unlock()
			return fmt.Errorf("agent is ambiguous: %s", msg.Destination)
		}
		if agent == nil {
			h.mu.Unlock()
			return fmt.Errorf("agent not connected: %s", msg.Destination)
		}
	}
	if connectedAt != nil && (!agent.info.ConnectedAt.Equal(*connectedAt) || agent.info.Key != msg.Destination) {
		h.mu.Unlock()
		return fmt.Errorf("agent changed, refresh before retrying")
	}
	command := pendingCommand{conn: conn, agentKey: agent.info.Key, agent: agent.conn}
	if conn != nil {
		if _, exists := h.pending[msg.ID]; exists {
			h.mu.Unlock()
			return fmt.Errorf("duplicate pending command ID")
		}
		h.pending[msg.ID] = command
	}
	h.mu.Unlock()

	err := agent.conn.writeJSON(msg)
	if err != nil && conn != nil {
		h.mu.Lock()
		if h.pending[msg.ID] == command {
			delete(h.pending, msg.ID)
		}
		h.mu.Unlock()
	}
	return err
}

// resolveAgentLocked selects a unique connected agent for a console command.
func (h *Hub) resolveAgentLocked(target string) (*agentConn, bool) {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, false
	}
	var match *agentConn
	for _, agent := range h.agents {
		if agent == nil {
			continue
		}
		if agent.info.GroupKey != target && agent.info.Source != target {
			continue
		}
		if match != nil {
			return nil, true
		}
		match = agent
	}
	return match, false
}

// HandleResponse routes a response back to the waiting console.
func (h *Hub) HandleResponse(msg Message) {
	h.handleResponse(msg, nil)
}

// handleResponse only accepts a reply from the socket that received the command.
func (h *Hub) handleResponse(msg Message, conn *wsConn) {
	h.mu.Lock()
	pending := h.pending[msg.ReplyTo]
	if conn != nil && pending.agent != conn {
		h.mu.Unlock()
		return
	}
	delete(h.pending, msg.ReplyTo)
	h.mu.Unlock()

	if pending.agentKey != "" {
		msg.Source = pending.agentKey
	}
	if pending.conn != nil {
		_ = pending.conn.writeJSON(msg)
	}
}

// RecordEvent stores a log entry if present and broadcasts the event.
func (h *Hub) RecordEvent(msg Message) {
	var payload struct {
		Log LogEntry `json:"log"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err == nil {
		if payload.Log.Message != "" || payload.Log.Level != "" {
			payload.Log.Source = msg.Source
			h.addLog(payload.Log)
		}
	}
	h.BroadcastEvent(msg)
}

// BroadcastEvent sends an event message to all console connections.
func (h *Hub) BroadcastEvent(msg Message) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for conn := range h.consoles {
		_ = conn.writeJSON(msg)
	}
}

// BroadcastAgents sends the current agent list to all consoles.
func (h *Hub) BroadcastAgents() {
	h.mu.RLock()
	agents := make([]AgentInfo, 0, len(h.agents)+1)
	for _, agent := range h.agents {
		agents = append(agents, agent.info)
	}
	if h.devwatchAgent != nil {
		found := false
		for _, agent := range agents {
			if agent.Key == h.devwatchAgent.Key {
				found = true
				break
			}
		}
		if !found {
			agents = append(agents, *h.devwatchAgent)
		}
	}
	consoles := make([]*wsConn, 0, len(h.consoles))
	for conn := range h.consoles {
		consoles = append(consoles, conn)
	}
	h.mu.RUnlock()

	payload, err := json.Marshal(map[string]any{"agents": agents})
	if err != nil {
		return
	}
	msg := Message{Type: "event", Payload: payload}
	for _, conn := range consoles {
		_ = conn.writeJSON(msg)
	}
}

// RecordDevwatch stores and broadcasts watcher output.
func (h *Hub) RecordDevwatch(line DevwatchLine) {
	h.mu.Lock()
	h.watchLog = append(h.watchLog, line)
	if len(h.watchLog) > h.watchCap {
		h.watchLog = h.watchLog[len(h.watchLog)-h.watchCap:]
	}
	if line.Watcher != "" {
		buffer := h.watchLogByWatcher[line.Watcher]
		buffer = append(buffer, line)
		if len(buffer) > h.watchCap {
			buffer = buffer[len(buffer)-h.watchCap:]
		}
		h.watchLogByWatcher[line.Watcher] = buffer
		if _, exists := h.watcherSet[line.Watcher]; !exists {
			h.watcherSet[line.Watcher] = struct{}{}
			h.watcherOrder = append(h.watcherOrder, line.Watcher)
		}
	}
	consoles := make([]*wsConn, 0, len(h.devwatch))
	for conn := range h.devwatch {
		consoles = append(consoles, conn)
	}
	h.mu.Unlock()

	payload, err := json.Marshal(map[string]any{"line": line})
	if err != nil {
		return
	}
	msg := Message{Type: "devwatch", Payload: payload}
	for _, conn := range consoles {
		_ = conn.writeJSON(msg)
	}
}

// BroadcastDevwatchControl sends a devwatch control message to sources.
func (h *Hub) BroadcastDevwatchControl(payload json.RawMessage) {
	h.mu.RLock()
	sources := make([]*wsConn, 0, len(h.sources))
	for conn := range h.sources {
		sources = append(sources, conn)
	}
	h.mu.RUnlock()

	msg := Message{Type: "devwatch-control", Payload: payload}
	for _, conn := range sources {
		_ = conn.writeJSON(msg)
	}
}

// sendAgentsTo pushes the current agent list to a single console.
func (h *Hub) sendAgentsTo(conn *wsConn) {
	agents := h.Agents()
	payload, err := json.Marshal(map[string]any{"agents": agents})
	if err != nil {
		return
	}
	msg := Message{Type: "event", Payload: payload}
	_ = conn.writeJSON(msg)
}

// sendDevwatchTo replays the cached devwatch output to a console.
func (h *Hub) sendDevwatchTo(conn *wsConn) {
	h.mu.RLock()
	lines := make([]DevwatchLine, 0, len(h.watchLog))
	lines = append(lines, h.watchLog...)
	watchers := make(map[string][]DevwatchLine, len(h.watchLogByWatcher))
	for name, buffer := range h.watchLogByWatcher {
		watchers[name] = append([]DevwatchLine{}, buffer...)
	}
	order := append([]string{}, h.watcherOrder...)
	h.mu.RUnlock()

	payload, err := json.Marshal(map[string]any{
		"lines":         lines,
		"watchers":      watchers,
		"watcher_order": order,
	})
	if err != nil {
		return
	}
	msg := Message{Type: "devwatch", Payload: payload}
	_ = conn.writeJSON(msg)
}

// broadcastInspectControl tells connected agents when console subscriptions change.
func (h *Hub) broadcastInspectControl() {
	h.mu.RLock()
	active := len(h.consoles) > 0
	agents := make([]*wsConn, 0, len(h.agents))
	for _, agent := range h.agents {
		if agent.conn != nil {
			agents = append(agents, agent.conn)
		}
	}
	h.mu.RUnlock()

	payload, err := json.Marshal(InspectControl{Active: active})
	if err != nil {
		return
	}
	msg := Message{Type: "inspect-control", Payload: payload}
	for _, conn := range agents {
		_ = conn.writeJSON(msg)
	}
}

// addLog appends a log entry to the ring buffer.
func (h *Hub) addLog(entry LogEntry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logs = append(h.logs, entry)
	if len(h.logs) > h.logCap {
		h.logs = h.logs[len(h.logs)-h.logCap:]
	}
}

// parseAgentInfo decodes agent registration payloads.
func parseAgentInfo(raw json.RawMessage) (AgentInfo, error) {
	var info AgentInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return AgentInfo{}, err
	}
	return normalizeAgentInfo(info), nil
}

// normalizeAgentInfo gives every runtime a stable command key without changing the raw runtime source.
func normalizeAgentInfo(info AgentInfo) AgentInfo {
	info.ID = strings.TrimSpace(info.ID)
	info.Source = strings.TrimSpace(info.Source)
	info.Project = strings.TrimSpace(info.Project)
	info.App = strings.TrimSpace(info.App)
	info.Host = strings.TrimSpace(info.Host)
	info.InstanceID = strings.TrimSpace(info.InstanceID)
	if info.App == "" {
		info.App = "app"
	}
	info.GroupKey = strings.TrimSpace(info.GroupKey)
	if info.GroupKey == "" {
		info.GroupKey = agentGroupKey(info.App, info.Source)
	}
	info.InstanceKey = strings.TrimSpace(info.InstanceKey)
	if info.InstanceKey == "" {
		info.InstanceKey = agentInstanceKey(info)
	}
	info.Key = strings.TrimSpace(info.Key)
	if info.Key == "" {
		info.Key = agentKey(info.GroupKey, info.InstanceKey)
	}
	return info
}

// agentGroupKey groups instances by App and source for console targeting.
func agentGroupKey(appName string, source string) string {
	appName = agentKeyPart(appName)
	source = agentKeyPart(source)
	if source == "" {
		source = "app"
	}
	if appName == "" || appName == "app" {
		return source
	}
	return appName + "/" + source
}

// agentKey qualifies an instance within its App and source group.
func agentKey(groupKey string, instanceKey string) string {
	groupKey = strings.Trim(strings.Join(strings.Fields(strings.TrimSpace(groupKey)), "_"), "/")
	instanceKey = agentKeyPart(instanceKey)
	if groupKey == "" {
		groupKey = "app"
	}
	if instanceKey == "" {
		return groupKey
	}
	return groupKey + "/" + instanceKey
}

// agentInstanceKey chooses the stable instance identity advertised by this agent.
func agentInstanceKey(info AgentInfo) string {
	if info.InstanceID != "" {
		return info.InstanceID
	}
	if info.Host != "" {
		return info.Host
	}
	return info.ID
}

// agentKeyPart normalizes whitespace in components of a console target.
func agentKeyPart(value string) string {
	value = str.Of(value).TrimSpace().ReplaceAll("/", "_").String()
	value = strings.Join(strings.Fields(value), "_")
	return value
}
