package speechinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
)

func decodeLarge(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) > maxInventoryBytes || d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return problem("install_record_invalid")
	}
	return nil
}
func readPrepared(ctx context.Context, o *Operation, expectedSHA string, scope Scope) (*Prepared, error) {
	return readPreparedRemaining(ctx, o, expectedSHA, nil, scope)
}
func readPreparedRecord(o *Operation, expectedSHA string) (preparedRecord, []byte, error) {
	raw, e := readLarge(o.root, "prepared.json", maxInventoryBytes)
	if e != nil || !validSHA(expectedSHA) || sha(raw) != expectedSHA {
		return preparedRecord{}, nil, problem("install_prepared_integrity")
	}
	var record preparedRecord
	if decodeLarge(raw, &record) != nil || record.Version != 1 || record.RootID != o.store.marker.ID || record.OperationID != o.record.OperationID || record.RequestSHA256 != o.record.RequestSHA256 || record.ContractSHA256 != o.record.ContractSHA256 || !record.DependencyPolicy.valid() || record.DependencyPolicy == ApprovedOfflineCache && !validSHA(record.ApprovedCacheSHA256) || record.DependencyPolicy == SourcePinnedPyPI && record.ApprovedCacheSHA256 != "" || !validSHA(record.ExecutableSHA256) {
		return preparedRecord{}, nil, problem("install_prepared_invalid")
	}
	entriesRaw, _ := json.Marshal(record.Inventory.Entries)
	if len(record.Inventory.Entries) == 0 || len(record.Inventory.Entries) > maxInstalledEntries || sha(entriesRaw) != record.Inventory.SHA256 {
		return preparedRecord{}, nil, problem("install_inventory_invalid")
	}
	var total int64
	prior := ""
	for _, entry := range record.Inventory.Entries {
		if entry.Path <= prior || entry.Bytes < 0 || entry.Bytes > o.inventoryLimit()-total {
			return preparedRecord{}, nil, problem("install_inventory_invalid")
		}
		prior = entry.Path
		if entry.Kind == "file" {
			total += entry.Bytes
		}
	}
	if total != record.Inventory.Bytes {
		return preparedRecord{}, nil, problem("install_inventory_invalid")
	}
	if e = validatePreparedManifest(o, record); e != nil {
		return preparedRecord{}, nil, e
	}
	if e = verifyCommandProofs(o, record.Commands); e != nil {
		return preparedRecord{}, nil, e
	}
	return record, raw, nil
}
func readPreparedRemaining(ctx context.Context, o *Operation, expectedSHA string, removed *removalTarget, scope Scope) (*Prepared, error) {
	record, raw, e := readPreparedRecord(o, expectedSHA)
	if e != nil {
		return nil, e
	}
	actual, e := inventoryTree(ctx, o.root, o.absolute(), generationPaths(record), o.inventoryLimit(), scope)
	if e != nil {
		return nil, e
	}
	expected := record.Inventory
	if removed != nil {
		if removed.GenerationID != o.record.OperationID || removed.PreparedSHA256 != expectedSHA || removed.OriginalInventorySHA256 != record.Inventory.SHA256 {
			return nil, problem("install_deletion_binding")
		}
		all := map[string]bool{}
		count := 0
		for _, entry := range record.Inventory.Entries {
			if entry.Kind == "file" && strings.HasPrefix(entry.Path, "weights/") {
				count++
			}
		}
		if len(removed.Files) != count {
			return nil, problem("install_deletion_incomplete")
		}
		for _, file := range removed.Files {
			all[file.Path] = true
		}
		expected, e = remainingInventory(record.Inventory, removed.Files, all)
		if e != nil || expected.SHA256 != removed.RemainingInventorySHA256 {
			return nil, problem("install_deletion_binding")
		}
	}
	want, _ := json.Marshal(expected)
	got, _ := json.Marshal(actual.inventory)
	if !bytes.Equal(want, got) {
		return nil, problem("install_environment_integrity")
	}
	return &Prepared{o, record, raw, actual}, nil
}
func validatePreparedManifest(o *Operation, r preparedRecord) error {
	if e := o.checkPreparedNames(r); e != nil {
		return e
	}
	entries := map[string]installedFile{}
	for _, item := range r.Inventory.Entries {
		if entries[item.Path].Path != "" || !privateRelative(item.Path) {
			return problem("install_inventory_invalid")
		}
		entries[item.Path] = item
	}
	engine, e := o.store.engineFiles()
	if e != nil {
		return problem("install_engine_manifest_invalid")
	}
	allowed := map[string]bool{"engine": true, "weights": true}
	addParents := func(relative string) {
		for relative != "." {
			allowed[relative] = true
			relative = path.Dir(relative)
		}
	}
	for _, f := range engine {
		relative := path.Join("engine", f.Relative)
		item := entries[relative]
		if item.Kind != "file" || item.Bytes != f.Size || item.SHA256 != f.SHA256 {
			return problem("install_engine_integrity")
		}
		addParents(relative)
	}
	for _, weight := range o.contract.Definition.Weights {
		relative := path.Join("weights", weight.Path)
		item := entries[relative]
		if item.Kind != "file" || item.Bytes != weight.Size || item.SHA256 != weight.SHA256 {
			return problem("install_weight_integrity")
		}
		addParents(relative)
	}
	for relative := range entries {
		if (relative == "weights" || strings.HasPrefix(relative, "weights/") || relative == "engine" || strings.HasPrefix(relative, "engine/")) && !allowed[relative] {
			return problem("install_unregistered_model_files")
		}
	}
	if entries["engine/"+o.contract.RequirementsRelative].SHA256 != o.contract.RequirementsSHA256 {
		return problem("install_lock_changed")
	}
	if len(o.contract.OfficialSourcePackages) > 0 && entries["extracted-source"].Kind != "directory" || len(o.contract.OfficialSourcePackages) == 0 && entries["extracted-source"].Path != "" {
		return problem("install_official_source_shape")
	}
	py := filepath.Join(o.absolute(), "environment", "bin", "python")
	if e = ownedExecutable(py, filepath.Join(o.absolute(), "extracted-python")); e != nil {
		return e
	}
	actual, e := filepath.EvalSymlinks(py)
	if e != nil {
		return problem("install_python_changed")
	}
	relative, e := filepath.Rel(o.absolute(), actual)
	if e != nil || entries[filepath.ToSlash(relative)].SHA256 != r.ExecutableSHA256 {
		return problem("install_python_integrity")
	}
	return nil
}

type verifiedGeneration struct {
	operation                *Operation
	prepared                 *Prepared
	publication              Publication
	publicationRaw, ownerRaw []byte
	deletion                 *deletionProof
}

func (g *verifiedGeneration) Close() error {
	if g == nil {
		return nil
	}
	var e error
	if g.deletion != nil {
		e = g.deletion.Close()
	}
	return errors.Join(e, g.operation.Close())
}
func (g *verifiedGeneration) check(ctx context.Context, scope Scope) error {
	if g == nil {
		return problem("install_generation_missing")
	}
	o := g.operation
	if o.closed.Load() {
		return problem("install_generation_closed")
	}
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := o.store.check(); e != nil {
		return e
	}
	named, e := o.store.root.Lstat("operation-" + o.record.OperationID)
	held, he := o.root.Stat(".")
	if e != nil || he != nil || !os.SameFile(named, o.info) || !os.SameFile(held, o.info) {
		return problem("install_generation_changed")
	}
	for name, want := range map[string][]byte{"operation.json": o.intentRaw, "publication.json": g.publicationRaw, "owner-receipt.json": g.ownerRaw} {
		raw, e := read(o.dir, name)
		if e != nil || !bytes.Equal(want, raw) {
			return problem("install_generation_receipt_changed")
		}
	}
	raw, e := readLarge(o.root, "prepared.json", maxInventoryBytes)
	if e != nil || !bytes.Equal(raw, g.prepared.raw) {
		return problem("install_prepared_changed")
	}
	if e = verifyCommandProofs(o, g.prepared.record.Commands); e != nil {
		return e
	}
	if e = o.checkPreparedNames(g.prepared.record); e != nil {
		return e
	}
	if g.deletion != nil {
		if e = g.deletion.check(ctx, scope); e != nil {
			return e
		}
	}
	return checkTreeVersions(ctx, o.root, o.absolute(), g.prepared.tree, scope)
}
func (s *Store) verifyGeneration(ctx context.Context, id, digest string, scope Scope) (*verifiedGeneration, error) {
	if !validID(id) || !validSHA(digest) {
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
	accepted := false
	defer func() {
		if !accepted {
			o.Close()
		}
	}()
	pubRaw, e := read(o.dir, "publication.json")
	type plain Publication
	var decoded plain
	if e != nil || sha(pubRaw) != digest || decode(pubRaw, &decoded) != nil {
		return nil, problem("install_publication_invalid")
	}
	p := Publication(decoded)
	if p.RootID != s.marker.ID || p.OperationID != id || p.RequestSHA256 != record.RequestSHA256 || p.ContractSHA256 != record.ContractSHA256 || p.Request != record.Request || !validSHA(p.BaseStateSHA256) || !bytes.Equal(pubRaw, p.privateJSON()) {
		return nil, problem("install_publication_binding")
	}
	ownerRaw, e := read(o.dir, "owner-receipt.json")
	var receipt OwnerReceipt
	if e != nil || decode(ownerRaw, &receipt) != nil || !receiptMatches(receipt, p) {
		return nil, problem("install_owner_receipt_invalid")
	}
	deletion, e := s.findCompletedDeletion(ctx, id, scope)
	if e != nil {
		return nil, e
	}
	deletionAccepted := false
	defer func() {
		if !deletionAccepted && deletion != nil {
			deletion.Close()
		}
	}()
	var target *removalTarget
	if deletion != nil {
		target = &deletion.target
	}
	prepared, e := readPreparedRemaining(ctx, o, p.PreparedSHA256, target, scope)
	if e != nil {
		return nil, e
	}
	g := &verifiedGeneration{o, prepared, p, pubRaw, ownerRaw, deletion}
	if e = g.check(ctx, scope); e != nil {
		return nil, e
	}
	accepted = true
	deletionAccepted = true
	return g, nil
}

// Installation is a checked, read-only view of current published artifact
// pointers. It contains no enabled setting and grants no task execution right.
// Replaced current state or changed bytes revoke it instead of silently adopting.
type Installation struct {
	store                *Store
	model                string
	stateRaw             []byte
	weights, environment *verifiedGeneration
	closed               atomic.Bool
	once                 sync.Once
	closeErr             error
}

func (*Installation) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private verified speech installation>")
}
func (*Installation) MarshalJSON() ([]byte, error) {
	return nil, problem("private_speech_installation")
}
func (i *Installation) Close() error {
	if i == nil {
		return nil
	}
	i.once.Do(func() {
		i.closed.Store(true)
		if i.weights != nil {
			i.closeErr = i.weights.Close()
		}
		if i.environment != nil && i.environment != i.weights {
			i.closeErr = errors.Join(i.closeErr, i.environment.Close())
		}
	})
	return i.closeErr
}
func readScope(authorize func(context.Context) error) Scope {
	return Scope{Check: authorize, Observe: func(Observation) error { return nil }}
}
func (s *Store) Verify(ctx context.Context, modelID string, authorize func(context.Context) error) (*Installation, error) {
	scope := readScope(authorize)
	if e := check(ctx, scope); e != nil {
		return nil, e
	}
	if e := s.CheckGate(ctx); e != nil {
		return nil, e
	}
	contract, e := s.contractFor(modelID, "install")
	if e != nil {
		return nil, problem("unsupported_local_speech_model")
	}
	state, raw, e := s.loadState()
	if e != nil {
		return nil, e
	}
	weightID, environmentID := state.Models[modelID], state.Environments[contract.EnvironmentRelative]
	if weightID == "" || environmentID == "" {
		return nil, problem("model_not_installed")
	}
	i := &Installation{store: s, model: modelID, stateRaw: raw}
	accepted := false
	defer func() {
		if !accepted {
			i.Close()
		}
	}()
	i.weights, e = s.verifyGeneration(ctx, weightID, state.History[weightID], scope)
	if e != nil {
		return nil, e
	}
	if i.weights.operation.contract.Definition.ID != modelID {
		return nil, problem("install_model_binding")
	}
	i.environment = i.weights
	if environmentID != weightID {
		i.environment, e = s.verifyGeneration(ctx, environmentID, state.History[environmentID], scope)
		if e != nil {
			return nil, e
		}
	}
	envContract := i.environment.operation.contract
	if envContract.EnvironmentRelative != contract.EnvironmentRelative || envContract.Definition.EnvironmentFamily != contract.Definition.EnvironmentFamily || envContract.Definition.EnvironmentVersion != contract.Definition.EnvironmentVersion || envContract.RequirementsSHA256 != contract.RequirementsSHA256 {
		return nil, problem("install_environment_binding")
	}
	if e = i.Check(ctx, authorize); e != nil {
		return nil, e
	}
	accepted = true
	return i, nil
}
func (i *Installation) Check(ctx context.Context, authorize func(context.Context) error) error {
	if i == nil || i.closed.Load() || i.store == nil || i.weights == nil || i.environment == nil {
		return problem("install_verification_closed")
	}
	scope := readScope(authorize)
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := i.store.CheckGate(ctx); e != nil {
		return e
	}
	_, raw, e := i.store.loadState()
	if e != nil || !bytes.Equal(raw, i.stateRaw) {
		return problem("install_current_state_changed")
	}
	if e = i.weights.check(ctx, scope); e != nil {
		return e
	}
	if i.environment != i.weights {
		return i.environment.check(ctx, scope)
	}
	return nil
}
func (i *Installation) RuntimeConfig(ctx context.Context, authorize func(context.Context) error) (localspeech.RuntimeConfig, error) {
	if e := i.Check(ctx, authorize); e != nil {
		return localspeech.RuntimeConfig{}, e
	}
	env := i.environment.operation
	definition := env.contract
	config := localspeech.RuntimeConfig{EngineRoot: filepath.Join(env.absolute(), "engine"), EnvironmentRoot: filepath.Join(env.absolute(), "environment"), InterpreterRoot: filepath.Join(env.absolute(), "extracted-python"), Executable: filepath.Join(env.absolute(), "environment", "bin", "python"), ExecutableSHA256: i.environment.prepared.record.ExecutableSHA256, ModelRoot: filepath.Join(i.weights.operation.absolute(), "weights"), ModelID: i.model}
	config.VerifyEnvironment = func(c context.Context, spec localspeech.EnvironmentSpec) error {
		if spec.EnvironmentRoot != config.EnvironmentRoot || spec.InterpreterRoot != config.InterpreterRoot || spec.Executable != config.Executable || spec.ExecutableSHA256 != config.ExecutableSHA256 || spec.Family != definition.Definition.EnvironmentFamily || spec.EnvironmentVersion != definition.Definition.EnvironmentVersion || spec.RequirementsSHA256 != definition.RequirementsSHA256 || spec.PythonArchive != definition.PythonArchive || spec.UVArchive != definition.UVArchive || spec.OfficialSource != definition.OfficialSource {
			return problem("install_environment_binding")
		}
		return i.Check(c, authorize)
	}
	return config, nil
}
