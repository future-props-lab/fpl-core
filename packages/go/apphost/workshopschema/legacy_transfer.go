package workshopschema

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"path/filepath"
	"strings"
	"time"
)

func legacyQuote(s string) string { return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\"" }

// ImportLegacyDatabases is an explicit provider-owned import into freshly
// initialized stores. Original files remain in the independent source tree.
func ImportLegacyDatabases(ctx context.Context, source, target string, registry map[string][]sqlite.Migration, from, to string, immutableTables ...string) error {
	if from == "" || to == "" {
		return fmt.Errorf("legacy owner is not verified")
	}
	for service := range registry {
		old, err := sqlite.Open(ctx, filepath.Join(source, service, "service.db"), true)
		if err != nil {
			return err
		}
		current, err := Open(ctx, target, service, registry)
		if err != nil {
			old.Close()
			return err
		}
		err = importLegacyService(ctx, old, current, from, to, immutableTables)
		closeOld, closeNew := old.Close(), current.Close()
		if err != nil {
			return fmt.Errorf("legacy %s: %w", service, err)
		}
		if closeOld != nil {
			return closeOld
		}
		if closeNew != nil {
			return closeNew
		}
	}
	return nil
}
func importLegacyService(ctx context.Context, source, target *sql.DB, from, to string, immutableTables []string) error {
	immutable := map[string]bool{}
	for _, t := range immutableTables {
		immutable[t] = true
	}
	var integrity string
	if err := source.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		return fmt.Errorf("legacy integrity check failed")
	}
	rows, err := source.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name")
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		if !strings.HasPrefix(name, "sqlite_") && name != "_fpl_service_schema" {
			tables = append(tables, name)
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	return sqlite.Transaction(ctx, target, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
			return err
		}
		for _, table := range tables {
			var exists int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name=?", table).Scan(&exists); err != nil {
				return err
			}
			if exists != 1 {
				return fmt.Errorf("unrecognized legacy table %s", table)
			}
			src, err := source.QueryContext(ctx, "SELECT * FROM "+legacyQuote(table))
			if err != nil {
				return err
			}
			columns, err := src.Columns()
			if err != nil {
				src.Close()
				return err
			}
			quoted := make([]string, len(columns))
			marks := make([]string, len(columns))
			for i, c := range columns {
				quoted[i] = legacyQuote(c)
				marks[i] = "?"
			}
			var n int
			for src.Next() {
				values := make([]any, len(columns))
				ptrs := make([]any, len(columns))
				for i := range ptrs {
					ptrs[i] = &values[i]
				}
				if err = src.Scan(ptrs...); err != nil {
					src.Close()
					return err
				}
				for i, col := range columns {
					if stamp, ok := values[i].(time.Time); ok {
						values[i] = stamp.UTC().Format(time.RFC3339Nano)
					}
					if !immutable[table] && (col == "owner_user_id" || col == "owner_id" || col == "owner") {
						if values[i] != from {
							src.Close()
							return fmt.Errorf("legacy ownership is ambiguous in %s", table)
						}
						values[i] = to
					}
				}
				if _, err = tx.ExecContext(ctx, "INSERT INTO "+legacyQuote(table)+"("+strings.Join(quoted, ",")+") VALUES("+strings.Join(marks, ",")+")", values...); err != nil {
					src.Close()
					return err
				}
				n++
			}
			if err = src.Err(); err != nil {
				src.Close()
				return err
			}
			src.Close()
			var copied int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+legacyQuote(table)).Scan(&copied); err != nil {
				return err
			}
			if copied != n {
				return fmt.Errorf("legacy row count mismatch in %s", table)
			}
		}
		var invalid int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&invalid); err != nil || invalid != 0 {
			return fmt.Errorf("legacy reference validation failed")
		}
		return nil
	})
}
