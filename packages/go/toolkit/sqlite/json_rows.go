package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

type RowQuery interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// JSONRows reads a caller-owned SQL projection. It opens no databases and
// discovers no tables. JSON columns are explicit, so ordinary strings stay
// strings and exact JSON integers are retained as json.Number.
func JSONRows(ctx context.Context, query RowQuery, statement string, jsonFields map[string]bool, args ...any) ([]map[string]any, error) {
	rows, err := query.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	result := []map[string]any{}
	for rows.Next() {
		values := make([]any, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		record := map[string]any{}
		for i, name := range columns {
			value := values[i]
			if data, ok := value.([]byte); ok {
				value = string(data)
			}
			if jsonFields[name] && value != nil {
				if text, ok := value.(string); ok {
					if !json.Valid([]byte(text)) {
						return nil, fmt.Errorf("原JSON字段不可读，未改写原记录")
					}
					decoder := json.NewDecoder(bytes.NewBufferString(text))
					decoder.UseNumber()
					var decoded any
					if err := decoder.Decode(&decoded); err != nil {
						return nil, err
					}
					value = decoded
				}
			}
			record[name] = value
		}
		result = append(result, record)
	}
	return result, rows.Err()
}
