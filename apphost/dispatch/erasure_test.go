package dispatch

import (
	"context"
	"database/sql"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"strings"
	"testing"
)

func TestErasedSessionRetainsRequestTombstoneAndCannotReplaySideEffects(t *testing.T) {
	store, envelope, content, fingerprint := fixture(t)
	ctx := context.Background()
	core := &fakeCore{}
	runner := Runner{Store: store, Core: core}
	if _, err := runner.Start(ctx, "token", "owner", "attempt", fingerprint, envelope, content); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Complete(ctx, "owner", "attempt", map[string]string{"text": "Private result"}); err != nil {
		t.Fatal(err)
	}
	expected := errors.New("synthetic source rollback")
	err := sqlite.Transaction(ctx, store.db, func(tx *sql.Tx) error {
		if err := EraseSessionTx(ctx, tx, "owner", core.ApplicationID(), "session"); err != nil {
			return err
		}
		return expected
	})
	if !errors.Is(err, expected) {
		t.Fatal(err)
	}
	preserved, err := store.Get(ctx, "owner", "attempt")
	if err != nil || preserved.Status != "completed" || !strings.Contains(string(preserved.Envelope.Value), "Private result") {
		t.Fatal("erasure survived source rollback", err)
	}
	if err := sqlite.Transaction(ctx, store.db, func(tx *sql.Tx) error { return EraseSessionTx(ctx, tx, "owner", core.ApplicationID(), "session") }); err != nil {
		t.Fatal(err)
	}
	erased, err := store.Get(ctx, "owner", "attempt")
	if err != nil || erased.Status != "erased" || erased.Fingerprint != fingerprint || (len(erased.Envelope.Value) != 0 && string(erased.Envelope.Value) != "null") || erased.Envelope.Input.Name != "" {
		t.Fatal("private cached bodies not scrubbed", err)
	}
	_, err = runner.Start(ctx, "token", "owner", "attempt", fingerprint, envelope, content)
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Status != 410 || core.submits != 1 || core.puts != 1 {
		t.Fatal("erased request was recreated", err)
	}
}
