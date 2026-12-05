// Package sqlite preserves the original fpl-kit import path.
package sqlite

import (
	"context"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type RowQuery = toolkit.RowQuery

func JSONRows(ctx context.Context, query RowQuery, statement string, jsonFields map[string]bool, args ...any) ([]map[string]any, error) {
	return toolkit.JSONRows(ctx, query, statement, jsonFields, args...)
}
