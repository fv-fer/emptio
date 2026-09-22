// Package migrations carries this service's SQL migrations inside the binary, so that
// at start the service can check the database is the shape it expects (migrate.Verify)
// and refuse to serve if it is not. Applying them is NOT its job (`make migrate`).
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
