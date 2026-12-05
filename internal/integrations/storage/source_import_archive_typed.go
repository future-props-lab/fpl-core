package storage

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

type sourceArchiveRecord struct {
	Kind         string                     `json:"kind"`
	Name         []byte                     `json:"name"`
	SQL          []byte                     `json:"sql,omitempty"`
	Columns      [][]byte                   `json:"columns,omitempty"`
	Rows         int64                      `json:"rows,omitempty"`
	RowID        *int64                     `json:"rowid,omitempty"`
	Cells        []sourceImportCell         `json:"cells,omitempty"`
	Source       *SourceMaintenanceEvidence `json:"source,omitempty"`
	KeyDomain    string                     `json:"key_domain,omitempty"`
	StreamSHA256 string                     `json:"stream_sha256,omitempty"`
	Tables       map[string]int64           `json:"tables,omitempty"`
}

func sourceArchiveCell(kind string, value any) (sourceImportCell, error) {
	switch kind {
	case "null":
		if value == nil {
			return sourceImportCell{kind, ""}, nil
		}
	case "text", "blob":
		if v, ok := value.([]byte); ok {
			return sourceImportCell{kind, base64.StdEncoding.EncodeToString(v)}, nil
		}
	case "integer":
		if v, ok := value.(int64); ok {
			return sourceImportCell{kind, strconv.FormatInt(v, 10)}, nil
		}
	case "real":
		if v, ok := value.(float64); ok {
			return sourceImportCell{kind, fmt.Sprintf("%016x", math.Float64bits(v))}, nil
		}
	}
	return sourceImportCell{}, ErrSourceIntegrations
}
func validateSourceArchiveCell(c sourceImportCell) error {
	switch c.Kind {
	case "null":
		if c.Value == "" {
			return nil
		}
	case "integer":
		if n, e := strconv.ParseInt(c.Value, 10, 64); e == nil && strconv.FormatInt(n, 10) == c.Value {
			return nil
		}
	case "real":
		if p, e := hex.DecodeString(c.Value); e == nil && len(p) == 8 && hex.EncodeToString(p) == c.Value {
			return nil
		}
	case "text", "blob":
		if p, e := base64.StdEncoding.DecodeString(c.Value); e == nil && len(p) <= 4<<20 && base64.StdEncoding.EncodeToString(p) == c.Value {
			return nil
		}
	}
	return ErrSourceIntegrations
}
func writeSourceTypedArchive(ctx context.Context, db *sql.DB, w *sourceArchiveWriter) error {
	list, e := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' ORDER BY CAST(name AS BLOB)`)
	if e != nil {
		return e
	}
	names := []string{"sqlite_schema"}
	for list.Next() {
		var name string
		if list.Scan(&name) != nil || len(names) >= 1024 {
			list.Close()
			return ErrSourceIntegrations
		}
		names = append(names, name)
	}
	e = list.Err()
	list.Close()
	if e != nil {
		return e
	}
	sort.Strings(names)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	if e = encoder.Encode(sourceArchiveRecord{Kind: "binding", Source: &w.scope.Source, KeyDomain: w.scope.KeyDomain}); e != nil {
		return e
	}
	for _, name := range names {
		if e = ctx.Err(); e != nil {
			return e
		}
		quoted := sourceImportQuote(name)
		shape, e := db.QueryContext(ctx, "SELECT * FROM "+quoted+" LIMIT 0")
		if e != nil {
			return e
		}
		columns, e := shape.Columns()
		shape.Close()
		if e != nil || len(columns) == 0 || len(columns) > 2048 {
			return ErrSourceIntegrations
		}
		meta := sourceArchiveRecord{Kind: "table", Name: []byte(name)}
		for _, c := range columns {
			meta.Columns = append(meta.Columns, []byte(c))
		}
		if name != "sqlite_schema" {
			if e = db.QueryRowContext(ctx, `SELECT CAST(sql AS BLOB) FROM sqlite_schema WHERE type='table' AND name=?`, name).Scan(&meta.SQL); e != nil {
				return e
			}
		}
		var length []string
		var projection []string
		for _, c := range columns {
			qc := sourceImportQuote(c)
			length = append(length, "COALESCE(length(CAST("+qc+" AS BLOB)),0)")
			projection = append(projection, "typeof("+qc+")", "CASE WHEN typeof("+qc+") IN ('text','blob') THEN CAST("+qc+" AS BLOB) ELSE "+qc+" END")
		}
		var largest int64
		if db.QueryRowContext(ctx, "SELECT count(*),COALESCE(max("+strings.Join(length, "+")+"),0) FROM "+quoted).Scan(&meta.Rows, &largest) != nil || largest > 4<<20 || largest < 0 || len(meta.SQL) > 1<<20 {
			return ErrSourceIntegrations
		}
		if e = encoder.Encode(meta); e != nil {
			return e
		}
		w.tables[base64.StdEncoding.EncodeToString([]byte(name))] = meta.Rows
		// All Source tables have rowids. For a future WITHOUT ROWID table, its
		// declared primary key supplies a deterministic full-row ordering instead.
		order, hasRowID, e := sourceArchiveOrder(ctx, db, name, columns)
		if e != nil {
			return e
		}
		if hasRowID {
			projection = append([]string{order}, projection...)
		}
		rows, e := db.QueryContext(ctx, "SELECT "+strings.Join(projection, ",")+" FROM "+quoted+" ORDER BY "+order)
		if e != nil {
			return e
		}
		var count int64
		for rows.Next() {
			values := make([]any, len(projection))
			ptr := make([]any, len(projection))
			for i := range values {
				ptr[i] = &values[i]
			}
			if e = rows.Scan(ptr...); e != nil {
				rows.Close()
				return e
			}
			rec := sourceArchiveRecord{Kind: "row", Name: []byte(name)}
			offset := 0
			if hasRowID {
				id, ok := values[0].(int64)
				if !ok {
					rows.Close()
					return ErrSourceIntegrations
				}
				rec.RowID = &id
				offset = 1
			}
			for i := range columns {
				kind, ok := values[offset+2*i].(string)
				if !ok {
					rows.Close()
					return ErrSourceIntegrations
				}
				cell, e := sourceArchiveCell(kind, values[offset+2*i+1])
				if e != nil {
					rows.Close()
					return e
				}
				rec.Cells = append(rec.Cells, cell)
			}
			if e = ctx.Err(); e == nil {
				e = encoder.Encode(rec)
			}
			if e != nil {
				rows.Close()
				return e
			}
			count++
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if count != meta.Rows {
			return ErrSourceIntegrations
		}
	}
	return nil
}
func sourceArchiveOrder(ctx context.Context, db *sql.DB, table string, columns []string) (string, bool, error) {
	declared := map[string]bool{}
	for _, c := range columns {
		declared[strings.ToLower(c)] = true
	}
	for _, alias := range []string{"rowid", "_rowid_", "oid"} {
		if declared[alias] {
			continue
		}
		q := alias // fixed SQLite aliases; quoting would permit DQS string fallback
		rows, e := db.QueryContext(ctx, "SELECT "+q+" FROM "+sourceImportQuote(table)+" LIMIT 0")
		if e == nil {
			rows.Close()
			return q, true, nil
		}
		break
	}
	rows, e := db.QueryContext(ctx, "PRAGMA table_info("+sourceImportQuote(table)+")")
	if e != nil {
		return "", false, e
	}
	keys := map[int]string{}
	var ordered []int
	for rows.Next() {
		var cid, notNull, pk int
		var name, kind string
		var def any
		if rows.Scan(&cid, &name, &kind, &notNull, &def, &pk) != nil {
			rows.Close()
			return "", false, ErrSourceIntegrations
		}
		if pk > 0 {
			keys[pk] = name
			ordered = append(ordered, pk)
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return "", false, e
	}
	if len(ordered) == 0 {
		return "", false, ErrSourceIntegrations
	}
	sort.Ints(ordered)
	var order []string
	for _, k := range ordered {
		order = append(order, sourceImportQuote(keys[k]))
	}
	return strings.Join(order, ","), false, nil
}
