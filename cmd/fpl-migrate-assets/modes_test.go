package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
)

func TestOptionalOriginalModePolicyIsStrictAndNotPartOfSourceFingerprint(t *testing.T) {
	f := commandFixture(t, false)
	raw := encodeEvidence(f.approved)
	for _, value := range []string{`""`, `"manifest"`, `"strip-write-bits-v1"`} {
		candidate := bytes.Replace(raw, []byte(`"read_request":{`), []byte(`"read_request":{"original_mode_policy":`+value+`,`), 1)
		if _, e := decodeEvidence(candidate); e != nil {
			t.Fatal("valid explicit policy", value, e)
		}
	}
	for _, value := range []string{`null`, `0`, `true`, `{}`, `[]`, `"strip-write-bits-v2"`, `"ignore-permissions"`} {
		candidate := bytes.Replace(raw, []byte(`"read_request":{`), []byte(`"read_request":{"original_mode_policy":`+value+`,`), 1)
		if _, e := decodeEvidence(candidate); e == nil {
			t.Fatal("wide policy accepted", value)
		}
	}
	duplicate := bytes.Replace(raw, []byte(`"read_request":{`), []byte(`"read_request":{"original_mode_policy":"manifest","original_mode_policy":"strip-write-bits-v1",`), 1)
	if _, e := decodeEvidence(duplicate); e == nil {
		t.Fatal("duplicate policy")
	}
	wrongCase := bytes.Replace(raw, []byte(`"read_request":{`), []byte(`"read_request":{"OriginalModePolicy":"manifest",`), 1)
	if _, e := decodeEvidence(wrongCase); e == nil {
		t.Fatal("Go default field case widened")
	}
}
func freezeCLISource(t *testing.T, root string) {
	t.Helper()
	var dirs []string
	filepath.WalkDir(root, func(path string, entry os.DirEntry, e error) error {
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
		if e := os.Chmod(dirs[i], info.Mode().Perm()&^0222); e != nil {
			t.Fatal(e)
		}
	}
	t.Cleanup(func() {
		for _, dir := range dirs {
			os.Chmod(dir, 0700)
		}
	})
}
func TestCLIExplicitReadonlyModeReusesConfirmedFactsAndBindsCustodyInput(t *testing.T) {
	f := commandFixture(t, false)
	ctx := context.Background()
	out, code, _, _ := invoke(t, ctx, "init-target", "--evidence", f.file, "--target", f.target)
	if code != 0 {
		t.Fatal(out.Error)
	}
	snapshot, e := sourceimport.ReadAssetsSnapshot(ctx, f.approved.Read)
	if e != nil {
		t.Fatal(e)
	}
	plan, e := sourceimport.PlanAssetsImport(ctx, snapshot, sourceimport.AssetsPlanRequest{OwnerID: ownerA})
	if e != nil {
		t.Fatal(e)
	}
	before := plan.Summary()
	components, e := openTarget(ctx, f.target, before.Source)
	if e != nil {
		t.Fatal(e)
	}
	receipt, e := components.archive.WriteAssets(ctx, plan)
	if e != nil {
		t.Fatal(e)
	}
	components.close()
	snapshot.Close()
	freezeCLISource(t, f.source.request.SnapshotRoot)
	// The old default remains strict and cannot silently choose the new mode.
	out, code, _, _ = invoke(t, ctx, "copy", "--evidence", f.file, "--target", f.target)
	if code == 0 || out.Copy == nil || out.Copy.SubmittedOriginals != 0 || out.Copy.OriginalsComplete {
		t.Fatal("default silently accepted frozen permissions")
	}
	f.approved.Read.OriginalModePolicy = sourceimport.AssetsOriginalModeStripWriteBitsV1
	if e = os.WriteFile(f.file, encodeEvidence(f.approved), 0600); e != nil {
		t.Fatal(e)
	}
	out, code, stdout, stderr := invoke(t, ctx, "copy", "--evidence", f.file, "--target", f.target)
	if code != 0 || out.Copy == nil || !out.Copy.OriginalsComplete || out.Copy.SubmittedOriginals != 2 || out.Copy.ArchiveKey != receipt.Key || out.Copy.ArchiveManifestSHA256 != receipt.ManifestSHA256 || out.Copy.PlanSHA256 != before.PlanSHA256 || out.Activated {
		t.Fatal("explicit frozen copy/archive reuse failed", out.Error)
	}
	assertPrivate(t, f, stdout, stderr)
	originals, e := custody.Open(ctx, filepath.Join(f.target, "custody"))
	if e != nil {
		t.Fatal(e)
	}
	defer originals.Close()
	alias, e := originals.InspectAlias(ctx, ownerA, assetA)
	if e != nil || !strings.Contains(string(alias.RawHistory), `"OriginalModePolicy":"strip-write-bits-v1"`) {
		t.Fatal("policy not bound in actual custody history", e)
	}
}
