// Package sqlite preserves the original fpl-kit import path.
package sqlite

import (
	"context"
	"database/sql"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func Open(ctx context.Context, path string, readOnly bool) (*sql.DB, error) {
	return toolkit.Open(ctx, path, readOnly)
}

func Create(ctx context.Context, path string) (*sql.DB, error) {
	return toolkit.Create(ctx, path)
}

type CommitError = toolkit.CommitError

func Transaction(ctx context.Context, db *sql.DB, apply func(*sql.Tx) error) error {
	return toolkit.Transaction(ctx, db, apply)
}
