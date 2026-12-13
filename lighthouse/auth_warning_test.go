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
	"goforj.dev/web/webtest"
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
		{0, "scheduler", false, false}, {14, "scheduler", false, false},
		{31, "scheduler", false, false}, {46, "scheduler", false, true},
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
		router := app.Router().Group("/ops", func(next web.Handler) web.Handler {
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
				req := httptest.NewRequest("GET", "/ops/lighthouse/ws/agent?test=1", nil)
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

// TestAgentAuthRecovery checks that valid credentials reach the upgrade handler and clear only that runtime.
func TestAgentAuthRecovery(t *testing.T) {
	var history agentAuthLog
	request := httptest.NewRequest(http.MethodGet, "/lighthouse/ws/agent", nil)
	request.RemoteAddr = "[::ffff:127.0.0.1]:4321"
	request.Header.Set("Authorization", "Bearer correct")
	request.Header.Set("X-Forj-Agent-Source", "jobs")
	r := webtest.NewContext(request, nil, request.URL.Path, nil)
	history.observe("127.0.0.1/jobs", false, time.Now())
	history.observe("127.0.0.1/http", false, time.Now())
	called := false
	handler := history.authenticate("correct")(func(web.Context) error {
		called = true
		return nil
	})
	if err := handler(r); err != nil || !called || r.Get("goforj.lighthouse.agentAuthRejected") != nil {
		t.Fatalf("valid agent did not reach upgrade cleanly: called=%t err=%v", called, err)
	}
	if len(history.failures) != 1 || history.failures["127.0.0.1/http"].rounds != 1 {
		t.Fatalf("unexpected history after recovery: %v", history.failures)
	}

	request.Header.Set("X-Real-IP", "malformed")
	request.Header.Set("X-Forj-Agent-Source", "custom")
	if got := agentAuthKey(r); got != "unknown/other" {
		t.Fatalf("unexpected fallback key %q", got)
	}
}

// TestDevwatchAuthLogging distinguishes CLI reconnects from ordinary browser and API failures.
func TestDevwatchAuthLogging(t *testing.T) {
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_ALLOW_REMOTE", "true")
	synctest.Test(t, func(t *testing.T) {
		sink := &warningSink{}
		app := echoweb.New()
		var handled bool
		router := app.Router().Group("", func(next web.Handler) web.Handler {
			return func(r web.Context) error {
				r.Set("goforj.lighthouse.authLogger", sink)
				err := next(r)
				handled = r.Get("goforj.lighthouse.agentAuthRejected") == true
				return err
			}
		})
		Attach(router, &Hub{}, ServerConfig{Secret: "correct"})
		check := func(path, auth string, want bool) {
			t.Helper()
			req := httptest.NewRequest("GET", "/lighthouse/"+path, nil)
			req.RemoteAddr = "[::1]:4567"
			req.Header.Set("Authorization", auth)
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, req)
			if rec.Code != 401 || handled != want {
				t.Fatalf("%s: status %d, handled %t", path, rec.Code, handled)
			}
		}
		for _, path := range []string{"ws/devwatch", "ws/devwatch?role=viewer", "ws/console?role=source", "api/agents?role=source"} {
			check(path, "Bearer wrong", false)
		}
		check("ws/devwatch?role=source", "", false)
		for round := range 4 {
			check("ws/devwatch?role=source", "Bearer wrong", true)
			check("ws/devwatch?role=source", "Bearer wrong", true)
			want := 0
			if round >= 2 {
				want = 1
			}
			if sink.calls != want {
				t.Fatalf("round %d: %d warnings", round, sink.calls)
			}
			time.Sleep(agentAuthRetry)
		}
	})
}
