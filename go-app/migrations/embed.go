package migrations

import "embed"

// FS embeds all SQL migration files into the compiled binary so migrations
// never depend on the runtime working directory.
//
//go:embed *.sql
var FS embed.FS
