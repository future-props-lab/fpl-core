package storage

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/integrationsui"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"strings"
)

type recordReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) IntegrationRecords(ctx context.Context, kind string) (integrationsui.Records, error) {
	return ReadRecords(ctx, s.db, kind)
}
func ReadRecords(ctx context.Context, db recordReader, kind string) (integrationsui.Records, error) {
	out := integrationsui.Records{Items: []map[string]any{}, Recent: []map[string]any{}}
	spec, ok := integrationReadQueries[kind]
	if !ok {
		return out, fmt.Errorf("未知集成目录")
	}
	var err error
	// SQL projects only public fields. Ciphertexts and environment/header values never leave storage.
	out.Items, err = sqlite.JSONRows(ctx, db, spec.query, integrationJSONFields, "local-owner")
	if err != nil {
		return out, err
	}
	for _, row := range out.Items {
		if err := integrationDates(row); err != nil {
			return out, err
		}
	}
	if err := db.QueryRowContext(ctx, spec.count, "local-owner").Scan(&out.Tertiary); err != nil {
		return out, err
	}
	if kind != "skills" {
		out.Recent, err = sqlite.JSONRows(ctx, db, `SELECT id,resource_kind,resource_id,resource_name,json(CASE WHEN ok THEN 'true' ELSE 'false' END) AS ok,status_code,latency_ms,summary,CAST(created_at AS TEXT) AS created_at FROM integration_checks WHERE owner_user_id=? AND resource_kind=? ORDER BY created_at DESC LIMIT 8`, integrationJSONFields, "local-owner", spec.history)
		if err != nil {
			return out, err
		}
		for _, row := range out.Recent {
			if err := integrationDates(row); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

func (s *Store) Record(ctx context.Context, kind, id string) (map[string]any, error) {
	return readRecord(ctx, s.db, kind, id)
}
func readRecord(ctx context.Context, db recordReader, kind, id string) (map[string]any, error) {
	spec, ok := integrationReadQueries[kind]
	if !ok {
		return nil, fault.New(404, "not_found", "集成不存在")
	}
	query := strings.Split(spec.query, " ORDER BY ")[0] + " AND id=?"
	rows, err := sqlite.JSONRows(ctx, db, query, integrationJSONFields, "local-owner", id)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, fault.New(404, "not_found", "集成不存在")
	}
	if err = integrationDates(rows[0]); err != nil {
		return nil, err
	}
	return rows[0], nil
}
