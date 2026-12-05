// Package sqlite preserves the original fpl-kit import path.
package sqlite

import (
	"context"
	"database/sql"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type Migration = toolkit.Migration

func Check(ctx context.Context, db *sql.DB, service string, migrations []Migration) error {
	return toolkit.Check(ctx, db, service, migrations)
}

func Apply(ctx context.Context, db *sql.DB, service string, migrations []Migration) error {
	return toolkit.Apply(ctx, db, service, migrations)
}
