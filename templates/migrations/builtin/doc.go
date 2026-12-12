// Package migrations contains the App-owned migrations seeded into new Projects.
package migrations

import "goforj.dev/migrate"

// Migrations holds the stock migrations when testing their source package.
var Migrations migrate.Set
