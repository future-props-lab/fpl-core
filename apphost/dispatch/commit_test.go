package dispatch

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Use the actual SQLite database and lose only a successful COMMIT's reply.
type ackConnector struct {
	base driver.Driver
	dsn  string
	lose *atomic.Bool
}

func (c ackConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.base.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return ackConn{conn, c.lose}, nil
}
func (c ackConnector) Driver() driver.Driver { return c.base }

type ackConn struct {
	driver.Conn
	lose *atomic.Bool
}

func (c ackConn) Begin() (driver.Tx, error) {
	tx, err := c.Conn.Begin()
	if err != nil {
		return nil, err
	}
	return ackTx{tx, c.lose}, nil
}
func (c ackConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if b, ok := c.Conn.(driver.ConnBeginTx); ok {
		tx, err := b.BeginTx(ctx, opts)
		if err != nil {
			return nil, err
		}
		return ackTx{tx, c.lose}, nil
	}
	return c.Begin()
}

type ackTx struct {
	driver.Tx
	lose *atomic.Bool
}

func (t ackTx) Commit() error {
	if err := t.Tx.Commit(); err != nil {
		return err
	}
	if t.lose.Swap(false) {
		return errors.New("synthetic commit acknowledgment loss")
	}
	return nil
}
func uncertainStore(t *testing.T, s *Store) (*Store, *atomic.Bool) {
	t.Helper()
	var seq int
	var name, path string
	if err := s.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("mode", "rw")
	q.Set("_txlock", "immediate")
	u.RawQuery = q.Encode()
	lose := new(atomic.Bool)
	db := sql.OpenDB(ackConnector{s.db.Driver(), u.String(), lose})
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return &Store{db: db}, lose
}
func TestUncertainAdmissionCommitNeverMintsPermission(t *testing.T) {
	original, e, b, fp := fixture(t)
	s, lose := uncertainStore(t, original)
	ctx := context.Background()
	lose.Store(true)
	_, permit, err := s.AdmitOwned(ctx, "owner", "attempt", fp, e, nil)
	var uncertain *sqlite.CommitError
	if !errors.As(err, &uncertain) || permit != nil {
		t.Fatal("unknown COMMIT granted execution", err)
	}
	record, err := original.Get(ctx, "owner", "attempt")
	if err != nil || record.Status != "prepared" {
		t.Fatal("real durable commit missing", record, err)
	}
	core := &fakeCore{}
	r := Runner{s, core}
	if _, err := r.Start(ctx, "token", "owner", "attempt", fp, e, b); err == nil {
		t.Fatal("committed row recreated permission")
	}
	if core.puts != 0 || core.submits != 0 {
		t.Fatal("unknown admission was executed")
	}
}
func TestUncertainPhaseCommitDoesNotIssueAndDoesNotBecomeNewPermission(t *testing.T) {
	original, e, b, fp := fixture(t)
	s, lose := uncertainStore(t, original)
	ctx := context.Background()
	_, permit, err := s.AdmitOwned(ctx, "owner", "attempt", fp, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	core := &fakeCore{}
	r := Runner{s, core}
	lose.Store(true)
	_, err = r.StartOwned(ctx, "token", permit, b)
	var uncertain *sqlite.CommitError
	if !errors.As(err, &uncertain) || core.puts != 0 || core.submits != 0 {
		t.Fatal("phase unknown COMMIT issued external call", err)
	}
	if _, err := r.StartOwned(ctx, "token", permit, b); err == nil {
		t.Fatal("unissued unknown stage treated as finished")
	}
	if core.puts != 0 || core.submits != 0 {
		t.Fatal("phase was resent")
	}
	record, err := original.Get(ctx, "owner", "attempt")
	if err != nil || record.Status != "uploading" {
		t.Fatal(record, err)
	}
}
