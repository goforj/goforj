// Package app checks generated assertions against the App's actual local resources.
package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"goforj.dev/feature"
	"goforj.dev/notification"
)

// failure captures the same fatal message that a consumer sees without failing the parent.
type failure struct{ testing.TB }

// Fatalf stops the assertion before any later check can obscure the original failure.
func (failure) Fatalf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }

// Fatal captures invalid resource selections.
func (failure) Fatal(args ...any) { panic(fmt.Sprint(args...)) }

// canceled simulates a storage lookup after the test context ends.
type canceled struct{ testing.TB }

// Context returns a canceled context to exercise the storage error path.
func (c canceled) Context() context.Context {
	ctx, cancel := context.WithCancel(c.TB.Context())
	cancel()
	return ctx
}

// TestAssertionFailures verifies that errors identify the resource without printing private data.
func TestAssertionFailures(t *testing.T) {
	a := New(t)
	const private = "private-value"
	if err := a.Resources.Storage.Default().Put(t.Context(), private, []byte(private)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, diagnostic string
		check            func(*App)
	}{
		{"empty", "nonempty resource", func(a *App) { a.Outbox("") }},
		{"multiple", "one nonempty", func(a *App) { a.Disk("one", "two") }},
		{"unknown evaluator", "unknown test feature evaluator", func(a *App) { a.SetFlags(nil, "other") }},
		{"invalid flags", "set flags for evaluator", func(a *App) {
			a.SetFlags(map[string]feature.Flag{"": feature.Default(private)})
		}},
		{"mailer", "unknown test mailer", func(a *App) { a.Outbox("other") }},
		{"sender", "unknown test notifier", func(a *App) { a.Notifier("other") }},
		{"disk", "unknown test disk", func(a *App) { a.Disk("other") }},
		{"mail count", `mailer "default": mail: sent 0 messages, want 1`, func(a *App) { a.Outbox().RequireCount(1) }},
		{"recipient", "no matching To", func(a *App) { a.Outbox().RequireSentTo(private) }},
		{"attempt count", `notifier "default": notification: recorded 0 attempts, want 1`, func(a *App) { a.Notifier().RequireCount(1) }},
		{"message", "no matching message", func(a *App) {
			a.Notifier().RequireRecorded(notification.Message{Body: private})
		}},
		{"missing", "exists = false, want true", func(a *App) { a.Disk("public").RequireExists(private) }},
		{"present", "exists = true, want false", func(a *App) { a.Disk().RequireMissing(private) }},
		{"contents", "contents differ", func(a *App) { a.Disk().RequireContent(private, []byte("wrong")) }},
		{"read", "read failed", func(a *App) { a.Disk("public").RequireContent(private, nil) }},
		{"canceled", "existence check failed", func(a *App) {
			a.t = canceled{a.t}
			a.Disk("public").RequireMissing(private)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := *a
			probe.t = failure{t}
			defer func() {
				message, ok := recover().(string)
				if !ok || !strings.Contains(message, tc.diagnostic) || strings.Contains(message, private) {
					t.Fatalf("expected safe diagnostic containing %q, got %q", tc.diagnostic, message)
				}
			}()
			tc.check(&probe)
		})
	}
}
