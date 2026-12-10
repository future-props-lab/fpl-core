package custody

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/internal/lockset"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const componentSQL = `
CREATE TABLE custody_blobs(owner TEXT NOT NULL,sha256 TEXT NOT NULL,asset_id TEXT NOT NULL UNIQUE REFERENCES visual_assets(id) ON DELETE RESTRICT,byte_size INTEGER NOT NULL CHECK(byte_size>0),PRIMARY KEY(owner,sha256));
CREATE TABLE custody_imports(owner TEXT NOT NULL,request_id TEXT NOT NULL,asset_id TEXT NOT NULL,fingerprint TEXT NOT NULL,input BLOB NOT NULL,state TEXT NOT NULL CHECK(state IN ('admitted','prepared','committed','rolled_back')),stage_asset_id TEXT,stage_storage_key TEXT,receipt BLOB,PRIMARY KEY(owner,request_id),UNIQUE(owner,asset_id));
CREATE TABLE custody_aliases(owner TEXT NOT NULL,asset_id TEXT NOT NULL,blob_sha256 TEXT NOT NULL,value BLOB NOT NULL,PRIMARY KEY(owner,asset_id),FOREIGN KEY(owner,blob_sha256) REFERENCES custody_blobs(owner,sha256) ON DELETE RESTRICT);
CREATE TABLE custody_holds(owner TEXT NOT NULL,asset_id TEXT NOT NULL,kind TEXT NOT NULL CHECK(kind='migration'),manifest_sha256 TEXT NOT NULL,request_id TEXT NOT NULL,PRIMARY KEY(owner,asset_id,kind),FOREIGN KEY(owner,asset_id) REFERENCES custody_aliases(owner,asset_id) ON DELETE RESTRICT);
`

func Migrations() []sqlite.Migration {
	return []sqlite.Migration{{ID: "custody-immutable-import-v1", SQL: componentSQL}, {ID: "custody-provider-projections-v1", SQL: projectionSQL}, {ID: "custody-unprepared-continuation-v1", SQL: resumeSQL}, {ID: "custody-original-validations-v1", SQL: presentationSQL}}
}
func Registry() []sqlite.Migration { return append(assets.Migrations(), Migrations()...) }

type Store struct {
	mu        sync.RWMutex
	txMu      sync.Mutex
	closed    bool
	root      string
	uncertain atomic.Bool
	db        *sql.DB
	originals *assets.Store
	lock      *lifecycle.Lock
	blobs     lockset.Locker
	// Tests may model loss of a COMMIT acknowledgement after a real commit.
	afterCommit   func() error
	beforePublish func()
}

// Initialize publishes only a new private component root. Existing empty or
// unknown directories are never adopted; no account/business root is opened.
func Initialize(ctx context.Context, root string) (*Store, error) {
	if _, err := os.Lstat(root); err == nil {
		return nil, fmt.Errorf("custody目标已存在，禁止收养或覆盖")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	parent, err := privatefile.CheckRoot(filepath.Dir(root))
	if err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(parent, ".custody-init-*")
	if err != nil {
		return nil, err
	}
	db, err := sqlite.Create(ctx, filepath.Join(stage, "custody.sqlite3"))
	if err != nil {
		return nil, err
	}
	if err = sqlite.Apply(ctx, db, "assets", Registry()); err == nil {
		err = os.Mkdir(filepath.Join(stage, "objects"), 0700)
	}
	if err == nil {
		err = privatefile.JSON(filepath.Join(stage, "custody.json"), map[string]any{"schema_version": 1, "service": "fpl-custody"})
	}
	err = errors.Join(err, db.Close())
	if err != nil {
		return nil, err
	}
	if err = privatefile.PublishDirectory(stage, root); err != nil {
		return nil, err
	}
	return Open(ctx, root)
}
func check(ctx context.Context, db *sql.DB) error {
	if err := sqlite.Check(ctx, db, "assets", Registry()); err != nil {
		return err
	}
	return checkTables(ctx, db, true)
}
func checkTables(ctx context.Context, db *sql.DB, projections bool) error {
	queries := []string{"SELECT owner,sha256,asset_id,byte_size FROM custody_blobs LIMIT 0", "SELECT owner,request_id,asset_id,fingerprint,input,state,stage_asset_id,stage_storage_key,receipt FROM custody_imports LIMIT 0", "SELECT owner,asset_id,blob_sha256,value FROM custody_aliases LIMIT 0", "SELECT owner,asset_id,kind,manifest_sha256,request_id FROM custody_holds LIMIT 0", "SELECT owner,application,asset_id,resource_kind,resource_id,resource_revision,mode,provider_receipt_sha256,plan_sha256,binding_sha256,binding FROM custody_provider_projections LIMIT 0"}
	if !projections {
		queries = queries[:len(queries)-1]
	}
	for _, q := range queries {
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	if projections {
		rows, err := db.QueryContext(ctx, "SELECT owner,asset_id,binding,binding_sha256 FROM custody_original_validations LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
		rows, err = db.QueryContext(ctx, "SELECT owner,request_id,fingerprint,nonce,absence_sha256,state FROM custody_unprepared_resumes LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
		rows, err = db.QueryContext(ctx, "SELECT owner,sha256,asset_id,policy,binding_sha256 FROM custody_archive_only_blobs LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	return nil
}
func Open(ctx context.Context, root string) (*Store, error) {
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	marker, err := privatefile.Read(filepath.Join(root, "custody.json"), 1024)
	if err != nil {
		return nil, err
	}
	if string(marker) != "{\"schema_version\":1,\"service\":\"fpl-custody\"}\n" {
		return nil, fmt.Errorf("custody根标识无效")
	}
	if _, err = privatefile.CheckRoot(filepath.Join(root, "objects")); err != nil {
		return nil, err
	}
	probe, err := sqlite.Open(ctx, filepath.Join(root, "custody.sqlite3"), true)
	if err != nil {
		return nil, err
	}
	err = errors.Join(check(ctx, probe), probe.Close())
	if err != nil {
		return nil, err
	}
	lock, err := lifecycle.AcquireNamed(root, ".custody.lock")
	if err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(root, "custody.sqlite3"), false)
	if err != nil {
		lock.Close()
		return nil, err
	}
	inner, err := assets.NewWithMigrations(ctx, db, filepath.Join(root, "objects"), Registry())
	if err != nil {
		db.Close()
		lock.Close()
		return nil, err
	}
	return &Store{root: root, db: db, originals: inner, lock: lock}, nil
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return errors.Join(s.db.Close(), s.lock.Close())
}
func writeOne(ctx context.Context, tx *sql.Tx, q string, args ...any) error {
	r, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("custody写入未确认，原证据保留")
	}
	return nil
}

// A failed COMMIT fences this open writer: its connection may still expose an
// uncommitted transaction. Only independent read-only reconciliation is safe.
func (s *Store) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	s.txMu.Lock()
	defer s.txMu.Unlock()
	if s.uncertain.Load() {
		return fmt.Errorf("custody提交未确认，必须关闭后核对原回执")
	}
	err := sqlite.Transaction(ctx, s.db, fn)
	var unknown *sqlite.CommitError
	if errors.As(err, &unknown) {
		s.uncertain.Store(true)
	}
	return err
}
