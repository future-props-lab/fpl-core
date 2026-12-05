package taskstore

import (
	"context"
	"database/sql"
	"fmt"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/integrationsui"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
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
	return integrationstorage.ReadRecords(ctx, db, kind)
}
