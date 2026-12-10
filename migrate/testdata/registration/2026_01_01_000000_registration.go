// Package registration provides a real timestamped call site for testing compiled migration metadata.
package registration

import (
	"github.com/goforj/goforj/migrate"
	"github.com/goforj/goforj/schema"
)

// Register exercises the same direct call made by a generated init.
func Register(set *migrate.Set, migration schema.Migration) { set.Add(migration) }

// Value declares its migration methods on a value receiver.
type Value struct{}

// Up represents an intentionally empty direction.
func (Value) Up(s *schema.Editor) { s.Noop() }

// Down preserves the fixture's empty schema.
func (Value) Down(s *schema.Editor) { s.Noop() }

// Pointer requires method lookup on the pointer's method set.
type Pointer struct{ Value }

// Up declares a pointer-only forward migration.
func (*Pointer) Up(s *schema.Editor) { s.Noop() }
