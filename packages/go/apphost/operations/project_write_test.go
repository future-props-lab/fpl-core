package operations

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestReservationRejectsIgnoredInsertBeforePreparation(t *testing.T) {
	db, scope := fixture(t)
	if _, err := db.Exec("CREATE TRIGGER ignore_reservation BEFORE INSERT ON project_operation_receipts BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := Reserve(ctx, db, scope); err == nil {
		t.Fatal("operation reported reserved but no receipt exists")
	}
	if _, err := db.Exec("DROP TRIGGER ignore_reservation"); err != nil {
		t.Fatal(err)
	}
	if err := Reserve(ctx, db, scope); err != nil {
		t.Fatal(err)
	}
	if err := Reserve(ctx, db, scope); err != nil {
		t.Fatal("reuse of a reservation", err)
	}
}

func TestProjectWritesRequireOneRow(t *testing.T) {
	db, _ := fixture(t)
	for _, tc := range []struct {
		check  func(sql.Result, error) error
		code   string
		status int
	}{{RequireProjectInsert, "project_create_unconfirmed", 503}, {RequireProjectUpdate, "revision_conflict", 409}} {
		t.Run(tc.code, func(t *testing.T) {
			failed := errors.New("write failed")
			if err := tc.check(nil, failed); !errors.Is(err, failed) {
				t.Fatalf("lost database failure %v", err)
			}
			if err := tc.check(nil, nil); err == nil {
				t.Fatal("missing write result")
			}
			if err := tc.check(db.Exec("INSERT INTO business VALUES(?,?)", tc.code, "v")); err != nil {
				t.Fatal(err)
			}
			for _, where := range []string{"WHERE 0", ""} {
				if where == "" {
					if _, err := db.Exec("INSERT INTO business VALUES(?,?)", tc.code+"-extra", "v"); err != nil {
						t.Fatal(err)
					}
				}
				err := tc.check(db.Exec("UPDATE business SET value='w' " + where))
				var problem *fault.Error
				if !errors.As(err, &problem) || problem.Code != tc.code || problem.Status != tc.status {
					t.Fatalf("unexpected result %v", err)
				}
			}
		})
	}
}

func TestAuthorizedReplayChecksAfterReadWithoutReturningDeniedData(t *testing.T) {
	db, scope := fixture(t)
	denied := errors.New("permission changed")
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		found bool
		err   error
	}{
		{"pending", false, nil}, {"complete", true, nil}, {"error", false, conflict()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checked, read := false, false
			lookup := AuthorizedReplay(ctx, scope, func(context.Context) error {
				checked = true
				if !read {
					t.Fatal("refresh must run after the read")
				}
				return denied
			}, func(_ context.Context, q Query, s Scope) (string, bool, error) {
				if q != db || s != scope {
					t.Fatal("wrong provider or scope")
				}
				read = true
				if tc.found {
					return "saved", true, nil
				}
				return "", false, tc.err
			})
			value, found, err := lookup(db)
			if tc.found || tc.err != nil {
				if !checked || value != "" || found || !errors.Is(err, denied) {
					t.Fatalf("returned a stale result %q %v %v", value, found, err)
				}
			} else if checked || err != nil || found {
				t.Fatal("a pending operation must continue to the write path")
			}
		})
	}
}
