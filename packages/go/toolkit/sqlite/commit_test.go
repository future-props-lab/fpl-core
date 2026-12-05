package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
)

type commitState struct{ committed, rolledBack bool }
type uncertainConnector struct{ state *commitState }

func (c uncertainConnector) Connect(context.Context) (driver.Conn, error) {
	return uncertainConn{c.state}, nil
}
func (c uncertainConnector) Driver() driver.Driver { return uncertainDriver{c.state} }

type uncertainDriver struct{ state *commitState }

func (d uncertainDriver) Open(string) (driver.Conn, error) { return uncertainConn{d.state}, nil }

type uncertainConn struct{ state *commitState }

func (uncertainConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not used") }
func (uncertainConn) Close() error                        { return nil }
func (c uncertainConn) Begin() (driver.Tx, error)         { return uncertainTx{c.state}, nil }

type uncertainTx struct{ state *commitState }

func (t uncertainTx) Commit() error {
	t.state.committed = true
	return errors.New("simulated acknowledgement loss after commit")
}
func (t uncertainTx) Rollback() error { t.state.rolledBack = true; return nil }
func TestCommitAcknowledgementLossIsExplicitlyUncertain(t *testing.T) {
	state := &commitState{}
	db := sql.OpenDB(uncertainConnector{state})
	defer db.Close()
	err := Transaction(context.Background(), db, func(*sql.Tx) error { return nil })
	var uncertain *CommitError
	if !state.committed || !errors.As(err, &uncertain) {
		t.Fatal("committed state was reported as an ordinary failed mutation", err)
	}
}
func TestCallbackFailureDoesNotStartCommit(t *testing.T) {
	state := &commitState{}
	db := sql.OpenDB(uncertainConnector{state})
	defer db.Close()
	failure := errors.New("business rejected input")
	err := Transaction(context.Background(), db, func(*sql.Tx) error { return failure })
	var uncertain *CommitError
	if state.committed || !state.rolledBack || !errors.Is(err, failure) || errors.As(err, &uncertain) {
		t.Fatal("callback failure did not remain a confirmed rollback", err)
	}
}
