package assistant

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Store owns a separate database with the original Amadeus schema ledger.
// It never reuses Core's model-test conversation configs or recovers jobs on read.
type Store struct {
	db    *sql.DB
	now   func() time.Time
	root  string
	files [64]sync.Mutex
	// Readiness is process-local. A restored input_ready_at is never authority
	// to feed an imported or restarted native process.
	historyImported bool
	historical      map[string]bool
	inputReady      sync.Map
	actionOutcomes  actionOutcomeMemory
}

func Create(ctx context.Context, root string) (*Store, error) {
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	db, err := sqlite.Create(ctx, filepath.Join(root, "amadeus.sqlite3"))
	if err != nil {
		return nil, err
	}
	if err := Initialize(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, now: time.Now, root: root}, nil
}
func Open(ctx context.Context, root string) (*Store, error) {
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(root, "amadeus.sqlite3"), false)
	if err != nil {
		return nil, err
	}
	if err := Check(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("助手数据版本不匹配，须显式升级或迁入: %w", err)
	}
	store := &Store{db: db, now: time.Now, root: root}
	if err := store.loadHistory(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if err := store.FlushActionOutcomes(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) RequireEmpty(ctx context.Context) error {
	for _, name := range []string{"conversations", "runs", "messages", "actions", "questions", "run_events", "native_jobs", "import_receipts", "fork_receipts", "run_instructions"} {
		var n int
		if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_"+name).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("目标 Core 已有助手记录，禁止覆盖迁入")
		}
	}
	var pending int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_go_workspace_deletions").Scan(&pending); err != nil {
		return err
	}
	if pending != 0 {
		return fmt.Errorf("目标Core已有助手删除回执，禁止覆盖迁入")
	}
	for _, name := range []string{"amadeus_go_run_ownership", "amadeus_go_action_ownership"} {
		var count int
		if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+name).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("目标Core已有助手归属回执，禁止覆盖迁入")
		}
	}
	return nil
}
func uuid() (string, error) {
	var v [16]byte
	if _, err := rand.Read(v[:]); err != nil {
		return "", err
	}
	v[6] = v[6]&15 | 64
	v[8] = v[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", v[:4], v[4:6], v[6:8], v[8:10], v[10:]), nil
}
func (s *Store) timestamp() string { return s.now().UTC().Format("2006-01-02 15:04:05.000000") }

// OpenForHistoryImport is offline maintenance. It does not flush an outcome,
// retire an owned task, run a queue or acquire an executor lease.
func OpenForHistoryImport(ctx context.Context, root string) (*Store, error) {
	root, e := privatefile.CheckRoot(root)
	if e != nil {
		return nil, e
	}
	db, e := sqlite.Open(ctx, filepath.Join(root, "amadeus.sqlite3"), false)
	if e != nil {
		return nil, e
	}
	if e = Check(ctx, db); e != nil {
		db.Close()
		return nil, e
	}
	s := &Store{db: db, root: root, now: time.Now}
	if e = s.loadHistory(ctx); e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}
