package assets

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestProjectFileProjectionScopeAndTransaction(t *testing.T) {
	_, db, _ := providerFileFixture(t)
	ctx := context.Background()
	for _, tc := range []struct {
		owner, project string
		scope          ProjectScope
	}{
		{"foreign", "project", VideoProject}, {"owner", "other", VideoProject}, {"owner", "project", VisualProject},
	} {
		if _, err := ReadProjectFileGuard(ctx, db, tc.owner, tc.project, tc.scope); err != sql.ErrNoRows {
			t.Fatalf("cross-scope projection: %v", err)
		}
	}
	if _, err := ReadProjectFileGuard(ctx, db, "owner", "project", GalgameProject); err == nil {
		t.Fatal("story uses a different deletion policy")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE asset_reference_sets SET resource_revision=27,revision=41 WHERE service_id='video'`)
	exec(`INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,deleted,updated_at)
 VALUES ('visual-set','owner','visual','canvas','project',9,22,1,CURRENT_TIMESTAMP)`)
	visual, err := ReadProjectFileGuard(ctx, tx, "owner", "project", VisualProject)
	if err != nil || visual != (ProjectFileGuard{Deleted: true}) {
		t.Fatal(visual, err)
	}
	facts := fileMutationFacts{tx: tx, owner: "owner", service: "video"}
	check := func(want ProjectFileGuard, narrow int64) {
		t.Helper()
		guard, err := ReadProjectFileGuard(ctx, tx, "owner", "project", VideoProject)
		if err != nil || guard != want {
			t.Fatal("publication", guard, err)
		}
		p, err := facts.Projection(ctx, "project", "project")
		if err != nil || p != (FileProjection{ResourceRevision: 27, Deleted: want.Deleted, PendingExisting: narrow}) {
			t.Fatal("mutation", p, err)
		}
	}
	insert := func(id, owner, service, state string, expected int64) {
		t.Helper()
		exec(`INSERT INTO asset_reference_intents(id,owner_user_id,service_id,request_id,reference_set_id,
 expected_resource_revision,payload_sha256,state,prepared_result,created_at,updated_at)
 SELECT ?,?,?,?,id,?,'hash',?,'{}',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM asset_reference_sets
 WHERE service_id='video' AND owner_user_id='owner' AND resource_id='project'`, id, owner, service, id, expected, state)
	}
	insert("create", "owner", "video", "prepared", -1)
	insert("foreign", "other", "video", "prepared", 0)
	insert("settled", "owner", "video", "committed", 0)
	check(ProjectFileGuard{}, 0)
	insert("legacy", "owner", "legacy", "prepared", 0)
	check(ProjectFileGuard{Pending: true}, 0)
	insert("first", "owner", "video", "prepared", 0)
	insert("second", "owner", "video", "prepared", 27)
	check(ProjectFileGuard{Pending: true}, 2)
	exec(`UPDATE asset_reference_sets SET deleted=1 WHERE service_id='video'`)
	check(ProjectFileGuard{Deleted: true}, 2)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	p, err := ReadProjectFileGuard(ctx, db, "owner", "project", VideoProject)
	if err != nil || p != (ProjectFileGuard{}) {
		t.Fatal("rollback", p, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := ReadProjectFileGuard(cancelled, db, "owner", "project", VideoProject); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
