package operations

import (
	"context"
	"errors"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestProjectCreationReplayChecksTheStoredProjectBeforeReturningIt(t *testing.T) {
	type project struct {
		ID string `json:"id"`
	}
	db, scope := fixture(t)
	ctx := t.Context()
	denied := errors.New("access revoked")
	var deleted, checked bool
	var access, pending error
	read := ProjectCreationReplay(ctx, scope,
		func(context.Context) error {
			if !checked {
				t.Fatal("access checked before the provider's deletion lookup")
			}
			checked = false
			return access
		},
		func(_ context.Context, q Query, owner, id string) (bool, error) {
			if q != db || owner != scope.Owner || id != scope.Resource {
				t.Fatal("wrong receipt scope")
			}
			checked = true
			return deleted, nil
		}, func(Query) error { return pending }, func(p project) string { return p.ID })
	if _, found, err := read(db); found || err != nil || checked {
		t.Fatal("missing receipt treated as completed", err)
	}
	// The historical row contains the raw project, without a session marker.
	if _, err := db.Exec(`INSERT INTO project_operation_receipts VALUES(?,?,?,?,?,?,'2026-01-01')`, scope.Owner, scope.Kind, scope.Resource, scope.Request, scope.Fingerprint, `{"id":"project"}`); err != nil {
		t.Fatal(err)
	}
	if p, found, err := read(db); !found || err != nil || p.ID != scope.Resource {
		t.Fatal("historical project", p, found, err)
	}
	pending = errors.New("not delivered")
	if p, found, err := read(db); !found || p.ID != "" || !errors.Is(err, pending) {
		t.Fatal("pending receipt acknowledged or treated as a miss", found, err)
	}
	pending = nil
	deleted = true
	var problem *fault.Error
	if p, found, err := read(db); !found || p.ID != "" || !errors.As(err, &problem) || problem.Status != 410 || problem.Code != "project_deleted" {
		t.Fatal("removal became a create miss", found, err)
	}
	access = denied
	if p, found, err := read(db); found || p.ID != "" || !errors.Is(err, denied) {
		t.Fatal("revocation exposed deletion state", found, err)
	}
	deleted, access = false, nil
	if _, err := db.Exec(`UPDATE project_operation_receipts SET result='{"id":"other"}'`); err != nil {
		t.Fatal(err)
	}
	if p, found, err := read(db); !found || p.ID != "" || err == nil {
		t.Fatal("accepted a different project", found, err)
	}
}
