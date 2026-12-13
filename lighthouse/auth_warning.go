package lighthouse

import (
	"net/http"
	"net/netip"
	"sync"
	"time"

	"goforj.dev/internal/logger"
	"goforj.dev/web"
)

const agentAuthRetry = 15 * time.Second

// authFailures counts retry rounds so a burst of simultaneous reconnects stays quiet.
type authFailures struct {
	last, roundStart time.Time
	rounds           int
}

// rejected reports a persistent mismatch once per uninterrupted series of retries.
func (f *authFailures) rejected(now time.Time) bool {
	if f.rounds == 0 || now.Sub(f.last) > 2*agentAuthRetry {
		*f = authFailures{last: now, roundStart: now, rounds: 1}
		return false
	}
	// A retry just before the next round still means the peer is active.
	if now.After(f.last) {
		f.last = now
	}
	if now.Sub(f.roundStart) < agentAuthRetry {
		return false
	}
	f.roundStart = now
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
	// Keep arbitrary forwarded header values out of the retained history.
	peer, err := netip.ParseAddr(r.RealIP())
	if err != nil {
		return "unknown/" + source
	}
	return peer.WithZone("").Unmap().String() + "/" + source
}

// authWarningLogger lets generated Apps use their normal structured logging pipeline.
type authWarningLogger interface {
	// LighthouseAuthWarning coalesces reports from agents sharing the App logger.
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

// authenticate owns rejection logging for the agent route, even under a router prefix.
func (l *agentAuthLog) authenticate(secret string) web.Middleware {
	return func(next web.Handler) web.Handler {
		return func(r web.Context) error {
			authorized := authorizeWebRequest(r, secret)
			if l.observe(agentAuthKey(r), authorized, time.Now()) {
				warnAgentAuth(r.Get("goforj.lighthouse.authLogger"))
			}
			if !authorized {
				r.Set("goforj.lighthouse.agentAuthRejected", true)
				return r.NoContent(http.StatusUnauthorized)
			}
			return next(r)
		}
	}
}
