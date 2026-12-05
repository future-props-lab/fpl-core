package speechinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
)

func (s *Store) historicalOperation(id string) (*Operation, error) {
	if !validID(id) {
		return nil, problem("install_generation_invalid")
	}
	dir, e := s.dir.Child("operation-"+id, false)
	if e != nil {
		return nil, problem("install_generation_missing")
	}
	raw, e := read(dir, "operation.json")
	dir.Close()
	var record intent
	if e != nil || decode(raw, &record) != nil || record.Version != 1 || record.RootID != s.marker.ID || record.OperationID != id || !validRequest(record.Request) || record.Phase != "started" {
		return nil, problem("install_generation_invalid")
	}
	req, _ := json.Marshal(record.Request)
	contract, e := s.contractFor(record.Request.ModelID, record.Request.Action)
	contractRaw, _ := json.Marshal(contract)
	if e != nil || sha(req) != record.RequestSHA256 || sha(contractRaw) != record.ContractSHA256 {
		return nil, problem("install_generation_contract_changed")
	}
	o, e := s.openOperation(record, raw)
	if e != nil {
		return nil, e
	}
	if e = checkHistoricalRoot(o); e != nil {
		o.Close()
		return nil, e
	}
	return o, nil
}
func checkHistoricalRoot(o *Operation) error {
	if o == nil || o.closed.Load() {
		return problem("install_generation_closed")
	}
	if e := o.store.check(); e != nil {
		return e
	}
	named, e := o.store.root.Lstat("operation-" + o.record.OperationID)
	held, he := o.root.Stat(".")
	if e != nil || he != nil || !os.SameFile(named, o.info) || !os.SameFile(held, o.info) || named.Mode().Perm() != 0700 {
		return problem("install_generation_changed")
	}
	raw, e := read(o.dir, "operation.json")
	if e != nil || !bytes.Equal(raw, o.intentRaw) {
		return problem("install_generation_receipt_changed")
	}
	return nil
}
func historicalPublication(o *Operation, expectedSHA string) (Publication, []byte, OwnerReceipt, []byte, error) {
	raw, e := read(o.dir, "publication.json")
	type plain Publication
	var decoded plain
	bad := func() (Publication, []byte, OwnerReceipt, []byte, error) {
		return Publication{}, nil, OwnerReceipt{}, nil, problem("install_publication_invalid")
	}
	if e != nil || sha(raw) != expectedSHA || decode(raw, &decoded) != nil {
		return bad()
	}
	p := Publication(decoded)
	if p.RootID != o.store.marker.ID || p.OperationID != o.record.OperationID || p.RequestSHA256 != o.record.RequestSHA256 || p.ContractSHA256 != o.record.ContractSHA256 || p.Request != o.record.Request || !validSHA(p.BaseStateSHA256) || !validSHA(p.PreparedSHA256) || !bytes.Equal(raw, p.privateJSON()) {
		return bad()
	}
	ownerRaw, e := read(o.dir, "owner-receipt.json")
	var owner OwnerReceipt
	if e != nil || decode(ownerRaw, &owner) != nil || !receiptMatches(owner, p) {
		return bad()
	}
	return p, raw, owner, ownerRaw, nil
}

// PrepareUninstall binds all still-present published generations of this exact
// model. An Installation from before Begin is mandatory. Failed/unregistered
// preparation directories are not candidates and are never scanned for deletion.
func (o *Operation) PrepareUninstall(ctx context.Context, existing *Installation, scope Scope) (*Removal, error) {
	if o == nil || o.record.Request.Action != "uninstall" || existing == nil || existing.store != o.store || existing.model != o.record.Request.ModelID || existing.closed.Load() {
		return nil, problem("install_uninstall_verified_existing_required")
	}
	if e := check(ctx, scope); e != nil {
		return nil, e
	}
	if e := o.check(); e != nil {
		return nil, e
	}
	state, base, e := o.store.loadState()
	if e != nil || !bytes.Equal(base, existing.stateRaw) {
		return nil, problem("install_uninstall_existing_changed")
	}
	if e = existing.weights.check(ctx, scope); e != nil {
		return nil, e
	}
	if existing.environment != existing.weights {
		if e = existing.environment.check(ctx, scope); e != nil {
			return nil, e
		}
	}
	if !o.preparing.CompareAndSwap(false, true) {
		return nil, problem("install_prepare_already_issued")
	}
	defer close(o.prepareDone)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(o.life, cancel)
	defer stop()
	if e = o.check(); e != nil {
		return nil, e
	}
	result := &Removal{operation: o, targets: map[string]*verifiedGeneration{}, plan: removalPlan{Version: 1, RootID: o.store.marker.ID, OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, BaseStateSHA256: sha(base)}}
	accepted := false
	defer func() {
		if !accepted {
			result.Close()
		}
	}()
	ids := make([]string, 0, len(state.History))
	for id := range state.History {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if e = check(ctx, scope); e != nil {
			return nil, e
		}
		historical, e := o.store.historicalOperation(id)
		if e != nil {
			return nil, e
		}
		candidate := historical.record.Request.ModelID == o.record.Request.ModelID && oneOf(historical.record.Request.Action, "install", "repair")
		historical.Close()
		if !candidate {
			continue
		}
		deleted, e := o.store.findCompletedDeletion(ctx, id, scope)
		if e != nil {
			return nil, e
		}
		if deleted != nil {
			deleted.Close()
			continue
		}
		generation, e := o.store.verifyGeneration(ctx, id, state.History[id], scope)
		if e != nil {
			return nil, e
		}
		result.targets[id] = generation
		target := removalTarget{GenerationID: id, PreparedSHA256: sha(generation.prepared.raw), OriginalInventorySHA256: generation.prepared.record.Inventory.SHA256, Identities: map[string]removalIdentity{}}
		removed := map[string]bool{}
		for _, entry := range generation.prepared.record.Inventory.Entries {
			if entry.Kind == "file" && strings.HasPrefix(entry.Path, "weights/") {
				target.Files = append(target.Files, entry)
				identity, e := removalIdentityOf(generation.prepared.tree.versions[entry.Path])
				if e != nil {
					return nil, e
				}
				target.Identities[entry.Path] = identity
				removed[entry.Path] = true
				result.plan.Files++
				result.plan.LogicalBytes += entry.Bytes
			}
		}
		if len(target.Files) == 0 {
			return nil, problem("install_uninstall_weights_missing")
		}
		remaining, e := remainingInventory(generation.prepared.record.Inventory, target.Files, removed)
		if e != nil {
			return nil, e
		}
		target.RemainingInventorySHA256 = remaining.SHA256
		result.plan.Targets = append(result.plan.Targets, target)
		if result.plan.Files > maxInstalledEntries || result.plan.LogicalBytes > maxRemovalLogicalBytes {
			return nil, problem("install_deletion_capacity")
		}
	}
	if len(result.plan.Targets) == 0 {
		return nil, problem("install_uninstall_weights_missing")
	}
	raw, e := json.Marshal(result.plan)
	if e != nil || len(raw) > maxInventoryBytes {
		return nil, problem("install_deletion_capacity")
	}
	if e = exclusive(o.root, "removal-plan.json", raw); e != nil {
		return nil, problem("install_removal_plan_unconfirmed")
	}
	result.raw = raw
	accepted = true
	if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "uninstall_prepared", ArtifactSHA256: sha(raw), Bytes: result.plan.LogicalBytes}); e != nil {
		return result, problem("install_observation_unconfirmed")
	}
	if e = result.check(ctx, scope); e != nil {
		return result, e
	}
	return result, nil
}
func (r *Removal) check(ctx context.Context, scope Scope) error {
	if r == nil || r.closed.Load() || r.operation == nil || len(r.raw) == 0 {
		return problem("install_removal_closed")
	}
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := r.operation.check(); e != nil {
		return e
	}
	raw, e := readLarge(r.operation.root, "removal-plan.json", maxInventoryBytes)
	if e != nil || !bytes.Equal(raw, r.raw) {
		return problem("install_removal_plan_changed")
	}
	for _, target := range r.targets {
		if e = target.check(ctx, scope); e != nil {
			return e
		}
	}
	return nil
}
func (r *Removal) Proof(ctx context.Context, scope Scope) (RemovalProof, error) {
	if r == nil || !r.busy.CompareAndSwap(false, true) {
		return RemovalProof{}, problem("install_removal_busy")
	}
	defer r.busy.Store(false)
	if e := r.check(ctx, scope); e != nil {
		return RemovalProof{}, e
	}
	return RemovalProof{r.plan.OperationID, sha(r.raw), len(r.plan.Targets), r.plan.Files, r.plan.LogicalBytes}, nil
}
