package custody

import (
	"bytes"
	"context"
	"github.com/google/uuid"
	"io"
	"testing"
)

func nextAlias(r ImportRequest) ImportRequest {
	r.RequestID = uuid.NewString()
	r.AssetID = uuid.NewString()
	return r
}
func TestOpaqueDedupPreservesExactSVGAndPerAliasNamesMIME(t *testing.T) {
	s, _ := fixture(t)
	body := legacySVG()
	first := svgRequest()
	if got, e := s.ImportQuarantined(background, first, source(t, body)); e != nil || got.State != "committed" {
		t.Fatal(e)
	}
	second := nextAlias(first)
	second.Filename = "另一份历史.vector"
	second.MIME = "application/x-legacy-vector"
	fd := source(t, body)
	fd.Seek(9, io.SeekStart)
	got, e := s.ImportQuarantined(background, second, fd)
	if e != nil || got.State != "committed" {
		t.Fatal("opaque dedup applied modern format normalization", got.State, e)
	}
	if n, _ := fd.Seek(0, io.SeekCurrent); n != 9 {
		t.Fatal("source offset changed")
	}
	for _, r := range []ImportRequest{first, second} {
		a, e := s.InspectAlias(background, r.Owner, r.AssetID)
		if e != nil || a.Filename != r.Filename || a.MIME != r.MIME || !bytes.Equal(a.RawHistory, r.RawHistory) {
			t.Fatal("alias facts changed", e)
		}
	}
	if countRows(t, s, "visual_assets") != 1 || countRows(t, s, "custody_blobs") != 1 || countRows(t, s, "custody_aliases") != 2 || countRows(t, s, "custody_archive_only_blobs") != 1 {
		t.Fatal("opaque original duplicated")
	}
}
func TestStrictImportCannotReuseOpaqueEvenWhenBytesAreModernValid(t *testing.T) {
	for _, repeat := range []bool{false, true} {
		t.Run(map[bool]string{false: "new-alias", true: "same-receipt"}[repeat], func(t *testing.T) {
			s, _ := fixture(t)
			body := []byte("valid ordinary text\n")
			r := request(body)
			r.Disposition = Quarantined
			if _, e := s.ImportQuarantined(background, r, source(t, body)); e != nil {
				t.Fatal(e)
			}
			if !repeat {
				r = nextAlias(r)
			}
			if _, e := s.Import(background, r, source(t, body)); e == nil {
				t.Fatal("strict import acknowledged opaque original as validated")
			}
			if countRows(t, s, "custody_aliases") != 1 {
				t.Fatal("strict import added an alias to opaque bytes")
			}
		})
	}
}
func TestExistingOpaquePendingAliasExplicitResumeAndRestart(t *testing.T) {
	s, root := fixture(t)
	body := legacySVG()
	first := svgRequest()
	if _, e := s.ImportQuarantined(background, first, source(t, body)); e != nil {
		t.Fatal(e)
	}
	second := nextAlias(first)
	second.Filename = "旧第二.svg"
	second.MIME = "image/svg+xml"
	// Reproduce the old durable admission without rerunning its already rejected
	// duplicate-format preflight or changing its input/UUID.
	r, fp, raw, e := second.freeze()
	if e != nil {
		t.Fatal(e)
	}
	prior, created, e := s.admit(background, r, fp, raw)
	if e != nil || !created || prior.State != "admitted" {
		t.Fatal(e)
	}
	p, e := s.AuditUnprepared(background, r.Owner, r.RequestID)
	if e != nil {
		t.Fatal(e)
	}
	got, e := s.ResumeUnprepared(background, p, r, source(t, body))
	if e != nil || got.State != "committed" || got.Fingerprint != fp {
		t.Fatal("dedup continuation", got.State, e)
	}
	s.Close()
	again, e := Open(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	if got, e = again.ImportQuarantined(background, r, nil); e != nil || got.State != "committed" || got.Fingerprint != fp {
		t.Fatal("restart receipt", e)
	}
	if countRows(t, again, "visual_assets") != 1 || countRows(t, again, "custody_aliases") != 2 {
		t.Fatal("restart/dedup recopy")
	}
	port, _ := again.Provider(r.Owner, visualApp, allowProvider)
	if _, e = port.Project(background, projectionRequest(r)); e == nil {
		t.Fatal("opaque scope expanded")
	}
}
func TestOpaqueDedupStillRejectsDifferentFullBytesBeforeNewAlias(t *testing.T) {
	s, _ := fixture(t)
	body := legacySVG()
	r := svgRequest()
	if _, e := s.ImportQuarantined(background, r, source(t, body)); e != nil {
		t.Fatal(e)
	}
	r = nextAlias(r)
	wrong := append([]byte(nil), body...)
	wrong[len(wrong)-1] ^= 1
	got, e := s.ImportQuarantined(background, r, source(t, wrong))
	if e == nil || got.State != "admitted" || countRows(t, s, "custody_aliases") != 1 {
		t.Fatal("dedup trusted digest without full FD hash", e)
	}
}

func TestQuarantineAliasCannotBorrowFirstStrictMIMEInterpretation(t *testing.T) {
	s, _ := fixture(t)
	body := []byte("<script>historical text bytes</script>\n")
	first := request(body)
	first.Disposition = Quarantined
	old, e := s.Import(background, first, source(t, body))
	if e != nil {
		t.Fatal(e)
	}
	second := nextAlias(first)
	second.Filename = "legacy.html"
	second.MIME = "text/html"
	if got, e := s.ImportQuarantined(background, second, source(t, body)); e != nil || got.State != "committed" {
		t.Fatal("opaque alias", e)
	}
	if countRows(t, s, "visual_assets") != 1 || countRows(t, s, "custody_archive_only_blobs") != 1 {
		t.Fatal("copy/policy")
	}
	current, e := s.ImportStatus(background, first.Owner, first.RequestID)
	if e != nil || current.Fingerprint != old.Fingerprint || current.State != "committed" {
		t.Fatal("strict receipt rewritten", e)
	}
	for _, r := range []ImportRequest{first, second} {
		port, _ := s.Provider(r.Owner, visualApp, allowProvider)
		if _, e = port.Project(background, projectionRequest(r)); e == nil {
			t.Fatal("MIME interpretation escaped archive-only policy")
		}
	}
}
