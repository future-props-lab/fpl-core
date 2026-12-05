package assets

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

// Only this synthetic provider owns these test contract names and scope rules.
// Core production code knows neither them nor the business/render relationship.
type fileFixturePolicy struct{}

var fixtureFileKeys = []string{"video_file_rename", "video_file_removal"}

type fileFixtureCommand struct {
	ProjectID   string  `json:"project_id"`
	DisplayName *string `json:"display_name,omitempty"`
	RenderID    *string `json:"render_id,omitempty"`
}

func (fileFixturePolicy) ResourceKinds() []string {
	return []string{"project", "timeline", "file-name", "file-removal"}
}
func (p fileFixturePolicy) Parse(raw json.RawMessage) (ReferenceChange, error) {
	var head struct {
		Kind string `json:"resource_kind"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return ReferenceChange{}, errors.New("invalid input")
	}
	if providerFileKind(head.Kind) {
		return ParseProviderFileReference(raw, fixtureFileKeys)
	}
	return ParseBasicReference(raw)
}
func (p fileFixturePolicy) Canonical(c ReferenceChange) (ReferenceChange, error) {
	if !providerFileKind(c.Kind) {
		return CanonicalBasicReference(c, []string{"project", "timeline"})
	}
	c, e := CanonicalProviderFileReference(c, fixtureFileKeys)
	if e != nil {
		return c, e
	}
	key := "video_file_rename"
	if c.Kind == "file-removal" {
		key = "video_file_removal"
	}
	if len(c.ProviderFields) != 1 || c.ProviderFields[key] == nil {
		return c, errors.New("conflicting command")
	}
	var v fileFixtureCommand
	d := json.NewDecoder(bytes.NewReader(c.ProviderFields[key]))
	d.DisallowUnknownFields()
	if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF || !referenceID.MatchString(v.ProjectID) {
		return c, errors.New("invalid command")
	}
	if c.Kind == "file-name" {
		if v.DisplayName == nil || v.RenderID != nil {
			return c, errors.New("invalid rename")
		}
	} else {
		if v.DisplayName != nil {
			return c, errors.New("invalid removal")
		}
		if v.RenderID != nil {
			u, e := uuid.Parse(*v.RenderID)
			if e != nil || u.String() != *v.RenderID {
				return c, errors.New("invalid render")
			}
		}
	}
	return c, nil
}
func (fileFixturePolicy) FileMutation(c ReferenceChange) (FileMutationSpec, error) {
	if c.Kind == "file-removal" {
		return FileMutationSpec{Operation: RemoveFile}, nil
	}
	var v fileFixtureCommand
	if json.Unmarshal(c.ProviderFields["video_file_rename"], &v) != nil {
		return FileMutationSpec{}, errors.New("invalid command")
	}
	return FileMutationSpec{Operation: RenameFile, DisplayName: v.DisplayName}, nil
}
func (fileFixturePolicy) ValidateAsset(c ReferenceChange, a Asset) error { return nil }
func (fileFixturePolicy) ValidateFileMutation(ctx context.Context, f FileMutationFacts, c ReferenceChange, a Asset) error {
	key := "video_file_rename"
	if c.Kind == "file-removal" {
		key = "video_file_removal"
	}
	var v fileFixtureCommand
	if json.Unmarshal(c.ProviderFields[key], &v) != nil {
		return errors.New("invalid scope")
	}
	if !a.VideoProjectID.Valid || a.VideoProjectID.String != v.ProjectID || a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid {
		return fault.New(404, "not_found", "scope mismatch")
	}
	p, e := f.Projection(ctx, "project", v.ProjectID)
	if e != nil {
		return e
	}
	if p.Deleted || p.PendingExisting > 0 {
		return errors.New("project fenced")
	}
	if v.RenderID != nil {
		receipt, e := f.WriteReceipt(ctx, VideoProject, strings.ReplaceAll(*v.RenderID, "-", ""))
		if e != nil {
			return e
		}
		var result []struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(receipt.Result, &result) != nil || len(result) != 1 || result[0].ID != a.ID || receipt.ProjectID != v.ProjectID {
			return errors.New("foreign render receipt")
		}
	}
	return nil
}
func providerFileFixture(t *testing.T) (*Store, *sql.DB, string) {
	t.Helper()
	_, db, root := assetFixture(t)
	ctx := context.Background()
	if _, e := db.Exec("UPDATE visual_assets SET video_editor_project_id='project',revision=37 WHERE id IN ('audio','audio-next')"); e != nil {
		t.Fatal(e)
	}
	s, e := New(ctx, db, root, PolicyDeclaration{Service: "video", Policy: fileFixturePolicy{}})
	if e != nil {
		t.Fatal(e)
	}
	prepared, e := s.PrepareLibraryReferences(ctx, "owner", "video", ReferenceChange{RequestID: "project-initial", Kind: "project", ResourceID: "project", Expected: -1, Assets: []string{}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.CommitReferences(ctx, "owner", "video", prepared.IntentID, 0, false); e != nil {
		t.Fatal(e)
	}
	return s, db, root
}
func fileFixtureChange(id, kind string, expected int64) ReferenceChange {
	key, body := "video_file_rename", `{"project_id":"project","display_name":"中文新名"}`
	if kind == "file-removal" {
		key, body = "video_file_removal", `{"project_id":"project","render_id":null}`
	}
	return ReferenceChange{RequestID: id, Kind: kind, ResourceID: "audio", Expected: expected, Assets: []string{}, ProviderFields: map[string]json.RawMessage{key: json.RawMessage(body)}}
}
func TestProviderFileMutationConcurrentFreezeReplayAndSourceRevision(t *testing.T) {
	s, db, root := providerFileFixture(t)
	ctx := context.Background()
	c := fileFixtureChange("rename", "file-name", 9)
	var wg sync.WaitGroup
	receipts := make(chan ReferenceReceipt, 12)
	for range 12 {
		wg.Go(func() {
			r, e := s.PrepareFileMutation(ctx, "owner", "video", c)
			if e != nil {
				t.Error(e)
				return
			}
			receipts <- r
		})
	}
	wg.Wait()
	close(receipts)
	var p ReferenceReceipt
	for r := range receipts {
		if p.IntentID != "" && !reflect.DeepEqual(p, r) {
			t.Fatal("concurrent prepare did not replay")
		}
		p = r
	}
	if p.IntentID == "" || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 {
		t.Fatal("original not frozen")
	}
	before, _ := s.Describe(ctx, "owner", "audio")
	if before.DisplayName != "Test" || before.Revision != 37 {
		t.Fatal("prepare changed original")
	}
	other := c
	other.RequestID = "another"
	if _, e := s.PrepareFileMutation(ctx, "owner", "video", other); e == nil {
		t.Fatal("pending file mutation bypassed")
	}
	if _, e := s.CommitReferences(ctx, "owner", "video", p.IntentID, 11, false); e == nil {
		t.Fatal("invalid business revision accepted")
	}
	// Reopen the component and settle only the already recorded source outcome.
	reopened, e := New(ctx, db, root, PolicyDeclaration{Service: "video", Policy: fileFixturePolicy{}})
	if e != nil {
		t.Fatal(e)
	}
	r, e := reopened.CommitReferences(ctx, "owner", "video", p.IntentID, 10, false)
	if e != nil {
		t.Fatal(e)
	}
	again, e := reopened.CommitReferences(ctx, "owner", "video", p.IntentID, 10, false)
	if e != nil || !reflect.DeepEqual(r, again) {
		t.Fatal("lost commit acknowledgment changed receipt", e)
	}
	a, _ := s.Describe(ctx, "owner", "audio")
	if a.DisplayName != "中文新名" || a.Revision != 37 || a.StorageVersion != before.StorageVersion || a.StorageKey != before.StorageKey {
		t.Fatal("business revision confused with original version")
	}
	if count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("settled pin remained")
	}
	if _, e := s.CommitReferences(ctx, "foreign", "video", p.IntentID, 10, false); e == nil {
		t.Fatal("cross-owner settle")
	}
}
func TestProviderRemovalKeepsNullReceiptAndDeletionJournal(t *testing.T) {
	s, db, _ := providerFileFixture(t)
	ctx := context.Background()
	c := fileFixtureChange("remove", "file-removal", 18)
	p, e := s.PrepareFileMutation(ctx, "owner", "video", c)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(p)
	if !bytes.Contains(raw, []byte(`"render_id":null`)) {
		t.Fatal("source null receipt removed")
	}
	if _, e = s.PrepareLibraryReferences(ctx, "owner", "annotation", change("use", -1, "audio")); e == nil {
		t.Fatal("removal fence bypassed")
	}
	if _, e = s.CommitReferences(ctx, "owner", "video", p.IntentID, 19, true); e != nil {
		t.Fatal(e)
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 1 || count(t, db, "SELECT count(*) FROM visual_assets WHERE id='audio'") != 0 {
		t.Fatal("deletion journal missing")
	}
	if _, e = s.CommitReferences(ctx, "owner", "video", p.IntentID, 19, true); e != nil {
		t.Fatal(e)
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 1 {
		t.Fatal("duplicate sole-original deletion")
	}
}
func TestProviderFileRollbackAndUnknownScopeKeepOriginalPinned(t *testing.T) {
	for _, mode := range []string{"sql-update", "sql-intent", "digest", "unknown-field", "missing-policy", "foreign-owner", "scope-changed"} {
		t.Run(mode, func(t *testing.T) {
			s, db, root := providerFileFixture(t)
			ctx := context.Background()
			c := fileFixtureChange("rename", "file-name", 3)
			p, e := s.PrepareFileMutation(ctx, "owner", "video", c)
			if e != nil {
				t.Fatal(e)
			}
			owner := "owner"
			switch mode {
			case "sql-update":
				_, e = db.Exec("CREATE TRIGGER fail_label BEFORE UPDATE OF display_name ON visual_assets BEGIN SELECT RAISE(ABORT,'synthetic SQL failure'); END")
			case "sql-intent":
				_, e = db.Exec("CREATE TRIGGER fail_receipt BEFORE UPDATE OF committed_result ON asset_reference_intents BEGIN SELECT RAISE(ABORT,'synthetic receipt failure'); END")
			case "digest":
				_, e = db.Exec("UPDATE asset_reference_intents SET prepared_result=json_set(prepared_result,'$.video_file_rename.display_name','changed') WHERE id=?", p.IntentID)
			case "unknown-field":
				_, e = db.Exec("UPDATE asset_reference_intents SET prepared_result=json_set(prepared_result,'$.video_file_rename.unknown',NULL) WHERE id=?", p.IntentID)
			case "missing-policy":
				s, e = New(ctx, db, root)
			case "foreign-owner":
				owner = "other-owner"
			case "scope-changed":
				_, e = db.Exec("UPDATE visual_assets SET video_editor_project_id='other-project' WHERE id='audio'")
			}
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.CommitReferences(ctx, owner, "video", p.IntentID, 4, false); e == nil {
				t.Fatal("unconfirmed mutation published")
			}
			if count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 || count(t, db, "SELECT count(*) FROM visual_assets WHERE id='audio' AND display_name='Test'") != 1 {
				t.Fatal("failed SQL/scope released original")
			}
		})
	}
}
func TestProviderFileReceiptFactsAndPolicyBoundaries(t *testing.T) {
	s, db, _ := providerFileFixture(t)
	ctx := context.Background()
	render := "11111111-1111-4111-8111-111111111111"
	c := fileFixtureChange("render-delete", "file-removal", 5)
	c.ProviderFields["video_file_removal"] = json.RawMessage(`{"project_id":"project","render_id":"` + render + `"}`)
	if _, e := s.PrepareFileMutation(ctx, "owner", "video", c); e == nil {
		t.Fatal("missing render receipt adopted")
	}
	_, e := db.Exec("INSERT INTO asset_video_file_write_receipts(owner_user_id,request_id,project_id,fingerprint,result) VALUES(?,?,?,?,?)", "other-owner", strings.ReplaceAll(render, "-", ""), "project", strings.Repeat("a", 64), `[{"id":"audio"}]`)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.PrepareFileMutation(ctx, "owner", "video", c); e == nil {
		t.Fatal("foreign write receipt used")
	}
	_, e = db.Exec("INSERT INTO asset_video_file_write_receipts(owner_user_id,request_id,project_id,fingerprint,result) VALUES(?,?,?,?,?)", "owner", strings.ReplaceAll(render, "-", ""), "project", strings.Repeat("a", 64), `[{"id":"audio"}]`)
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.PrepareFileMutation(ctx, "owner", "video", c)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.AbortReferences(ctx, "owner", "video", p.IntentID); e != nil {
		t.Fatal(e)
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 0 || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("abort deleted original or retained protection")
	}
	for _, mutate := range []func(*ReferenceChange){
		func(c *ReferenceChange) { c.ProviderFields["unexpected"] = json.RawMessage(`{}`) },
		func(c *ReferenceChange) { c.ProviderFields["request_id"] = json.RawMessage(`{}`) },
		func(c *ReferenceChange) { c.ProviderFields = nil },
		func(c *ReferenceChange) {
			c.ProviderFields["video_file_rename"] = json.RawMessage(`{"project_id":"project","display_name":"x","unknown":null}`)
		},
		func(c *ReferenceChange) {
			c.ProviderFields["video_file_rename"] = json.RawMessage(`{"project_id":"project","display_name":"` + strings.Repeat("x", maxProviderFieldBytes) + `"}`)
		},
	} {
		bad := fileFixtureChange("bad", "file-name", 5)
		mutate(&bad)
		if _, e = s.PrepareFileMutation(ctx, "owner", "video", bad); e == nil {
			t.Fatal("unknown or invalid extension accepted")
		}
	}
	c = fileFixtureChange("plain", "file-name", 5)
	if _, e = s.PrepareLibraryReferences(ctx, "owner", "video", c); e == nil {
		t.Fatal("file mutation bypassed dedicated frozen transaction")
	}
}

func TestProviderFileDeletionJournalFailureRollsBackSoleOriginal(t *testing.T) {
	s, db, _ := providerFileFixture(t)
	ctx := context.Background()
	p, e := s.PrepareFileMutation(ctx, "owner", "video", fileFixtureChange("remove-fault", "file-removal", 4))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("CREATE TRIGGER fail_original_journal BEFORE INSERT ON asset_file_deletions BEGIN SELECT RAISE(ABORT,'synthetic journal failure'); END"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.CommitReferences(ctx, "owner", "video", p.IntentID, 5, true); e == nil {
		t.Fatal("missing original journal acknowledged")
	}
	if count(t, db, "SELECT count(*) FROM visual_assets WHERE id='audio'") != 1 || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 || count(t, db, "SELECT count(*) FROM asset_file_deletions") != 0 {
		t.Fatal("journal failure lost original or pin")
	}
	if _, e = db.Exec("DROP TRIGGER fail_original_journal"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.CommitReferences(ctx, "owner", "video", p.IntentID, 5, true); e != nil {
		t.Fatal(e)
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 1 {
		t.Fatal("recovery did not journal exactly one original")
	}
}
