package storage

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"math"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

func checkSourceIntegrationSchema(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	registry := sourceIntegrationMigrations()
	if e := sqlite.Check(ctx, db, "integrations", registry); e != nil {
		return nil, ErrSourceIntegrations
	}
	base, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		return nil, e
	}
	defer base.Close()
	base.SetMaxOpenConns(1)
	if sqlite.Apply(ctx, base, "integrations", registry) != nil {
		return nil, ErrSourceIntegrations
	}
	known := map[string]bool{}
	rows, e := base.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil {
			rows.Close()
			return nil, ErrSourceIntegrations
		}
		known[name] = true
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	for name := range known {
		for _, pragma := range []string{"table_info", "foreign_key_list"} {
			a, e := sourceImportPragma(ctx, base, pragma, name)
			if e != nil {
				return nil, e
			}
			b, e := sourceImportPragma(ctx, db, pragma, name)
			if e != nil || !reflect.DeepEqual(a, b) {
				return nil, ErrSourceIntegrations
			}
		}
	}
	var result string
	if db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result) != nil || result != "ok" {
		return nil, ErrSourceIntegrations
	}
	fk, e := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if e != nil {
		return nil, e
	}
	bad := fk.Next()
	e = fk.Err()
	fk.Close()
	if bad || e != nil {
		return nil, ErrSourceIntegrations
	}
	return known, nil
}

type sourceImportRowsQuery interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func sourceImportPragma(ctx context.Context, db sourceImportRowsQuery, pragma, table string) ([][]any, error) {
	rows, e := db.QueryContext(ctx, "PRAGMA "+pragma+"("+sourceImportQuote(table)+")")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	var out [][]any
	for rows.Next() {
		v := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range v {
			ptr[i] = &v[i]
		}
		if rows.Scan(ptr...) != nil {
			return nil, ErrSourceIntegrations
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func readSourceTableCounts(ctx context.Context, db *sql.DB, out map[string]int64) error {
	rows, e := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if e != nil {
		return e
	}
	var names []string
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil || !utf8.ValidString(name) || len(names) > 1024 {
			rows.Close()
			return ErrSourceIntegrations
		}
		names = append(names, name)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, name := range names {
		var n int64
		if db.QueryRowContext(ctx, "SELECT count(*) FROM "+sourceImportQuote(name)).Scan(&n) != nil {
			return ErrSourceIntegrations
		}
		out[name] = n
	}
	return nil
}
func sourceImportCellValue(v any) (sourceImportCell, error) {
	switch x := v.(type) {
	case nil:
		return sourceImportCell{"null", ""}, nil
	case string:
		if !utf8.ValidString(x) {
			return sourceImportCell{}, ErrSourceIntegrations
		}
		return sourceImportCell{"text", x}, nil
	case []byte:
		return sourceImportCell{"blob", base64.StdEncoding.EncodeToString(x)}, nil
	case int64:
		return sourceImportCell{"integer", strconv.FormatInt(x, 10)}, nil
	case float64:
		return sourceImportCell{"real-bits", fmt.Sprintf("%016x", math.Float64bits(x))}, nil
	}
	return sourceImportCell{}, ErrSourceIntegrations
}
func (r SourceAccountReader) readSourceProjection(ctx context.Context, db *sql.DB, table, owner string, remaining *int64) ([]sourceImportRow, error) {
	query := "SELECT c.* FROM " + sourceImportQuote(table) + " c WHERE c.owner_user_id=? ORDER BY c.rowid"
	if table == "integration_mcp_tools" {
		query = "SELECT c.* FROM integration_mcp_tools c JOIN integration_mcp_servers p ON p.id=c.server_id WHERE p.owner_user_id=? ORDER BY c.rowid"
	}
	if table == "integration_skill_versions" {
		query = "SELECT c.* FROM integration_skill_versions c JOIN integration_skills p ON p.id=c.skill_id WHERE p.owner_user_id=? ORDER BY c.rowid"
	}
	// Bound text/blob allocation before the driver scans a source value. The
	// full-history archive remains a separate streaming closure, not this plan.
	shape, e := db.QueryContext(ctx, query+" LIMIT 0", owner)
	if e != nil {
		return nil, e
	}
	columns, e := shape.Columns()
	shape.Close()
	if e != nil {
		return nil, e
	}
	parts := make([]string, 0, len(columns))
	for _, column := range columns {
		parts = append(parts, "COALESCE(length(CAST("+sourceImportQuote(column)+" AS BLOB)),0)")
	}
	var total, largest, count int64
	preflight := "SELECT COALESCE(sum(n),0),COALESCE(max(n),0),count(*) FROM (SELECT " + strings.Join(parts, "+") + " AS n FROM (" + query + "))"
	if db.QueryRowContext(ctx, preflight, owner).Scan(&total, &largest, &count) != nil || remaining == nil || total < 0 || total > *remaining || largest > 4<<20 || count > 100_000 {
		return nil, ErrSourceIntegrations
	}
	*remaining -= total
	// CASE removes the declared DATETIME driver's conversion while preserving
	// each actual SQLite value. A valid timestamp must retain its source lexical
	// bytes, just like other TEXT, rather than become a Go time.Time/UTC rewrite.
	var projection []string
	for _, column := range columns {
		qc := "c." + sourceImportQuote(column)
		projection = append(projection, "CASE WHEN typeof("+qc+")='text' THEN CAST("+qc+" AS TEXT) ELSE "+qc+" END AS "+sourceImportQuote(column))
	}
	readQuery := strings.Replace(query, "SELECT c.* FROM ", "SELECT "+strings.Join(projection, ",")+" FROM ", 1)
	rows, e := db.QueryContext(ctx, readQuery, owner)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []sourceImportRow
	for rows.Next() {
		values := make([]any, len(columns))
		ptr := make([]any, len(columns))
		for i := range values {
			ptr[i] = &values[i]
		}
		if e = rows.Scan(ptr...); e != nil {
			return nil, e
		}
		row := sourceImportRow{Table: table, Columns: slices.Clone(columns), Values: make([]sourceImportCell, len(columns))}
		for i, v := range values {
			row.Values[i], e = sourceImportCellValue(v)
			if e != nil {
				return nil, e
			}
		}
		original, _ := jsonio.Bytes(row)
		row.SourceSHA256 = sourceImportHash(original)
		for i, name := range columns {
			if name == "owner_user_id" {
				if row.Values[i] != (sourceImportCell{"text", owner}) {
					return nil, ErrSourceIntegrations
				}
				row.Values[i] = sourceImportCell{"text", "local-owner"}
			}
			if sourceSecretColumns[table][name] {
				if row.Values[i].Kind != "text" {
					return nil, ErrSourceIntegrations
				}
				if row.Values[i].Value != "" {
					plain, e := r.Credentials.Decrypt(row.Values[i].Value)
					if e != nil {
						return nil, ErrSourceIntegrations
					}
					encrypted, e := r.TargetCipher.Encrypt(plain)
					if e != nil {
						return nil, ErrSourceIntegrations
					}
					back, e := r.TargetCipher.Decrypt(encrypted)
					if e != nil || back != plain {
						return nil, ErrSourceIntegrations
					}
					row.Values[i] = sourceImportCell{"text", encrypted}
				}
			}
		}
		if table == "integration_mcp_servers" {
			for _, v := range []struct {
				name string
				cell sourceImportCell
			}{{"cwd", sourceImportCell{"text", ""}}, {"headers_ciphertext", sourceImportCell{"text", ""}}, {"header_keys", sourceImportCell{"text", "[]"}}, {"timeout_ms", sourceImportCell{"integer", "30000"}}} {
				row.Columns = append(row.Columns, v.name)
				row.Values = append(row.Values, v.cell)
			}
		}
		if table == "integration_skill_versions" {
			skill, version := sourceImportText(row, "skill_id"), sourceImportText(row, "version")
			if !validSkillSegment(skill) || !skillVersionPattern.MatchString(version) || len(version) > 24 {
				return nil, ErrSourceIntegrations
			}
			for i, name := range row.Columns {
				if name == "storage_path" {
					row.Values[i] = sourceImportCell{"text", "accounts/local-owner/integrations/skills/" + skill + "/" + version}
				}
			}
		}
		out = append(out, row)
		if len(out) > 100_000 {
			return nil, ErrSourceIntegrations
		}
	}
	return out, rows.Err()
}
func sourceImportText(r sourceImportRow, key string) string {
	for i, name := range r.Columns {
		if name == key && r.Values[i].Kind == "text" {
			return r.Values[i].Value
		}
	}
	return ""
}
func checkSourceVersionBindings(rows []sourceImportRow) error {
	versions := map[string][]string{}
	var skills []sourceImportRow
	for _, r := range rows {
		if r.Table == "integration_skill_versions" {
			versions[sourceImportText(r, "skill_id")] = append(versions[sourceImportText(r, "skill_id")], sourceImportText(r, "version"))
		}
		if r.Table == "integration_skills" {
			skills = append(skills, r)
		}
	}
	for _, r := range skills {
		id := sourceImportText(r, "id")
		vs := versions[id]
		sort.Strings(vs)
		if !validSkillSegment(id) || !slices.Contains(vs, sourceImportText(r, "default_version")) || !slices.Contains(vs, sourceImportText(r, "latest_version")) {
			return ErrSourceIntegrations
		}
	}
	return nil
}
