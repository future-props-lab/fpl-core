package retention

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type ownedFilePolicy struct{}

func (ownedFilePolicy) ResourceKinds() []string { return []string{"file-name", "file-removal"} }
func (ownedFilePolicy) Canonical(c assets.ReferenceChange) (assets.ReferenceChange, error) {
	c, e := assets.CanonicalProviderFileReference(c, []string{"owned_file_edit"})
	if e != nil {
		return c, e
	}
	if len(c.ProviderFields) != 1 {
		return c, errors.New("scope missing")
	}
	var body struct {
		Project string `json:"project"`
		Name    string `json:"name"`
	}
	d := json.NewDecoder(bytes.NewReader(c.ProviderFields["owned_file_edit"]))
	d.DisallowUnknownFields()
	if d.Decode(&body) != nil || body.Project != "project" || body.Name == "" {
		return c, errors.New("scope invalid")
	}
	return c, nil
}
func (ownedFilePolicy) Parse(raw json.RawMessage) (assets.ReferenceChange, error) {
	return assets.ParseProviderFileReference(raw, []string{"owned_file_edit"})
}
func (ownedFilePolicy) ValidateAsset(assets.ReferenceChange, assets.Asset) error { return nil }
func (ownedFilePolicy) FileMutation(c assets.ReferenceChange) (assets.FileMutationSpec, error) {
	var body struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(c.ProviderFields["owned_file_edit"], &body) != nil {
		return assets.FileMutationSpec{}, errors.New("scope invalid")
	}
	return assets.FileMutationSpec{Operation: assets.RenameFile, DisplayName: &body.Name}, nil
}
func (ownedFilePolicy) ValidateFileMutation(_ context.Context, _ assets.FileMutationFacts, _ assets.ReferenceChange, a assets.Asset) error {
	if !a.ProjectID.Valid || a.ProjectID.String != "project" {
		return errors.New("foreign file")
	}
	return nil
}

type losingOwnedFiles struct {
	*assets.Store
	losePrepare, loseCommit bool
}

func (f *losingOwnedFiles) PrepareFileMutation(ctx context.Context, owner, service string, c assets.ReferenceChange) (assets.ReferenceReceipt, error) {
	r, e := f.Store.PrepareFileMutation(ctx, owner, service, c)
	if e == nil && f.losePrepare {
		f.losePrepare = false
		return assets.ReferenceReceipt{}, errors.New("lost preparation acknowledgement")
	}
	return r, e
}
func (f *losingOwnedFiles) CommitReferences(ctx context.Context, owner, service, id string, revision int64, deleted bool) (assets.ReferenceReceipt, error) {
	r, e := f.Store.CommitReferences(ctx, owner, service, id, revision, deleted)
	if e == nil && f.loseCommit {
		f.loseCommit = false
		return assets.ReferenceReceipt{}, errors.New("lost commit acknowledgement")
	}
	return r, e
}
func ownedFileSourceFixture(t *testing.T) (*Source, *sql.DB, *losingOwnedFiles) {
	t.Helper()
	ctx := context.Background()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	db, e := sqlite.Create(ctx, filepath.Join(root, "service.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	if e = sqlite.Apply(ctx, db, "assets", assets.Migrations()); e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`CREATE TABLE annotation_reference_mutations(owner_user_id TEXT NOT NULL,request_id TEXT NOT NULL,change_sha256 TEXT NOT NULL,"change" JSON NOT NULL,authority TEXT NOT NULL,state TEXT NOT NULL,asset_intent_id TEXT,resource_revision INTEGER,deleted BOOLEAN NOT NULL,delivered_result JSON,created_at DATETIME NOT NULL,updated_at DATETIME NOT NULL,PRIMARY KEY(owner_user_id,request_id));CREATE TABLE business(id TEXT PRIMARY KEY,revision INTEGER NOT NULL);`)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`INSERT INTO visual_assets(id,owner_user_id,project_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES('file','owner','project','fixture.png','Old','fixture',2,'image','image/png',3,37,'2026-01-01','2026-01-01');INSERT INTO business(id,revision) VALUES('file',9)`)
	if e != nil {
		t.Fatal(e)
	}
	store, e := assets.New(ctx, db, root, assets.PolicyDeclaration{Service: "file-provider", Policy: ownedFilePolicy{}})
	if e != nil {
		t.Fatal(e)
	}
	refs := &losingOwnedFiles{Store: store}
	s, e := NewWithPolicy(db, refs, "annotation_reference_mutations", "file-provider", ownedFilePolicy{})
	if e != nil {
		t.Fatal(e)
	}
	return s, db, refs
}
func ownedFileChange(id string) assets.ReferenceChange {
	return assets.ReferenceChange{RequestID: id, Kind: "file-name", ResourceID: "file", Expected: 9, Assets: []string{}, ProviderFields: map[string]json.RawMessage{"owned_file_edit": json.RawMessage(`{"project":"project","name":"New 中文"}`)}}
}
func TestProviderFileSourceMarkerAndUnknownAcknowledgmentRecover(t *testing.T) {
	s, db, refs := ownedFileSourceFixture(t)
	ctx := context.Background()
	c := ownedFileChange("rename")
	refs.losePrepare = true
	if _, e := s.Prepare(ctx, "owner", c); e == nil {
		t.Fatal("lost preparation acknowledgement hidden")
	}
	if state(t, db, "rename") != "preparing" {
		t.Fatal("source marker not retained")
	}
	p, e := s.Prepare(ctx, "owner", c)
	if e != nil {
		t.Fatal(e)
	}
	e = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "UPDATE business SET revision=10 WHERE id='file' AND revision=9"); e != nil {
			return e
		}
		return s.Record(ctx, tx, p, 10, false)
	})
	if e != nil {
		t.Fatal(e)
	}
	refs.loseCommit = true
	if e = s.Deliver(ctx, "owner", "rename"); e == nil {
		t.Fatal("lost asset commit acknowledgement hidden")
	}
	if state(t, db, "rename") != "commit" {
		t.Fatal("durable source commit downgraded")
	}
	// Startup recovery only delivers the same outcome; no source operation replay.
	if _, e = db.Exec("CREATE TRIGGER reject_business_replay BEFORE UPDATE ON business BEGIN SELECT RAISE(ABORT,'business replay'); END;CREATE TRIGGER reject_file_replay BEFORE UPDATE OF display_name ON visual_assets BEGIN SELECT RAISE(ABORT,'file replay'); END"); e != nil {
		t.Fatal(e)
	}
	reopened, e := NewWithPolicy(db, refs, "annotation_reference_mutations", "file-provider", ownedFilePolicy{})
	if e != nil {
		t.Fatal(e)
	}
	if e = reopened.RecoverExclusive(ctx); e != nil {
		t.Fatal(e)
	}
	if e = reopened.ResumePending(ctx); e != nil {
		t.Fatal(e)
	}
	a, e := refs.Describe(ctx, "owner", "file")
	if e != nil || a.DisplayName != "New 中文" || a.Revision != 37 || state(t, db, "rename") != "delivered" {
		t.Fatal("recovery changed original or lost outcome", e)
	}
}
func TestProviderFileUncommittedMarkerAbortsOnlyOnExclusiveRecovery(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "prepared", true: "preparing"}[lost], func(t *testing.T) {
			s, db, refs := ownedFileSourceFixture(t)
			ctx := context.Background()
			refs.losePrepare = lost
			_, e := s.Prepare(ctx, "owner", ownedFileChange("pending"))
			if !lost && e != nil {
				t.Fatal(e)
			}
			var pins int
			db.QueryRow("SELECT count(*) FROM asset_prepared_pins").Scan(&pins)
			if pins != 1 {
				t.Fatal("unconfirmed source lost pin")
			}
			if e = s.Deliver(ctx, "owner", "pending"); e != nil {
				t.Fatal(e)
			}
			db.QueryRow("SELECT count(*) FROM asset_prepared_pins").Scan(&pins)
			if pins != 1 {
				t.Fatal("ordinary delivery guessed unknown outcome")
			}
			reopened, e := NewWithPolicy(db, refs, "annotation_reference_mutations", "file-provider", ownedFilePolicy{})
			if e != nil {
				t.Fatal(e)
			}
			if e = reopened.RecoverExclusive(ctx); e != nil {
				t.Fatal(e)
			}
			if e = reopened.ResumePending(ctx); e != nil {
				t.Fatal(e)
			}
			a, e := refs.Describe(ctx, "owner", "file")
			if e != nil || a.DisplayName != "Old" || a.Revision != 37 {
				t.Fatal("aborted unknown source mutated original")
			}
			db.QueryRow("SELECT count(*) FROM asset_prepared_pins").Scan(&pins)
			if pins != 0 {
				t.Fatal("exclusive abort did not release pin")
			}
		})
	}
}
