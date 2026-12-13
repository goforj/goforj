package lighthouse

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"goforj.dev/internal/logger"
	"goforj.dev/web"
)

const agentAuthRetry = 15 * time.Second

// authFailures counts retry rounds so a burst of simultaneous reconnects stays quiet.
type authFailures struct {
	last   time.Time
	rounds int
}

// rejected reports a persistent mismatch once per uninterrupted series of retries.
func (f *authFailures) rejected(now time.Time) bool {
	if f.rounds == 0 || now.Sub(f.last) > 2*agentAuthRetry {
		*f = authFailures{last: now, rounds: 1}
		return false
	}
	if now.Sub(f.last) < agentAuthRetry {
		return false
	}
	f.last = now
	f.rounds++
	return f.rounds == 3
}

// agentAuthLog isolates reconnect history by peer and runtime within a console.
type agentAuthLog struct {
	mu       sync.Mutex
	failures map[string]authFailures
}

// observe clears a recovered runtime before it enters its long-lived WebSocket session.
func (l *agentAuthLog) observe(key string, authorized bool, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if authorized {
		delete(l.failures, key)
		return false
	}
	if l.failures == nil {
		l.failures = make(map[string]authFailures)
	}
	state, exists := l.failures[key]
	if !exists && len(l.failures) >= 256 {
		// Evict the oldest peer so untrusted connection attempts cannot grow the map.
		var oldest string
		var last time.Time
		for k, f := range l.failures {
			if last.IsZero() || f.last.Before(last) {
				oldest, last = k, f.last
			}
		}
		delete(l.failures, oldest)
	}
	warn := state.rejected(now)
	l.failures[key] = state
	return warn
}

// agentAuthKey separates a healthy HTTP agent from a misconfigured worker on the same host.
func agentAuthKey(r web.Context) string {
	source := r.Header("X-Forj-Agent-Source")
	switch source {
	case "http", "jobs", "scheduler":
	default:
		source = "other"
	}
	return strings.TrimSpace(r.RealIP()) + "/" + source
}

// authWarningLogger lets generated Apps use their normal structured logging pipeline.
type authWarningLogger interface {
	LighthouseAuthWarning()
}

// warnAgentAuth keeps credentials and URLs out of diagnostics, including for standalone agents.
func warnAgentAuth(logs any) {
	if sink, ok := logs.(authWarningLogger); ok {
		sink.LighthouseAuthWarning()
		return
	}
	logger.NewAppLogger().Warn().Int("status", http.StatusUnauthorized).Msg("Lighthouse agent authentication failed repeatedly. Check LIGHTHOUSE_SECRET")
}

// retryDelay keeps unrelated dial errors from contributing to a credential warning.
func (f *authFailures) retryDelay(status int, now time.Time, logs authWarningLogger) time.Duration {
	if status != http.StatusUnauthorized {
		*f = authFailures{}
		return 2 * time.Second
	}
	if f.rejected(now) {
		warnAgentAuth(logs)
	}
	return agentAuthRetry
}
