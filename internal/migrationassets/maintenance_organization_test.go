package migrationassets

import (
	"database/sql"
	"encoding/json"
	"testing"
)

func TestOrganizationEvidencePreservesTypedFolderLinkAndReferenceFacts(t *testing.T) {
	source := sourceFixture(t, false, func(db *sql.DB) {
		insert(t, db, "visual_asset_folders", map[string]any{"id": "source-folder", "owner_user_id": ownerA, "project_id": "visual-owned", "name": "原文件夹", "revision": int64(9007199254740993)})
		insert(t, db, "asset_visual_project_links", map[string]any{"id": "source-link", "owner_user_id": ownerA, "project_id": "visual-owned", "asset_id": assetA2, "folder_id": "source-folder", "display_name": "原素材名", "revision": int64(7)})
		insert(t, db, "asset_reference_pins", map[string]any{"reference_set_id": "historic-set", "asset_id": assetA, "owner_user_id": ownerA})
	})
	dst := targets(t)
	if _, err := dst.service.Run(background, source.plan, source.request, 1<<30); err != nil {
		t.Fatal(err)
	}
	reader, err := NewMetadataReader(dst.custody)
	if err != nil {
		t.Fatal(err)
	}
	p := source.plan.Summary().Source
	store := &Store{store: dst.custody, reader: reader, config: Config{Source: Source{p.Revision, p.ManifestSHA256, p.IdentitySHA256, p.AssetsSHA256}, MaximumBytes: 1 << 30}}
	var retained OrganizationEvidence
	seen := map[string]int{}
	err = store.WithInventory(background, source.request, ownerA, func(i Inventory) error {
		return i.VisitOrganization(background, func(e OrganizationEvidence) error {
			retained = e
			d := e.Snapshot()
			seen[d.Table]++
			if e.Check(background) != nil || d.PlanSHA256 != source.plan.Summary().PlanSHA256 || len(d.SourceRow) == 0 {
				t.Fatal("organization source proof")
			}
			if d.Folder != nil && (d.Folder.Name != "原文件夹" || d.Folder.Revision != 9007199254740993 || d.Folder.ProjectID.String != "visual-owned") {
				t.Fatal("folder value changed")
			}
			if d.VisualLink != nil && (d.VisualLink.AssetID != assetA2 || d.VisualLink.FolderID.String != "source-folder" || d.VisualLink.Revision != 7) {
				t.Fatal("link scope lost")
			}
			if d.ReferencePin != nil && d.ReferencePin.ReferenceSetID != "historic-set" {
				t.Fatal("pin identity changed")
			}
			if _, err := json.Marshal(e); err == nil {
				t.Fatal("organization evidence serialized")
			}
			d.SourceRow[0] ^= 1
			if d.Folder != nil {
				d.Folder.Name = "borrower changed copy"
			}
			return e.Check(background)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"visual_asset_folders", "asset_visual_project_links", "asset_reference_sets", "asset_reference_pins"} {
		if seen[table] != 1 {
			t.Fatal("missing known organization fact", table, seen[table])
		}
	}
	if retained.Check(background) == nil {
		t.Fatal("organization evidence escaped source inventory")
	}
}
