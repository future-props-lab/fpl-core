package sourceimport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
)

type AssetsPlanRequest struct{ OwnerID string }
type AssetsPlanBlocker struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}
type AssetsPlanSummary struct {
	Valid                     bool                    `json:"valid"`
	State                     string                  `json:"state"`
	Source                    AssetsSourceFingerprint `json:"source"`
	OwnerSHA256               string                  `json:"owner_sha256"`
	PlanSHA256                string                  `json:"plan_sha256"`
	Rows                      int                     `json:"rows"`
	Assets                    int                     `json:"assets"`
	Folders                   int                     `json:"folders"`
	ReferenceSets             int                     `json:"reference_sets"`
	ReferenceIntents          int                     `json:"reference_intents"`
	CurrentPins               int                     `json:"current_pins"`
	PreparedPins              int                     `json:"prepared_pins"`
	UnpinnedAssets            int                     `json:"unpinned_assets"`
	CrossAppSharedAssets      int                     `json:"cross_app_shared_assets"`
	DeferredAssets            int                     `json:"deferred_assets"`
	UnassignedAssets          int                     `json:"unassigned_assets"`
	LargeAssets               int                     `json:"large_assets"`
	ManifestFiles             int                     `json:"manifest_files"`
	UnclassifiedManifestFiles int                     `json:"unclassified_manifest_files"`
	SymlinkFacts              int                     `json:"symlink_facts"`
	Blockers                  []AssetsPlanBlocker     `json:"blockers"`
}

type assetsCandidate struct {
	AssetID   string
	Services  []string
	Placement string
	File      string
}
type assetsPlannedFile struct {
	Path     string
	Evidence assetsManifestEntry
	AssetIDs []string
	Class    string
}
type assetsPlannedLink struct{ Path, Target string }
type assetsPlanState struct {
	snapshot   *assetsSnapshotState
	owner      string
	source     AssetsSourceFingerprint
	facts      []assetsFact
	candidates []assetsCandidate
	files      []assetsPlannedFile
	links      []assetsPlannedLink
	summary    AssetsPlanSummary
}

// AssetsPlan is an immutable, private proposal. It creates no new asset owner,
// mapping, task, queue entry, publication status or target database record.
type AssetsPlan struct{ state *assetsPlanState }

func (AssetsPlan) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private planned Assets import closure")
}
func (AssetsPlan) String() string                 { return "private planned Assets import closure" }
func (AssetsPlan) GoString() string               { return "private planned Assets import closure" }
func (p AssetsPlan) MarshalJSON() ([]byte, error) { return json.Marshal(p.Summary()) }
func (p AssetsPlan) Summary() AssetsPlanSummary {
	if p.state == nil {
		return AssetsPlanSummary{}
	}
	d := p.state.snapshot.disk
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.verify() != nil {
		return AssetsPlanSummary{State: "invalid", Blockers: []AssetsPlanBlocker{{Code: "source_snapshot_unavailable", Count: 1}}}
	}
	out := p.state.summary
	out.Blockers = slices.Clone(out.Blockers)
	return out
}
func assetsServices(table string) string {
	for _, s := range []string{"visual", "video", "presentation", "thought", "galgame", "motion"} {
		if strings.HasPrefix(table, "asset_"+s+"_") {
			return s
		}
	}
	return ""
}
func assetsKnownService(s string) bool {
	return slices.Contains([]string{"visual", "video", "presentation", "thought", "galgame", "annotation", "motion"}, s)
}
func assetsDeferred(s string) bool {
	return slices.Contains([]string{"galgame", "annotation", "motion"}, s)
}

// PlanAssetsImport starts with every account-owned source fact, including
// unpinned assets and every historical state. References only add conservative
// candidate edges; they never assign a second writable owner or replay work.
func PlanAssetsImport(ctx context.Context, snapshot AssetsSnapshot, request AssetsPlanRequest) (AssetsPlan, error) {
	if ctx.Err() != nil {
		return AssetsPlan{}, ctx.Err()
	}
	s := snapshot.state
	if s == nil || s.disk == nil {
		return AssetsPlan{}, assetsInvalid()
	}
	s.disk.mu.RLock()
	defer s.disk.mu.RUnlock()
	if s.disk.verify() != nil || !s.accounts[request.OwnerID] {
		return AssetsPlan{}, assetsInvalid()
	}
	// Bound all retained closure selections before allocating them. Opaque
	// values are scanned separately and are never added to these indexes.
	if s.indexBytes+s.rows*384+len(s.files)*512 > assetsMaxTotalCellBytes {
		return AssetsPlan{}, assetsInvalid()
	}
	owner := request.OwnerID
	state := &assetsPlanState{snapshot: s, owner: owner, source: s.source, facts: []assetsFact{}, candidates: []assetsCandidate{}, files: []assetsPlannedFile{}}
	summary := AssetsPlanSummary{Valid: true, State: "planned", Source: s.source, OwnerSHA256: credentialsSHA([]byte(owner)), Blockers: []AssetsPlanBlocker{}}
	blockers := map[string]int{"provider_business_closure_unverified": 1, "original_file_bytes_unverified": 1, "account_full_import_gate_required": 1}
	if s.unknownTables > 0 {
		blockers["unknown_table_global_archive_required"] = s.unknownTables
	}
	if s.unknownOwnerRows > 0 {
		blockers["unclassified_owner_facts"] = s.unknownOwnerRows
	}
	allAssets, sets, intents, folders, dedupe := map[string]assetsFact{}, map[string]assetsFact{}, map[string]assetsFact{}, map[string]assetsFact{}, map[string]assetsFact{}
	for table, index := range map[string]map[string]assetsFact{"visual_assets": allAssets, "asset_reference_sets": sets, "asset_reference_intents": intents, "visual_asset_folders": folders, "asset_dedupe_operations": dedupe} {
		for _, r := range s.tables[table].Rows {
			index[r.text("id")] = r
		}
	}
	services := map[string]map[string]bool{}
	pinned := map[string]bool{}
	addAsset := func(id, service string) {
		if id == "" {
			return
		}
		a, ok := allAssets[id]
		if !ok {
			return
		}
		if a.text("owner_user_id") != owner {
			blockers["cross_account_reference"]++
			return
		}
		if service == "" {
			return
		}
		if !assetsKnownService(service) {
			blockers["unknown_reference_service"]++
			return
		}
		if services[id] == nil {
			services[id] = map[string]bool{}
		}
		services[id][service] = true
	}
	linked := func(index map[string]assetsFact, id string) (assetsFact, bool) {
		row, ok := index[id]
		if !ok {
			blockers["unresolved_reference"]++
			return row, false
		}
		if row.text("owner_user_id") != owner {
			blockers["cross_account_reference"]++
			return row, false
		}
		return row, true
	}
	names := []string{}
	for table, v := range s.tables {
		if v.Known && table != "_fpl_service_schema" {
			names = append(names, table)
		}
	}
	slices.Sort(names)
	for _, table := range names {
		refs := map[string]assetsFact{}
		for _, r := range s.tables[table].Rows {
			refs[r.SHA256] = r
		}
		err := s.eachFact(ctx, table, func(r assetsFact) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if r.text("owner_user_id") != owner {
				return nil
			}
			state.facts = append(state.facts, refs[r.SHA256])
			service := r.text("service_id")
			if service == "" {
				service = assetsServices(table)
			}
			switch table {
			case "asset_reference_sets":
				summary.ReferenceSets++
				if !assetsKnownService(service) {
					blockers["unknown_reference_service"]++
				}
			case "asset_reference_intents":
				summary.ReferenceIntents++
				if parent, ok := linked(sets, r.text("reference_set_id")); ok && parent.text("service_id") != service {
					blockers["reference_service_conflict"]++
				}
			case "asset_reference_pins":
				summary.CurrentPins++
				if parent, ok := linked(sets, r.text("reference_set_id")); ok {
					service = parent.text("service_id")
				}
				pinned[r.text("asset_id")] = true
			case "asset_prepared_pins":
				summary.PreparedPins++
				if parent, ok := linked(intents, r.text("intent_id")); ok {
					service = parent.text("service_id")
				}
			case "visual_asset_folders":
				summary.Folders++
			case "asset_dedupe_canonical_pins":
				linked(dedupe, r.text("operation_id"))
			case "asset_visual_upload_stages":
				if parent, ok := linked(intents, r.text("intent_id")); ok && parent.text("service_id") != "visual" {
					blockers["reference_service_conflict"]++
				}
			}
			if assetsDeferred(service) {
				blockers["deferred_history_archive_required"]++
			}
			addAsset(r.text("asset_id"), service)
			// Retain all folder ancestry, including empty folders and old links. Cycles
			// or cross-account parents cannot silently become a new personal hierarchy.
			if folder := r.text("folder_id"); folder != "" {
				assetsCheckFolders(owner, folder, folders, blockers)
			}
			if table == "visual_asset_folders" {
				assetsCheckFolders(owner, r.text("id"), folders, blockers)
			}
			for _, column := range assetsJSONColumns[table] {
				raw, ok := r.Cells[column].text()
				if r.Cells[column].Type == "null" {
					continue
				}
				if !ok || (!strings.HasPrefix(strings.TrimSpace(raw), "{") && !strings.HasPrefix(strings.TrimSpace(raw), "[")) {
					blockers["opaque_history_json_review_required"]++
					continue
				}
				if assetsVisitJSON(raw, nil) != nil {
					blockers["opaque_history_json_review_required"]++
					continue
				}
				if err := assetsVisitJSON(raw, func(key, v string) {
					if key == "owner_user_id" && v != "" && v != owner {
						blockers["cross_account_history_owner"]++
					}
					if _, ok := allAssets[v]; ok {
						addAsset(v, service)
					}
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return AssetsPlan{}, err
		}
	}
	slices.SortFunc(state.facts, func(a, b assetsFact) int {
		if a.Table != b.Table {
			return strings.Compare(a.Table, b.Table)
		}
		return strings.Compare(a.SHA256, b.SHA256)
	})
	summary.Rows = len(state.facts)
	paths := map[string]assetsPlannedFile{}
	prefix := assetsRootRelative + "accounts/" + owner + "/"
	for p, e := range s.files {
		if strings.HasPrefix(p, prefix) {
			paths[p] = assetsPlannedFile{Path: p, Evidence: e, Class: "unclassified-history"}
			if assetsPathLinked(p, s.symlinks) {
				blockers["manifest_symlink_requires_review"]++
			}
		}
	}
	for p, target := range s.symlinks {
		if strings.HasPrefix(p, prefix) {
			state.links = append(state.links, assetsPlannedLink{p, target})
			blockers["manifest_symlink_requires_review"]++
		}
	}
	slices.SortFunc(state.links, func(a, b assetsPlannedLink) int { return strings.Compare(a.Path, b.Path) })
	summary.SymlinkFacts = len(state.links)
	for _, a := range s.tables["visual_assets"].Rows {
		if a.text("owner_user_id") != owner {
			continue
		}
		summary.Assets++
		id := a.text("id")
		if !pinned[id] {
			summary.UnpinnedAssets++
		}
		size, ok := a.Cells["byte_size"].integer()
		if !ok || size < 0 {
			blockers["asset_metadata_invalid"]++
		}
		if size > 256<<20 {
			summary.LargeAssets++
		}
		candidate := assetsCandidate{AssetID: id, Services: []string{}, Placement: "unassigned"}
		projects := 0
		for field, service := range map[string]string{"project_id": "visual", "galgame_project_id": "galgame", "video_editor_project_id": "video", "motion_compositor_project_id": "motion"} {
			if a.Cells[field].Type != "null" {
				projects++
				if !assetsSegment(a.text(field)) {
					blockers["asset_metadata_invalid"]++
				}
				addAsset(id, service)
			}
		}
		if projects > 1 {
			blockers["project_ownership_conflict"]++
		}
		for service := range services[id] {
			candidate.Services = append(candidate.Services, service)
		}
		slices.Sort(candidate.Services)
		switch {
		case len(candidate.Services) > 1:
			candidate.Placement = "shared-review"
			summary.CrossAppSharedAssets++
			blockers["cross_application_ownership_review_required"]++
		case len(candidate.Services) == 1:
			if assetsDeferred(candidate.Services[0]) {
				candidate.Placement = "deferred-readonly-archive"
				summary.DeferredAssets++
				blockers["deferred_component_archive_required"]++
			} else {
				candidate.Placement = "provider-candidate"
			}
		default:
			summary.UnassignedAssets++
			blockers["unassigned_asset_ownership_review_required"]++
		}
		if projects == 0 {
			blockers["public_library_policy_required"]++
		}
		file, e := assetsOriginalRelative(a)
		if e != nil {
			blockers["asset_path_review_required"]++
		} else {
			candidate.File = file
			entry, exists := s.files[file]
			if !exists || entry.Bytes != size || assetsPathLinked(file, s.symlinks) {
				blockers["original_manifest_evidence_missing"]++
			} else {
				v := paths[file]
				v.Class = "asset-original-candidate"
				v.AssetIDs = append(v.AssetIDs, id)
				paths[file] = v
			}
		}
		state.candidates = append(state.candidates, candidate)
	}
	slices.SortFunc(state.candidates, func(a, b assetsCandidate) int { return strings.Compare(a.AssetID, b.AssetID) })
	for _, v := range paths {
		if v.Class == "unclassified-history" {
			summary.UnclassifiedManifestFiles++
		}
		slices.Sort(v.AssetIDs)
		state.files = append(state.files, v)
	}
	slices.SortFunc(state.files, func(a, b assetsPlannedFile) int { return strings.Compare(a.Path, b.Path) })
	summary.ManifestFiles = len(state.files)
	if summary.UnclassifiedManifestFiles > 0 {
		blockers["unclassified_originals_archive_required"] = summary.UnclassifiedManifestFiles
	}
	for p := range s.files {
		if strings.HasPrefix(p, assetsRootRelative+"accounts/") {
			parts := strings.Split(strings.TrimPrefix(p, assetsRootRelative+"accounts/"), "/")
			if len(parts) < 2 || !s.accounts[parts[0]] {
				blockers["global_unknown_owner_files"]++
			}
		}
		if strings.HasPrefix(p, assetsRootRelative) && p != assetsDBRelative && !strings.HasPrefix(p, assetsRootRelative+"accounts/") {
			blockers["global_asset_sidecars_unclassified"]++
		}
	}
	codes := []string{}
	for c := range blockers {
		codes = append(codes, c)
	}
	slices.Sort(codes)
	for _, c := range codes {
		summary.Blockers = append(summary.Blockers, AssetsPlanBlocker{c, blockers[c]})
	}
	// Hash records incrementally rather than constructing a second whole-plan
	// JSON buffer containing all preserved history cells.
	digest := sha256.New()
	write := func(kind string, value any) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		raw, e := json.Marshal(value)
		if e != nil {
			return assetsInvalid()
		}
		digest.Write([]byte(kind + "\n"))
		digest.Write(raw)
		digest.Write([]byte("\n"))
		return nil
	}
	if e := write("assets-plan-v2", struct {
		Source   AssetsSourceFingerprint
		Owner    string
		Blockers []AssetsPlanBlocker
	}{s.source, owner, summary.Blockers}); e != nil {
		return AssetsPlan{}, e
	}
	for _, v := range state.facts {
		if e := write("fact", v); e != nil {
			return AssetsPlan{}, e
		}
	}
	for _, v := range state.candidates {
		if e := write("candidate", v); e != nil {
			return AssetsPlan{}, e
		}
	}
	for _, v := range state.files {
		if e := write("file", v); e != nil {
			return AssetsPlan{}, e
		}
	}
	for _, v := range state.links {
		if e := write("symlink", v); e != nil {
			return AssetsPlan{}, e
		}
	}
	summary.PlanSHA256 = hex.EncodeToString(digest.Sum(nil))
	state.summary = summary
	if ctx.Err() != nil {
		return AssetsPlan{}, ctx.Err()
	}
	if s.disk.verify() != nil {
		return AssetsPlan{}, assetsInvalid()
	}
	return AssetsPlan{state: state}, nil
}
func assetsCheckFolders(owner, id string, folders map[string]assetsFact, blockers map[string]int) {
	seen := map[string]bool{}
	for id != "" {
		if len(seen) >= 256 {
			blockers["folder_ancestry_review_required"]++
			return
		}
		if seen[id] {
			blockers["folder_cycle"]++
			return
		}
		seen[id] = true
		row, ok := folders[id]
		if !ok {
			blockers["unresolved_folder_parent"]++
			return
		}
		if row.text("owner_user_id") != owner {
			blockers["cross_account_reference"]++
			return
		}
		id = row.text("parent_id")
	}
}
func assetsOriginalRelative(a assetsFact) (string, error) {
	owner, key := a.text("owner_user_id"), a.text("storage_key")
	if !assetsSegment(owner) || !assetsSegment(key) {
		return "", assetsInvalid()
	}
	version, ok := a.Cells["storage_version"].integer()
	if !ok {
		return "", assetsInvalid()
	}
	base := assetsRootRelative + "accounts/" + owner
	if version < 2 {
		return path.Join(base, "legacy-assets", key), nil
	}
	fields := []struct{ column, app string }{{"project_id", "visual-workshop"}, {"galgame_project_id", "galgame-workshop"}, {"video_editor_project_id", "video-editor"}, {"motion_compositor_project_id", "motion-compositor"}}
	count := 0
	for _, f := range fields {
		if a.Cells[f.column].Type == "null" {
			continue
		}
		id := a.text(f.column)
		if !assetsSegment(id) {
			return "", assetsInvalid()
		}
		count++
		base = path.Join(base, "applications", f.app, "projects", id, "assets")
	}
	if count > 1 {
		return "", assetsInvalid()
	}
	if count == 0 {
		base = path.Join(base, "library", "assets")
	}
	return path.Join(base, key), nil
}
