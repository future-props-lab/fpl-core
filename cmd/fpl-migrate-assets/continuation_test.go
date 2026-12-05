package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func legacySVGSource(t *testing.T, f *cliFixture) {
	t.Helper()
	body := []byte(`<svg width="8" height="9"><path d="M0 0h8" fill="hsl(120,100%,50%)"/></svg>`)
	path := f.source.originals[assetA2]
	if e := os.WriteFile(path, body, 0600); e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", f.approved.Read.Assets.Path)
	if e != nil {
		t.Fatal(e)
	}
	execute(t, db, `UPDATE visual_assets SET original_filename='旧图.svg',mime_type='image/svg+xml',byte_size=? WHERE id=?`, len(body), assetA2)
	db.Close()
	raw, e := os.ReadFile(f.approved.Read.Manifest.Path)
	if e != nil {
		t.Fatal(e)
	}
	var manifest map[string]json.RawMessage
	json.Unmarshal(raw, &manifest)
	var files map[string]json.RawMessage
	json.Unmarshal(manifest["files"], &files)
	entry := func(path string) sourceimport.AssetsFileEvidence {
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		rel, e := filepath.Rel(f.approved.Read.SnapshotRoot, path)
		if e != nil {
			t.Fatal(e)
		}
		files[filepath.ToSlash(rel)], _ = json.Marshal(map[string]any{"bytes": len(raw), "sha256": digest(raw), "mode": 0600})
		return sourceimport.AssetsFileEvidence{Path: path, Bytes: int64(len(raw)), SHA256: digest(raw)}
	}
	entry(path)
	f.approved.Read.Assets = entry(f.approved.Read.Assets.Path)
	manifest["files"], _ = json.Marshal(files)
	raw, _ = json.Marshal(manifest)
	os.WriteFile(f.approved.Read.Manifest.Path, raw, 0600)
	f.approved.Read.Manifest.Bytes = int64(len(raw))
	f.approved.Read.Manifest.SHA256 = digest(raw)
	os.WriteFile(f.file, encodeEvidence(f.approved), 0600)
}
func seedStrictAndRejectedSVG(t *testing.T, f cliFixture) (string, string) {
	t.Helper()
	ctx := context.Background()
	snapshot, e := sourceimport.ReadAssetsSnapshot(ctx, f.approved.Read)
	if e != nil {
		t.Fatal(e)
	}
	defer snapshot.Close()
	plan, e := sourceimport.PlanAssetsImport(ctx, snapshot, sourceimport.AssetsPlanRequest{OwnerID: ownerA})
	if e != nil {
		t.Fatal(e)
	}
	c, e := openTarget(ctx, f.target, plan.Summary().Source)
	if e != nil {
		t.Fatal(e)
	}
	defer c.close()
	if _, e = c.archive.WriteAssets(ctx, plan); e != nil {
		t.Fatal(e)
	}
	bound, e := sourceimport.BindCustodyOriginals(ctx, plan, f.approved.Read)
	if e != nil {
		t.Fatal(e)
	}
	defer bound.Close()
	var pending, fp string
	e = bound.VisitCustodyInputs(ctx, f.approved.Maximum, func(in sourceimport.AssetsCustodyInput) error {
		r := custody.ImportRequest{Owner: in.OwnerID, RequestID: in.RequestID, AssetID: in.AssetID, Filename: in.Filename, MIME: in.MIME, SHA256: in.SHA256, ByteSize: in.ByteSize, MaxBytes: in.MaxBytes, Disposition: custody.Quarantined, RawPlacement: in.RawPlacement, RawHistory: in.RawHistory, Source: custody.SourceEvidence{Revision: in.Source.Revision, ManifestSHA256: in.Source.ManifestSHA256, IdentitySHA256: in.Source.IdentitySHA256, AssetsSHA256: in.Source.AssetsSHA256, AssetRowSHA256: in.AssetRowSHA256, PlacementSHA256: digest(in.RawPlacement), HistorySHA256: digest(in.RawHistory)}}
		file, e := os.Open(f.source.originals[in.AssetID])
		if e != nil {
			return e
		}
		defer file.Close()
		receipt, e := c.custody.Import(ctx, r, file)
		if in.AssetID == assetA2 {
			if e == nil || receipt.State != "admitted" {
				t.Fatal("SVG preflight", e)
			}
			pending = receipt.RequestID
			fp = receipt.Fingerprint
			return nil
		}
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
	if pending == "" {
		t.Fatal("no synthetic pending")
	}
	return pending, fp
}
func TestCLIExplicitAuditAndSVGContinuationPreserveStrictReceipt(t *testing.T) {
	f := commandFixture(t, false)
	legacySVGSource(t, &f)
	ctx := context.Background()
	if out, code, _, _ := invoke(t, ctx, "init-target", "--evidence", f.file, "--target", f.target); code != 0 {
		t.Fatal(out.Error)
	}
	pending, fp := seedStrictAndRejectedSVG(t, f)
	out, code, stdout, stderr := invoke(t, ctx, "copy", "--evidence", f.file, "--target", f.target)
	if code == 0 || out.Copy == nil || out.Copy.SubmittedOriginals != 0 || out.Copy.LastReceiptState != "admitted" {
		t.Fatal("copy adopted pending", out.Error)
	}
	assertPrivate(t, f, stdout, stderr)
	out, code, stdout, stderr = invoke(t, ctx, "audit-unprepared", "--evidence", f.file, "--target", f.target, "--request-id", pending)
	if code != 0 || out.Audit == nil || out.Audit.Fingerprint != fp || !out.Audit.OriginalNotPrepared || out.Activated {
		t.Fatal("audit", out.Error)
	}
	assertPrivate(t, f, stdout, stderr)
	out, code, stdout, stderr = invoke(t, ctx, "resume-unprepared", "--evidence", f.file, "--target", f.target, "--request-id", pending)
	if code != 0 || out.Copy == nil || !out.Copy.OriginalsComplete || out.Copy.ExistingOriginals != 1 || out.Copy.SubmittedOriginals != 1 || out.Activated {
		t.Fatal("resume", out.Copy, out.Error)
	}
	assertPrivate(t, f, stdout, stderr)
	s, e := custody.Open(ctx, filepath.Join(f.target, "custody"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	got, e := s.ImportStatus(ctx, ownerA, pending)
	if e != nil || got.Fingerprint != fp || got.State != "committed" {
		t.Fatal("old receipt replaced", e)
	}
	db, e := sqlite.Open(ctx, filepath.Join(f.target, "custody", "custody.sqlite3"), true)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var strict, opaque int
	db.QueryRow(`SELECT count(*) FROM visual_assets WHERE media_kind<>'opaque'`).Scan(&strict)
	db.QueryRow(`SELECT count(*) FROM custody_archive_only_blobs`).Scan(&opaque)
	if strict != 1 || opaque != 1 {
		t.Fatal("strict history changed or no opaque", strict, opaque)
	}
}
func TestCLIUpgradeTargetIsExplicitAndSourceBound(t *testing.T) {
	f := commandFixture(t, false)
	ctx := context.Background()
	if _, code, _, _ := invoke(t, ctx, "init-target", "--evidence", f.file, "--target", f.target); code != 0 {
		t.Fatal("init")
	}
	db, e := sqlite.Open(ctx, filepath.Join(f.target, "custody", "custody.sqlite3"), false)
	if e != nil {
		t.Fatal(e)
	}
	execute(t, db, `DROP TABLE custody_unprepared_resumes`)
	execute(t, db, `DROP TABLE custody_archive_only_blobs`)
	execute(t, db, `DROP TABLE custody_original_validations`)
	execute(t, db, `DELETE FROM _fpl_service_schema WHERE version IN ('custody-unprepared-continuation-v1','custody-original-validations-v1')`)
	db.Close()
	if _, code, _, _ := invoke(t, ctx, "copy", "--evidence", f.file, "--target", f.target); code == 0 {
		t.Fatal("Open silently upgraded")
	}
	out, code, stdout, stderr := invoke(t, ctx, "upgrade-target", "--evidence", f.file, "--target", f.target)
	if code != 0 || !out.Upgraded || out.Activated {
		t.Fatal("explicit upgrade", out.Error)
	}
	assertPrivate(t, f, stdout, stderr)
	if _, code, _, _ := invoke(t, ctx, "copy", "--evidence", f.file, "--target", f.target); code != 0 {
		t.Fatal("upgraded copy")
	}
}

func TestCLIContinuationActualBinaryEntry(t *testing.T) {
	binary := os.Getenv("FPL_TEST_MIGRATION_CLI")
	if binary == "" {
		t.Skip("explicit isolated binary not supplied")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("explicit absolute binary")
	}
	f := commandFixture(t, false)
	legacySVGSource(t, &f)
	ctx := context.Background()
	if _, code, _, _ := invoke(t, ctx, "init-target", "--evidence", f.file, "--target", f.target); code != 0 {
		t.Fatal("init")
	}
	request, _ := seedStrictAndRejectedSVG(t, f)
	for _, command := range []string{"upgrade-target", "audit-unprepared", "resume-unprepared", "copy"} {
		args := []string{command, "--evidence", f.file, "--target", f.target}
		if command == "audit-unprepared" || command == "resume-unprepared" {
			args = append(args, "--request-id", request)
		}
		cmd := exec.Command(binary, args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "TMPDIR=" + f.approved.Read.TempDir, "GOTRACEBACK=none"}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if e := cmd.Run(); e != nil {
			t.Fatal("isolated continuation command failed", command, e)
		}
		var out output
		decoder := json.NewDecoder(&stdout)
		raw := append([]byte(nil), stdout.Bytes()...)
		if decoder.Decode(&out) != nil || decoder.Decode(new(any)) != io.EOF || !out.OK || out.Activated {
			t.Fatal("unsafe binary reply")
		}
		if command == "audit-unprepared" && (out.Audit == nil || !out.Audit.OriginalNotPrepared) {
			t.Fatal("missing negative audit")
		}
		if command == "resume-unprepared" && (out.Copy == nil || !out.Copy.OriginalsComplete) {
			t.Fatal("no continuation closure")
		}
		assertPrivate(t, f, string(raw), stderr.String())
	}
}
