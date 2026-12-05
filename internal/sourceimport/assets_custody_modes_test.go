package sourceimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Freeze only synthetic source files. The real importer never chmods a Source.
func readonlyCustodyFixture(t *testing.T, mode uint32) (AssetsReadRequest, AssetsSnapshot, AssetsPlan, string) {
	t.Helper()
	r, old, _, file := custodySourceFixture(t, []byte("original\n"), false)
	if e := old.Close(); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(file, os.FileMode(mode)); e != nil {
		t.Fatal(e)
	}
	relative, e := filepath.Rel(r.SnapshotRoot, file)
	if e != nil {
		t.Fatal(e)
	}
	body, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	assetsRefreshFixture(t, &r, map[string]assetsManifestEntry{filepath.ToSlash(relative): {int64(len(body)), credentialsSHA(body), mode}})
	temp, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(temp, 0700)
	r.TempDir = temp
	snapshot, e := assetsTestRead(t, context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	plan, e := PlanAssetsImport(context.Background(), snapshot, AssetsPlanRequest{OwnerID: assetsOwner})
	if e != nil {
		t.Fatal(e)
	}
	var dirs []string
	filepath.WalkDir(r.SnapshotRoot, func(path string, entry os.DirEntry, e error) error {
		if e != nil {
			t.Fatal(e)
		}
		info, e := entry.Info()
		if e != nil {
			t.Fatal(e)
		}
		if entry.IsDir() {
			dirs = append(dirs, path)
		} else if e = os.Chmod(path, info.Mode().Perm()&^0222); e != nil {
			t.Fatal(e)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		info, _ := os.Stat(dirs[i])
		if e = os.Chmod(dirs[i], info.Mode().Perm()&^0222); e != nil {
			t.Fatal(e)
		}
	}
	t.Cleanup(func() {
		for _, dir := range dirs {
			os.Chmod(dir, 0700)
		}
	})
	return r, snapshot, plan, file
}
func TestFrozenOriginalModeIsExplicitExactAndFingerprintBound(t *testing.T) {
	for _, mode := range []uint32{0600, 0644} {
		t.Run(strings.TrimPrefix(os.FileMode(mode).String(), "-"), func(t *testing.T) {
			r, _, plan, _ := readonlyCustodyFixture(t, mode)
			before := plan.Summary()
			r.OriginalModePolicy = AssetsOriginalModeStripWriteBitsV1
			reader, e := BindCustodyOriginals(context.Background(), plan, r)
			if e != nil {
				t.Fatal(e)
			}
			defer reader.Close()
			target, _ := custodyDestination(t)
			p, e := reader.CopyCustodyOriginals(context.Background(), 1<<20, target)
			if e != nil || p.Submitted != 1 || p.Last.State != "committed" {
				t.Fatal("explicit frozen permission transform rejected", p, e)
			}
			alias, e := target.store.InspectAlias(context.Background(), assetsOwner, assetsOne)
			if e != nil || !bytes.Contains(alias.RawHistory, []byte(`"OriginalModePolicy":"strip-write-bits-v1"`)) {
				t.Fatal("mode declaration missing from custody FP", e)
			}
			after := plan.Summary()
			if before.Source != after.Source || before.PlanSHA256 != after.PlanSHA256 {
				t.Fatal("mode policy changed immutable Source/archive identity")
			}
		})
	}
}
func TestDefaultManifestPolicyKeepsStrictOldBytesAndMode(t *testing.T) {
	r, _, plan, _ := custodySourceFixture(t, []byte("original\n"), false)
	f := assetsTestFact(t, AssetsSnapshot{state: plan.state.snapshot}, "visual_assets", 0)
	planned := map[string]assetsCandidate{}
	for _, candidate := range plan.state.candidates {
		planned[candidate.AssetID] = candidate
	}
	before, _, _, e := plan.custodyInput(f, planned, 1<<20)
	if e != nil {
		t.Fatal(e)
	}
	for _, policy := range []string{"", AssetsOriginalModeManifest} {
		r.OriginalModePolicy = policy
		reader, e := BindCustodyOriginals(context.Background(), plan, r)
		if e != nil {
			t.Fatal(e)
		}
		if reader.state.modePolicy != "" {
			t.Fatal("manifest alias was not normalized")
		}
		current, _, _, e := plan.custodyInputMode(f, planned, 1<<20, reader.state.modePolicy)
		reader.Close()
		if e != nil || !bytes.Equal(before.RawHistory, current.RawHistory) {
			t.Fatal("default history changed", e)
		}
		expected, e := json.Marshal(struct {
			Format, PlanSHA256 string
			Source             AssetsSourceFingerprint
			AssetRow           json.RawMessage
		}{"source-assets-custody-evidence-v1", plan.state.summary.PlanSHA256, plan.state.source, before.RawAsset})
		if e != nil || !bytes.Equal(expected, before.RawHistory) {
			t.Fatal("old byte vector changed")
		}
	}
	frozen, _, p, _ := readonlyCustodyFixture(t, 0600)
	for _, policy := range []string{"", AssetsOriginalModeManifest} {
		frozen.OriginalModePolicy = policy
		reader, e := BindCustodyOriginals(context.Background(), p, frozen)
		if e != nil {
			t.Fatal(e)
		}
		target, _ := custodyDestination(t)
		_, e = reader.CopyCustodyOriginals(context.Background(), 1<<20, target)
		reader.Close()
		if e == nil || target.imports != 0 {
			t.Fatal("default silently accepted stripped mode")
		}
	}
}
func TestFrozenModeRejectsWritableWrongModeLinkAndChangedBytes(t *testing.T) {
	for _, which := range []string{"root-write", "directory-write", "file-write", "wrong-mode", "symlink", "parent-link", "bytes", "unknown-policy"} {
		t.Run(which, func(t *testing.T) {
			r, _, plan, file := readonlyCustodyFixture(t, 0600)
			r.OriginalModePolicy = AssetsOriginalModeStripWriteBitsV1
			parent := filepath.Dir(file)
			switch which {
			case "root-write":
				os.Chmod(r.SnapshotRoot, 0700)
			case "directory-write":
				os.Chmod(parent, 0700)
			case "file-write":
				os.Chmod(file, 0600)
			case "wrong-mode":
				os.Chmod(file, 0444)
			case "bytes":
				os.Chmod(file, 0600)
				os.WriteFile(file, []byte("replaced\n"), 0600)
				os.Chmod(file, 0400)
			case "unknown-policy":
				r.OriginalModePolicy = "ignore-permissions"
			case "symlink":
				os.Chmod(parent, 0700)
				os.Rename(file, file+".held")
				os.Symlink(file+".held", file)
				os.Chmod(parent, 0500)
			case "parent-link":
				above := filepath.Dir(parent)
				os.Chmod(above, 0700)
				os.Rename(parent, parent+".held")
				os.Symlink(parent+".held", parent)
				os.Chmod(above, 0500)
				t.Cleanup(func() { os.Chmod(above, 0700); os.Remove(parent); os.Rename(parent+".held", parent) })
			}
			reader, e := BindCustodyOriginals(context.Background(), plan, r)
			if e != nil {
				if which == "root-write" || which == "unknown-policy" {
					return
				}
				t.Fatal("unexpected bind failure", e)
			}
			defer reader.Close()
			target, _ := custodyDestination(t)
			_, e = reader.CopyCustodyOriginals(context.Background(), 1<<20, target)
			if e == nil || target.imports != 0 {
				t.Fatal("invalid frozen source copied", which, e)
			}
		})
	}
}
func TestReadonlyDirectoryTemporaryChmodRestoreIsDetectedAfterActualCommit(t *testing.T) {
	r, _, plan, file := readonlyCustodyFixture(t, 0600)
	r.OriginalModePolicy = AssetsOriginalModeStripWriteBitsV1
	reader, e := BindCustodyOriginals(context.Background(), plan, r)
	if e != nil {
		t.Fatal(e)
	}
	defer reader.Close()
	target, _ := custodyDestination(t)
	target.afterImport = func() {
		parent := filepath.Dir(file)
		if e := os.Chmod(parent, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.Chmod(parent, 0500); e != nil {
			t.Fatal(e)
		}
	}
	result, e := reader.CopyCustodyOriginals(context.Background(), 1<<20, target)
	if e == nil || result.Last.State != "committed" {
		t.Fatal("directory change erased real receipt or was ignored", result, e)
	}
}
func TestChangingImportedModePolicyConflictsWithoutSourceReopen(t *testing.T) {
	r, snapshot, plan, file := custodySourceFixture(t, []byte("original\n"), false)
	target, _ := custodyDestination(t)
	reader, e := BindCustodyOriginals(context.Background(), plan, r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = reader.CopyCustodyOriginals(context.Background(), 1<<20, target); e != nil {
		t.Fatal(e)
	}
	reader.Close()
	snapshot.Close()
	// Preserve the approved bytes while changing only the explicit maintenance
	// mode. Existing default receipts must not be rebound to the new policy.
	temp, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(temp, 0700)
	r.TempDir = temp
	fresh, e := assetsTestRead(t, context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	plan, e = PlanAssetsImport(context.Background(), fresh, AssetsPlanRequest{OwnerID: assetsOwner})
	if e != nil {
		t.Fatal(e)
	}
	var dirs []string
	filepath.WalkDir(r.SnapshotRoot, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			dirs = append(dirs, path)
		} else {
			info, _ := d.Info()
			os.Chmod(path, info.Mode().Perm()&^0222)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		os.Chmod(dirs[i], 0500)
	}
	t.Cleanup(func() {
		for _, dir := range dirs {
			os.Chmod(dir, 0700)
		}
	})
	// A symlink would fail if the retry tried to open this original, but the exact
	// prior-input fingerprint conflict must win before that open.
	parent := filepath.Dir(file)
	os.Chmod(parent, 0700)
	os.Rename(file, file+".held")
	os.Symlink(file+".held", file)
	os.Chmod(parent, 0500)
	r.OriginalModePolicy = AssetsOriginalModeStripWriteBitsV1
	reader, e = BindCustodyOriginals(context.Background(), plan, r)
	if e != nil {
		t.Fatal(e)
	}
	defer reader.Close()
	before := target.imports
	_, e = reader.CopyCustodyOriginals(context.Background(), 1<<20, target)
	if e == nil || !strings.Contains(e.Error(), "source input binding mismatch") || target.imports != before || errors.Is(e, ErrAssetsCustodyPending) {
		t.Fatal("policy rebound/reopened original instead of FP conflict", e)
	}
}
