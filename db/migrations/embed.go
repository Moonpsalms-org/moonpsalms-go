package migrations

import "embed"

// FS contains the versioned SQL migrations used by server migrate.
//
//go:embed *.sql
var FS embed.FS
