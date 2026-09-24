// Package migrations carries this service's SQL migrations inside the binary, so the
// service can tell at start whether the database is the shape it expects (migrate.Verify)
// and refuse to serve if it is not. Applying them is NOT the service's job — the schema is
// a deployment step (`make migrate`). See docs/adr/0006.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
