package speechinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
)

// ReconcileUninstall only looks up the original owner receipt and continues
// exact local deletions already declared by that request. No tool is launched.
func (s *Store) ReconcileUninstall(ctx context.Context, owner OwnerCommit, scope Scope) (OwnerReceipt, error) {
	var empty OwnerReceipt
	if owner == nil {
		return empty, problem("install_owner_unavailable")
	}
	if e := check(ctx, scope); e != nil {
		return empty, e
	}
	if e := s.check(); e != nil {
		return empty, e
	}
	record, intentRaw, e := s.loadIntent()
	if e != nil || record.Request.Action != "uninstall" {
		return empty, problem("install_uninstall_pending_missing")
	}
	o, e := s.openOperation(record, intentRaw)
	if e != nil {
		return empty, e
	}
	defer o.Close()
	issued, e := read(o.dir, "owner-commit-issued.json")
	type plain Publication
	var decoded plain
	if e != nil || decode(issued, &decoded) != nil {
		return empty, problem("install_owner_commit_not_issued")
	}
	publication := Publication(decoded)
	if publication.RootID != s.marker.ID || publication.OperationID != record.OperationID || publication.Request != record.Request || publication.RequestSHA256 != record.RequestSHA256 || publication.ContractSHA256 != record.ContractSHA256 || !validSHA(publication.PreparedSHA256) || !validSHA(publication.BaseStateSHA256) || !bytes.Equal(issued, publication.privateJSON()) {
		return empty, problem("install_publication_invalid")
	}
	raw, e := readLarge(o.root, "removal-plan.json", maxInventoryBytes)
	var plan removalPlan
	if e != nil || sha(raw) != publication.PreparedSHA256 || decodeLarge(raw, &plan) != nil || validateRemovalPlan(o, plan) != nil || plan.BaseStateSHA256 != publication.BaseStateSHA256 {
		return empty, problem("install_removal_plan_invalid")
	}
	receipt, found, e := owner.Lookup(ctx, publication)
	if e != nil || !found || !receiptMatches(receipt, publication) {
		return empty, problem("install_owner_commit_unconfirmed")
	}
	if e = saveOwnerReceipt(o, receipt); e != nil {
		return receipt, e
	}
	if e = check(ctx, scope); e != nil {
		return receipt, e
	}
	progressRaw, e := readLarge(o.root, "deletion-progress.json", maxInventoryBytes)
	var progress removalProgress
	if os.IsNotExist(e) || isMissingRecord(o.root, "deletion-progress.json") {
		progress = removalProgress{1, o.record.OperationID, sha(raw), map[string]string{}}
		progressRaw, _ = json.Marshal(progress)
		if e = exclusive(o.root, "deletion-progress.json", progressRaw); e != nil {
			return receipt, problem("install_deletion_progress_unconfirmed")
		}
	} else if e != nil || decodeLarge(progressRaw, &progress) != nil || validateRemovalProgress(o, plan, raw, progress, false) != nil {
		return receipt, problem("install_deletion_progress_invalid")
	}
	removal := &Removal{operation: o, plan: plan, raw: raw, targets: map[string]*verifiedGeneration{}}
	defer removal.Close()
	state, base, e := s.loadState()
	if e != nil {
		return receipt, e
	}
	if sha(base) != plan.BaseStateSHA256 && state.History[o.record.OperationID] != sha(publication.privateJSON()) {
		return receipt, problem("install_state_conflict")
	}
	for _, target := range plan.Targets {
		if e = check(ctx, scope); e != nil {
			return receipt, e
		}
		generation, e := s.loadPartialRemovalTarget(ctx, target, progress, state, record.Request.ModelID, scope)
		if e != nil {
			return receipt, e
		}
		removal.targets[target.GenerationID] = generation
	}
	if e = removal.cleanup(ctx, publication, receipt, progress, progressRaw, scope); e != nil {
		return receipt, e
	}
	return receipt, nil
}

// readLarge deliberately gives redacted errors; missing is distinguished only
// through the same held root, never by interpreting public error text.
func isMissingRecord(root *os.Root, name string) bool {
	_, e := root.Lstat(name)
	return os.IsNotExist(e)
}
func (s *Store) loadPartialRemovalTarget(ctx context.Context, target removalTarget, progress removalProgress, state installedState, model string, scope Scope) (*verifiedGeneration, error) {
	if !validSHA(state.History[target.GenerationID]) {
		return nil, problem("install_deletion_target_unregistered")
	}
	o, e := s.historicalOperation(target.GenerationID)
	if e != nil {
		return nil, e
	}
	accepted := false
	defer func() {
		if !accepted {
			o.Close()
		}
	}()
	if o.record.Request.ModelID != model || !oneOf(o.record.Request.Action, "install", "repair") {
		return nil, problem("install_deletion_target_binding")
	}
	publication, pubRaw, _, ownerRaw, e := historicalPublication(o, state.History[target.GenerationID])
	if e != nil {
		return nil, e
	}
	if publication.PreparedSHA256 != target.PreparedSHA256 {
		return nil, problem("install_deletion_target_binding")
	}
	record, raw, e := readPreparedRecord(o, target.PreparedSHA256)
	if e != nil {
		return nil, e
	}
	if target.OriginalInventorySHA256 != record.Inventory.SHA256 {
		return nil, problem("install_deletion_target_binding")
	}
	count := 0
	for _, entry := range record.Inventory.Entries {
		if entry.Kind == "file" && strings.HasPrefix(entry.Path, "weights/") {
			count++
		}
	}
	if count != len(target.Files) {
		return nil, problem("install_deletion_incomplete")
	}
	all := map[string]bool{}
	for _, file := range target.Files {
		all[file.Path] = true
	}
	complete, e := remainingInventory(record.Inventory, target.Files, all)
	if e != nil || complete.SHA256 != target.RemainingInventorySHA256 {
		return nil, problem("install_deletion_target_binding")
	}
	removed := map[string]bool{}
	for _, file := range target.Files {
		phase := progress.States[removalKey(target.GenerationID, file.Path)]
		info, e := o.root.Lstat(file.Path)
		if os.IsNotExist(e) {
			if phase != "issued" && phase != "deleted" {
				return nil, problem("install_deletion_unissued_missing")
			}
			removed[file.Path] = true
			continue
		}
		if e != nil || phase == "deleted" {
			return nil, problem("install_deletion_original_changed")
		}
		identity, e := removalIdentityOf(info)
		if e != nil || (phase != "issued" && identity != target.Identities[file.Path]) || (phase == "issued" && !sameRemovalOriginal(identity, target.Identities[file.Path])) {
			return nil, problem("install_deletion_original_changed")
		}
	}
	expected, e := remainingInventory(record.Inventory, target.Files, removed)
	if e != nil {
		return nil, e
	}
	actual, e := inventoryTree(ctx, o.root, o.absolute(), generationPaths(record), o.inventoryLimit(), scope)
	if e != nil {
		return nil, e
	}
	a, _ := json.Marshal(expected)
	b, _ := json.Marshal(actual.inventory)
	if !bytes.Equal(a, b) {
		return nil, problem("install_deletion_remaining_integrity")
	}
	prepared := &Prepared{o, record, raw, actual}
	g := &verifiedGeneration{o, prepared, publication, pubRaw, ownerRaw, nil}
	if e = g.check(ctx, scope); e != nil {
		return nil, e
	}
	accepted = true
	return g, nil
}
