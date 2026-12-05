package speechinstall

import (
	"io"
)

// Only named installer artifacts/control files and explicitly isolated mutable
// maintenance caches are allowed at the generation top level. Runtime files
// beneath every executable root are covered by the complete inventory.
func (o *Operation) checkGenerationNames() error {
	allowed := map[string]bool{"operation.json": true, "prepare-issued.json": true, "prepared.json": true, "engine": true, "environment": true, "weights": true, "extracted-python": true, "extracted-uv": true, "extracted-python.json": true, "extracted-uv.json": true, "maintenance-home": true, "maintenance-tmp": true, "maintenance-cache": true, "dependency-cache": true, "owner-commit-issued.json": true, "owner-receipt.json": true, "publication.json": true}

	roles := []string{"python", "uv"}
	if len(o.contract.OfficialSourcePackages) > 0 {
		roles = append(roles, "source")
		allowed["extracted-source"] = true
		allowed["extracted-source.json"] = true
	}
	if o.contract.Action == "install" {
		for _, weight := range o.contract.Definition.Weights {
			roles = append(roles, "weight:"+weight.Path)
		}
	}
	for _, role := range roles {
		token := "artifact-" + sha([]byte(role))
		allowed[token] = true
		allowed[token+".json"] = true
	}
	for _, step := range []string{"venv", "dependencies", "dependency_check", "model_check"} {
		allowed["command-"+step+".json"] = true
	}
	if len(o.contract.OfficialSourcePackages) > 0 {
		allowed["command-official_packages.json"] = true
	}
	if o.record.Request.Action == "uninstall" {
		allowed = map[string]bool{"operation.json": true, "removal-plan.json": true, "deletion-progress.json": true, "deletion-results.json": true, "owner-commit-issued.json": true, "owner-receipt.json": true, "publication.json": true}
	}
	dir, e := o.root.Open(".")
	if e != nil {
		return problem("install_generation_changed")
	}
	defer dir.Close()
	count := 0
	for {
		names, e := dir.Readdirnames(128)
		count += len(names)
		if count > len(allowed) {
			return problem("install_generation_unknown_files")
		}
		for _, name := range names {
			if !allowed[name] {
				return problem("install_generation_unknown_files")
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return problem("install_generation_changed")
		}
	}
	return nil
}
