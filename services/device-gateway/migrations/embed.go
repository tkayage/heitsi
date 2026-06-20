// Package migrations embeds the gateway's goose plain-SQL up/down migration
// files so a single binary carries its own schema. The embedded FS is consumed
// by db.Migrate; keeping the //go:embed directive in this package (a sibling of
// the .sql files) is required because go:embed can only reach files at or below
// the embedding source file's own directory.
package migrations

import "embed"

// FS holds every *.sql migration in this directory, in goose version order.
//
//go:embed *.sql
var FS embed.FS
