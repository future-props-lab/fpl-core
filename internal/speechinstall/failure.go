package speechinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
)

const failureSnapshotLimit int64 = 64 << 30

type failureReceipt struct {
	Version           int               `json:"version"`
	RootID            string            `json:"root_id"`
	OperationID       string            `json:"operation_id"`
	RequestSHA256     string            `json:"request_sha256"`
	ContractSHA256    string            `json:"contract_sha256"`
	BaseStateSHA256   string            `json:"base_state_sha256"`
	SnapshotSHA256    string            `json:"snapshot_sha256"`
	Commands          map[string]string `json:"commands"`
	Phase             string            `json:"phase"`
	NoOwnerIssued     bool              `json:"no_owner_issued"`
	OwnedChildStopped bool              `json:"owned_child_stopped"`
}

// RetainFailure explicitly retires only this live operation after its owned
// child has been joined. It keeps every private byte; nothing is installed or
// enabled. No owner-issued operation can use this path, even if Lookup reports
// no receipt yet: absence does not fence a transaction's possible late commit.
func (o *Operation) RetainFailure(ctx context.Context, owner OwnerCommit, scope Scope) error {
	if o == nil || o.serial == nil || o.closed.Load() {
		return problem("install_live_operation_required")
	}
	if e := check(ctx, scope); e != nil {
		return e
	}
	if !o.publicationPhase.CompareAndSwap(0, 2) {
		return lookupOwnerForFailure(ctx, o, owner, scope)
	}
	defer o.Close()
	if e := o.stopChild(); e != nil {
		return problem("install_child_cleanup_unconfirmed")
	}
	if o.preparing.Load() {
		if o.prepareDone == nil {
			return problem("install_live_operation_required")
		}
		select {
		case <-o.prepareDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case o.serial <- struct{}{}:
		defer func() { <-o.serial }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if e := o.checkCurrent(true); e != nil {
		return e
	}
	if e := ownerNeverIssued(o); e != nil {
		return lookupOwnerForFailure(ctx, o, owner, scope)
	}
	if e := o.checkGenerationNames(); e != nil {
		return e
	}
	commands, e := failureCommandFacts(o)
	if e != nil {
		return e
	}
	state, base, e := o.store.loadState()
	if e != nil {
		return e
	}
	if state.Sequence >= maxGenerations {
		return problem("install_history_capacity")
	}
	tree, e := inventoryTree(ctx, o.root, o.absolute(), []string{"."}, failureSnapshotLimit, scope)
	if e != nil {
		return e
	}
	snapshot, _ := json.Marshal(tree.inventory)
	if len(snapshot) > maxInventoryBytes {
		return problem("install_failure_snapshot_capacity")
	}
	if e = exclusive(o.root, "failure-snapshot.json", snapshot); e != nil {
		return problem("install_failure_snapshot_unconfirmed")
	}
	receipt := failureReceipt{1, o.store.marker.ID, o.record.OperationID, o.record.RequestSHA256, o.record.ContractSHA256, sha(base), sha(snapshot), commands, "failed_retained", true, true}
	raw, _ := json.Marshal(receipt)
	if e = exclusive(o.root, "failure.json", raw); e != nil {
		return problem("install_failure_receipt_unconfirmed")
	}
	if e = check(ctx, scope); e != nil {
		return e
	}
	if e = ownerNeverIssued(o); e != nil {
		return lookupOwnerForFailure(ctx, o, owner, scope)
	}
	return o.store.finishFailure(ctx, o, receipt, raw, scope)
}
func ownerNeverIssued(o *Operation) error {
	for _, name := range []string{"owner-commit-issued.json", "owner-receipt.json", "publication.json"} {
		if _, e := o.root.Lstat(name); !os.IsNotExist(e) {
			return problem("install_owner_reconciliation_required")
		}
	}
	return nil
}
func lookupOwnerForFailure(ctx context.Context, o *Operation, owner OwnerCommit, scope Scope) error {
	if e := check(ctx, scope); e != nil {
		return e
	}
	raw, e := read(o.dir, "owner-commit-issued.json")
	type plain Publication
	var value plain
	if e != nil || decode(raw, &value) != nil || owner == nil {
		return problem("install_owner_reconciliation_required")
	}
	p := Publication(value)
	if p.OperationID != o.record.OperationID || p.RootID != o.store.marker.ID || p.Request != o.record.Request || p.RequestSHA256 != o.record.RequestSHA256 || p.ContractSHA256 != o.record.ContractSHA256 || !validSHA(p.PreparedSHA256) || !validSHA(p.BaseStateSHA256) || !bytes.Equal(raw, p.privateJSON()) {
		return problem("install_owner_reconciliation_required")
	}
	_, _, _ = owner.Lookup(ctx, p)
	return problem("install_owner_reconciliation_required")
}
func failureCommandFacts(o *Operation) (map[string]string, error) {
	result := map[string]string{}
	for _, step := range []string{"venv", "dependencies", "official_packages", "dependency_check", "model_check"} {
		raw, e := read(o.dir, "command-"+step+".json")
		if os.IsNotExist(e) {
			continue
		}
		var p commandProof
		if e != nil || decode(raw, &p) != nil || p.Version != 1 || p.OperationID != o.record.OperationID || p.Step != step || !oneOf(p.Phase, "issued", "confirmed", "failed", "unconfirmed") || p.CleanupUnconfirmed || !validSHA(p.ExecutableSHA256) || !validSHA(p.ArgumentsSHA256) || !validSHA(p.EnvironmentSHA256) {
			return nil, problem("install_child_cleanup_unconfirmed")
		}
		result[step] = sha(raw)
	}
	return result, nil
}
func (s *Store) ReconcileFailure(ctx context.Context, owner OwnerCommit, scope Scope) error {
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := s.check(); e != nil {
		return e
	}
	record, raw, e := s.loadIntent()
	if e != nil {
		return problem("install_pending_missing")
	}
	o, e := s.openOperation(record, raw)
	if e != nil {
		return e
	}
	defer o.Close()
	if e = ownerNeverIssued(o); e != nil {
		return lookupOwnerForFailure(ctx, o, owner, scope)
	}
	proofRaw, e := read(o.dir, "failure.json")
	var receipt failureReceipt
	if e != nil || decode(proofRaw, &receipt) != nil || receipt.Version != 1 || receipt.RootID != s.marker.ID || receipt.OperationID != record.OperationID || receipt.RequestSHA256 != record.RequestSHA256 || receipt.ContractSHA256 != record.ContractSHA256 || !validSHA(receipt.BaseStateSHA256) || !validSHA(receipt.SnapshotSHA256) || receipt.Phase != "failed_retained" || !receipt.NoOwnerIssued || !receipt.OwnedChildStopped {
		return problem("install_live_cleanup_proof_required")
	}
	if e = verifyFailureSnapshot(ctx, o, receipt, scope); e != nil {
		return e
	}
	return s.finishFailure(ctx, o, receipt, proofRaw, scope)
}
func verifyFailureSnapshot(ctx context.Context, o *Operation, r failureReceipt, scope Scope) error {
	snapshot, e := readLarge(o.root, "failure-snapshot.json", maxInventoryBytes)
	var wanted fileInventory
	if e != nil || sha(snapshot) != r.SnapshotSHA256 || decodeLarge(snapshot, &wanted) != nil {
		return problem("install_failure_snapshot_invalid")
	}
	commands, e := failureCommandFacts(o)
	a, _ := json.Marshal(commands)
	b, _ := json.Marshal(r.Commands)
	if e != nil || !bytes.Equal(a, b) {
		return problem("install_failure_commands_changed")
	}
	tree, e := inventoryTree(ctx, o.root, o.absolute(), []string{"."}, failureSnapshotLimit+2*maxInventoryBytes, scope)
	if e != nil {
		return e
	}
	filtered := fileInventory{}
	for _, item := range tree.inventory.Entries {
		if item.Path == "failure.json" || item.Path == "failure-snapshot.json" {
			continue
		}
		filtered.Entries = append(filtered.Entries, item)
		if item.Kind == "file" {
			filtered.Bytes += item.Bytes
		}
	}
	entries, _ := json.Marshal(filtered.Entries)
	filtered.SHA256 = sha(entries)
	actual, _ := json.Marshal(filtered)
	if !bytes.Equal(actual, snapshot) {
		return problem("install_failure_snapshot_changed")
	}
	return nil
}
func (s *Store) finishFailure(ctx context.Context, o *Operation, r failureReceipt, proofRaw []byte, scope Scope) error {
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := o.checkCurrent(true); e != nil {
		return e
	}
	if e := ownerNeverIssued(o); e != nil {
		return e
	}
	if e := verifyFailureSnapshot(ctx, o, r, scope); e != nil {
		return e
	}
	state, base, e := s.loadState()
	if e != nil {
		return e
	}
	digest := sha(proofRaw)
	if state.Failed[o.record.OperationID] != digest {
		if sha(base) != r.BaseStateSHA256 || state.Sequence >= maxGenerations {
			return problem("install_state_conflict")
		}
		state.Sequence++
		state.Failed[o.record.OperationID] = digest
		next, _ := json.Marshal(state)
		_, e = s.dir.Replace(ctx, stateName, bytes.NewReader(next), recordLimit, func(current *os.File) error {
			if e := o.checkCurrent(true); e != nil {
				return e
			}
			var old []byte
			if current != nil {
				old, _ = io.ReadAll(io.LimitReader(current, recordLimit+1))
			}
			if !bytes.Equal(old, base) {
				return problem("install_state_conflict")
			}
			return ownerNeverIssued(o)
		})
		if e != nil {
			return problem("install_failure_state_unconfirmed")
		}
	}
	if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "failed_retained", ArtifactSHA256: digest}); e != nil {
		return problem("install_observation_unconfirmed")
	}
	if e = check(ctx, scope); e != nil {
		return e
	}
	if e = ownerNeverIssued(o); e != nil {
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
		return ownerNeverIssued(o)
	})
	if e != nil {
		return problem("install_gate_release_unconfirmed")
	}
	return nil
}
