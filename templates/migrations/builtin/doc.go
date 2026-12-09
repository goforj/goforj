// Package migrations contains the App-owned migrations seeded into new Projects.
package migrations

import "github.com/goforj/goforj/migrate"

// Migrations holds the stock migrations when testing their source package.
var Migrations migrate.Set
