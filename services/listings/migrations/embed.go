// Package migrations carries this service's SQL migrations inside the binary, so at start
// the service can tell whether the database it was pointed at is the shape it expects and
// refuse to serve if it is not.
//
// Applying them is NOT the service's job: the schema is a deployment step, run by the
// one-shot migrate tool, so no replica races DDL on start. See docs/adr/0006.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
