// Package migrations carries this service's SQL migrations inside the binary so
// the service can verify its database's shape at start and refuse to serve when
// it is behind. Applying them is the migrate tool's job (docs/adr/0006).
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
