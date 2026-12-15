package storage

import (
	"context"
	"database/sql"
	"reflect"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const sourceImportReceiptTable = "go_source_integration_import_v1"
const sourceImportReceiptDDL = `CREATE TABLE go_source_integration_import_v1 (
 id INTEGER PRIMARY KEY CHECK(id=1),
 version INTEGER NOT NULL CHECK(version=1),
 binding_sha256 TEXT NOT NULL,
 intent_sha256 TEXT NOT NULL,
 archive_sha256 TEXT NOT NULL,
 content_sha256 TEXT NOT NULL,
 result TEXT NOT NULL
)`

type sourceAccountQuery interface {
	sourceImportRowsQuery
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

var sourceTargetTables = append(append([]string{}, sourceProjectedTables...), "integration_transfer_receipts")

func (s *Store) SourceImportInitialized(ctx context.Context) (bool, error) {
	if s == nil || s.db == nil {
		return false, ErrSourceIntegrations
	}
	if e := checkSourceImportTarget(ctx, s.db); e != nil {
		return false, e
	}
	return checkSourceImportReceiptTable(ctx, s.db)
}

// InitializeSourceImport explicitly installs the single fixed Go-owned receipt
// table in a checked, unused staging account. It does not modify the original
// integration_migrations v1, and normal Open never calls it.
func (s *Store) InitializeSourceImport(ctx context.Context, checkStaging func(context.Context) error) error {
	if s == nil || s.db == nil || checkStaging == nil {
		return ErrSourceIntegrations
	}
	if e := checkStaging(ctx); e != nil {
		return e
	}
	e := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if e := checkSourceImportTarget(ctx, tx); e != nil {
			return e
		}
		if e := sourceImportTargetUnused(ctx, tx); e != nil {
			return e
		}
		present, e := checkSourceImportReceiptTable(ctx, tx)
		if e != nil {
			return e
		}
		if present {
			var count int
			if tx.QueryRowContext(ctx, "SELECT count(*) FROM "+sourceImportReceiptTable).Scan(&count) != nil || count != 0 {
				return ErrSourceIntegrations
			}
			return nil
		}
		if _, e = tx.ExecContext(ctx, sourceImportReceiptDDL); e != nil {
			return e
		}
		present, e = checkSourceImportReceiptTable(ctx, tx)
		if e != nil || !present {
			return ErrSourceIntegrations
		}
		return nil
	})
	if e != nil {
		return e
	}
	return checkStaging(ctx)
}
func checkSourceImportTarget(ctx context.Context, q sourceAccountQuery) error {
	return checkSourceImportTargetMode(ctx, q, false)
}
func checkSourceImportTargetMode(ctx context.Context, q sourceAccountQuery, ordinary bool) error {
	p, e := schema()
	if e != nil {
		return e
	}
	var n, version int
	var checksum string
	if q.QueryRowContext(ctx, `SELECT count(*) FROM integration_migrations`).Scan(&n) != nil || n != 1 || q.QueryRowContext(ctx, `SELECT version,checksum FROM integration_migrations`).Scan(&version, &checksum) != nil || version != 1 || checksum != p.Checksum {
		return ErrSourceIntegrations
	}
	base, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		return e
	}
	defer base.Close()
	base.SetMaxOpenConns(1)
	for _, ddl := range p.Statements {
		if _, e = base.ExecContext(ctx, ddl); e != nil {
			return e
		}
	}
	for _, table := range sourceTargetTables {
		for _, pragma := range []string{"table_info", "foreign_key_list"} {
			want, e := sourceImportPragma(ctx, base, pragma, table)
			if e != nil {
				return e
			}
			got, e := sourceImportPragma(ctx, q, pragma, table)
			if e != nil || !reflect.DeepEqual(want, got) {
				return ErrSourceIntegrations
			}
		}
	}
	rows, e := q.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if e != nil {
		return e
	}
	defer rows.Close()
	known := map[string]bool{"integration_migrations": true, sourceImportReceiptTable: true}
	if ordinary {
		for _, table := range []string{"external_sync_migrations", "integration_external_executions", "integration_external_step_receipts", "integration_external_closures"} {
			known[table] = true
		}
	}
	for _, t := range sourceTargetTables {
		known[t] = true
	}
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil || !known[name] {
			return ErrSourceIntegrations
		}
	}
	return rows.Err()
}
func sourceImportTargetUnused(ctx context.Context, q sourceAccountQuery) error {
	for _, table := range sourceTargetTables {
		var count int64
		if q.QueryRowContext(ctx, "SELECT count(*) FROM "+sourceImportQuote(table)).Scan(&count) != nil || count != 0 {
			return ErrSourceIntegrations
		}
	}
	return nil
}
func checkSourceImportReceiptTable(ctx context.Context, q sourceAccountQuery) (bool, error) {
	var ddl string
	e := q.QueryRowContext(ctx, `SELECT sql FROM sqlite_schema WHERE type='table' AND name=?`, sourceImportReceiptTable).Scan(&ddl)
	if e == sql.ErrNoRows {
		return false, nil
	}
	if e != nil || ddl != sourceImportReceiptDDL {
		return false, ErrSourceIntegrations
	}
	return true, nil
}
