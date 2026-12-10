package mcp

import (
	"context"
	"fmt"

	"github.com/goforj/goforj/internal/atlas/diagnostics"
	"github.com/goforj/goforj/internal/atlas/workflows"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// databaseConnections returns safe connection metadata without secrets.
func (s Server) databaseConnections(ctx context.Context, _ mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	connections, err := s.diagnosticsProvider().DatabaseConnections(_context(ctx))
	if err != nil {
		return nil, err
	}
	return jsonResult(connections)
}

// databaseSchema returns safe schema metadata for one connection.
func (s Server) databaseSchema(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	connection, err := request.RequireString("connection")
	if err != nil {
		return toolError(err)
	}
	schema, err := s.diagnosticsProvider().DatabaseSchema(_context(ctx), connection)
	if err != nil {
		return nil, err
	}
	return jsonResult(schema)
}

// databaseQuery delegates to a provider that must enforce read-only query policy.
func (s Server) databaseQuery(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	connection, err := request.RequireString("connection")
	if err != nil {
		return toolError(err)
	}
	sql, err := request.RequireString("sql")
	if err != nil {
		return toolError(err)
	}
	result, err := s.diagnosticsProvider().DatabaseQuery(_context(ctx), diagnostics.QueryRequest{
		Connection: connection,
		SQL:        sql,
		Limit:      request.GetInt("limit", 100),
	})
	if err != nil {
		return toolError(err)
	}
	return jsonResult(result)
}

// readLogEntries returns bounded runtime log entries.
func (s Server) readLogEntries(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	entries, err := s.diagnosticsProvider().LogEntries(_context(ctx), diagnostics.LogRequest{
		App:   appName(request),
		Limit: request.GetInt("limit", 100),
	})
	if err != nil {
		return nil, err
	}
	return jsonResult(entries)
}

// lastError returns the latest error while preserving a "not found" success shape.
func (s Server) lastError(ctx context.Context, _ mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	entry, ok, err := s.diagnosticsProvider().LastError(_context(ctx))
	if err != nil {
		return nil, err
	}
	return jsonResult(map[string]any{
		"found": ok,
		"entry": entry,
	})
}

// getAbsoluteURL resolves local URLs so agents do not guess ports.
func (s Server) getAbsoluteURL(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	url, err := s.diagnosticsProvider().AbsoluteURL(_context(ctx), diagnostics.URLRequest{
		App:  appName(request),
		Path: request.GetString("path", ""),
	})
	if err != nil {
		return toolError(err)
	}
	return jsonResult(map[string]string{"url": url})
}

// browserLogs returns captured browser logs without requiring Lighthouse UI.
func (s Server) browserLogs(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	entries, err := s.diagnosticsProvider().BrowserLogs(_context(ctx), diagnostics.BrowserLogRequest{
		App:   appName(request),
		Limit: request.GetInt("limit", 100),
	})
	if err != nil {
		return nil, err
	}
	return jsonResult(entries)
}

// metricsMetadata returns app/runtime labels and metric hints for observability work.
func (s Server) metricsMetadata(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	metadata, err := s.diagnosticsProvider().MetricsMetadata(_context(ctx), diagnostics.MetricsMetadataRequest{
		App:     appName(request),
		Runtime: request.GetString("runtime", ""),
	})
	if err != nil {
		return nil, err
	}
	return jsonResult(metadata)
}

// runtimeSnapshot combines local runtime evidence without requiring every source to exist.
func (s Server) runtimeSnapshot(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	snapshot, err := s.runtimeSnapshotResult(ctx, request)
	if err != nil {
		return toolError(err)
	}
	return jsonResult(snapshot)
}

// debugPlan returns read-only debugging steps derived from the runtime snapshot.
func (s Server) debugPlan(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	snapshot, err := s.runtimeSnapshotResult(ctx, request)
	if err != nil {
		return toolError(err)
	}
	return jsonResult(workflows.DebugPlan(snapshot))
}

// runtimeSnapshotResult collects diagnostics for the App and runtime named in the tool request.
func (s Server) runtimeSnapshotResult(ctx context.Context, request mcpgo.CallToolRequest) (workflows.RuntimeSnapshotResult, error) {
	ctx = _context(ctx)
	p := s.projectWithDefaults()
	app, ok := p.AppByName(appName(request))
	if !ok {
		return workflows.RuntimeSnapshotResult{}, fmt.Errorf("app not found: %s", appName(request))
	}
	limit := request.GetInt("limit", 50)
	if limit <= 0 {
		limit = 50
	}
	runtime := request.GetString("runtime", "")
	if runtime == "" && len(app.Runtimes) > 0 {
		runtime = app.Runtimes[0]
	}
	snapshot := workflows.RuntimeSnapshotResult{
		App:        app.Name,
		Runtime:    runtime,
		Path:       request.GetString("path", ""),
		RouteName:  request.GetString("route_name", ""),
		TimeWindow: request.GetString("time_window", ""),
		Routes:     append([]string(nil), s.Inventory.Routes[app.Name]...),
		Resources:  workflows.FilterResourcesForRuntime(s.Inventory.Resources, app.Name, runtime),
	}
	provider := s.diagnosticsProvider()
	if snapshot.Path != "" {
		url, err := provider.AbsoluteURL(ctx, diagnostics.URLRequest{App: app.Name, Path: snapshot.Path})
		if err != nil {
			snapshot.MissingEvidence = append(snapshot.MissingEvidence, "absolute-url")
		} else {
			snapshot.AbsoluteURL = url
		}
	}
	logs, err := provider.LogEntries(ctx, diagnostics.LogRequest{App: app.Name, Limit: limit})
	if err != nil {
		snapshot.MissingEvidence = append(snapshot.MissingEvidence, "logs")
	} else {
		snapshot.Logs = logs
	}
	last, found, err := provider.LastError(ctx)
	if err != nil {
		snapshot.MissingEvidence = append(snapshot.MissingEvidence, "last-error")
	} else {
		snapshot.LastError = last
		snapshot.LastErrorFound = found
		if !found {
			snapshot.MissingEvidence = append(snapshot.MissingEvidence, "last-error")
		}
	}
	browser, err := provider.BrowserLogs(ctx, diagnostics.BrowserLogRequest{App: app.Name, Limit: limit})
	if err != nil {
		snapshot.MissingEvidence = append(snapshot.MissingEvidence, "browser-logs")
	} else {
		snapshot.BrowserLogs = browser
		if len(browser) == 0 {
			snapshot.MissingEvidence = append(snapshot.MissingEvidence, "browser-logs")
		}
	}
	metrics, err := provider.MetricsMetadata(ctx, diagnostics.MetricsMetadataRequest{App: app.Name, Runtime: runtime})
	if err != nil {
		snapshot.MissingEvidence = append(snapshot.MissingEvidence, "metrics")
	} else {
		snapshot.Metrics = metrics
		if len(metrics.Targets) == 0 {
			snapshot.MissingEvidence = append(snapshot.MissingEvidence, "metrics-targets")
		}
	}
	if len(snapshot.Routes) == 0 {
		snapshot.MissingEvidence = append(snapshot.MissingEvidence, "routes")
	}
	if len(snapshot.Resources) == 0 {
		snapshot.MissingEvidence = append(snapshot.MissingEvidence, "resources")
	}
	snapshot.Confidence = workflows.ConfidenceForRuntimeEvidence(snapshot)
	return snapshot, nil
}
