package lighthouse

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"goforj.dev/env/v3"
	"goforj.dev/lighthouse/access"
	"goforj.dev/lighthouseui"
	"goforj.dev/project"
	"goforj.dev/str/v3"
	"goforj.dev/web"
	"gopkg.in/yaml.v3"
)

// ServerConfig configures the dev console server.
type ServerConfig struct {
	Secret          string
	StorageDownload func(r web.Context, disk string, path string) error
	Inspects        InspectStore
	About           func() any
	Dashboard       func(web.Router)
}

const lighthouseAuthCookie = "lighthouse_token"
const lighthouseRouteBase = "/lighthouse"

// RouteBase returns the framework-owned HTTP mount used by Lighthouse and maintenance routing.
func RouteBase() string {
	return lighthouseRouteBase
}

// MaintenanceRouteAllowed reports whether a request targets a framework-owned Lighthouse route.
func MaintenanceRouteAllowed(method, path string) bool {
	base := strings.TrimRight(lighthouseRouteBase, "/")
	if !strings.HasPrefix(path, base) {
		return false
	}
	relative := strings.TrimPrefix(path, base)
	if method == http.MethodGet {
		switch relative {
		case "", "/", "/login", "/routes", "/schedules", "/queues", "/cache", "/storage", "/benchmarks", "/devwatch", "/config", "/commands", "/env", "/inspect/requests", "/inspect/commands", "/inspect/jobs", "/inspect/schedule", "/inspect/events", "/logs", "/components", "/api/agents", "/api/local", "/api/storage/download", "/api/env", "/api/goforj", "/api/about", "/api/inspect", "/ws/agent", "/ws/console", "/ws/devwatch":
			return true
		}
		return strings.HasPrefix(relative, "/assets/") || strings.HasPrefix(relative, "/auth/dev/") || strings.HasPrefix(relative, "/api/inspect/")
	}
	if method != http.MethodPost {
		return false
	}
	switch relative {
	case "/auth", "/auth/logout", "/auth/dev-session", "/api/env", "/api/editor", "/api/editor/symbols", "/api/goforj":
		return true
	default:
		return false
	}
}

// devSessions keeps single-use browser sign-ins scoped to the console that issued them.
type devSessions struct {
	mu      sync.Mutex
	expires map[string]time.Time
}

// Attach mounts the dev console routes onto the provided web router.
func Attach(router web.Router, hub *Hub, config ServerConfig) {
	if !Enabled() {
		return
	}
	sessions := devSessions{expires: make(map[string]time.Time)}
	group := router.Group(lighthouseRouteBase)
	if !env.Get("LIGHTHOUSE_ALLOW_REMOTE", false) {
		group.Use(access.LoopbackOnly)
	}
	baseURL := strings.TrimRight(str.Of(os.Getenv("APP_URL")).TrimSpace().String(), "/")
	if baseURL == "" {
		baseURL = "http://localhost:3000"
	}

	group.POST("/auth", func(r web.Context) error {
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := r.Bind(&req); err != nil {
			return r.NoContent(http.StatusBadRequest)
		}
		if strings.TrimSpace(req.Username) != "admin" {
			return r.NoContent(http.StatusUnauthorized)
		}
		if config.Secret == "" || req.Password != config.Secret {
			return r.NoContent(http.StatusUnauthorized)
		}
		r.SetCookie(&http.Cookie{
			Name:     lighthouseAuthCookie,
			Value:    config.Secret,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
		return r.NoContent(http.StatusNoContent)
	})

	group.POST("/auth/logout", func(r web.Context) error {
		r.SetCookie(&http.Cookie{
			Name:     lighthouseAuthCookie,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
		return r.NoContent(http.StatusNoContent)
	})
	if env.IsAppEnvLocal() {
		group.POST("/auth/dev-session", func(r web.Context) error {
			if config.Secret == "" {
				return r.NoContent(http.StatusServiceUnavailable)
			}
			if !authorizeWebBearerToken(r, config.Secret) {
				return r.NoContent(http.StatusUnauthorized)
			}
			code := uuid.NewString()
			sessions.store(code, time.Now().Add(30*time.Second))
			return r.JSON(http.StatusOK, map[string]any{
				"url": fmt.Sprintf("%s/auth/dev/%s", lighthouseRouteBase, code),
			})
		})
		group.GET("/auth/dev/:code", func(r web.Context) error {
			if config.Secret == "" {
				return r.NoContent(http.StatusServiceUnavailable)
			}
			if !sessions.consume(strings.TrimSpace(r.Param("code"))) {
				return r.NoContent(http.StatusUnauthorized)
			}
			r.SetCookie(&http.Cookie{
				Name:     lighthouseAuthCookie,
				Value:    config.Secret,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
			return r.Redirect(http.StatusSeeOther, lighthouseRouteBase)
		})
	}

	var agentLog agentAuthLog
	authMiddleware := func(next web.Handler) web.Handler {
		return func(r web.Context) error {
			authorized := authorizeWebRequest(r, config.Secret)
			if r.Path() == lighthouseRouteBase+"/ws/agent" {
				if !authorized {
					r.Set("goforj.lighthouse.agentAuthRejected", true)
				}
				if agentLog.observe(agentAuthKey(r), authorized, time.Now()) {
					warnAgentAuth(r.Get("goforj.lighthouse.authLogger"))
				}
			} else if !authorized {
				logLighthouseWebAuthFailure(r)
			}
			if !authorized {
				return r.NoContent(http.StatusUnauthorized)
			}
			return next(r)
		}
	}

	apiGroup := group.Group("/api", authMiddleware)
	wsGroup := group.Group("/ws", authMiddleware)

	apiGroup.GET("/agents", func(r web.Context) error {
		agents := hub.Agents()
		hasDev := false
		sources := make([]string, 0, len(agents))
		for _, agent := range agents {
			sources = append(sources, agent.Source)
			if agent.Source == "dev" {
				hasDev = true
			}
		}
		if !hasDev && lighthouseDebugEnabled() {
			log.Printf("lighthouse agents missing dev source; sources=%v pid=%d hub=%p", sources, os.Getpid(), hub)
		}
		return r.JSON(http.StatusOK, agents)
	})

	apiGroup.GET("/local", func(r web.Context) error {
		ip := r.RealIP()
		local := ip == "127.0.0.1" || ip == "::1"
		return r.JSON(http.StatusOK, map[string]any{"local": local})
	})
	if config.StorageDownload != nil {
		apiGroup.GET("/storage/download", func(r web.Context) error {
			return config.StorageDownload(r, r.Query("disk"), r.Query("path"))
		})
	}
	apiGroup.GET("/env", func(r web.Context) error {
		name := strings.TrimSpace(r.Query("file"))
		if name == "" {
			return r.JSON(http.StatusOK, map[string]any{
				"files": listEnvFiles(),
			})
		}
		path, ok := resolveEnvFile(name)
		if !ok {
			return r.NoContent(http.StatusNotFound)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return r.NoContent(http.StatusInternalServerError)
		}
		return r.JSON(http.StatusOK, map[string]any{
			"name":    name,
			"content": string(data),
		})
	})
	apiGroup.POST("/env", func(r web.Context) error {
		name := strings.TrimSpace(r.Query("file"))
		if name == "" {
			return r.NoContent(http.StatusBadRequest)
		}
		path, ok := resolveEnvFile(name)
		if !ok {
			return r.NoContent(http.StatusNotFound)
		}
		var payload struct {
			Content string `json:"content"`
		}
		if err := r.Bind(&payload); err != nil {
			return r.NoContent(http.StatusBadRequest)
		}
		if err := os.WriteFile(path, []byte(payload.Content), 0644); err != nil {
			return r.NoContent(http.StatusInternalServerError)
		}
		return r.NoContent(http.StatusNoContent)
	})

	apiGroup.POST("/editor", func(r web.Context) error {
		var payload editorRequest
		if err := r.Bind(&payload); err != nil {
			return r.NoContent(http.StatusBadRequest)
		}
		payload.Path = strings.TrimSpace(payload.Path)
		payload.Symbol = strings.TrimSpace(payload.Symbol)
		if payload.Path == "" && payload.Symbol == "" {
			return r.NoContent(http.StatusBadRequest)
		}
		if err := defaultEditorService.launch(payload); err != nil {
			log.Printf("failed to open editor: %v", err)
			return r.Text(http.StatusInternalServerError, err.Error())
		}
		return r.NoContent(http.StatusNoContent)
	})
	apiGroup.POST("/editor/symbols", func(r web.Context) error {
		var payload editorSymbolCheckRequest
		if err := r.Bind(&payload); err != nil {
			return r.NoContent(http.StatusBadRequest)
		}
		return r.JSON(http.StatusOK, map[string]any{
			"symbols": defaultEditorService.validateSymbols(payload.Symbols),
		})
	})

	apiGroup.GET("/goforj", func(r web.Context) error {
		project, err := loadProjectConfig()
		if err != nil {
			return r.NoContent(http.StatusInternalServerError)
		}
		return r.JSON(http.StatusOK, project)
	})
	if config.About != nil {
		apiGroup.GET("/about", func(r web.Context) error { return r.JSON(http.StatusOK, config.About()) })
	}
	listInspect := func(r web.Context) error {
		if config.Inspects == nil {
			return r.JSON(http.StatusOK, map[string]any{"inspects": []any{}})
		}
		limit := 50
		if raw := strings.TrimSpace(r.Query("limit")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
				limit = parsed
			}
		}
		items, err := config.Inspects.recent(r.Request().Context(), r.Query("source"), limit)
		if err != nil {
			return r.NoContent(http.StatusInternalServerError)
		}
		return r.JSON(http.StatusOK, map[string]any{"inspects": items})
	}
	apiGroup.GET("/inspect", listInspect)
	getInspect := func(r web.Context) error {
		if config.Inspects == nil {
			return r.NoContent(http.StatusNotFound)
		}
		record, ok, err := config.Inspects.byID(r.Request().Context(), r.Param("id"))
		if err != nil {
			return r.NoContent(http.StatusInternalServerError)
		}
		if !ok {
			return r.NoContent(http.StatusNotFound)
		}
		return r.JSON(http.StatusOK, record)
	}
	apiGroup.GET("/inspect/:id", getInspect)
	apiGroup.POST("/goforj", func(r web.Context) error {
		current, err := loadProjectConfig()
		if err != nil {
			return r.NoContent(http.StatusInternalServerError)
		}
		var payload struct {
			ProjectName  *string             `json:"project_name"`
			GoModuleName *string             `json:"module_name"`
			Dev          *devConfigUpdate    `json:"dev"`
			Components   *project.Components `json:"components"`
		}
		if err := r.Bind(&payload); err != nil {
			return r.NoContent(http.StatusBadRequest)
		}
		if payload.ProjectName != nil {
			current.ProjectName = strings.TrimSpace(*payload.ProjectName)
		}
		if payload.GoModuleName != nil && *payload.GoModuleName != "" {
			current.GoModuleName = *payload.GoModuleName
		}
		if payload.Dev != nil {
			applyDevConfigUpdate(&current.Dev, *payload.Dev)
		}
		if payload.Components != nil {
			current.Render.Components = *payload.Components
		}
		if err := saveProjectConfig(current); err != nil {
			return r.NoContent(http.StatusInternalServerError)
		}
		return r.NoContent(http.StatusNoContent)
	})

	wsGroup.GETWS("/agent", func(r web.Context, conn web.WebSocketConn) error {
		return handleAgentWS(r, conn, hub, config.Secret, config.Inspects)
	})

	wsGroup.GETWS("/console", func(r web.Context, conn web.WebSocketConn) error {
		return handleConsoleWS(r, conn, hub)
	})
	wsGroup.GETWS("/devwatch", func(r web.Context, conn web.WebSocketConn) error {
		return handleDevwatchWS(r, conn, hub)
	})

	if config.Dashboard != nil {
		config.Dashboard(group)
	} else {
		lighthouseui.Mount(group)
	}
}

// authorizeWebRequest accepts the console session cookie or an agent bearer token.
func authorizeWebRequest(r web.Context, token string) bool {
	if strings.TrimSpace(token) == "" {
		return false
	}
	if cookie, err := r.Cookie(lighthouseAuthCookie); err == nil && cookie != nil {
		if cookie.Value == token {
			return true
		}
	}
	return authorizeWebBearerToken(r, token)
}

// authorizeWebBearerToken checks the credential used by non-browser clients.
func authorizeWebBearerToken(r web.Context, token string) bool {
	if strings.TrimSpace(token) == "" {
		return false
	}
	auth := r.Header("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return false
	}
	return str.Of(auth).TrimPrefix("Bearer ").TrimSpace().String() == token
}

// store retains a short-lived sign-in code and expires older entries.
func (s *devSessions) store(code string, expiresAt time.Time) {
	if strings.TrimSpace(code) == "" {
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, value := range s.expires {
		if !value.After(now) {
			delete(s.expires, key)
		}
	}
	s.expires[code] = expiresAt
}

// consume redeems an unexpired sign-in code once.
func (s *devSessions) consume(code string) bool {
	if strings.TrimSpace(code) == "" {
		return false
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	expiresAt, ok := s.expires[code]
	if !ok {
		return false
	}
	delete(s.expires, code)
	return expiresAt.After(now)
}

// logLighthouseWebAuthFailure records which credential channels were present on a rejected request.
func logLighthouseWebAuthFailure(r web.Context) {
	if r == nil || !strings.HasPrefix(r.Path(), lighthouseRouteBase) {
		return
	}
	remote := strings.TrimSpace(r.RealIP())
	bearer := str.Of(r.Header("Authorization")).TrimPrefix("Bearer ").TrimSpace().String()
	hasCookie := false
	if cookie, err := r.Cookie(lighthouseAuthCookie); err == nil && cookie != nil && strings.TrimSpace(cookie.Value) != "" {
		hasCookie = true
	}

	log.Printf(
		"lighthouse http unauthorized path=%s remote=%s has_bearer=%t has_cookie=%t",
		r.Path(),
		remote,
		bearer != "",
		hasCookie,
	)
}

// lighthouseDebugEnabled recognizes the App and framework debug settings.
func lighthouseDebugEnabled() bool {
	for _, key := range []string{"LIGHTHOUSE_DEBUG", "FORJ_DEBUG", "APP_DEBUG", "DEBUG"} {
		value := os.Getenv(key)
		if value != "" && value != "0" {
			return true
		}
	}
	return false
}

// listEnvFiles lists available .env and .env.* files in the project root.
func listEnvFiles() []string {
	files := []string{}
	entries, err := os.ReadDir(".")
	if err != nil {
		return files
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == ".env" || strings.HasPrefix(name, ".env.") {
			files = append(files, name)
		}
	}
	return files
}

// resolveEnvFile validates an env filename and returns its path if it exists.
func resolveEnvFile(name string) (string, bool) {
	if name != ".env" && !strings.HasPrefix(name, ".env.") {
		return "", false
	}
	clean := filepath.Base(name)
	if clean != name {
		return "", false
	}
	path := filepath.Join(".", clean)
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	return path, true
}

// loadProjectConfig reads .goforj.yml into a project config instance.
func loadProjectConfig() (*project.Config, error) {
	return project.LoadProjectConfig()
}

// saveProjectConfig persists the project config back to .goforj.yml.
func saveProjectConfig(config *project.Config) error {
	config.UpdatedAt = time.Now().Format("2006-01-02 15:04:05 MST")
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	defer encoder.Close()
	if err := encoder.Encode(config); err != nil {
		return err
	}
	return os.WriteFile(".goforj.yml", buf.Bytes(), 0644)
}

// handleAgentWS processes upgraded agent websocket connections.
func handleAgentWS(_ web.Context, conn web.WebSocketConn, hub *Hub, secret string, inspectManager InspectStore) error {
	defer conn.Close()
	ws := newWSConnWithSecret(conn, secret)

	source := ""
	defer func() {
		if source != "" {
			hub.removeAgent(source, ws)
		}
	}()
	for {
		var msg Message
		if err := ws.readJSON(&msg); err != nil {
			return nil
		}
		if source != "" {
			msg.Source = source
		}
		switch msg.Type {
		case "register":
			info, err := parseAgentInfo(msg.Payload)
			if err != nil {
				return err
			}
			source = info.Key
			hub.RegisterAgent(ws, info)
		case "heartbeat":
			var heartbeat struct {
				StartedAt time.Time `json:"started_at"`
			}
			if err := json.Unmarshal(msg.Payload, &heartbeat); err == nil {
				hub.updateHeartbeat(msg.Source, heartbeat.StartedAt, ws)
			} else {
				hub.updateHeartbeat(msg.Source, time.Time{}, ws)
			}
		case "event":
			hub.RecordEvent(msg)
		case "inspect-batch":
			if inspectManager != nil {
				_ = inspectManager.ingestBatch(msg.Payload)
			}
		case "response":
			hub.handleResponse(msg, ws)
		}
	}
}

// handleConsoleWS handles upgraded console websocket connections.
func handleConsoleWS(_ web.Context, conn web.WebSocketConn, hub *Hub) error {
	defer conn.Close()

	ws := newWSConn(conn)
	hub.RegisterConsole(ws)
	defer hub.UnregisterConsole(ws)

	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			return nil
		}
		if msg.Type != "command" {
			continue
		}
		var cmd struct {
			Command
			ConnectedAt *time.Time `json:"connected_at,omitempty"`
		}
		if err := json.Unmarshal(msg.Payload, &cmd); err != nil {
			payload, _ := json.Marshal(Response{Ok: false, Error: err.Error()})
			_ = ws.writeJSON(Message{
				Type:    "response",
				ID:      msg.ID,
				ReplyTo: msg.ID,
				Payload: payload,
			})
			continue
		}
		if msg.Destination == "control" && cmd.Name == "logs:history" {
			limit := 5000
			if len(cmd.Params) > 0 {
				var params map[string]any
				if err := json.Unmarshal(cmd.Params, &params); err == nil {
					if raw, ok := params["limit"]; ok {
						if parsed, err := strconv.Atoi(fmt.Sprint(raw)); err == nil {
							limit = parsed
						}
					}
				}
			}
			payload, _ := json.Marshal(map[string]any{
				"logs": hub.LogSnapshot(limit),
			})
			response, _ := json.Marshal(Response{Ok: true, Data: payload})
			_ = ws.writeJSON(Message{
				Type:    "response",
				ID:      uuid.NewString(),
				ReplyTo: msg.ID,
				Source:  "control",
				Payload: response,
			})
			continue
		}
		if err := hub.routeCommand(ws, msg, cmd.ConnectedAt); err != nil {
			payload, _ := json.Marshal(Response{Ok: false, Error: err.Error()})
			_ = ws.writeJSON(Message{
				Type:    "response",
				ID:      msg.ID,
				ReplyTo: msg.ID,
				Payload: payload,
			})
		}
	}
}

type devwatchControlPayload struct {
	Action string `json:"action"`
}

// handleDevwatchWS handles upgraded devwatch websocket connections for streaming output.
func handleDevwatchWS(r web.Context, conn web.WebSocketConn, hub *Hub) error {
	defer conn.Close()

	ws := newWSConn(conn)
	isSource := r.Query("role") == "source"
	roleLabel := "console"
	if isSource {
		roleLabel = "source"
	}
	remoteAddr := r.RealIP()
	if lighthouseDebugEnabled() {
		log.Printf("lighthouse devwatch ws connected role=%s remote=%s pid=%d hub=%p", roleLabel, remoteAddr, os.Getpid(), hub)
		defer log.Printf("lighthouse devwatch ws disconnected role=%s remote=%s pid=%d hub=%p", roleLabel, remoteAddr, os.Getpid(), hub)
	}
	if !isSource {
		hub.RegisterDevwatch(ws)
		defer hub.UnregisterDevwatch(ws)
	} else {
		hub.RegisterDevwatchSource(ws)
		defer hub.UnregisterDevwatchSource(ws)

		const devwatchAgentSource = "dev"
		appName := os.Getenv("APP_NAME")
		if appName == "" {
			appName = "GoForj Dev Watcher"
		}
		agentInfo := AgentInfo{
			ID:           uuid.NewString(),
			Key:          devwatchAgentSource,
			Source:       devwatchAgentSource,
			Project:      appName,
			App:          "app",
			Version:      os.Getenv("APP_VERSION"),
			Env:          os.Getenv("APP_ENV"),
			Capabilities: []string{"devwatch"},
			InstanceID:   uuid.NewString(),
			InstanceKind: "dev",
			Host:         r.Host(),
			StartedAt:    time.Now(),
		}
		hub.RegisterDevwatchAgent(ws, agentInfo)
		if lighthouseDebugEnabled() {
			log.Printf("lighthouse devwatch agent registered source=%s host=%s pid=%d hub=%p", agentInfo.Source, agentInfo.Host, os.Getpid(), hub)
			defer log.Printf("lighthouse devwatch agent removed source=%s pid=%d hub=%p", devwatchAgentSource, os.Getpid(), hub)
		}
		defer hub.removeAgent(devwatchAgentSource, ws)

		done := make(chan struct{})
		defer close(done)
		go func(startedAt time.Time) {
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					hub.updateHeartbeat(devwatchAgentSource, startedAt, ws)
				}
			}
		}(agentInfo.StartedAt)
	}

	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			return nil
		}
		if msg.Type == "devwatch-control" {
			if !isSource {
				var control devwatchControlPayload
				_ = json.Unmarshal(msg.Payload, &control)
				if control.Action == "restart" {
					hub.ClearDevwatchLog()
				}
				hub.BroadcastDevwatchControl(msg.Payload)
			}
			continue
		}
		if msg.Type != "devwatch" {
			continue
		}
		var payload struct {
			Line DevwatchLine `json:"line"`
		}
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			continue
		}
		if payload.Line.Line == "" {
			continue
		}
		if payload.Line.Timestamp.IsZero() {
			payload.Line.Timestamp = time.Now()
		}
		hub.RecordDevwatch(payload.Line)
	}
}
