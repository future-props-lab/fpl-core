package speechinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
)

// copyBuildSource uses the already verified source archive, not a directory
// existence claim. The pristine extraction remains frozen for the entire
// command sequence; only this independent private copy may acquire build output.
func (o *Operation) copyBuildSource(ctx context.Context, archive *VerifiedArtifact, scope Scope) (capturedTree, error) {
	var zero capturedTree
	if archive == nil || archive.operation != o || archive.record.Role != "source" || archive.record.Artifact != o.contract.OfficialSource {
		return zero, problem("install_build_source_binding")
	}
	if e := archive.check(); e != nil {
		return zero, e
	}
	expected, summary, e := scanTar(ctx, archive, scope)
	if e != nil {
		return zero, e
	}
	if e = archive.check(); e != nil {
		return zero, e
	}
	raw, e := readLarge(o.root, "extracted-source.json", maxInventoryBytes)
	var receipt extractionRecord
	expectedRaw, _ := json.Marshal(expected)
	if e != nil || decodeLarge(raw, &receipt) != nil || receipt.Version != 1 || receipt.OperationID != o.record.OperationID || receipt.ArtifactSHA256 != archive.record.Artifact.SHA256 || receipt.ContractSHA256 != o.record.ContractSHA256 || receipt.Phase != "extracted" || receipt.Summary != summary {
		return zero, problem("install_build_source_receipt")
	}
	actualRaw, _ := json.Marshal(receipt.Inventory)
	if !bytes.Equal(expectedRaw, actualRaw) {
		return zero, problem("install_build_source_receipt")
	}
	root, e := o.root.OpenRoot("extracted-source")
	if e != nil {
		return zero, problem("install_build_source_missing")
	}
	defer root.Close()
	info, e := root.Stat(".")
	if e != nil {
		return zero, problem("install_build_source_missing")
	}
	if e = verifyExtracted(ctx, root, expected, scope); e != nil {
		return zero, e
	}
	absolute := filepath.Join(o.absolute(), "extracted-source")
	source, e := inventoryTree(ctx, root, absolute, []string{"."}, maxExpandedBytes, scope)
	if e != nil {
		return zero, e
	}
	checkSource := func(c context.Context) error {
		if e := archive.check(); e != nil {
			return e
		}
		if e := o.check(); e != nil {
			return e
		}
		named, e := o.root.Lstat("extracted-source")
		held, he := root.Stat(".")
		if e != nil || he != nil || !os.SameFile(info, named) || !os.SameFile(info, held) {
			return problem("install_build_source_changed")
		}
		return checkTreeVersions(c, root, absolute, source, scope)
	}
	if e = availableDisk(o.absolute(), source.inventory.Bytes); e != nil {
		return zero, e
	}
	if _, e = o.copyBoundTree(ctx, root, source, "build-source", checkSource, scope); e != nil {
		return zero, e
	}
	copyRoot, e := o.root.OpenRoot("build-source")
	if e != nil {
		return zero, problem("install_build_copy_unconfirmed")
	}
	copied, e := inventoryTree(ctx, copyRoot, filepath.Join(o.absolute(), "build-source"), []string{"."}, maxExpandedBytes, scope)
	copyRoot.Close()
	if e != nil || copied.inventory.SHA256 != source.inventory.SHA256 {
		return zero, problem("install_build_copy_integrity")
	}
	if e = checkSource(ctx); e != nil {
		return zero, e
	}
	return inventoryTree(ctx, o.root, o.absolute(), []string{"build-source"}, maxExpandedBytes, scope)
}
