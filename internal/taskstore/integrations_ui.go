package taskstore

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/integrationsui"
	"github.com/future-props-lab/fpl-kit/sqlite"
	"os"
	"path/filepath"
)

// Each database is below the authenticated Core tenant, never an application DB.
func (s *Store) integrationReadSource(ctx context.Context) (*sql.DB, error) {
	directory := filepath.Join(filepath.Dir(s.root), "integrations")
	_, dirErr := os.Lstat(directory)
	if dirErr != nil && !os.IsNotExist(dirErr) {
		return nil, dirErr
	}
	if os.IsNotExist(dirErr) {
		return nil, nil
	}
	db, err := sqlite.Open(ctx, filepath.Join(directory, "integrations.sqlite3"), true)
	if err != nil {
		return nil, err
	}
	var version, count int
	var checksum string
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM integration_migrations").Scan(&count); err != nil {
		db.Close()
		return nil, err
	}
	if err := db.QueryRowContext(ctx, "SELECT version,checksum FROM integration_migrations").Scan(&version, &checksum); err != nil {
		db.Close()
		return nil, err
	}
	if version != 1 || count != 1 || checksum != legacyIntegrationsChecksum {
		db.Close()
		return nil, fmt.Errorf("集成数据库迁移历史不匹配")
	}
	return db, nil
}
func (s *Store) IntegrationRecords(ctx context.Context, kind string) (integrationsui.Records, error) {
	out := integrationsui.Records{Items: []map[string]any{}, Recent: []map[string]any{}}
	db, err := s.integrationReadSource(ctx)
	if err != nil {
		return out, err
	}
	if db == nil {
		return out, nil
	}
	defer db.Close()
	spec, ok := integrationReadQueries[kind]
	if !ok {
		return out, fmt.Errorf("未知集成目录")
	}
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
