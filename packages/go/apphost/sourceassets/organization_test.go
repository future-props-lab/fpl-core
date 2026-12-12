package sourceassets

import (
	"context"
	"database/sql"
	"testing"

	coreoriginals "github.com/future-props-lab/fpl-core/maintenance/originals"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestOrganizationRowsPreserveIDsRevisionsAndRefuseConflictingExistingFacts(t *testing.T) {
	_, _, db := fixtureAssets(t)
	ctx := context.Background()
	folder := coreoriginals.OrganizationSnapshot{Table: "visual_asset_folders", Folder: &coreoriginals.FolderSnapshot{ID: "source-folder", OwnerID: "original", Name: "原始文件夹", Revision: 9007199254740993, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-02 00:00:00"}}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return insertOrganizationFact(ctx, tx, folder) }); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return insertOrganizationFact(ctx, tx, folder) }); err != nil {
		t.Fatal("identical stopped retry", err)
	}
	var name string
	var revision int64
	if err := db.QueryRow(`SELECT name,revision FROM visual_asset_folders WHERE id='source-folder'`).Scan(&name, &revision); err != nil || name != "原始文件夹" || revision != 9007199254740993 {
		t.Fatal("source folder values lost")
	}
	conflicting := folder
	changed := *folder.Folder
	changed.Name = "conflicting saved work"
	conflicting.Folder = &changed
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return insertOrganizationFact(ctx, tx, conflicting) }); err == nil {
		t.Fatal("existing folder overwritten")
	}
	if err := db.QueryRow(`SELECT name FROM visual_asset_folders WHERE id='source-folder'`).Scan(&name); err != nil || name != "原始文件夹" {
		t.Fatal("conflict damaged original")
	}
}

func TestOrganizationRequiresTheReceiptApplication(t *testing.T) {
	_, _, db := fixtureAssets(t)
	source := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
	foreign := SourceOriginalBindings{DB: db, Application: "dsh-video-editor", Service: "video"}
	input := sourceOriginalInput(1)
	// A library import may omit a historical folder.
	input.Items[0].Original.FolderID = sql.NullString{Valid: true, String: "omitted"}
	ctx := t.Context()
	if _, err := source.ImportSourceOriginals(ctx, input, sourceOriginalChecks(db)); err != nil {
		t.Fatal(err)
	}
	owner, ids := input.Items[0].Binding.Owner, []string{input.Items[0].Binding.AssetID}
	checks := SourceOrganizationChecks{
		CheckStaging: func(context.Context) error { return nil },
		VerifyScope:  func(context.Context, coreoriginals.OrganizationSnapshot) error { return nil },
	}
	if _, err := source.ImportSourceOrganization(ctx, owner, nil, ids, checks); err != nil {
		t.Fatal(err)
	}
	if err := source.VerifySourceOrganization(ctx, owner, nil, ids); err != nil {
		t.Fatal(err)
	}
	if _, err := foreign.ImportSourceOrganization(ctx, owner, nil, ids, checks); err == nil {
		t.Error("import accepted another application's original")
	}
	if err := foreign.VerifySourceOrganization(ctx, owner, nil, ids); err == nil {
		t.Error("verification accepted another application's original")
	}
}

func TestVerifyOrganizationDoesNotSubstituteOrRepeatRows(t *testing.T) {
	_, _, db := fixtureAssets(t)
	store := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
	signature := sourceOriginalInput(2)
	ctx := t.Context()
	if _, err := store.ImportSourceOriginals(ctx, signature, sourceOriginalChecks(db)); err != nil {
		t.Fatal(err)
	}
	owner := signature.Items[0].Binding.Owner
	ids := []string{signature.Items[0].Binding.AssetID, signature.Items[1].Binding.AssetID}
	folder := func(id, account string) coreoriginals.OrganizationSnapshot {
		d := coreoriginals.OrganizationSnapshot{Table: "visual_asset_folders", Folder: &coreoriginals.FolderSnapshot{ID: id, OwnerID: account, Name: id, CreatedAt: "2026-01-01", UpdatedAt: "2026-01-01"}}
		if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return insertOrganizationFact(ctx, tx, d) }); err != nil {
			t.Fatal(err)
		}
		return d
	}
	a, b, other := folder("a", owner), folder("b", owner), folder("c", "other")
	facts := []coreoriginals.OrganizationSnapshot{a, b}
	if err := store.VerifySourceOrganization(ctx, owner, facts, ids); err != nil {
		t.Fatal(err)
	}
	for name, rows := range map[string][]coreoriginals.OrganizationSnapshot{
		"repeated folder": {a, a}, "another owner": {a, other},
	} {
		if err := store.VerifySourceOrganization(ctx, owner, rows, ids); err == nil {
			t.Errorf("%s masked a missing row", name)
		}
	}
	if err := store.VerifySourceOrganization(ctx, owner, facts, []string{ids[0], ids[0]}); err == nil {
		t.Error("repeated original masked a missing asset")
	}
	// Exact SQL equality and the right owner count do not prove that the
	// parent belongs to this selection.
	a.Folder.ParentID = sql.NullString{Valid: true, String: other.Folder.ID}
	if _, err := db.ExecContext(ctx, "UPDATE visual_asset_folders SET parent_id=? WHERE id=?", other.Folder.ID, a.Folder.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifySourceOrganization(ctx, owner, facts, ids); err == nil {
		t.Error("accepted another account's parent folder")
	}
}

func TestOrganizationKeysRetainDistinctPinsWithinTheService(t *testing.T) {
	keys := organizationKeys{}
	set := coreoriginals.OrganizationSnapshot{Table: "asset_reference_sets", ReferenceSet: &coreoriginals.ReferenceSetSnapshot{ID: "set", OwnerID: "owner", ServiceID: "visual"}}
	if keys.add("owner", "video", set) || !keys.add("owner", "visual", set) {
		t.Fatal("wrong reference service")
	}
	for _, id := range []string{"a", "b"} {
		pin := coreoriginals.OrganizationSnapshot{Table: "asset_reference_pins", ReferencePin: &coreoriginals.ReferencePinSnapshot{ReferenceSetID: "set", AssetID: id, OwnerID: "owner"}}
		if !keys.add("owner", "visual", pin) || keys.add("owner", "visual", pin) {
			t.Fatal("incorrect composite key", id)
		}
	}
}

func TestOrganizationPlanResolvesSelectedEndpointsBeforeWriting(t *testing.T) {
	ref := func(id string) sql.NullString { return sql.NullString{String: id, Valid: true} }
	root := coreoriginals.FolderSnapshot{ID: "root", OwnerID: "owner", ProjectID: ref("project")}
	child := coreoriginals.FolderSnapshot{ID: "child", OwnerID: "owner", ProjectID: root.ProjectID, ParentID: ref(root.ID)}
	link := coreoriginals.VisualLinkSnapshot{ID: "link", OwnerID: "owner", ProjectID: "project", AssetID: "asset", FolderID: ref(child.ID)}
	set := coreoriginals.ReferenceSetSnapshot{ID: "set", OwnerID: "owner", ServiceID: "visual"}
	pin := coreoriginals.ReferencePinSnapshot{ReferenceSetID: set.ID, OwnerID: "owner", AssetID: "asset"}
	rows := []coreoriginals.OrganizationSnapshot{
		{Table: "asset_reference_pins", ReferencePin: &pin},
		{Table: "asset_visual_project_links", VisualLink: &link},
		{Table: "visual_asset_folders", Folder: &child},
		{Table: "asset_reference_sets", ReferenceSet: &set},
		{Table: "visual_asset_folders", Folder: &root},
	}
	plan := func() (*organizationPlan, error) { return planOrganization("owner", "visual", rows, []string{"asset"}) }
	valid, err := plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(valid.order) != len(rows) || valid.order[0] != 4 || valid.order[1] != 2 || valid.order[len(rows)-1] != 0 {
		t.Fatalf("expected parents before children and set before pin, got %v", valid.order)
	}
	for name, change := range map[string]func(){
		"missing set":             func() { pin.ReferenceSetID = "elsewhere" },
		"missing pinned original": func() { pin.AssetID = "other" },
		"missing linked original": func() { link.AssetID = "other" },
		"missing linked folder":   func() { link.FolderID = ref("other") },
		"link outside project":    func() { link.ProjectID = "other" },
		"parent outside project":  func() { root.ProjectID = ref("other") },
		"cycle":                   func() { root.ParentID = ref(child.ID) },
	} {
		t.Run(name, func(t *testing.T) {
			savedRoot, savedLink, savedPin := root, link, pin
			change()
			if _, err := plan(); err == nil {
				t.Error("invalid relation accepted")
			}
			root, link, pin = savedRoot, savedLink, savedPin
		})
	}
}
