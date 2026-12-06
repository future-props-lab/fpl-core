package custody

import (
	"bytes"
	"io"
	"testing"
)

func TestPreservedSafeSVGHasSeparateProofAndExactScopedRead(t *testing.T) {
	s, _ := fixture(t)
	body := []byte(`<svg width="8" height="9"><path d="M0 0h8" fill="red"/></svg>`)
	r := request(body)
	r.Filename = "old.svg"
	r.MIME = "image/svg+xml"
	r.Disposition = Quarantined
	if _, e := s.ImportQuarantined(background, r, source(t, body)); e != nil {
		t.Fatal(e)
	}
	if _, e := s.ValidateOriginal(background, r.Owner, r.AssetID, r.ByteSize, allowValidation); e == nil {
		t.Fatal("ordinary canonical policy changed")
	}
	v, e := s.ValidatePreservedOriginal(background, r.Owner, r.AssetID, r.ByteSize, allowValidation)
	if e != nil || v.Policy != "preserved-safe-svg-v1" || v.SHA256 != r.SHA256 {
		t.Fatal(v, e)
	}
	port, _ := s.Provider(r.Owner, visualApp, allowProvider)
	p, e := port.Project(background, projectionRequest(r))
	if e != nil {
		t.Fatal(e)
	}
	reader := scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{})
	f, m, e := reader.Open(background, readRequest(p))
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(f)
	f.Close()
	if e != nil || !bytes.Equal(got, body) || m.MIME != "image/svg+xml" {
		t.Fatal(m, e)
	}
	if countRows(t, s, "custody_holds") != 1 {
		t.Fatal("source hold released")
	}
	unsafe := []byte(`<svg width="8" height="9"><script>alert(1)</script></svg>`)
	bad := request(unsafe)
	bad.Filename = "unsafe.svg"
	bad.MIME = "image/svg+xml"
	bad.Disposition = Quarantined
	if _, e := s.ImportQuarantined(background, bad, source(t, unsafe)); e != nil {
		t.Fatal(e)
	}
	if _, e := s.ValidatePreservedOriginal(background, bad.Owner, bad.AssetID, bad.ByteSize, allowValidation); e == nil {
		t.Fatal("script allowed")
	}
	if _, e := port.Project(background, projectionRequest(bad)); e == nil {
		t.Fatal("failed original projected")
	}
}
