package speechinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func (r *Removal) Commit(ctx context.Context, owner OwnerCommit, scope Scope) (OwnerReceipt, error) {
	var empty OwnerReceipt
	if r == nil || !r.busy.CompareAndSwap(false, true) {
		return empty, problem("install_removal_busy")
	}
	defer r.busy.Store(false)
	if owner == nil {
		return empty, problem("install_owner_unavailable")
	}
	if e := r.check(ctx, scope); e != nil {
		return empty, e
	}
	o := r.operation
	if !o.publicationPhase.CompareAndSwap(0, 1) {
		return empty, problem("install_publication_already_issued")
	}
	state, base, e := o.store.loadState()
	if e != nil {
		return empty, e
	}
	if sha(base) != r.plan.BaseStateSHA256 || state.Sequence >= maxGenerations {
		return empty, problem("install_state_conflict")
	}
	publication := Publication{o.store.marker.ID, o.record.OperationID, o.record.RequestSHA256, o.record.ContractSHA256, sha(r.raw), sha(base), o.record.Request}
	issued := publication.privateJSON()
	if e = exclusive(o.root, "owner-commit-issued.json", issued); e != nil {
		return empty, problem("install_owner_commit_exists_or_unknown")
	}
	if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "owner_commit_issued", ArtifactSHA256: sha(issued)}); e != nil {
		return empty, problem("install_observation_unconfirmed")
	}
	if e = r.check(ctx, scope); e != nil {
		return empty, e
	}
	receipt, commitErr := owner.Commit(ctx, publication)
	if !receiptMatches(receipt, publication) {
		return empty, problem("install_owner_commit_unconfirmed")
	}
	if e = saveOwnerReceipt(o, receipt); e != nil {
		return receipt, e
	}
	if commitErr != nil {
		return receipt, problem("install_owner_commit_unconfirmed")
	}
	if e = r.check(ctx, scope); e != nil {
		return receipt, e
	}
	progress := removalProgress{1, o.record.OperationID, sha(r.raw), map[string]string{}}
	raw, _ := json.Marshal(progress)
	if e = exclusive(o.root, "deletion-progress.json", raw); e != nil {
		return receipt, problem("install_deletion_progress_unconfirmed")
	}
	if e = r.cleanup(ctx, publication, receipt, progress, raw, scope); e != nil {
		return receipt, e
	}
	return receipt, nil
}
func (r *Removal) cleanup(ctx context.Context, p Publication, receipt OwnerReceipt, progress removalProgress, progressRaw []byte, scope Scope) error {
	o := r.operation
	pending := func(e error) error {
		_ = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "cleanup_pending", ArtifactSHA256: sha(r.raw)})
		return e
	}
	for _, target := range r.plan.Targets {
		generation := r.targets[target.GenerationID]
		if generation == nil {
			return pending(problem("install_deletion_target_missing"))
		}
		for _, file := range target.Files {
			if e := check(ctx, scope); e != nil {
				return pending(e)
			}
			if e := o.check(); e != nil {
				return pending(e)
			}
			if e := generation.check(ctx, scope); e != nil {
				return pending(e)
			}
			key := removalKey(target.GenerationID, file.Path)
			if progress.States[key] == "deleted" {
				continue
			}
			if progress.States[key] == "issued" {
				if _, e := generation.operation.root.Lstat(file.Path); os.IsNotExist(e) {
					progress.States[key] = "deleted"
					var pe error
					progressRaw, pe = saveRemovalProgress(ctx, o, progress, progressRaw)
					if pe != nil {
						return pending(pe)
					}
					continue
				}
			}
			if progress.States[key] == "" {
				progress.States[key] = "issued"
				var e error
				progressRaw, e = saveRemovalProgress(ctx, o, progress, progressRaw)
				if e != nil {
					return pending(e)
				}
			}
			if e := check(ctx, scope); e != nil {
				return pending(e)
			}
			if e := removeKnownWeight(ctx, generation, target, file, scope); e != nil {
				return pending(e)
			}
			if e := updateRemovedTree(generation, file); e != nil {
				return pending(e)
			}
			if e := generation.check(ctx, scope); e != nil {
				return pending(e)
			}
			progress.States[key] = "deleted"
			var e error
			progressRaw, e = saveRemovalProgress(ctx, o, progress, progressRaw)
			if e != nil {
				return pending(e)
			}
			if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "weight_deleted", ArtifactSHA256: file.SHA256, Bytes: file.Bytes}); e != nil {
				return pending(problem("install_observation_unconfirmed"))
			}
		}
	}
	if e := validateRemovalProgress(o, r.plan, r.raw, progress, true); e != nil {
		return pending(e)
	}
	remaining := map[string]string{}
	for _, target := range r.plan.Targets {
		g := r.targets[target.GenerationID]
		if e := g.check(ctx, scope); e != nil {
			return pending(e)
		}
		if g.prepared.tree.inventory.SHA256 != target.RemainingInventorySHA256 {
			return pending(problem("install_deletion_remaining_integrity"))
		}
		remaining[target.GenerationID] = target.RemainingInventorySHA256
	}
	ownerRaw, e := read(o.dir, "owner-receipt.json")
	if e != nil {
		return pending(problem("install_owner_receipt_invalid"))
	}
	var actualOwner OwnerReceipt
	if decode(ownerRaw, &actualOwner) != nil || actualOwner != receipt || !receiptMatches(receipt, p) {
		return pending(problem("install_owner_receipt_invalid"))
	}
	results := removalResults{Version: 1, RootID: o.store.marker.ID, OperationID: o.record.OperationID, PlanSHA256: sha(r.raw), OwnerReceiptSHA256: sha(ownerRaw), ProgressSHA256: sha(progressRaw), Phase: "completed", Remaining: remaining, Files: r.plan.Files, LogicalBytes: r.plan.LogicalBytes}
	resultRaw, _ := json.Marshal(results)
	prior, e := read(o.dir, "deletion-results.json")
	if os.IsNotExist(e) {
		if e = exclusive(o.root, "deletion-results.json", resultRaw); e != nil {
			return pending(problem("install_deletion_result_unconfirmed"))
		}
	} else if e != nil || !bytes.Equal(prior, resultRaw) {
		return pending(problem("install_deletion_result_conflict"))
	}
	if e = o.store.finishRemoval(ctx, r, p, receipt, scope); e != nil {
		return pending(e)
	}
	return nil
}
func saveRemovalProgress(ctx context.Context, o *Operation, p removalProgress, prior []byte) ([]byte, error) {
	raw, _ := json.Marshal(p)
	if len(raw) > maxInventoryBytes {
		return nil, problem("install_deletion_capacity")
	}
	_, e := o.dir.Replace(ctx, "deletion-progress.json", bytes.NewReader(raw), maxInventoryBytes, func(current *os.File) error {
		if e := o.check(); e != nil {
			return e
		}
		if current == nil {
			return problem("install_deletion_progress_missing")
		}
		got, e := io.ReadAll(io.LimitReader(current, maxInventoryBytes+1))
		if e != nil || !bytes.Equal(got, prior) {
			return problem("install_deletion_progress_changed")
		}
		return nil
	})
	if e != nil {
		return nil, problem("install_deletion_progress_unconfirmed")
	}
	return raw, nil
}
func removeKnownWeight(ctx context.Context, g *verifiedGeneration, target removalTarget, file installedFile, scope Scope) error {
	expected, ok := target.Identities[file.Path]
	if !ok {
		return problem("install_deletion_identity_invalid")
	}
	snapshot, e := removalIdentityOf(g.prepared.tree.versions[file.Path])
	if e != nil || !sameRemovalOriginal(expected, snapshot) {
		return problem("install_deletion_original_changed")
	}
	expected = snapshot

	named, e := g.operation.root.Lstat(file.Path)
	if e != nil {
		return problem("install_deletion_original_missing")
	}
	identity, e := removalIdentityOf(named)
	if e != nil || identity != expected {
		return problem("install_deletion_original_changed")
	}
	directory := g.operation.dir
	var opened []*privatefile.Directory
	defer func() {
		for i := len(opened) - 1; i >= 0; i-- {
			opened[i].Close()
		}
	}()
	for _, part := range strings.Split(path.Dir(file.Path), "/") {
		child, e := directory.Child(part, false)
		if e != nil {
			return problem("install_deletion_parent_changed")
		}
		opened = append(opened, child)
		directory = child
	}
	checked := false
	e = directory.RemoveFile(ctx, path.Base(file.Path), func(f *os.File) error {
		if e := check(ctx, scope); e != nil {
			return e
		}
		if e := checkHistoricalRoot(g.operation); e != nil {
			return e
		}
		info, e := f.Stat()
		actual, ie := removalIdentityOf(info)
		if e != nil || ie != nil {
			return problem("install_deletion_original_changed")
		}
		if !checked {
			if actual != expected {
				return problem("install_deletion_original_changed")
			}
			checked = true
		} else {
			actual.ChangedSec = expected.ChangedSec
			actual.ChangedNsec = expected.ChangedNsec
			if actual != expected {
				return problem("install_deletion_original_changed")
			}
		}
		digest, e := copyHash(ctx, io.NewSectionReader(f, 0, file.Bytes), io.Discard, file.Bytes, scope)
		if e != nil || digest != file.SHA256 {
			return problem("install_deletion_original_changed")
		}
		return nil
	})
	if e != nil || !checked {
		return problem("install_deletion_unconfirmed")
	}
	return nil
}
func updateRemovedTree(g *verifiedGeneration, file installedFile) error {
	tree := &g.prepared.tree
	delete(tree.versions, file.Path)
	removed := map[string]bool{file.Path: true}
	updated, e := remainingInventory(tree.inventory, []installedFile{file}, removed)
	if e != nil {
		return e
	}
	tree.inventory = updated
	for directory := path.Dir(file.Path); directory != "."; directory = path.Dir(directory) {
		before := tree.versions[directory]
		if before == nil {
			continue
		}
		now, e := g.operation.root.Lstat(directory)
		if e != nil || !now.IsDir() || !os.SameFile(before, now) || now.Mode() != before.Mode() {
			return problem("install_deletion_parent_changed")
		}
		tree.versions[directory] = now
	}
	return nil
}
func (s *Store) finishRemoval(ctx context.Context, r *Removal, p Publication, receipt OwnerReceipt, scope Scope) error {
	o := r.operation
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := o.check(); e != nil {
		return e
	}
	if !receiptMatches(receipt, p) {
		return problem("install_owner_receipt_invalid")
	}
	state, base, e := s.loadState()
	if e != nil {
		return e
	}
	pubRaw := p.privateJSON()
	digest := sha(pubRaw)
	if state.History[o.record.OperationID] != digest {
		if sha(base) != r.plan.BaseStateSHA256 || state.Sequence >= maxGenerations {
			return problem("install_state_conflict")
		}
		state.Sequence++
		state.History[o.record.OperationID] = digest
		delete(state.Models, o.record.Request.ModelID)
		next, _ := json.Marshal(state)
		_, e = s.dir.Replace(ctx, stateName, bytes.NewReader(next), recordLimit, func(current *os.File) error {
			if e := o.check(); e != nil {
				return e
			}
			var prior []byte
			if current != nil {
				prior, _ = io.ReadAll(io.LimitReader(current, recordLimit+1))
			}
			if !bytes.Equal(prior, base) {
				return problem("install_state_conflict")
			}
			return nil
		})
		if e != nil {
			return problem("install_state_unconfirmed")
		}
	}
	prior, e := read(o.dir, "publication.json")
	if os.IsNotExist(e) {
		if e = exclusive(o.root, "publication.json", pubRaw); e != nil {
			return problem("install_publication_unconfirmed")
		}
	} else if e != nil || !bytes.Equal(prior, pubRaw) {
		return problem("install_publication_conflict")
	}
	if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "uninstalled", ArtifactSHA256: digest, Bytes: r.plan.LogicalBytes}); e != nil {
		return problem("install_observation_unconfirmed")
	}
	if e = check(ctx, scope); e != nil {
		return e
	}
	e = s.dir.RemoveFile(ctx, intentName, func(current *os.File) error {
		if e := s.check(); e != nil {
			return e
		}
		raw, e := io.ReadAll(io.LimitReader(current, recordLimit+1))
		if e != nil || !bytes.Equal(raw, o.intentRaw) {
			return problem("install_intent_changed")
		}
		return nil
	})
	if e != nil {
		return problem("install_gate_release_unconfirmed")
	}
	return nil
}
