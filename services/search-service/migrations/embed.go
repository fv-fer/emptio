// Package migrations carries this service's SQL migrations inside the binary, so it can
// tell at start whether the database is the shape it expects (migrate.Verify) and refuse
// to serve if it is not. Applying them is NOT the service's job (`make migrate` does it),
// so no replica races DDL on start and the app never needs DDL rights: docs/adr/0006.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
