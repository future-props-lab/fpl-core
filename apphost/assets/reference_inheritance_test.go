package assets

import (
	"context"
	"testing"
)

func TestCommittedReferenceInheritanceIsExactOwnedServiceFact(t *testing.T) {
	_, db, _ := assetFixture(t)
	ctx := context.Background()
	add := func(id, owner, service, kind, resource string, revision int64, deleted bool) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,deleted,updated_at) VALUES(?,?,?,?,?,?,0,?,'2026-01-01')`, id, owner, service, kind, resource, revision, deleted); err != nil {
			t.Fatal(err)
		}
	}
	pin := func(set, owner, asset string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO asset_reference_pins(reference_set_id,owner_user_id,asset_id) VALUES(?,?,?)`, set, owner, asset); err != nil {
			t.Fatal(err)
		}
	}
	add("target", "owner", "visual", "canvas", "project", 0, false)
	add("committed", "owner", "visual", "generation-input", "plan", 0, false)
	pin("committed", "owner", "audio")
	add("service-other", "owner", "other-service", "generation-input", "foreign-service", 0, false)
	pin("service-other", "owner", "audio")
	add("owner-other", "other-owner", "visual", "generation-input", "foreign-owner", 0, false)
	pin("owner-other", "other-owner", "foreign")
	add("not-committed", "owner", "visual", "generation-input", "pending", -1, false)
	pin("not-committed", "owner", "audio")
	add("deleted", "owner", "visual", "generation-input", "deleted", 1, true)
	pin("deleted", "owner", "audio")
	add("wrong-kind", "owner", "visual", "canvas", "other-kind", 0, false)
	pin("wrong-kind", "owner", "audio")
	f := referenceFacts{query: db, owner: "owner", set: "target", expected: 0}
	for _, tc := range []struct {
		resource, asset string
		want            bool
	}{{"plan", "audio", true}, {"plan", "audio-next", false}, {"foreign-service", "audio", false}, {"foreign-owner", "foreign", false}, {"pending", "audio", false}, {"deleted", "audio", false}, {"other-kind", "audio", false}, {"absent", "audio", false}} {
		t.Run(tc.resource+"/"+tc.asset, func(t *testing.T) {
			got, err := f.InheritedFrom(ctx, "generation-input", tc.resource, tc.asset)
			if err != nil || got != tc.want {
				t.Fatal(got, err)
			}
		})
	}
	if inherited, err := f.InheritedFile(ctx, "audio"); err != nil || inherited {
		t.Fatal("old current-set inheritance broadened", err)
	}
	if _, ok := any(selectedOriginalFacts{}).(CommittedReferenceFacts); ok {
		t.Fatal("fresh original reader gained historical authority")
	}
	f.owner = "other-owner"
	if got, err := f.InheritedFrom(ctx, "generation-input", "plan", "audio"); err != nil || got {
		t.Fatal("target owner bypass")
	}
	f.owner = "owner"
	db.Close()
	if _, err := f.InheritedFrom(ctx, "generation-input", "plan", "audio"); err == nil {
		t.Fatal("failed fact query became absent")
	}
}
