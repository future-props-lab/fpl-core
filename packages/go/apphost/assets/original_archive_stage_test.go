package assets

import (
	"bytes"
	"context"
	"github.com/google/uuid"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestOpaqueArchivePreservesSVGBytesWithoutBroadeningOrdinaryStager(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	body := []byte(`<svg width="8" height="9"><path d="M0 0h8" fill="hsl(120,100%,50%)"/></svg>`)
	f, sha := originalSource(t, body)
	r := originalRequest(sha, int64(len(body)))
	r.Filename = "legacy.svg"
	r.MIME = "image/svg+xml"
	r.Placement = Asset{}
	if p, e := s.PrepareOriginal(ctx, r, f); e == nil || p != nil {
		t.Fatal("ordinary format gate relaxed")
	}
	f.Seek(7, io.SeekStart)
	p, e := s.PrepareQuarantinedOriginal(ctx, r, f)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	a := p.Record()
	if a.Kind != "opaque" || a.MIMEType != "application/octet-stream" || filepath.Ext(a.StorageKey) != ".bin" || a.OriginalFilename != "quarantined-original.bin" || a.VideoProjectID.Valid {
		t.Fatal("archive not isolated", a)
	}
	if n, _ := f.Seek(0, io.SeekCurrent); n != 7 {
		t.Fatal("offset")
	}
	originalRecordInsert(t, db, a)
	if e = p.Committed(ctx); e != nil {
		t.Fatal(e)
	}
	got, _, e := s.Content(ctx, r.Owner, a.ID)
	if e != nil {
		t.Fatal(e)
	}
	actual, e := io.ReadAll(got)
	got.Close()
	if e != nil || !bytes.Equal(body, actual) {
		t.Fatal("archive transformed")
	}
	r.Placement = originalRequest(sha, int64(len(body))).Placement
	if p, e := s.PrepareQuarantinedOriginal(ctx, r, f); e == nil || p != nil {
		t.Fatal("opaque acquired project scope")
	}
}
func TestOriginalAbsenceRejectsMatchingUnknownAndMalformedMarkers(t *testing.T) {
	s, _, root := assetFixture(t)
	ctx := context.Background()
	f, sha := originalSource(t, []byte("raw archive"))
	r := originalRequest(sha, 11)
	r.Placement = Asset{}
	first, e := s.OriginalStageAbsence(ctx, r.Owner, r.RequestID, r.SHA256)
	if e != nil || first == "" {
		t.Fatal(e)
	}
	p, e := s.PrepareQuarantinedOriginal(ctx, r, f)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	if _, e = s.OriginalStageAbsence(ctx, r.Owner, r.RequestID, r.SHA256); e == nil {
		t.Fatal("matching stage granted absence")
	}
	if _, e = s.OriginalStageAbsence(ctx, r.Owner, "another-request", r.SHA256); e == nil {
		t.Fatal("same hash preparation ignored")
	}
	if _, e = s.OriginalStageAbsence(ctx, "other-owner", "other-request", r.SHA256); e != nil {
		t.Fatal("unrelated valid marker", e)
	}
	path := filepath.Join(root, originalStageDirectory, uuid.NewString()+".json")
	if e = os.WriteFile(path, []byte(`{"schema_version":999}`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.OriginalStageAbsence(ctx, "other-owner", "other-request", r.SHA256); e == nil {
		t.Fatal("bad marker ignored")
	}
}
