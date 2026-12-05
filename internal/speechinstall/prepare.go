package speechinstall

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"
)

// PreparationOptions selects explicit already-approved sources. Neither this
// value nor DependencyPolicy replaces the original owner's Scope.Check.
type PreparationOptions struct {
	EngineRoot       string
	DependencyPolicy DependencyPolicy
	OfflineCache     *DependencyCache
	Existing         *Installation
}
type PreparationProof struct {
	OperationID, RequestSHA256, ContractSHA256, PreparedSHA256, InventorySHA256 string
	Bytes                                                                       int64
}
type preparedRecord struct {
	Version             int               `json:"version"`
	RootID              string            `json:"root_id"`
	OperationID         string            `json:"operation_id"`
	RequestSHA256       string            `json:"request_sha256"`
	ContractSHA256      string            `json:"contract_sha256"`
	DependencyPolicy    DependencyPolicy  `json:"dependency_policy"`
	ApprovedCacheSHA256 string            `json:"approved_cache_sha256,omitempty"`
	Inventory           fileInventory     `json:"inventory"`
	Commands            map[string]string `json:"commands"`
	ExecutableSHA256    string            `json:"executable_sha256"`
}

// Prepared is a privately staged generation with actual command exit proofs.
// It is not an Installation, enabled-model config, or a permission to execute.
type Prepared struct {
	operation *Operation
	record    preparedRecord
	raw       []byte
	tree      capturedTree
}

func (*Prepared) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private prepared speech installation>") }
func (*Prepared) MarshalJSON() ([]byte, error) { return nil, problem("private_prepared_installation") }
func (p *Prepared) Proof(ctx context.Context, scope Scope) (PreparationProof, error) {
	if e := p.check(ctx, scope); e != nil {
		return PreparationProof{}, e
	}
	r := p.record
	return PreparationProof{r.OperationID, r.RequestSHA256, r.ContractSHA256, sha(p.raw), r.Inventory.SHA256, r.Inventory.Bytes}, nil
}
func (p *Prepared) check(ctx context.Context, scope Scope) error {
	if p == nil || p.operation == nil || len(p.raw) == 0 {
		return problem("install_prepared_missing")
	}
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := p.operation.check(); e != nil {
		return e
	}
	raw, e := readLarge(p.operation.root, "prepared.json", maxInventoryBytes)
	if e != nil || string(raw) != string(p.raw) {
		return problem("install_prepared_changed")
	}
	if e = checkTreeVersions(ctx, p.operation.root, p.operation.absolute(), p.tree, scope); e != nil {
		return e
	}
	if e = p.operation.checkPreparedNames(p.record); e != nil {
		return e
	}
	return verifyCommandProofs(p.operation, p.record.Commands)
}
func (o *Operation) absolute() string {
	return filepath.Join(o.store.path, "operation-"+o.record.OperationID)
}

// Prepare performs explicit installation in this operation's new private
// generation. It never starts a runtime worker or writes business settings.
// Repair requires an existing verified publication and never fetches weights.
func (o *Operation) Prepare(ctx context.Context, options PreparationOptions, source ArtifactSource, scope Scope) (*Prepared, error) {
	if o == nil || !oneOf(o.contract.Action, "install", "repair") {
		return nil, problem("install_prepare_action_requires_existing_publication")
	}
	if !options.DependencyPolicy.valid() || options.DependencyPolicy == ApprovedOfflineCache && options.OfflineCache == nil || options.DependencyPolicy == SourcePinnedPyPI && options.OfflineCache != nil {
		return nil, problem("install_dependency_policy_required")
	}
	if e := check(ctx, scope); e != nil {
		return nil, e
	}
	if e := o.check(); e != nil {
		return nil, e
	}
	if o.contract.Action == "repair" {
		if e := options.Existing.checkForRepair(ctx, o, scope); e != nil {
			return nil, e
		}
	} else if options.Existing != nil {
		return nil, problem("install_unexpected_existing_publication")
	}
	if !o.store.platform() {
		return nil, problem("unsupported_platform")
	}
	if !o.preparing.CompareAndSwap(false, true) {
		return nil, problem("install_prepare_already_issued")
	}
	defer close(o.prepareDone)
	ctx, cancelPrepare := context.WithCancel(ctx)
	defer cancelPrepare()
	stopCancel := context.AfterFunc(o.life, cancelPrepare)
	defer stopCancel()
	if e := o.check(); e != nil {
		return nil, e
	}

	if e := availableDisk(o.absolute(), o.contract.Definition.RequiredDiskBytes); e != nil {
		return nil, e
	}
	raw, _ := json.Marshal(struct {
		Version int              `json:"version"`
		Policy  DependencyPolicy `json:"dependency_policy"`
	}{1, options.DependencyPolicy})
	if e := exclusive(o.root, "prepare-issued.json", raw); e != nil {
		return nil, problem("install_prepare_already_issued")
	}
	engine, e := o.copyEngine(ctx, options.EngineRoot, scope)
	if e != nil {
		return nil, e
	}
	defer engine.Close()
	for _, name := range []string{"maintenance-home", "maintenance-tmp", "maintenance-cache"} {
		if e = o.root.Mkdir(name, 0700); e != nil {
			return nil, problem("install_private_directory_exists")
		}
	}
	cacheSHA := ""
	if options.DependencyPolicy == ApprovedOfflineCache {
		cacheSHA, e = o.copyCache(ctx, options.OfflineCache, scope)
	} else {
		e = o.root.Mkdir("dependency-cache", 0700)
	}
	if e != nil {
		return nil, e
	}
	roles := []string{"python", "uv"}
	if len(o.contract.OfficialSourcePackages) > 0 {
		roles = append(roles, "source")
	}
	var archives []*VerifiedArtifact
	var sourceArchive *VerifiedArtifact
	for _, role := range roles {
		artifact, e := o.StageArtifact(ctx, role, source, scope)
		if artifact != nil {
			defer artifact.Close()
		}
		if e != nil {
			return nil, e
		}
		archives = append(archives, artifact)
		if role == "source" {
			sourceArchive = artifact
		}
		if _, e = o.ExtractTar(ctx, artifact, scope); e != nil {
			return nil, e
		}
	}
	if o.contract.Action == "repair" {
		e = o.copyExistingWeights(ctx, options.Existing, scope)
	} else {
		e = o.stageWeights(ctx, source, scope)
	}
	if e != nil {
		return nil, e
	}
	prefixes := []string{"engine", "extracted-python", "extracted-uv", "weights"}
	if len(roles) == 3 {
		prefixes = append(prefixes, "extracted-source")
	}
	fixed, e := inventoryTree(ctx, o.root, o.absolute(), prefixes, o.inventoryLimit(), scope)
	if e != nil {
		return nil, e
	}
	var buildTree capturedTree
	buildMutable := false
	if sourceArchive != nil {
		buildTree, e = o.copyBuildSource(ctx, sourceArchive, scope)
		if e != nil {
			return nil, e
		}
	}
	py := filepath.Join(o.absolute(), "extracted-python", "python", "bin", "python3")
	uv := filepath.Join(o.absolute(), "extracted-uv", "uv-aarch64-apple-darwin", "uv")
	envRoot := filepath.Join(o.absolute(), "environment")
	venvPython := filepath.Join(envRoot, "bin", "python")
	if e = ownedExecutable(py, filepath.Join(o.absolute(), "extracted-python")); e != nil {
		return nil, e
	}
	if e = ownedExecutable(uv, filepath.Join(o.absolute(), "extracted-uv")); e != nil {
		return nil, e
	}
	environment := fixedEnvironment(o.absolute(), options.DependencyPolicy)
	commonCheck := func(c context.Context) error {
		for _, archive := range archives {
			if e := archive.check(); e != nil {
				return e
			}
		}
		if sourceArchive != nil {
			named, err := o.root.Lstat("build-source")
			if err != nil || !os.SameFile(named, buildTree.versions["build-source"]) {
				return problem("install_build_source_changed")
			}
		}
		if sourceArchive != nil && !buildMutable {
			if e := checkTreeVersions(c, o.root, o.absolute(), buildTree, scope); e != nil {
				return e
			}
		}
		if e := engine.check(); e != nil {
			return e
		}
		return checkTreeVersions(c, o.root, o.absolute(), fixed, scope)
	}
	commandCheck := func(c context.Context) error {
		if e := commonCheck(c); e != nil {
			return e
		}
		return ownedExecutable(venvPython, filepath.Join(o.absolute(), "extracted-python"))
	}
	specs := []commandSpec{{Step: "venv", Executable: uv, Args: []string{"venv", "--python", py, envRoot}, Env: environment, Timeout: 900 * time.Second, Check: commonCheck}}
	args := []string{"pip", "sync", "--python", venvPython, "--require-hashes", "--default-index", "https://pypi.org/simple"}
	if o.contract.OnlyBinaryDependencies {
		args = append(args, "--only-binary", ":all:")
	}
	if options.DependencyPolicy == ApprovedOfflineCache {
		args = append(args, "--offline")
	}
	args = append(args, filepath.Join(o.absolute(), "engine", filepath.FromSlash(o.contract.RequirementsRelative)))
	specs = append(specs, commandSpec{"dependencies", uv, args, environment, time.Duration(o.contract.DependencyTimeoutSeconds) * time.Second, commandCheck})
	if len(o.contract.OfficialSourcePackages) > 0 {
		sourceRoot, e := o.officialSourceRoot()
		if e != nil {
			return nil, e
		}
		args = []string{"pip", "install", "--python", venvPython, "--no-deps", "--no-build-isolation", "--default-index", "https://pypi.org/simple"}
		if options.DependencyPolicy == ApprovedOfflineCache {
			args = append(args, "--offline")
		}
		for _, pkg := range o.contract.OfficialSourcePackages {
			if !privateRelative(pkg) {
				return nil, problem("install_source_package_invalid")
			}
			args = append(args, filepath.Join(sourceRoot, filepath.FromSlash(pkg)))
		}
		specs = append(specs, commandSpec{"official_packages", uv, args, environment, 900 * time.Second, commandCheck})
	}
	imports := "import mlx.core, mlx_audio, soundfile"
	if o.contract.Definition.EnvironmentFamily == "zonos" {
		imports = "from zonos3_mlx.engine import Engine; from zonos3_mlx.scheduler import Scheduler"
	}
	specs = append(specs, commandSpec{"dependency_check", venvPython, []string{"-I", "-B", "-c", imports}, environment, 900 * time.Second, commandCheck}, commandSpec{"model_check", venvPython, []string{"-I", "-B", filepath.Join(o.absolute(), "engine", o.contract.Definition.EnvironmentFamily, "worker.py"), "--check", filepath.Join(o.absolute(), "weights")}, environment, time.Duration(o.contract.ModelSelfTestTimeoutSeconds) * time.Second, commandCheck})
	commands := map[string]string{}
	for _, spec := range specs {
		if spec.Step == "official_packages" {
			if e = commonCheck(ctx); e != nil {
				return nil, e
			}
			buildMutable = true
		}
		if _, e = o.command(ctx, spec, scope); e != nil {
			return nil, e
		}
		if spec.Step == "official_packages" {
			built, err := inventoryTree(ctx, o.root, o.absolute(), []string{"build-source"}, maxExpandedBytes, scope)
			if err != nil {
				return nil, err
			}
			if !os.SameFile(buildTree.versions["build-source"], built.versions["build-source"]) {
				return nil, problem("install_build_source_changed")
			}
			buildTree = built
			buildMutable = false
			if e = commonCheck(ctx); e != nil {
				return nil, e
			}
		}
		raw, e := read(o.dir, "command-"+spec.Step+".json")
		if e != nil {
			return nil, problem("install_command_receipt_missing")
		}
		commands[spec.Step] = sha(raw)
	}
	if e = check(ctx, scope); e != nil {
		return nil, e
	}
	if e = o.root.Chmod("environment", 0700); e != nil {
		return nil, problem("install_environment_permissions")
	}
	if e = commonCheck(ctx); e != nil {
		return nil, e
	}
	if sourceArchive != nil {
		prefixes = append(prefixes, "build-source")
	}
	prefixes = append(prefixes, "environment")
	inventory, e := inventoryTree(ctx, o.root, o.absolute(), prefixes, o.inventoryLimit(), scope)
	if e != nil {
		return nil, e
	}
	if e = syncTreeDirectories(o.root, inventory.inventory); e != nil {
		return nil, e
	}
	// A new final inventory cannot bless changes to any already frozen input.
	if e = commonCheck(ctx); e != nil {
		return nil, e
	}
	pythonResolved, e := filepath.EvalSymlinks(venvPython)
	if e != nil {
		return nil, problem("install_python_changed")
	}
	pythonRelative, e := filepath.Rel(o.absolute(), pythonResolved)
	if e != nil {
		return nil, problem("install_python_changed")
	}
	pythonSHA := ""
	for _, entry := range inventory.inventory.Entries {
		if entry.Path == filepath.ToSlash(pythonRelative) && entry.Kind == "file" {
			pythonSHA = entry.SHA256
		}
	}
	if !validSHA(pythonSHA) {
		return nil, problem("install_python_untracked")
	}
	record := preparedRecord{1, o.store.marker.ID, o.record.OperationID, o.record.RequestSHA256, o.record.ContractSHA256, options.DependencyPolicy, cacheSHA, inventory.inventory, commands, pythonSHA}
	raw, e = json.Marshal(record)
	if e != nil || len(raw) > maxInventoryBytes {
		return nil, problem("install_prepared_capacity")
	}
	if e = exclusive(o.root, "prepared.json", raw); e != nil {
		return nil, problem("install_prepared_unconfirmed")
	}
	result := &Prepared{o, record, raw, inventory}
	// Receipt first: a late observer or authority error must not erase actual
	// complete bytes and true waited self-test exits, and never permits publish.
	if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "prepared", ArtifactSHA256: sha(raw), Bytes: inventory.inventory.Bytes}); e != nil {
		return result, problem("install_observation_unconfirmed")
	}
	if e = result.check(ctx, scope); e != nil {
		return result, e
	}
	return result, nil
}
func (o *Operation) inventoryLimit() int64 {
	limit := o.contract.Definition.RequiredDiskBytes
	if limit <= 0 || limit > 64<<30 {
		return 0
	}
	return limit
}
func (o *Operation) stageWeights(ctx context.Context, source ArtifactSource, scope Scope) error {
	if e := o.root.Mkdir("weights", 0700); e != nil {
		return problem("install_weights_exist")
	}
	seen := map[string]bool{}
	for _, weight := range o.contract.Definition.Weights {
		if !privateRelative(weight.Path) || seen[archiveFold(weight.Path)] {
			return problem("install_weight_path_invalid")
		}
		seen[archiveFold(weight.Path)] = true
		a, e := o.StageArtifact(ctx, "weight:"+weight.Path, source, scope)
		if a != nil {
			defer a.Close()
		}
		if e != nil {
			return e
		}
		if e = a.check(); e != nil {
			return e
		}
		relative := path.Join("weights", weight.Path)
		if e = o.root.MkdirAll(path.Dir(relative), 0700); e != nil {
			return problem("install_weight_write_unconfirmed")
		}
		out, e := o.root.OpenFile(relative, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return problem("install_weight_write_unconfirmed")
		}
		digest, ce := copyHash(ctx, io.NewSectionReader(a.file, 0, weight.Size), out, weight.Size, scope)
		se := out.Sync()
		cl := out.Close()
		if ce != nil || se != nil || cl != nil || digest != weight.SHA256 {
			return problem("install_weight_integrity")
		}
		if e = a.check(); e != nil {
			return e
		}
	}
	if len(seen) == 0 {
		return problem("install_weights_missing")
	}
	return syncRoot(o.root)
}
func ownedExecutable(executable, root string) error {
	actual, e := filepath.EvalSymlinks(executable)
	if e != nil || !inside(root, actual) {
		return problem("install_executable_outside_distribution")
	}
	info, e := os.Stat(actual)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return problem("install_executable_invalid")
	}
	return nil
}
func (o *Operation) officialSourceRoot() (string, error) {
	root, e := o.root.Open("build-source")
	if e != nil {
		return "", problem("install_official_source_missing")
	}
	defer root.Close()
	names, e := root.Readdirnames(3)
	if e != nil && e != io.EOF || len(names) != 1 || !privateRelative(names[0]) {
		return "", problem("install_official_source_shape")
	}
	candidate := filepath.Join(o.absolute(), "build-source", names[0])
	for _, pkg := range o.contract.OfficialSourcePackages {
		if !privateRelative(pkg) {
			return "", problem("install_official_source_shape")
		}
		f, e := openCodeFile(o.root, path.Join("build-source", names[0], pkg, "pyproject.toml"))
		if e != nil {
			return "", problem("install_official_source_shape")
		}
		f.Close()
	}
	return candidate, nil
}
func readLarge(root *os.Root, name string, limit int64) ([]byte, error) {
	f, e := openCodeFile(root, name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || info.Mode().Perm() != 0600 || info.Size() > limit {
		return nil, problem("install_record_invalid")
	}
	raw, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(raw)) > limit {
		return nil, problem("install_record_invalid")
	}
	return raw, nil
}
func verifyCommandProofs(o *Operation, hashes map[string]string) error {
	required := []string{"venv", "dependencies", "dependency_check", "model_check"}
	if len(o.contract.OfficialSourcePackages) > 0 {
		required = append(required, "official_packages")
	}
	sort.Strings(required)
	if len(hashes) != len(required) {
		return problem("install_command_proof_incomplete")
	}
	for _, name := range required {
		raw, e := read(o.dir, "command-"+name+".json")
		var proof commandProof
		if e != nil || sha(raw) != hashes[name] || decode(raw, &proof) != nil || proof.Version != 1 || proof.OperationID != o.record.OperationID || proof.Step != name || proof.Phase != "confirmed" || !proof.Attempted || proof.ExitCode == nil || *proof.ExitCode != 0 || proof.CleanupUnconfirmed || !validSHA(proof.ExecutableSHA256) || !validSHA(proof.ArgumentsSHA256) || !validSHA(proof.EnvironmentSHA256) || !validSHA(proof.OutputSHA256) || proof.OutputBytes < 0 || proof.OutputBytes > commandOutputLimit {
			return problem("install_command_proof_invalid")
		}
	}
	return nil
}
