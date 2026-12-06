package assistant

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

type historyCell struct{ Kind, Value string }
type historyRow struct {
	Table   string
	Columns []string
	Values  []historyCell
}

var historyTables = []string{"amadeus_conversations", "amadeus_runs", "amadeus_messages", "amadeus_actions", "amadeus_questions", "amadeus_run_events", "amadeus_native_jobs", "amadeus_import_receipts", "amadeus_fork_receipts", "amadeus_run_instructions"}

func historyQuote(v string) string { return `"` + strings.ReplaceAll(v, `"`, `""`) + `"` }
func historyBytes(v any) []byte    { raw, _ := json.Marshal(v); return raw }
func historyCellOf(v any) (historyCell, error) {
	switch x := v.(type) {
	case nil:
		return historyCell{"null", ""}, nil
	case string:
		return historyCell{"text", x}, nil
	case []byte:
		return historyCell{"blob", base64.StdEncoding.EncodeToString(x)}, nil
	case int64:
		return historyCell{"integer", strconv.FormatInt(x, 10)}, nil
	case float64:
		return historyCell{"real", strconv.FormatFloat(x, 'g', -1, 64)}, nil
	default:
		return historyCell{}, fmt.Errorf("助手历史SQL值类型无效")
	}
}
func (c historyCell) sql() (any, error) {
	switch c.Kind {
	case "null":
		return nil, nil
	case "text":
		return c.Value, nil
	case "blob":
		return base64.StdEncoding.DecodeString(c.Value)
	case "integer":
		return strconv.ParseInt(c.Value, 10, 64)
	case "real":
		return strconv.ParseFloat(c.Value, 64)
	}
	return nil, fmt.Errorf("助手历史SQL值无效")
}
func (r historyRow) text(key string) string {
	for i, c := range r.Columns {
		if c == key && r.Values[i].Kind == "text" {
			return r.Values[i].Value
		}
	}
	return ""
}
func historyColumns(ctx context.Context, q query, table string) ([]string, error) {
	rows, e := q.QueryContext(ctx, "SELECT * FROM "+historyQuote(table)+" LIMIT 0")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	return rows.Columns()
}
func historyRows(ctx context.Context, q query, owner string, tables []string) ([]historyRow, error) {
	out := []historyRow{}
	budget := int64(64 << 20)
	for _, table := range tables {
		cols, e := historyColumns(ctx, q, table)
		if e != nil {
			return nil, e
		}
		expr := []string{}
		hasOwner := false
		for _, c := range cols {
			quoted := historyQuote(c)
			expr = append(expr, "CASE WHEN typeof("+quoted+")='text' THEN CAST("+quoted+" AS TEXT) ELSE "+quoted+" END")
			hasOwner = hasOwner || c == "owner_user_id"
		}
		if !hasOwner {
			return nil, fmt.Errorf("助手历史缺少账号边界")
		}
		rows, e := q.QueryContext(ctx, "SELECT "+strings.Join(expr, ",")+" FROM "+historyQuote(table)+" WHERE owner_user_id=?", owner)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			values := make([]any, len(cols))
			ptr := make([]any, len(cols))
			for i := range ptr {
				ptr[i] = &values[i]
			}
			if e = rows.Scan(ptr...); e != nil {
				rows.Close()
				return nil, e
			}
			r := historyRow{Table: table, Columns: append([]string{}, cols...), Values: make([]historyCell, len(cols))}
			for i, v := range values {
				r.Values[i], e = historyCellOf(v)
				if e != nil {
					rows.Close()
					return nil, e
				}
				budget -= int64(len(r.Values[i].Value))
				if budget < 0 {
					rows.Close()
					return nil, fmt.Errorf("助手历史超过有限读取预算")
				}
			}
			out = append(out, r)
			if len(out) > 100000 {
				rows.Close()
				return nil, fmt.Errorf("助手历史记录过多")
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
	}
	sort.Slice(out, func(i, j int) bool { return string(historyBytes(out[i])) < string(historyBytes(out[j])) })
	return out, nil
}
func historyInsert(ctx context.Context, tx *sql.Tx, r historyRow) error {
	columns, e := historyColumns(ctx, tx, r.Table)
	if e != nil || !reflect.DeepEqual(columns, r.Columns) {
		return fmt.Errorf("助手历史目标结构不匹配")
	}
	names := []string{}
	marks := []string{}
	values := []any{}
	for i, c := range r.Columns {
		names = append(names, historyQuote(c))
		marks = append(marks, "?")
		v, e := r.Values[i].sql()
		if e != nil {
			return e
		}
		values = append(values, v)
	}
	result, e := tx.ExecContext(ctx, "INSERT INTO "+historyQuote(r.Table)+" ("+strings.Join(names, ",")+") VALUES ("+strings.Join(marks, ",")+")", values...)
	if e != nil {
		return e
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return fmt.Errorf("助手历史写入未确认")
	}
	return nil
}
