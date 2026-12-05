package operations

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestErasureRetainsInputBindingWithoutReplayingDeletedContent(t *testing.T) {
	db, scope := fixture(t)
	ctx := context.Background()
	if err := Reserve(ctx, db, scope); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		return Record(ctx, tx, scope, map[string]string{"document": "Synthetic private body"})
	}); err != nil {
		t.Fatal(err)
	}
	other := scope
	other.Kind = "unknown-legacy-task"
	if err := Reserve(ctx, db, other); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		return Record(ctx, tx, other, map[string]string{"observation": "Synthetic uncertain fact"})
	}); err != nil {
		t.Fatal(err)
	}
	deletion := scope
	deletion.Request = "purge"
	if err := Reserve(ctx, db, deletion); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("synthetic rollback")
	err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := EraseResource(ctx, tx, scope.Owner, scope.Kind, scope.Resource, deletion.Request); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if _, found, err := Lookup(ctx, db, scope); err != nil || !found {
		t.Fatal("erasure escaped rollback", err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := EraseResource(ctx, tx, scope.Owner, scope.Kind, scope.Resource, deletion.Request); err != nil {
			return err
		}
		return RecordErased(ctx, tx, deletion)
	}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []Scope{scope, deletion} {
		_, found, err := Lookup(ctx, db, item)
		var public *fault.Error
		if found || !errors.As(err, &public) || public.Status != 410 {
			t.Fatal("erased result became a replayable success", err)
		}
		if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return Record(ctx, tx, item, map[string]string{"document": "recreated"}) }); err == nil {
			t.Fatal("erased content recreated")
		}
	}
	changed := scope
	changed.Fingerprint = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	_, _, err = Lookup(ctx, db, changed)
	var public *fault.Error
	if !errors.As(err, &public) || public.Status != 409 {
		t.Fatal("erasure lost original input binding", err)
	}
	if _, found, err := Lookup(ctx, db, other); err != nil || !found {
		t.Fatal("unknown legacy task outcome erased", err)
	}
}
