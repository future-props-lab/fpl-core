package operations

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestIgnoredResultWritesRollBackTogether(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trigger string
		write   func(context.Context, *sql.Tx, Scope) error
	}{
		{"temporary receipt", "BEFORE INSERT ON fpl_session_operation_results", func(ctx context.Context, tx *sql.Tx, scope Scope) error {
			return Record(ctx, tx, scope, "content")
		}},
		{"deletion receipt", "BEFORE UPDATE ON project_operation_receipts", RecordErased},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, scope := fixture(t)
			writeSessionResult(t, db, scope, "original")
			scope.Request = "next"
			ctx := t.Context()
			if err := Reserve(ctx, db, scope); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("CREATE TEMP TRIGGER ignore_result " + tc.trigger + " BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			save := func() error {
				return sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
					if _, err := tx.ExecContext(ctx, "INSERT INTO business VALUES('next','content')"); err != nil {
						return err
					}
					return tc.write(ctx, tx, scope)
				})
			}
			if err := save(); err == nil {
				t.Fatal("published without its receipt")
			}
			if _, found, err := Lookup(ctx, db, scope); found || err != nil {
				t.Fatal("failed transaction completed the request", err)
			}
			if _, err := db.Exec("DROP TRIGGER ignore_result"); err != nil {
				t.Fatal(err)
			}
			if err := save(); err != nil {
				t.Fatal("retry must write both rows", err)
			}
		})
	}
}

func TestIgnoredReceiptCleanupDoesNotPublishDeletion(t *testing.T) {
	for _, tc := range []struct{ name, trigger string }{
		{"durable", "BEFORE UPDATE ON project_operation_receipts"},
		{"temporary", "BEFORE DELETE ON fpl_session_operation_results"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, scope := fixture(t)
			ctx := t.Context()
			writeSessionResult(t, db, scope, "original")
			if _, err := db.Exec("CREATE TEMP TRIGGER ignore_cleanup " + tc.trigger + " BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
				return EraseResource(ctx, tx, scope.Owner, scope.Kind, scope.Resource, "")
			})
			if err == nil {
				t.Fatal("cleanup was silently ignored")
			}
			if _, found, err := Lookup(ctx, db, scope); !found || err != nil {
				t.Fatal("rollback lost original result", err)
			}
			if tc.name == "temporary" && ClearSessionOwner(ctx, db, scope.Owner) == nil {
				t.Fatal("owner cleanup was silently ignored")
			}
		})
	}
}

func TestSessionEvictionCannotIgnoreDeletion(t *testing.T) {
	for _, bySize := range []bool{false, true} {
		t.Run(fmt.Sprintf("byte-limit=%t", bySize), func(t *testing.T) {
			db, scope := fixture(t)
			ctx := t.Context()
			n := SessionResultLimit
			if bySize {
				n = 1
			}
			for i := 0; i < n; i++ {
				scope.Request = fmt.Sprintf("original-%03d", i)
				writeSessionResult(t, db, scope, "original")
			}
			if _, err := db.Exec("CREATE TEMP TRIGGER ignore_eviction BEFORE DELETE ON fpl_session_operation_results BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			next := scope
			next.Request = "next"
			if err := Reserve(ctx, db, next); err != nil {
				t.Fatal(err)
			}
			bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			err := sqlite.Transaction(bounded, db, func(tx *sql.Tx) error {
				if err := Record(bounded, tx, next, "new"); err != nil {
					return err
				}
				if bySize {
					return trimSessionBytes(bounded, tx, 1)
				}
				return nil
			})
			if err == nil || bounded.Err() != nil {
				t.Fatalf("eviction must fail without waiting for timeout: %v", err)
			}
			if _, found, err := Lookup(ctx, db, next); found || err != nil {
				t.Fatal("unbounded receipt committed", err)
			}
			if _, found, err := Lookup(ctx, db, scope); !found || err != nil {
				t.Fatal("eviction lost a previous result", err)
			}
		})
	}
}
