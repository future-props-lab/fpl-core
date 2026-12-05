package sourceimport

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

const assetsTwo = "44444444-4444-4444-8444-444444444444"
const assetsThree = "55555555-5555-4555-8555-555555555555"
const assetsFour = "66666666-6666-4666-8666-666666666666"
const assetsForeign = "77777777-7777-4777-8777-777777777777"

func assetsHasBlocker(p AssetsPlan, code string) bool {
	for _, b := range p.Summary().Blockers {
		if b.Code == code {
			return true
		}
	}
	return false
}
func TestAssetsPlanPreservesUnpinnedHistoricalSharedAndLargeOriginals(t *testing.T) {
	r := assetsFixture(t, func(db *sql.DB) {
		for _, a := range []struct {
			id, owner, project, field string
			size                      int64
		}{{assetsOne, assetsOwner, "visual-project", "project_id", 300 << 20}, {assetsTwo, assetsOwner, "video-project", "video_editor_project_id", 10}, {assetsThree, assetsOwner, "", "", 11}, {assetsFour, assetsOwner, "galgame-project", "galgame_project_id", 12}, {assetsForeign, assetsOtherOwner, "other-project", "project_id", 13}} {
			values := map[string]any{"id": a.id, "owner_user_id": a.owner, "storage_key": "key-" + a.id, "storage_version": int64(2), "byte_size": a.size}
			if a.field != "" {
				values[a.field] = a.project
			}
			assetsFixtureInsert(t, db, "visual_assets", values)
		}
		assetsFixtureInsert(t, db, "visual_asset_folders", map[string]any{"id": "folder-root", "owner_user_id": assetsOwner})
		assetsFixtureInsert(t, db, "visual_asset_folders", map[string]any{"id": "empty-folder-child", "owner_user_id": assetsOwner, "parent_id": "folder-root"})
		assetsFixtureInsert(t, db, "asset_reference_sets", map[string]any{"id": "deleted-video-set", "owner_user_id": assetsOwner, "service_id": "video", "resource_kind": "history", "resource_id": "old-project", "deleted": int64(1)})
		assetsFixtureInsert(t, db, "asset_reference_intents", map[string]any{"id": "old-aborted-intent", "owner_user_id": assetsOwner, "service_id": "video", "reference_set_id": "deleted-video-set", "state": "unknown", "prepared_result": `{"hidden":["` + assetsOne + `"],"future":{"n":9007199254740993}}`})
		assetsFixtureInsert(t, db, "asset_reference_pins", map[string]any{"reference_set_id": "deleted-video-set", "asset_id": assetsOne, "owner_user_id": assetsOwner})
		assetsFixtureInsert(t, db, "asset_prepared_pins", map[string]any{"intent_id": "old-aborted-intent", "asset_id": assetsTwo, "owner_user_id": assetsOwner})
		assetsFixtureInsert(t, db, "asset_file_deletions", map[string]any{"id": "pending-removal", "owner_user_id": assetsOwner, "asset_id": "deleted-old-id", "status": "queued", "asset_snapshot": `{"storage_key":"historic-file","storage_version":1}`})
		assetsFixtureInsert(t, db, "asset_video_output_history", map[string]any{"id": "old-output", "owner_user_id": assetsOwner, "record": `{"hidden":{"asset_id":"` + assetsOne + `"},"unknown_state":"keep"}`})
		if _, e := db.Exec("CREATE TABLE future_unknown_history(owner_user_id TEXT,record BLOB)"); e != nil {
			t.Fatal(e)
		}
		if _, e := db.Exec("INSERT INTO future_unknown_history VALUES(?,?)", assetsOtherOwner, []byte("foreign-private-history")); e != nil {
			t.Fatal(e)
		}
	})
	files := map[string]assetsManifestEntry{}
	for _, v := range []struct {
		owner, relative string
		size            int64
	}{{assetsOwner, "applications/visual-workshop/projects/visual-project/assets/key-" + assetsOne, 300 << 20}, {assetsOwner, "applications/video-editor/projects/video-project/assets/key-" + assetsTwo, 10}, {assetsOwner, "library/assets/key-" + assetsThree, 11}, {assetsOwner, "applications/galgame-workshop/projects/galgame-project/assets/key-" + assetsFour, 12}, {assetsOtherOwner, "applications/visual-workshop/projects/other-project/assets/key-" + assetsForeign, 13}, {assetsOwner, "legacy-assets/historic-file", 20}, {assetsOwner, ".archive-staging/unfinished-original", 30}} {
		files[assetsRootRelative+"accounts/"+v.owner+"/"+v.relative] = assetsManifestEntry{v.size, strings.Repeat("a", 64), 0600}
	}
	assetsRefreshFixture(t, &r, files)
	snapshot, e := ReadAssetsSnapshot(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	plan, e := PlanAssetsImport(context.Background(), snapshot, AssetsPlanRequest{OwnerID: assetsOwner})
	if e != nil {
		t.Fatal(e)
	}
	summary := plan.Summary()
	if summary.Assets != 4 || summary.UnpinnedAssets != 3 || summary.CrossAppSharedAssets != 1 || summary.LargeAssets != 1 || summary.DeferredAssets != 1 || summary.UnassignedAssets != 1 || summary.Folders != 2 || summary.ReferenceIntents != 1 || summary.PreparedPins != 1 || summary.ManifestFiles != 6 || summary.UnclassifiedManifestFiles != 2 {
		t.Fatalf("closure summary differs: %#v", summary)
	}
	for _, code := range []string{"unknown_table_global_archive_required", "cross_application_ownership_review_required", "deferred_component_archive_required", "provider_business_closure_unverified", "original_file_bytes_unverified", "account_full_import_gate_required"} {
		if !assetsHasBlocker(plan, code) {
			t.Fatal("missing required blocker", code)
		}
	}
	for _, fact := range plan.state.facts {
		if fact.text("owner_user_id") != assetsOwner || fact.Table == "future_unknown_history" {
			t.Fatal("foreign or unknown table leaked into owner plan")
		}
	}
	var history assetsFact
	for _, f := range plan.state.facts {
		if f.Table == "asset_reference_intents" {
			history = f
		}
	}
	if history.text("state") != "unknown" || !strings.Contains(history.text("prepared_result"), "9007199254740993") {
		t.Fatal("old state or exact JSON lost")
	}
	again, e := PlanAssetsImport(context.Background(), snapshot, AssetsPlanRequest{OwnerID: assetsOwner})
	if e != nil || again.Summary().PlanSHA256 != summary.PlanSHA256 {
		t.Fatal("plan not deterministic")
	}
	raw, e := json.Marshal(plan)
	if e != nil {
		t.Fatal(e)
	}
	for _, private := range []string{assetsOwner, assetsOne, "historic-file", "foreign-private-history"} {
		if strings.Contains(string(raw), private) || strings.Contains(fmt.Sprintf("%#v", plan), private) {
			t.Fatal("public plan leaked private content")
		}
	}
}
func TestAssetsPlanBlocksCrossOwnerFoldersAndReferences(t *testing.T) {
	r := assetsFixture(t, func(db *sql.DB) {
		assetsFixtureInsert(t, db, "visual_asset_folders", map[string]any{"id": "foreign-folder", "owner_user_id": assetsOtherOwner})
		assetsFixtureInsert(t, db, "visual_assets", map[string]any{"id": assetsOne, "owner_user_id": assetsOwner, "storage_key": "../escape", "folder_id": "foreign-folder"})
		assetsFixtureInsert(t, db, "asset_reference_sets", map[string]any{"id": "foreign-set", "owner_user_id": assetsOtherOwner, "service_id": "visual"})
		assetsFixtureInsert(t, db, "asset_reference_pins", map[string]any{"reference_set_id": "foreign-set", "asset_id": assetsOne, "owner_user_id": assetsOwner})
	})
	s, e := ReadAssetsSnapshot(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	p, e := PlanAssetsImport(context.Background(), s, AssetsPlanRequest{OwnerID: assetsOwner})
	if e != nil {
		t.Fatal(e)
	}
	if !assetsHasBlocker(p, "cross_account_reference") || !assetsHasBlocker(p, "asset_path_review_required") {
		t.Fatal("cross account/path issue hidden")
	}
	if _, e := PlanAssetsImport(context.Background(), s, AssetsPlanRequest{OwnerID: "unknown"}); e == nil {
		t.Fatal("invented account")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := PlanAssetsImport(ctx, s, AssetsPlanRequest{OwnerID: assetsOwner}); e != context.Canceled {
		t.Fatal(e)
	}
}

func TestAssetsPlanKeepsSymlinkFactsAndUnknownOwnersIsolated(t *testing.T) {
	r := assetsFixture(t, func(db *sql.DB) {
		assetsFixtureInsert(t, db, "visual_asset_folders", map[string]any{"id": "cycle-a", "owner_user_id": assetsOwner, "parent_id": "cycle-b"})
		assetsFixtureInsert(t, db, "visual_asset_folders", map[string]any{"id": "cycle-b", "owner_user_id": assetsOwner, "parent_id": "cycle-a"})
		assetsFixtureInsert(t, db, "asset_reference_receipts", map[string]any{"id": "unknown-owner-fact", "owner_user_id": "unregistered", "service_id": "visual"})
	})
	raw, e := os.ReadFile(r.Manifest.Path)
	if e != nil {
		t.Fatal(e)
	}
	var manifest map[string]any
	if json.Unmarshal(raw, &manifest) != nil {
		t.Fatal("fixture manifest")
	}
	manifest["symlinks"] = map[string]string{assetsRootRelative + "accounts/" + assetsOwner + "/historic-link": "../../unknown-private-target"}
	raw, e = json.Marshal(manifest)
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile(r.Manifest.Path, raw, 0600)
	r.Manifest.Bytes = int64(len(raw))
	r.Manifest.SHA256 = credentialsSHA(raw)
	s, e := ReadAssetsSnapshot(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	p, e := PlanAssetsImport(context.Background(), s, AssetsPlanRequest{OwnerID: assetsOwner})
	if e != nil {
		t.Fatal(e)
	}
	if p.Summary().SymlinkFacts != 1 || !assetsHasBlocker(p, "folder_cycle") || !assetsHasBlocker(p, "unclassified_owner_facts") || !assetsHasBlocker(p, "manifest_symlink_requires_review") {
		t.Fatal("unresolved historical facts dropped")
	}
	for _, row := range p.state.facts {
		if row.text("owner_user_id") != assetsOwner {
			t.Fatal("unregistered owner row adopted")
		}
	}
}
