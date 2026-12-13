package lighthouse

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"goforj.dev/web"
	"goforj.dev/web/adapter/echoweb"
)

// TestAgentAuthRetries verifies recovery, quiet gaps and independent sources on a shared host.
func TestAgentAuthRetries(t *testing.T) {
	var history agentAuthLog
	now := time.Now()
	for _, tc := range []struct {
		seconds       int
		key           string
		success, want bool
	}{
		{0, "jobs", false, false}, {0, "jobs", false, false}, {0, "jobs", false, false},
		{14, "jobs", false, false}, {15, "jobs", false, false}, {20, "http", true, false},
		{30, "jobs", false, true}, {45, "jobs", false, false}, {60, "jobs", false, false},
		{61, "jobs", true, false}, {62, "jobs", false, false}, {77, "jobs", false, false},
		{108, "jobs", false, false}, {123, "jobs", false, false}, {138, "jobs", false, true},
	} {
		if got := history.observe(tc.key, tc.success, now.Add(time.Duration(tc.seconds)*time.Second)); got != tc.want {
			t.Errorf("at %ds, %s warning=%t, want %t", tc.seconds, tc.key, got, tc.want)
		}
	}
}

// TestAgentAuthConcurrentBurst protects the warning boundary from simultaneous dial attempts.
func TestAgentAuthConcurrentBurst(t *testing.T) {
	var history agentAuthLog
	var warnings atomic.Int32
	var group sync.WaitGroup
	now := time.Now()
	for round := range 4 {
		for range 32 {
			group.Go(func() {
				if history.observe("jobs", false, now.Add(time.Duration(round)*agentAuthRetry)) {
					warnings.Add(1)
				}
			})
		}
		group.Wait()
	}
	if warnings.Load() != 1 {
		t.Fatalf("got %d warnings", warnings.Load())
	}
	for i := range 300 {
		history.observe(time.Duration(i).String(), false, now.Add(time.Minute))
	}
	if len(history.failures) != 256 {
		t.Fatalf("unbounded peer history: %d", len(history.failures))
	}
}

type warningSink struct{ calls int }

// LighthouseAuthWarning captures only the App-facing warning.
func (s *warningSink) LighthouseAuthWarning() { s.calls++ }

// TestAgentAuthRoute exercises the actual router without waiting for real retry intervals.
func TestAgentAuthRoute(t *testing.T) {
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_ALLOW_REMOTE", "true")
	synctest.Test(t, func(t *testing.T) {
		sink := &warningSink{}
		rejections := 0
		app := echoweb.New()
		router := app.Router().Group("", func(next web.Handler) web.Handler {
			return func(r web.Context) error {
				r.Set("goforj.lighthouse.authLogger", sink)
				err := next(r)
				if r.Get("goforj.lighthouse.agentAuthRejected") == true {
					rejections++
				}
				return err
			}
		})
		Attach(router, &Hub{}, ServerConfig{Secret: "correct"})
		for round := range 4 {
			for range 3 {
				req := httptest.NewRequest("GET", "/lighthouse/ws/agent?test=1", nil)
				req.RemoteAddr = "[::1]:4567"
				req.Header.Set("Authorization", "Bearer wrong")
				req.Header.Set("X-Forj-Agent-Source", "jobs")
				rec := httptest.NewRecorder()
				app.ServeHTTP(rec, req)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("got HTTP %d", rec.Code)
				}
			}
			want := 0
			if round >= 2 {
				want = 1
			}
			if sink.calls != want || rejections != 3*(round+1) {
				t.Fatalf("round %d: %d warnings, %d rejections", round, sink.calls, rejections)
			}
			time.Sleep(agentAuthRetry)
		}
	})
}

// TestAgentAuthDialRetry checks that interrupted dial failures do not imply a bad secret.
func TestAgentAuthDialRetry(t *testing.T) {
	var failures authFailures
	sink := &warningSink{}
	now := time.Now()
	for i, status := range []int{401, 401, 503, 401, 401, 401, 401} {
		delay := failures.retryDelay(status, now, sink)
		want := agentAuthRetry
		if status == 503 {
			want = 2 * time.Second
		}
		if delay != want {
			t.Fatalf("attempt %d: retry in %s, want %s", i, delay, want)
		}
		if i < 5 && sink.calls != 0 || i >= 5 && sink.calls != 1 {
			t.Fatalf("attempt %d: %d warnings", i, sink.calls)
		}
		now = now.Add(delay)
	}
}
