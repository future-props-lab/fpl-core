package custody

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

func legacySVG() []byte {
	return []byte(`<svg width="8" height="9"><path d="M0 0h8" fill="hsl(120,100%,50%)"/></svg>`)
}
func svgRequest() ImportRequest {
	r := request(legacySVG())
	r.Filename = "旧图.svg"
	r.MIME = "image/svg+xml"
	r.Disposition = Quarantined
	return r
}
func assertOpaqueBytes(t *testing.T, s *Store, r ImportRequest) {
	t.Helper()
	var id, kind, mime string
	if e := s.db.QueryRow(`SELECT b.asset_id,v.media_kind,v.mime_type FROM custody_blobs b JOIN visual_assets v ON v.id=b.asset_id WHERE b.owner=? AND b.sha256=?`, r.Owner, r.SHA256).Scan(&id, &kind, &mime); e != nil {
		t.Fatal(e)
	}
	if kind != "opaque" || mime != "application/octet-stream" {
		t.Fatal("not opaque")
	}
	f, _, e := s.originals.Content(background, r.Owner, id)
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(f)
	f.Close()
	if e != nil || !bytes.Equal(body, legacySVG()) {
		t.Fatal("changed immutable SVG")
	}
	a, e := s.InspectAlias(background, r.Owner, r.AssetID)
	if e != nil || a.Filename != r.Filename || a.MIME != r.MIME || !bytes.Equal(a.RawHistory, r.RawHistory) {
		t.Fatal("alias changed", e)
	}
}
func TestQuarantineOpaqueCannotProjectOrReadEvenWithAllGatesAllowing(t *testing.T) {
	s, _ := fixture(t)
	r := svgRequest()
	got, e := s.ImportQuarantined(background, r, source(t, legacySVG()))
	if e != nil || got.State != "committed" {
		t.Fatal(got, e)
	}
	assertOpaqueBytes(t, s, r)
	port, _ := s.Provider(r.Owner, visualApp, allowProvider)
	if _, e = port.Project(background, projectionRequest(r)); e == nil {
		t.Fatal("opaque projected")
	}
	// The independent immutable policy survives incidental physical metadata drift.
	mustExec(t, s, `UPDATE visual_assets SET media_kind='image'`)
	if _, e = port.Project(background, projectionRequest(r)); e == nil {
		t.Fatal("Kind drift bypassed durable archive policy")
	}
	// Corrupt/legacy external projection cannot bypass the independent reader gate.
	p := Projection{Owner: r.Owner, Application: visualApp, ProjectionRequest: projectionRequest(r)}
	raw, sha, _ := p.binding()
	_, e = s.db.Exec(`INSERT INTO custody_provider_projections(owner,application,asset_id,resource_kind,resource_id,resource_revision,mode,provider_receipt_sha256,plan_sha256,binding_sha256,binding)VALUES(?,?,?,?,?,?,?,?,?,?,?)`, p.Owner, p.Application, p.AssetID, p.ResourceKind, p.ResourceID, p.ResourceRevision, p.Mode, p.ProviderReceiptSHA256, p.PlanSHA256, sha, raw)
	if e != nil {
		t.Fatal(e)
	}
	reader := scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{})
	if f, _, e := reader.Open(background, readRequest(p)); e == nil || f != nil {
		t.Fatal("opaque preview allowed")
	}
	if countRows(t, s, "asset_reference_pins") != 0 || countRows(t, s, "custody_holds") != 1 {
		t.Fatal("archive granted scope")
	}
}
func TestUnpreparedSVGExplicitContinuationKeepsOriginalRequestAndOneLease(t *testing.T) {
	s, root := fixture(t)
	r := svgRequest()
	old, e := s.Import(background, r, source(t, legacySVG()))
	if e == nil || old.State != "admitted" {
		t.Fatal(old, e)
	}
	retry, e := s.ImportQuarantined(background, r, nil)
	if e != nil || retry.State != "admitted" {
		t.Fatal("ordinary retry obtained copy", e)
	}
	p, e := s.AuditUnprepared(background, r.Owner, r.RequestID)
	if e != nil || p.Fingerprint() != old.Fingerprint {
		t.Fatal(e)
	}
	if _, e = s.AuditUnprepared(background, r.Owner, r.RequestID); e == nil {
		t.Fatal("duplicate live permit")
	}
	got, e := s.ResumeUnprepared(background, p, r, source(t, legacySVG()))
	if e != nil || got.State != "committed" || got.Fingerprint != old.Fingerprint {
		t.Fatal(got, e)
	}
	if _, e = s.ResumeUnprepared(background, p, r, nil); e == nil {
		t.Fatal("permit replay")
	}
	p.Close()
	assertOpaqueBytes(t, s, r)
	s.Close()
	again, e := Open(background, root)
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	got, e = again.ImportQuarantined(background, r, nil)
	if e != nil || got.State != "committed" || got.Fingerprint != old.Fingerprint {
		t.Fatal("restart", e)
	}
}
func TestUnpreparedIntentRestartUnknownAndClosedUnusedPermit(t *testing.T) {
	s, root := fixture(t)
	r := svgRequest()
	s.Import(background, r, source(t, legacySVG()))
	p, e := s.AuditUnprepared(background, r.Owner, r.RequestID)
	if e != nil {
		t.Fatal(e)
	}
	if e = p.Close(); e != nil {
		t.Fatal(e)
	}
	p, e = s.AuditUnprepared(background, r.Owner, r.RequestID)
	if e != nil {
		t.Fatal("positive unused close should permit fresh audit", e)
	}
	s.Close()
	again, e := Open(background, root)
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	if _, e = again.AuditUnprepared(background, r.Owner, r.RequestID); e == nil {
		t.Fatal("restart reissued unknown live intent")
	}
	if got, e := again.ImportQuarantined(background, r, nil); e != nil || got.State != "admitted" {
		t.Fatal("unknown replaced", e)
	}
	_ = p
}
func TestUnpreparedAuditBlocksStageEvidenceAndConcurrentDoubleClaim(t *testing.T) {
	for _, which := range []string{"matching", "bad", "link", "concurrent"} {
		t.Run(which, func(t *testing.T) {
			s, root := fixture(t)
			r := svgRequest()
			s.Import(background, r, source(t, legacySVG()))
			if which == "matching" {
				stage, e := s.originals.PrepareQuarantinedOriginal(background, originalArchiveRequest(r), source(t, legacySVG()))
				if e != nil {
					t.Fatal(e)
				}
				defer stage.Close()
			}
			if which == "bad" || which == "link" {
				dir := filepath.Join(root, "objects", ".go-original-stages-v1")
				if e := os.MkdirAll(dir, 0700); e != nil {
					t.Fatal(e)
				}
				name := filepath.Join(dir, uuid.NewString()+".json")
				if which == "bad" {
					os.WriteFile(name, []byte(`{"schema_version":999}`), 0600)
				} else {
					os.Symlink("/not-a-marker", name)
				}
			}
			if which != "concurrent" {
				if _, e := s.AuditUnprepared(background, r.Owner, r.RequestID); e == nil {
					t.Fatal("unsafe audit")
				}
				return
			}
			var wg sync.WaitGroup
			wins := make(chan *UnpreparedPermit, 8)
			for range 8 {
				wg.Go(func() {
					p, e := s.AuditUnprepared(background, r.Owner, r.RequestID)
					if e == nil {
						wins <- p
					}
				})
			}
			wg.Wait()
			close(wins)
			if len(wins) != 1 {
				t.Fatal("not exactly one permit", len(wins))
			}
			for p := range wins {
				p.Close()
			}
		})
	}
}
func TestUnpreparedResumeSQLFailureAndUnknownCommitNeverReacquire(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{false: "rollback", true: "unknown"}[unknown], func(t *testing.T) {
			s, root := fixture(t)
			r := svgRequest()
			s.Import(background, r, source(t, legacySVG()))
			p, e := s.AuditUnprepared(background, r.Owner, r.RequestID)
			if e != nil {
				t.Fatal(e)
			}
			if unknown {
				s.afterCommit = func() error { return &sqlite.CommitError{Cause: errors.New("ack lost")} }
			} else {
				mustExec(t, s, `CREATE TRIGGER deny_archive BEFORE INSERT ON custody_aliases BEGIN SELECT RAISE(ABORT,'no'); END;`)
			}
			got, e := s.ResumeUnprepared(background, p, r, source(t, legacySVG()))
			if e == nil {
				t.Fatal("fault disappeared")
			}
			if unknown && got.State != "committed" {
				t.Fatal("confirmed receipt lost", got.State)
			}
			if !unknown && got.State != "rolled_back" {
				t.Fatal(got.State)
			}
			s.Close()
			again, e := Open(context.Background(), root)
			if e != nil {
				t.Fatal(e)
			}
			defer again.Close()
			if _, e = again.AuditUnprepared(background, r.Owner, r.RequestID); e == nil {
				t.Fatal("reclaimed consumed continuation")
			}
		})
	}
}

func originalArchiveRequest(r ImportRequest) assets.OriginalRequest {
	return assets.OriginalRequest{Owner: r.Owner, RequestID: r.RequestID, Filename: r.Filename, MIME: r.MIME, SHA256: r.SHA256, ByteSize: r.ByteSize, MaxBytes: r.MaxBytes}
}

func TestUnpreparedIgnoredIntentOrClaimCannotAcknowledgeLiveCopy(t *testing.T) {
	for _, at := range []string{"audit", "claim"} {
		t.Run(at, func(t *testing.T) {
			s, _ := fixture(t)
			r := svgRequest()
			s.Import(background, r, source(t, legacySVG()))
			if at == "audit" {
				mustExec(t, s, `CREATE TRIGGER ignore_intent BEFORE INSERT ON custody_unprepared_resumes BEGIN SELECT RAISE(IGNORE); END;`)
				if p, e := s.AuditUnprepared(background, r.Owner, r.RequestID); e == nil || p != nil {
					t.Fatal("false permit")
				}
				return
			}
			p, e := s.AuditUnprepared(background, r.Owner, r.RequestID)
			if e != nil {
				t.Fatal(e)
			}
			mustExec(t, s, `CREATE TRIGGER ignore_claim BEFORE UPDATE ON custody_unprepared_resumes WHEN NEW.state='copying' BEGIN SELECT RAISE(IGNORE); END;`)
			if _, e = s.ResumeUnprepared(background, p, r, source(t, legacySVG())); e == nil {
				t.Fatal("false claim acknowledged")
			}
			if countRows(t, s, "visual_assets") != 0 || countRows(t, s, "custody_blobs") != 0 {
				t.Fatal("ignored claim copied")
			}
			if _, e = s.AuditUnprepared(background, r.Owner, r.RequestID); e == nil {
				t.Fatal("lost claim reissued")
			}
		})
	}
}
