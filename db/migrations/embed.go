// Package migrations carries the schema of Postgres inside the programs. An applied file never
// changes: its checksum is stored in the database.
package migrations

import "embed"

// Files are the migrations, named <version>_<description>.sql.
//
//go:embed *.sql
var Files embed.FS
