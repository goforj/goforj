// Package migrate_test exercises the migration API from an App package.
package migrate_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/goforj/goforj/migrate"
	"github.com/goforj/goforj/migrate/testdata/registration"
	"github.com/goforj/goforj/schema"
)

// elsewhere represents a valid migration accidentally registered from another file.
type elsewhere struct{ registration.Value }

// Up belongs to this test file rather than the timestamped fixture.
func (elsewhere) Up(s *schema.Editor) { s.Noop() }

// TestCompiledRegistration checks real Go source metadata for each supported receiver form.
func TestCompiledRegistration(t *testing.T) {
	const file = "2026_01_01_000000_registration.go"
	for _, m := range []schema.Migration{registration.Value{}, &registration.Value{}, &registration.Pointer{}} {
		var set migrate.Set
		registration.Register(&set, m)
		if set[file] != m {
			t.Fatal(set)
		}
	}
	for _, tc := range []struct {
		name string
		m    schema.Migration
		want string
	}{
		{"wrong file", elsewhere{}, "Up method"}, {"nil", nil, "Up method"}, {"duplicate", registration.Value{}, "multiple migrations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var set migrate.Set
			registration.Register(&set, registration.Value{})
			defer func() {
				got := fmt.Sprint(recover())
				if !strings.Contains(got, file) || !strings.Contains(got, tc.want) {
					t.Fatalf("unexpected diagnostic: %s", got)
				}
			}()
			registration.Register(&set, tc.m)
		})
	}
}
