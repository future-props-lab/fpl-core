package speechinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
)

const stateName = "state.json"
const maxGenerations = 256

type Publication struct {
	RootID, OperationID, RequestSHA256, ContractSHA256, PreparedSHA256, BaseStateSHA256 string
	Request                                                                             Request
}

func (Publication) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private speech installation publication>")
}
func (Publication) MarshalJSON() ([]byte, error) { return nil, problem("private_install_publication") }
func (p Publication) privateJSON() []byte {
	type plain Publication
	raw, _ := json.Marshal(plain(p))
	return raw
}

// OwnerReceipt is returned only by the owner that atomically commits the
// original revision, model config and request receipt. This package holds no
// enabled/config copy. ReceiptID is an opaque owner lookup token, not a secret.
type OwnerReceipt struct {
	Version        int    `json:"version"`
	OperationID    string `json:"operation_id"`
	RequestSHA256  string `json:"request_sha256"`
	PreparedSHA256 string `json:"prepared_sha256"`
	ConfigRevision int64  `json:"config_revision"`
	ReceiptID      string `json:"receipt_id"`
}
type OwnerCommit interface {
	Commit(context.Context, Publication) (OwnerReceipt, error)
	Lookup(context.Context, Publication) (OwnerReceipt, bool, error)
}
type installedState struct {
	Version      int               `json:"version"`
	RootID       string            `json:"root_id"`
	Sequence     int64             `json:"sequence"`
	Models       map[string]string `json:"models"`
	Environments map[string]string `json:"environments"`
	History      map[string]string `json:"history"`
	Failed       map[string]string `json:"failed,omitempty"`
}

func (s *Store) loadState() (installedState, []byte, error) {
	initial := installedState{Version: 1, RootID: s.marker.ID, Models: map[string]string{}, Environments: map[string]string{}, History: map[string]string{}, Failed: map[string]string{}}
	raw, e := read(s.dir, stateName)
	if os.IsNotExist(e) {
		return initial, nil, nil
	}
	if e != nil {
		return initial, nil, problem("install_state_invalid")
	}
	var state installedState
	if decode(raw, &state) != nil || state.Version != 1 || state.RootID != s.marker.ID || state.Sequence <= 0 || state.Sequence > maxGenerations || len(state.History)+len(state.Failed) != int(state.Sequence) || state.Models == nil || state.Environments == nil || len(state.Models) > 3 || len(state.Environments) > 2 {
		return initial, nil, problem("install_state_invalid")
	}
	if state.Failed == nil {
		state.Failed = map[string]string{}
	}
	for id, digest := range state.Failed {
		if !validID(id) || !validSHA(digest) || state.History[id] != "" {
			return initial, nil, problem("install_state_invalid")
		}
	}
	for id, digest := range state.History {
		if !validID(id) || !validSHA(digest) {
			return initial, nil, problem("install_state_invalid")
		}
	}
	for model, id := range state.Models {
		if _, e = s.contractFor(model, "install"); e != nil || !validSHA(state.History[id]) {
			return initial, nil, problem("install_state_invalid")
		}
	}
	for slot, id := range state.Environments {
		valid := false
		for _, model := range []string{localspeech.QwenSmall, localspeech.QwenLarge, localspeech.Zonos} {
			c, e := s.contractFor(model, "install")
			if e == nil && slot == c.EnvironmentRelative {
				valid = true
			}
		}
		if !valid || !validSHA(state.History[id]) {
			return initial, nil, problem("install_state_invalid")
		}
	}
	return state, raw, nil
}
func receiptMatches(r OwnerReceipt, p Publication) bool {
	return r.Version == 1 && r.OperationID == p.OperationID && r.RequestSHA256 == p.RequestSHA256 && r.PreparedSHA256 == p.PreparedSHA256 && r.ConfigRevision > p.Request.ExpectedConfigRevision && r.ConfigRevision == p.Request.ExpectedConfigRevision+1 && r.ReceiptID != "" && len(r.ReceiptID) <= 160 && utf8.ValidString(r.ReceiptID)
}
func (p *Prepared) Commit(ctx context.Context, owner OwnerCommit, scope Scope) (OwnerReceipt, error) {
	var empty OwnerReceipt
	if owner == nil {
		return empty, problem("install_owner_unavailable")
	}
	if e := p.check(ctx, scope); e != nil {
		return empty, e
	}
	o := p.operation
	if !o.publicationPhase.CompareAndSwap(0, 1) {
		return empty, problem("install_publication_already_issued")
	}
	state, base, e := o.store.loadState()
	if e != nil {
		return empty, e
	}
	if state.Sequence >= maxGenerations {
		return empty, problem("install_history_capacity")
	}
	publication := Publication{o.store.marker.ID, o.record.OperationID, o.record.RequestSHA256, o.record.ContractSHA256, sha(p.raw), sha(base), o.record.Request}
	raw := publication.privateJSON()
	if e = exclusive(o.root, "owner-commit-issued.json", raw); e != nil {
		return empty, problem("install_owner_commit_exists_or_unknown")
	}
	if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "owner_commit_issued", ArtifactSHA256: sha(raw)}); e != nil {
		return empty, problem("install_observation_unconfirmed")
	}
	if e = p.check(ctx, scope); e != nil {
		return empty, e
	}
	receipt, commitErr := owner.Commit(ctx, publication)
	if receiptMatches(receipt, publication) {
		if e = saveOwnerReceipt(o, receipt); e != nil {
			return receipt, e
		}
	} else {
		return empty, problem("install_owner_commit_unconfirmed")
	}
	if commitErr != nil {
		return receipt, problem("install_owner_commit_unconfirmed")
	}
	if e = p.check(ctx, scope); e != nil {
		return receipt, e
	}
	if e = o.store.finishPublication(ctx, o, publication, receipt, scope); e != nil {
		return receipt, e
	}
	return receipt, nil
}
func saveOwnerReceipt(o *Operation, r OwnerReceipt) error {
	raw, _ := json.Marshal(r)
	prior, e := read(o.dir, "owner-receipt.json")
	if e == nil {
		if !bytes.Equal(prior, raw) {
			return problem("install_owner_receipt_conflict")
		}
		return nil
	}
	if !os.IsNotExist(e) {
		return problem("install_owner_receipt_invalid")
	}
	if e = exclusive(o.root, "owner-receipt.json", raw); e != nil {
		return problem("install_owner_receipt_unconfirmed")
	}
	return nil
}
func (s *Store) finishPublication(ctx context.Context, o *Operation, p Publication, r OwnerReceipt, scope Scope) error {
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := o.check(); e != nil {
		return e
	}
	state, base, e := s.loadState()
	if e != nil {
		return e
	}
	raw := p.privateJSON()
	digest := sha(raw)
	already := state.History[p.OperationID] == digest
	if !already {
		if sha(base) != p.BaseStateSHA256 || state.Sequence >= maxGenerations {
			return problem("install_state_conflict")
		}
		state.Sequence++
		state.History[p.OperationID] = digest
		state.Models[p.Request.ModelID] = p.OperationID
		state.Environments[o.contract.EnvironmentRelative] = p.OperationID
		next, _ := json.Marshal(state)
		_, e = s.dir.Replace(ctx, stateName, bytes.NewReader(next), recordLimit, func(old *os.File) error {
			if e := o.check(); e != nil {
				return e
			}
			var current []byte
			if old != nil {
				current, _ = io.ReadAll(io.LimitReader(old, recordLimit+1))
			}
			if !bytes.Equal(base, current) {
				return problem("install_state_conflict")
			}
			return nil
		})
		if e != nil {
			return problem("install_state_unconfirmed")
		}
	}
	if e = check(ctx, scope); e != nil {
		return e
	}
	if !receiptMatches(r, p) {
		return problem("install_owner_receipt_invalid")
	}
	prior, e := read(o.dir, "publication.json")
	if os.IsNotExist(e) {
		if e = exclusive(o.root, "publication.json", raw); e != nil {
			return problem("install_publication_unconfirmed")
		}
	} else if e != nil || !bytes.Equal(prior, raw) {
		return problem("install_publication_conflict")
	}
	if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "published", ArtifactSHA256: digest}); e != nil {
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

// Reconcile never reruns commands or calls Commit. Only the original owner's
// lookup can settle an issued publication after a lost acknowledgement.
func (s *Store) Reconcile(ctx context.Context, owner OwnerCommit, scope Scope) (OwnerReceipt, error) {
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
	record, raw, e := s.loadIntent()
	if e != nil {
		return empty, problem("install_pending_missing")
	}
	if record.Request.Action == "uninstall" {
		return s.ReconcileUninstall(ctx, owner, scope)
	}
	o, e := s.openOperation(record, raw)
	if e != nil {
		return empty, e
	}
	defer o.Close()
	issued, e := read(o.dir, "owner-commit-issued.json")
	if e != nil {
		return empty, problem("install_owner_commit_not_issued")
	}
	var p Publication
	type plain Publication
	var decoded plain
	if decode(issued, &decoded) != nil {
		return empty, problem("install_publication_invalid")
	}
	p = Publication(decoded)
	if p.RootID != s.marker.ID || p.OperationID != record.OperationID || p.RequestSHA256 != record.RequestSHA256 || p.ContractSHA256 != record.ContractSHA256 || p.Request != record.Request || !validSHA(p.BaseStateSHA256) || !validSHA(p.PreparedSHA256) || !bytes.Equal(issued, p.privateJSON()) {
		return empty, problem("install_publication_invalid")
	}
	prepared, e := readPrepared(ctx, o, p.PreparedSHA256, scope)
	if e != nil {
		return empty, e
	}
	if e = prepared.check(ctx, scope); e != nil {
		return empty, e
	}
	receipt, found, e := owner.Lookup(ctx, p)
	if e != nil || !found || !receiptMatches(receipt, p) {
		return empty, problem("install_owner_commit_unconfirmed")
	}
	if e = saveOwnerReceipt(o, receipt); e != nil {
		return receipt, e
	}
	if e = prepared.check(ctx, scope); e != nil {
		return receipt, e
	}
	if e = s.finishPublication(ctx, o, p, receipt, scope); e != nil {
		return receipt, e
	}
	return receipt, nil
}
func (s *Store) openOperation(record intent, raw []byte) (*Operation, error) {
	name := "operation-" + record.OperationID
	root, e := s.root.OpenRoot(name)
	if e != nil {
		return nil, problem("install_operation_unavailable")
	}
	dir, e := s.dir.Child(name, false)
	if e != nil {
		root.Close()
		return nil, problem("install_operation_unavailable")
	}
	contract, e := s.contractFor(record.Request.ModelID, record.Request.Action)
	if e != nil {
		root.Close()
		dir.Close()
		return nil, problem("install_contract_changed")
	}
	o := &Operation{store: s, record: record, intentRaw: raw, root: root, dir: dir, contract: contract}
	o.preparing.Store(true)
	o.info, e = root.Stat(".")
	if e != nil {
		o.Close()
		return nil, problem("install_operation_unavailable")
	}
	return o, nil
}
func (s *Store) registeredNames(operation string) error {
	state, _, e := s.loadState()
	if e != nil {
		return e
	}
	allowed := map[string]bool{markerName: true}
	if state.Sequence > 0 {
		allowed[stateName] = true
	}
	if operation != "" {
		allowed[operation] = true
		allowed[intentName] = true
	}
	for id := range state.Failed {
		allowed["operation-"+id] = true
	}
	for id := range state.History {
		allowed["operation-"+id] = true
	}
	root, e := s.root.Open(".")
	if e != nil {
		return problem("install_root_changed")
	}
	defer root.Close()
	names, e := root.Readdirnames(maxGenerations + 5)
	if e != nil && e != io.EOF {
		return problem("install_root_changed")
	}
	if len(names) > maxGenerations+3 {
		return problem("install_unknown_files")
	}
	for _, name := range names {
		if !allowed[name] {
			return problem("install_unknown_files")
		}
	}
	all := map[string]bool{}
	for id := range state.History {
		all[id] = true
	}
	for id := range state.Failed {
		all[id] = true
	}
	for id := range all {
		info, e := s.root.Lstat("operation-" + id)
		if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0700 {
			return problem("install_registered_generation_missing")
		}
	}
	for id, digest := range state.Failed {
		dir, e := s.dir.Child("operation-"+id, false)
		if e != nil {
			return problem("install_failed_generation_missing")
		}
		raw, e := read(dir, "failure.json")
		dir.Close()
		if e != nil || sha(raw) != digest {
			return problem("install_failed_generation_changed")
		}
	}
	return nil
}
func generationPaths(record preparedRecord) []string {
	paths := []string{"engine", "environment", "extracted-python", "extracted-uv", "weights"}
	for _, item := range record.Inventory.Entries {
		if item.Path == "extracted-source" || item.Path == "build-source" {
			paths = append(paths, item.Path)
		}
	}
	sort.Strings(paths)
	return paths
}
