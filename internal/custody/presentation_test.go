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

func archiveText(t *testing.T, s *Store) (ImportRequest, []byte) {
	t.Helper()
	body := []byte("历史正文：9007199254740993\n")
	r := request(body)
	r.Disposition = Quarantined
	r.MIME = "application/octet-stream"
	if got, e := s.ImportQuarantined(background, r, source(t, body)); e != nil || got.State != "committed" {
		t.Fatal(got, e)
	}
	return r, body
}
func allowValidation(context.Context, Alias) error { return nil }

func TestValidateArchiveThenSeparateProjectionAndActivation(t *testing.T) {
	s, _ := fixture(t)
	r, body := archiveText(t, s)
	p, _ := s.Provider(r.Owner, visualApp, allowProvider)
	if _, e := p.Project(background, projectionRequest(r)); e == nil {
		t.Fatal("archive became projection")
	}
	before, e := s.ImportStatus(background, r.Owner, r.RequestID)
	if e != nil {
		t.Fatal(e)
	}
	v, e := s.ValidateOriginal(background, r.Owner, r.AssetID, r.ByteSize, allowValidation)
	if e != nil || v.MIME != "text/plain" || v.SHA256 != r.SHA256 {
		t.Fatal(v, e)
	}
	if countRows(t, s, "custody_provider_projections") != 0 {
		t.Fatal("validation granted provider scope")
	}
	after, e := s.ImportStatus(background, r.Owner, r.RequestID)
	if e != nil || after != before {
		t.Fatal("changed original receipt", e)
	}
	var kind string
	if e = s.db.QueryRow(`SELECT media_kind FROM visual_assets`).Scan(&kind); e != nil || kind != "opaque" {
		t.Fatal("archive policy changed", kind, e)
	}
	projection, e := p.Project(background, projectionRequest(r))
	if e != nil {
		t.Fatal(e)
	}
	denied := errors.New("account still preparing")
	reader := scoped(t, s, r.Owner, visualApp, allowScope, func(context.Context, Projection) error { return denied }, ReadPolicy{})
	if f, _, e := reader.Open(background, readRequest(projection)); f != nil || !errors.Is(e, denied) {
		t.Fatal("activation bypass", e)
	}
	reader = scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{})
	f, m, e := reader.Open(background, readRequest(projection))
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(f)
	f.Close()
	if e != nil || !bytes.Equal(got, body) || m.MIME != "text/plain" || m.AssetID != r.AssetID {
		t.Fatal("original bytes or canonical MIME", m, e)
	}
	if countRows(t, s, "custody_holds") != 1 || countRows(t, s, "asset_reference_pins") != 0 {
		t.Fatal("validation released migration hold")
	}
}

func TestValidationBindsAliasNotJustSharedBlob(t *testing.T) {
	s, _ := fixture(t)
	r, body := archiveText(t, s)
	if _, e := s.ValidateOriginal(background, r.Owner, r.AssetID, r.ByteSize, allowValidation); e != nil {
		t.Fatal(e)
	}
	sibling := r
	sibling.AssetID = uuid.NewString()
	sibling.RequestID = uuid.NewString()
	sibling.Filename = "旧图.png"
	sibling.MIME = "image/png"
	if _, e := s.ImportQuarantined(background, sibling, source(t, body)); e != nil {
		t.Fatal(e)
	}
	p, _ := s.Provider(r.Owner, visualApp, allowProvider)
	if _, e := p.Project(background, projectionRequest(sibling)); e == nil {
		t.Fatal("sibling inherited format proof")
	}
	if _, e := s.ValidateOriginal(background, sibling.Owner, sibling.AssetID, sibling.ByteSize, allowValidation); e == nil {
		t.Fatal("fake PNG validated")
	}
	if countRows(t, s, "custody_original_validations") != 1 || countRows(t, s, "visual_assets") != 1 {
		t.Fatal("format/bytes ownership changed")
	}
}

func TestValidationRefusesNormalizationRevocationAndChangedBytes(t *testing.T) {
	t.Run("SVG unchanged", func(t *testing.T) {
		s, _ := fixture(t)
		r := svgRequest()
		if _, e := s.ImportQuarantined(background, r, source(t, legacySVG())); e != nil {
			t.Fatal(e)
		}
		if _, e := s.ValidateOriginal(background, r.Owner, r.AssetID, r.ByteSize, allowValidation); e == nil {
			t.Fatal("normalization laundered")
		}
		assertOpaqueBytes(t, s, r)
		if countRows(t, s, "custody_original_validations") != 0 {
			t.Fatal("failed validation published")
		}
	})
	for _, scenario := range []string{"missing", "limit", "revoked", "cancelled", "changed"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := fixture(t)
			r, _ := archiveText(t, s)
			ctx, cancel := context.WithCancel(background)
			defer cancel()
			authorize := allowValidation
			maxBytes := r.ByteSize
			calls := 0
			switch scenario {
			case "missing":
				authorize = nil
			case "limit":
				maxBytes--
			case "revoked":
				authorize = func(context.Context, Alias) error {
					calls++
					if calls == 2 {
						return errors.New("revoked")
					}
					return nil
				}
			case "cancelled":
				authorize = func(context.Context, Alias) error { cancel(); return nil }
			case "changed":
				authorize = func(context.Context, Alias) error {
					calls++
					if calls != 2 {
						return nil
					}
					var id string
					if e := s.db.QueryRow(`SELECT asset_id FROM custody_blobs`).Scan(&id); e != nil {
						return e
					}
					a, e := s.originals.Describe(background, r.Owner, id)
					if e != nil {
						return e
					}
					// This is a hostile in-place change of our synthetic private original.
					path := filepath.Join(s.root, "objects", "accounts", r.Owner, "library", "assets", a.StorageKey)
					return os.WriteFile(path, bytes.Repeat([]byte{'x'}, int(r.ByteSize)), 0600)
				}
			}
			if _, e := s.ValidateOriginal(ctx, r.Owner, r.AssetID, maxBytes, authorize); e == nil {
				t.Fatal("invalid validation accepted", scenario)
			}
			if countRows(t, s, "custody_original_validations") != 0 {
				t.Fatal("denied validation persisted")
			}
		})
	}
}

func TestValidationSQLIgnoresLostAckAndRestart(t *testing.T) {
	s, root := fixture(t)
	r, _ := archiveText(t, s)
	mustExec(t, s, `CREATE TRIGGER ignore_validation BEFORE INSERT ON custody_original_validations BEGIN SELECT RAISE(IGNORE); END;`)
	if _, e := s.ValidateOriginal(background, r.Owner, r.AssetID, r.ByteSize, allowValidation); e == nil {
		t.Fatal("IGNORE acknowledged")
	}
	mustExec(t, s, `DROP TRIGGER ignore_validation`)
	lost := errors.New("lost ack")
	s.afterCommit = func() error { return lost }
	v, e := s.ValidateOriginal(background, r.Owner, r.AssetID, r.ByteSize, allowValidation)
	if !errors.Is(e, lost) || v.AssetID != r.AssetID {
		t.Fatal("lost durable fact", v, e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(background, root)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, e := s.ValidateOriginal(background, r.Owner, r.AssetID, r.ByteSize, allowValidation)
			if e != nil || got != v {
				t.Errorf("same validation replay %v", e)
			}
		})
	}
	wg.Wait()
	if countRows(t, s, "custody_original_validations") != 1 {
		t.Fatal("duplicate proof")
	}
	mustExec(t, s, `UPDATE custody_original_validations SET binding_sha256='bad'`)
	p, _ := s.Provider(r.Owner, visualApp, allowProvider)
	if _, e = p.Project(background, projectionRequest(r)); e == nil {
		t.Fatal("corrupt format proof allowed projection")
	}
}

func TestValidationRequiresExplicitOfflineUpgrade(t *testing.T) {
	parent, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	root := filepath.Join(parent, "old")
	if e = os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(root, "objects"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "custody.json"), []byte("{\"schema_version\":1,\"service\":\"fpl-custody\"}\n"), 0600); e != nil {
		t.Fatal(e)
	}
	db, e := sqlite.Create(background, filepath.Join(root, "custody.sqlite3"))
	if e != nil {
		t.Fatal(e)
	}
	old := append(assets.Migrations(), Migrations()[:3]...)
	if e = sqlite.Apply(background, db, "assets", old); e != nil {
		t.Fatal(e)
	}
	db.Close()
	if s, e := Open(background, root); e == nil {
		s.Close()
		t.Fatal("Open silently upgraded")
	}
	if e = Upgrade(background, root); e != nil {
		t.Fatal(e)
	}
	s, e := Open(background, root)
	if e != nil {
		t.Fatal(e)
	}
	s.Close()
}
