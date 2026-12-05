// Package sqlite opens explicitly provisioned SQLite stores and validates owned migrations.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	_ "modernc.org/sqlite"
)

// Open only opens existing storage. Initialization is a separate, explicit operation.
func Open(ctx context.Context, path string, readOnly bool) (*sql.DB, error) {
	if _, err := privatefile.CheckRoot(filepath.Dir(path)); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("数据库不存在，必须显式初始化或迁入: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("数据库类型或权限无效")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: absolute}
	q := u.Query()
	mode := "rw"
	if readOnly {
		mode = "ro"
	}
	q.Set("mode", mode)
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	if readOnly {
		q.Add("_pragma", "query_only(1)")
	} else {
		q.Set("_txlock", "immediate")
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Create reserves a new database file and never overwrites an existing store.
func Create(ctx context.Context, path string) (*sql.DB, error) {
	if _, err := privatefile.CheckRoot(filepath.Dir(path)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	db, err := Open(ctx, path, false)
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// CommitError means COMMIT started but its acknowledgement was not confirmed.
// Callers must inspect a durable receipt before releasing external protection or repeating work.
type CommitError struct{ Cause error }

func (e *CommitError) Error() string {
	return "事务提交结果未确认，请先读取原操作回执"
}
func (e *CommitError) Unwrap() error { return e.Cause }

func Transaction(ctx context.Context, db *sql.DB, apply func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := apply(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return &CommitError{Cause: err}
	}
	return nil
}
