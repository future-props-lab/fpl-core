package speechinstall

import (
	"bytes"
	"context"
	"strings"
	"sync"
)

type deletionProof struct {
	operation *Operation
	target    removalTarget
	files     []pinnedInput
	once      sync.Once
}

func (d *deletionProof) Close() error {
	if d == nil {
		return nil
	}
	d.once.Do(func() {
		for _, f := range d.files {
			f.file.Close()
		}
		d.operation.Close()
	})
	return nil
}
func (d *deletionProof) check(ctx context.Context, scope Scope) error {
	if d == nil {
		return problem("install_deletion_proof_missing")
	}
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := checkHistoricalRoot(d.operation); e != nil {
		return e
	}
	if e := d.operation.checkGenerationNames(); e != nil {
		return e
	}
	for _, f := range d.files {
		named, e := d.operation.root.Lstat(f.relative)
		held, he := f.file.Stat()
		if e != nil || he != nil || !sameVersion(f.info, named) || !sameVersion(f.info, held) {
			return problem("install_deletion_proof_changed")
		}
	}
	return nil
}
func validateRemovalPlan(o *Operation, p removalPlan) error {
	if o.record.Request.Action != "uninstall" || p.Version != 1 || p.RootID != o.store.marker.ID || p.OperationID != o.record.OperationID || p.RequestSHA256 != o.record.RequestSHA256 || p.ContractSHA256 != o.record.ContractSHA256 || !validSHA(p.BaseStateSHA256) || len(p.Targets) == 0 || len(p.Targets) > maxGenerations {
		return problem("install_removal_plan_invalid")
	}
	seen := map[string]bool{}
	count := 0
	var total int64
	for _, target := range p.Targets {
		if !validID(target.GenerationID) || seen[target.GenerationID] || !validSHA(target.PreparedSHA256) || !validSHA(target.OriginalInventorySHA256) || !validSHA(target.RemainingInventorySHA256) || len(target.Files) == 0 || len(target.Identities) != len(target.Files) {
			return problem("install_removal_plan_invalid")
		}
		seen[target.GenerationID] = true
		names := map[string]bool{}
		for _, file := range target.Files {
			if file.Kind != "file" || !privateRelative(file.Path) || !strings.HasPrefix(file.Path, "weights/") || names[file.Path] || !validSHA(file.SHA256) || file.Bytes < 0 || file.Bytes > maxRemovalLogicalBytes-total {
				return problem("install_removal_plan_invalid")
			}
			identity, ok := target.Identities[file.Path]
			if !ok || identity.Inode == 0 || identity.Size != file.Bytes || identity.Mode != file.Mode {
				return problem("install_deletion_identity_invalid")
			}
			names[file.Path] = true
			count++
			total += file.Bytes
			if count > maxInstalledEntries {
				return problem("install_deletion_capacity")
			}
		}
	}
	if p.Files != count || p.LogicalBytes != total {
		return problem("install_removal_plan_invalid")
	}
	return nil
}
func validateRemovalProgress(o *Operation, p removalPlan, rawPlan []byte, r removalProgress, complete bool) error {
	if r.Version != 1 || r.OperationID != o.record.OperationID || r.PlanSHA256 != sha(rawPlan) || r.States == nil {
		return problem("install_deletion_progress_invalid")
	}
	known := map[string]bool{}
	for _, target := range p.Targets {
		for _, f := range target.Files {
			known[removalKey(target.GenerationID, f.Path)] = true
		}
	}
	for key, state := range r.States {
		if !known[key] || !oneOf(state, "issued", "deleted") {
			return problem("install_deletion_progress_invalid")
		}
	}
	if complete {
		if len(r.States) != len(known) {
			return problem("install_deletion_incomplete")
		}
		for _, state := range r.States {
			if state != "deleted" {
				return problem("install_deletion_incomplete")
			}
		}
	}
	return nil
}

// Completed deletion is found only through the sole registered publication
// history. A detached marker/tombstone cannot exempt missing originals.
func (s *Store) findCompletedDeletion(ctx context.Context, generationID string, scope Scope) (*deletionProof, error) {
	state, _, e := s.loadState()
	if e != nil {
		return nil, e
	}
	var result *deletionProof
	accepted := false
	defer func() {
		if !accepted && result != nil {
			result.Close()
		}
	}()
	var aggregate int
	for id, digest := range state.History {
		if e = check(ctx, scope); e != nil {
			return nil, e
		}
		o, e := s.historicalOperation(id)
		if e != nil {
			return nil, e
		}
		if o.record.Request.Action != "uninstall" {
			o.Close()
			continue
		}
		publication, pubRaw, _, ownerRaw, e := historicalPublication(o, digest)
		if e != nil {
			o.Close()
			return nil, e
		}
		raw, e := readLarge(o.root, "removal-plan.json", maxInventoryBytes)
		aggregate += len(raw)
		var plan removalPlan
		if e != nil || aggregate > maxInventoryBytes || sha(raw) != publication.PreparedSHA256 || decodeLarge(raw, &plan) != nil || validateRemovalPlan(o, plan) != nil || plan.BaseStateSHA256 != publication.BaseStateSHA256 {
			o.Close()
			return nil, problem("install_removal_plan_invalid")
		}
		var target *removalTarget
		for _, candidate := range plan.Targets {
			if candidate.GenerationID == generationID {
				copy := candidate
				target = &copy
				break
			}
		}
		if target == nil {
			o.Close()
			continue
		}
		if result != nil {
			o.Close()
			return nil, problem("install_deletion_duplicate")
		}
		progressRaw, e := readLarge(o.root, "deletion-progress.json", maxInventoryBytes)
		var progress removalProgress
		if e != nil || decodeLarge(progressRaw, &progress) != nil || validateRemovalProgress(o, plan, raw, progress, true) != nil {
			o.Close()
			return nil, problem("install_deletion_incomplete")
		}
		resultsRaw, e := read(o.dir, "deletion-results.json")
		var results removalResults
		if e != nil || decode(resultsRaw, &results) != nil || results.Version != 1 || results.RootID != s.marker.ID || results.OperationID != id || results.PlanSHA256 != sha(raw) || results.OwnerReceiptSHA256 != sha(ownerRaw) || results.ProgressSHA256 != sha(progressRaw) || results.Phase != "completed" || results.Files != plan.Files || results.LogicalBytes != plan.LogicalBytes || len(results.Remaining) != len(plan.Targets) {
			o.Close()
			return nil, problem("install_deletion_result_invalid")
		}
		for _, candidate := range plan.Targets {
			if results.Remaining[candidate.GenerationID] != candidate.RemainingInventorySHA256 {
				o.Close()
				return nil, problem("install_deletion_result_invalid")
			}
		}
		result = &deletionProof{operation: o, target: *target}
		for name, wanted := range map[string][]byte{"publication.json": pubRaw, "owner-receipt.json": ownerRaw, "removal-plan.json": raw, "deletion-progress.json": progressRaw, "deletion-results.json": resultsRaw} {
			f, e := openCodeFile(o.root, name)
			if e != nil {
				return nil, e
			}
			info, e := f.Stat()
			actual, re := readLarge(o.root, name, maxInventoryBytes)
			after, ae := f.Stat()
			if e != nil || re != nil || ae != nil || !sameVersion(info, after) || !bytes.Equal(actual, wanted) {
				f.Close()
				return nil, problem("install_deletion_proof_changed")
			}
			result.files = append(result.files, pinnedInput{name, f, info, sha(wanted)})
		}
		if e = result.check(ctx, scope); e != nil {
			return nil, e
		}
	}
	accepted = true
	return result, nil
}
