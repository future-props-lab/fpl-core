package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func encodeEvidence(e evidence) []byte {
	f := func(f sourceimport.AssetsFileEvidence) any {
		return map[string]any{"path": f.Path, "bytes": f.Bytes, "sha256": f.SHA256}
	}
	request := map[string]any{"snapshot_root": e.Read.SnapshotRoot, "source_revision": e.Read.SourceRevision, "manifest": f(e.Read.Manifest), "identity": f(e.Read.Identity), "assets": f(e.Read.Assets), "temp_dir": e.Read.TempDir}
	if e.Read.OriginalModePolicy != "" {
		request["original_mode_policy"] = e.Read.OriginalModePolicy
	}
	raw, _ := json.Marshal(map[string]any{"version": e.Version, "owner_id": e.Owner, "maximum_bytes": e.Maximum, "read_request": request})
	return raw
}

type cliFixture struct {
	source               synthetic
	approved             evidence
	file, target, parent string
}

func commandFixture(t *testing.T, large bool) cliFixture {
	t.Helper()
	source := sourceFixture(t, large)
	source.snapshot.Close()
	parent, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(parent, 0700)
	temp := filepath.Join(parent, "metadata-temp")
	os.Mkdir(temp, 0700)
	source.request.TempDir = temp
	maximum := int64(1 << 30)
	if large {
		maximum = source.size
	}
	approved := evidence{Version: 1, Owner: ownerA, Maximum: maximum, Read: source.request}
	file := filepath.Join(parent, "approved.json")
	if e = os.WriteFile(file, encodeEvidence(approved), 0600); e != nil {
		t.Fatal(e)
	}
	return cliFixture{source, approved, file, filepath.Join(parent, "target"), parent}
}
func invoke(t *testing.T, ctx context.Context, args ...string) (output, int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(ctx, args, &stdout, &stderr)
	var out output
	decoder := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
	if e := decoder.Decode(&out); e != nil || decoder.Decode(new(any)) != io.EOF {
		t.Fatal("stdout was not one safe JSON", stdout.String(), e)
	}
	return out, code, stdout.String(), stderr.String()
}
func assertPrivate(t *testing.T, f cliFixture, streams ...string) {
	t.Helper()
	for _, stream := range streams {
		for _, private := range []string{ownerA, assetA, assetA2, f.parent, f.source.request.SnapshotRoot, "synthetic-private-token"} {
			if strings.Contains(stream, private) {
				t.Fatal("diagnostic leaked a private value")
			}
		}
	}
}
func TestCLIInspectInitCopyResumeAndNoActivation(t *testing.T) {
	f := commandFixture(t, false)
	before, e := os.ReadFile(f.source.request.Assets.Path)
	if e != nil {
		t.Fatal(e)
	}
	out, code, stdout, stderr := invoke(t, context.Background(), "inspect", "--evidence", f.file)
	if code != 0 || !out.OK || out.Plan == nil || out.Plan.Assets != 2 || out.Activated || out.Initialized || out.Copy != nil {
		t.Fatal("inspect", out.Error)
	}
	assertPrivate(t, f, stdout, stderr)
	after, _ := os.ReadFile(f.source.request.Assets.Path)
	if !bytes.Equal(before, after) {
		t.Fatal("inspect wrote source")
	}
	if _, e = os.Stat(f.target); !os.IsNotExist(e) {
		t.Fatal("inspect initialized target")
	}
	out, code, stdout, stderr = invoke(t, context.Background(), "init-target", "--evidence", f.file, "--target", f.target)
	if code != 0 || !out.OK || !out.Initialized || out.Activated {
		t.Fatal("init-target", out.Error)
	}
	assertPrivate(t, f, stdout, stderr)
	out, code, stdout, stderr = invoke(t, context.Background(), "copy", "--evidence", f.file, "--target", f.target)
	if code != 0 || out.Copy == nil || !out.Copy.OriginalsComplete || out.Copy.SubmittedOriginals != 2 || out.Activated {
		t.Fatal("copy", out.Error)
	}
	first := out.Copy.OwnerReceiptSHA256
	assertPrivate(t, f, stdout, stderr)
	for _, id := range []string{assetA, assetA2} {
		os.Remove(f.source.originals[id])
	}
	out, code, _, _ = invoke(t, context.Background(), "copy", "--evidence", f.file, "--target", f.target)
	if code != 0 || out.Copy == nil || !out.Copy.OriginalsComplete || out.Copy.SubmittedOriginals != 0 || out.Copy.ExistingOriginals != 2 || out.Copy.OwnerReceiptSHA256 != first {
		t.Fatal("resume reopened missing original", out.Error)
	}
	db, e := sqlite.Open(context.Background(), filepath.Join(f.target, "custody", "custody.sqlite3"), true)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	for table, want := range map[string]int{"custody_holds": 2, "custody_provider_projections": 0, "asset_reference_pins": 0, "asset_prepared_pins": 0, "visual_assets": 1} {
		var n int
		if e = db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); e != nil || n != want {
			t.Fatal("scope/hold closure", table, n, e)
		}
	}
	out, code, _, _ = invoke(t, context.Background(), "init-target", "--evidence", f.file, "--target", f.target)
	if code == 0 || out.Error == nil || out.Error.Code != "target_exists" {
		t.Fatal("adopted existing root")
	}
}
func TestEvidenceStrictFieldsDuplicatesCaseNumbersAndPrivateFiles(t *testing.T) {
	f := commandFixture(t, false)
	valid := encodeEvidence(f.approved)
	for _, raw := range [][]byte{
		append(append([]byte(nil), valid...), []byte(` {"another":1}`)...),
		[]byte(strings.Replace(string(valid), `"version":1`, `"Version":1`, 1)),
		[]byte(strings.Replace(string(valid), `"version":1`, `"version":1,"version":1`, 1)),
		[]byte(strings.Replace(string(valid), `"read_request":{`, `"read_request":{"SnapshotRoot":"synthetic-private-token",`, 1)),
		[]byte(strings.Replace(string(valid), `"maximum_bytes":1073741824`, `"maximum_bytes":"1073741824"`, 1)),
		[]byte(strings.Replace(string(valid), `"maximum_bytes":1073741824`, `"maximum_bytes":1073741824.0`, 1)),
		[]byte(strings.Replace(string(valid), `"owner_id":`, `"token":"synthetic-private-token","owner_id":`, 1)),
	} {
		if _, e := decodeEvidence(raw); e == nil {
			t.Fatal("wide/duplicate evidence accepted")
		}
		os.WriteFile(f.file, raw, 0600)
		out, code, stdout, stderr := invoke(t, context.Background(), "inspect", "--evidence", f.file)
		if code == 0 || out.Error == nil {
			t.Fatal("invalid evidence inspected")
		}
		assertPrivate(t, f, stdout, stderr)
	}
	os.WriteFile(f.file, valid, 0644)
	os.Chmod(f.file, 0644)
	if _, e := readEvidence(context.Background(), f.file); e == nil {
		t.Fatal("public evidence accepted")
	}
	os.Chmod(f.file, 0600)
	if e := os.Rename(f.file, f.file+".held"); e != nil {
		t.Fatal(e)
	}
	os.Symlink(f.file+".held", f.file)
	if _, e := readEvidence(context.Background(), f.file); e == nil {
		t.Fatal("evidence symlink accepted")
	}
	os.Remove(f.file)
	os.Rename(f.file+".held", f.file)
	huge := bytes.Repeat([]byte{' '}, evidenceLimit+1)
	os.WriteFile(f.file, huge, 0600)
	if _, e := readEvidence(context.Background(), f.file); e == nil {
		t.Fatal("unbounded evidence accepted")
	}
}
func TestSourceTargetTempOverlapAndSymlinkAncestorsRefused(t *testing.T) {
	f := commandFixture(t, false)
	for _, target := range []string{f.source.request.SnapshotRoot, filepath.Join(f.source.request.SnapshotRoot, "new"), filepath.Dir(f.source.request.SnapshotRoot), f.approved.Read.TempDir, filepath.Join(f.approved.Read.TempDir, "new"), "relative-target"} {
		out, code, _, _ := invoke(t, context.Background(), "init-target", "--evidence", f.file, "--target", target)
		if code == 0 || out.Error == nil {
			t.Fatal("overlap/relative target accepted")
		}
	}
	linked := filepath.Join(f.parent, "linked-parent")
	actual := filepath.Join(f.parent, "real-parent")
	os.Mkdir(actual, 0700)
	os.Symlink(actual, linked)
	if out, code, _, _ := invoke(t, context.Background(), "init-target", "--evidence", f.file, "--target", filepath.Join(linked, "new")); code == 0 || out.Error == nil {
		t.Fatal("symlink target ancestor accepted")
	}
	raw := f.approved
	raw.Read.TempDir = f.source.request.SnapshotRoot
	os.WriteFile(f.file, encodeEvidence(raw), 0600)
	if _, e := readEvidence(context.Background(), f.file); e == nil {
		t.Fatal("Source used as writable metadata temp")
	}
}
func TestBadTargetMarkerComponentsSourceBindingAndPartialRootsNotAdopted(t *testing.T) {
	for _, which := range []string{"empty", "marker", "component", "source", "unknown-entry"} {
		t.Run(which, func(t *testing.T) {
			f := commandFixture(t, false)
			if which == "empty" {
				os.Mkdir(f.target, 0700)
			} else {
				out, code, _, _ := invoke(t, context.Background(), "init-target", "--evidence", f.file, "--target", f.target)
				if code != 0 {
					t.Fatal(out.Error)
				}
				switch which {
				case "marker":
					os.WriteFile(filepath.Join(f.target, targetMarker), []byte(`{"version":1,"token":"synthetic-private-token"}`), 0600)
				case "component":
					os.Rename(filepath.Join(f.target, "custody"), filepath.Join(f.parent, "saved-component"))
				case "source":
					raw, _ := os.ReadFile(filepath.Join(f.target, targetMarker))
					m, e := decodeMarker(raw)
					if e != nil {
						t.Fatal(e)
					}
					m.Source.AssetsSHA256 = strings.Repeat("0", 64)
					raw, _ = json.Marshal(m)
					os.WriteFile(filepath.Join(f.target, targetMarker), raw, 0600)
				case "unknown-entry":
					os.WriteFile(filepath.Join(f.target, "unknown"), []byte("synthetic-private-token"), 0600)
				}
			}
			out, code, stdout, stderr := invoke(t, context.Background(), "copy", "--evidence", f.file, "--target", f.target)
			if code == 0 || out.OK || out.Error == nil || out.Error.Code != "target_invalid" {
				t.Fatal("bad root adopted", out.Error)
			}
			assertPrivate(t, f, stdout, stderr)
			if _, code, _, _ := invoke(t, context.Background(), "init-target", "--evidence", f.file, "--target", f.target); code == 0 {
				t.Fatal("bad partial root overwritten")
			}
		})
	}
}
func TestCommandCancellationAndArgumentsAlwaysSafeJSON(t *testing.T) {
	f := commandFixture(t, false)
	for _, args := range [][]string{nil, {"synthetic-private-token"}, {"inspect"}, {"copy", "--evidence", f.file}, {"inspect", "--evidence", f.file, "--owner", "synthetic-private-token"}, {"inspect", "--evidence", f.file, "extra-private"}} {
		out, code, stdout, stderr := invoke(t, context.Background(), args...)
		if code == 0 || out.Error == nil {
			t.Fatal("ambiguous flags accepted")
		}
		assertPrivate(t, f, stdout, stderr)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, code, _, _ := invoke(t, ctx, "copy", "--evidence", f.file, "--target", f.target)
	if code == 0 || out.Error == nil || out.Error.Code != "maintenance_cancelled" {
		t.Fatal("cancel not distinguished", out.Error)
	}
	if _, e := os.Stat(f.target); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("cancel initialized target")
	}
}
func TestCLI257MiBExplicitLimitAndFullCopy(t *testing.T) {
	if testing.Short() {
		t.Skip("large synthetic CLI copy")
	}
	f := commandFixture(t, true)
	out, code, _, _ := invoke(t, context.Background(), "init-target", "--evidence", f.file, "--target", f.target)
	if code != 0 {
		t.Fatal(out.Error)
	}
	out, code, _, _ = invoke(t, context.Background(), "copy", "--evidence", f.file, "--target", f.target)
	if code != 0 || out.Copy == nil || !out.Copy.OriginalsComplete || out.Copy.SubmittedOriginals != 1 {
		t.Fatal("large maintenance cap narrowed", out.Error)
	}
	db, e := sqlite.Open(context.Background(), filepath.Join(f.target, "custody", "custody.sqlite3"), true)
	if e != nil {
		t.Fatal(e)
	}
	var key string
	var size int64
	if e = db.QueryRow("SELECT storage_key,byte_size FROM visual_assets").Scan(&key, &size); e != nil {
		t.Fatal(e)
	}
	db.Close()
	var path string
	filepath.WalkDir(filepath.Join(f.target, "custody", "objects"), func(p string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() && d.Name() == key {
			path = p
		}
		return e
	})
	file, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	h := newDigest()
	n, e := io.CopyBuffer(h, file, make([]byte, 64<<10))
	if e != nil || n != f.source.size || size != f.source.size || hashString(h) != f.source.sha {
		t.Fatal("CLI large original bytes changed", e)
	}
}

func TestActualBinaryEntryUsesOnlyExplicitEvidenceAndTarget(t *testing.T) {
	binary := os.Getenv("FPL_TEST_MIGRATION_CLI")
	if binary == "" {
		t.Skip("explicit isolated binary not supplied")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("binary path must be explicit")
	}
	f := commandFixture(t, false)
	for _, args := range [][]string{{"inspect", "--evidence", f.file}, {"init-target", "--evidence", f.file, "--target", f.target}, {"copy", "--evidence", f.file, "--target", f.target}} {
		cmd := exec.Command(binary, args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "TMPDIR=" + f.approved.Read.TempDir, "GOTRACEBACK=none"}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if e := cmd.Run(); e != nil {
			t.Fatal("isolated binary failed", args[0], e, stderr.String())
		}
		var out output
		d := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
		if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF || !out.OK || out.Activated {
			t.Fatal("unsafe binary output")
		}
		assertPrivate(t, f, stdout.String(), stderr.String())
	}
}
