package sqlite

import (
	"context"
	"database/sql"
)

// Strings materializes one string column in query order. It closes the cursor
// before the caller uses the same connection again. Empty results are non-nil.
// A query, scan or iteration error never exposes a partial list.
func Strings(ctx context.Context, query RowQuery, statement string, args ...any) ([]string, error) {
	return collect(ctx, query, statement, args, func(rows *sql.Rows, value *string) error {
		return rows.Scan(value)
	})
}

// StringPairs is the two-column form of Strings. It preserves column order and
// duplicate rows. The caller supplies the projection and owns its meaning.
func StringPairs(ctx context.Context, query RowQuery, statement string, args ...any) ([][2]string, error) {
	return collect(ctx, query, statement, args, func(rows *sql.Rows, pair *[2]string) error {
		return rows.Scan(&pair[0], &pair[1])
	})
}

func collect[T any](ctx context.Context, query RowQuery, statement string, args []any, scan func(*sql.Rows, *T) error) ([]T, error) {
	rows, err := query.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []T{}
	for rows.Next() {
		var value T
		if err := scan(rows, &value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
