package assets

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Delegate real SQLite transactions and lose only the COMMIT acknowledgment.
// This exercises durable rows and prepared pins, not a synthetic success flag.
type fileAckConnector struct {
	base driver.Driver
	dsn  string
	lose *atomic.Bool
}

func (c fileAckConnector) Connect(context.Context) (driver.Conn, error) {
	conn, e := c.base.Open(c.dsn)
	if e != nil {
		return nil, e
	}
	return fileAckConn{conn, c.lose}, nil
}
func (c fileAckConnector) Driver() driver.Driver { return c.base }

type fileAckConn struct {
	driver.Conn
	lose *atomic.Bool
}

func (c fileAckConn) Begin() (driver.Tx, error) {
	tx, e := c.Conn.Begin()
	if e != nil {
		return nil, e
	}
	return fileAckTx{tx, c.lose}, nil
}
func (c fileAckConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if underlying, ok := c.Conn.(driver.ConnBeginTx); ok {
		tx, e := underlying.BeginTx(ctx, opts)
		if e != nil {
			return nil, e
		}
		return fileAckTx{tx, c.lose}, nil
	}
	return c.Begin()
}

type fileAckTx struct {
	driver.Tx
	lose *atomic.Bool
}

func (t fileAckTx) Commit() error {
	if e := t.Tx.Commit(); e != nil {
		return e
	}
	if t.lose.Swap(false) {
		return errors.New("synthetic lost SQLite COMMIT acknowledgment")
	}
	return nil
}
func TestProviderFileRealSQLiteUnknownCommitRecoversOnlyReceipt(t *testing.T) {
	_, db, root := providerFileFixture(t)
	ctx := context.Background()
	var lose atomic.Bool
	u := url.URL{Scheme: "file", Path: filepath.Join(root, "service.db")}
	q := u.Query()
	q.Set("mode", "rw")
	q.Set("_txlock", "immediate")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	wrapped := sql.OpenDB(fileAckConnector{db.Driver(), u.String(), &lose})
	defer wrapped.Close()
	wrapped.SetMaxOpenConns(1)
	s, e := New(ctx, wrapped, root, PolicyDeclaration{Service: "video", Policy: fileFixturePolicy{}})
	if e != nil {
		t.Fatal(e)
	}
	c := fileFixtureChange("unknown", "file-name", 7)
	lose.Store(true)
	_, e = s.PrepareFileMutation(ctx, "owner", "video", c)
	var uncertain *sqlite.CommitError
	if !errors.As(e, &uncertain) {
		t.Fatal("unknown prepare COMMIT reported definite", e)
	}
	p, e := s.PreparedReference(ctx, "owner", "video", c)
	if e != nil || p == nil || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 {
		t.Fatal("unknown prepare lost pin/receipt", e)
	}
	lose.Store(true)
	_, e = s.CommitReferences(ctx, "owner", "video", p.IntentID, 8, false)
	if !errors.As(e, &uncertain) {
		t.Fatal("unknown settle COMMIT reported definite", e)
	}
	a, e := s.Describe(ctx, "owner", "audio")
	if e != nil || a.DisplayName != "中文新名" || a.Revision != 37 {
		t.Fatal("real SQLite commit not exercised")
	}
	// Repeating a settled request must never repeat its asset UPDATE.
	if _, e = db.Exec("CREATE TRIGGER deny_second_label BEFORE UPDATE OF display_name ON visual_assets BEGIN SELECT RAISE(ABORT,'duplicate original mutation'); END"); e != nil {
		t.Fatal(e)
	}
	reopened, e := New(ctx, db, root, PolicyDeclaration{Service: "video", Policy: fileFixturePolicy{}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = reopened.CommitReferences(ctx, "owner", "video", p.IntentID, 8, false); e != nil {
		t.Fatal("did not replay exact known receipt", e)
	}
	if count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("committed pin remained")
	}
}
