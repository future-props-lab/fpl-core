// Package storage owns the account's original integration database and schema.
package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/lockset"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

//go:embed source-schema.json
var sourceSchema []byte

type schemaPlan struct {
	Checksum   string   `json:"checksum"`
	Statements []string `json:"statements"`
}

func schema() (schemaPlan, error) {
	var out schemaPlan
	if err := json.Unmarshal(sourceSchema, &out); err != nil {
		return out, err
	}
	sum := sha256.Sum256([]byte(strings.Join(out.Statements, "\n")))
	if hex.EncodeToString(sum[:]) != out.Checksum || len(out.Statements) == 0 {
		return out, fmt.Errorf("集成来源 schema 摘要不匹配")
	}
	return out, nil
}

type Store struct {
	skillOperations lockset.Locker
	db              *sql.DB
	root            string
	now             func() time.Time
}

// Create operates only on a new explicitly prepared directory. It never
// upgrades, adopts or overwrites an existing SQLite file.
func Create(ctx context.Context, root string) (*Store, error) {
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	plan, err := schema()
	if err != nil {
		return nil, err
	}
	db, err := sqlite.Create(ctx, filepath.Join(root, "integrations.sqlite3"))
	if err != nil {
		return nil, err
	}
	err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		for _, statement := range plan.Statements {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "CREATE TABLE integration_migrations (version INTEGER PRIMARY KEY, checksum TEXT NOT NULL)"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO integration_migrations VALUES(1,?)", plan.Checksum)
		return err
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, root: root, now: time.Now}, nil
}
func Open(ctx context.Context, root string) (*Store, error) {
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(root, "integrations.sqlite3"), false)
	if err != nil {
		return nil, err
	}
	if err = Check(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, root: root, now: time.Now}, nil
}
func Check(ctx context.Context, db *sql.DB) error {
	plan, err := schema()
	if err != nil {
		return err
	}
	var count, version int
	var checksum string
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM integration_migrations").Scan(&count); err != nil {
		return err
	}
	if err = db.QueryRowContext(ctx, "SELECT version,checksum FROM integration_migrations").Scan(&version, &checksum); err != nil {
		return err
	}
	if count != 1 || version != 1 || checksum != plan.Checksum {
		return fmt.Errorf("集成数据库来源迁移历史不匹配；未自动创建或修复")
	}
	return nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) RequireEmpty(ctx context.Context) error {
	for _, table := range []string{"integration_tool_apis", "integration_mcp_servers", "integration_mcp_tools", "integration_skills", "integration_skill_versions", "integration_checks", "integration_external_connections", "integration_transfer_receipts"} {
		var count int
		if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("目标 Core 已有集成记录，禁止覆盖迁入")
		}
	}
	return nil
}

// InitializeAccount is for explicit account preparation or stopped Go upgrade.
// Existing directories must already contain the checked original database.
// A new directory is fully built and closed before exclusive atomic publication.
func InitializeAccount(ctx context.Context, profileRoot string) error {
	profileRoot, err := privatefile.CheckRoot(profileRoot)
	if err != nil {
		return err
	}
	target := filepath.Join(profileRoot, "integrations")
	if _, err := os.Lstat(target); err == nil {
		s, err := Open(ctx, target)
		if err != nil {
			return err
		}
		return s.Close()
	} else if !os.IsNotExist(err) {
		return err
	}
	staging, err := os.MkdirTemp(profileRoot, ".integrations-prepare-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	s, err := Create(ctx, staging)
	if err != nil {
		return err
	}
	if err = s.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return privatefile.PublishDirectory(staging, target)
}
