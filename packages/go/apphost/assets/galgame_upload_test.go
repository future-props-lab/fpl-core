package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediatools"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func readyUploadScope(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	c := storyChange("scope", -1)
	r, err := s.PrepareStoryReferences(ctx, "owner", c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
}

func TestGalgamePublicTypedUploadManifestOracles(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-galgame-upload-manifests.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Name        string         `json:"name"`
			Members     []UploadMember `json:"members"`
			Raw         string         `json:"raw"`
			Fingerprint string         `json:"fingerprint"`
			Error       bool           `json:"error"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	if len(corpus.Cases) != 21 {
		t.Fatal("incomplete upload manifest corpus")
	}
	for _, sample := range corpus.Cases {
		t.Run(sample.Name, func(t *testing.T) {
			body, fp, err := GalgameManifest(sample.Members)
			if sample.Error {
				if err == nil {
					t.Fatal("invalid source description accepted")
				}
				return
			}
			if err != nil || string(body) != sample.Raw || fp != sample.Fingerprint {
				t.Fatal("typed manifest spelling/fingerprint differs", err)
			}
		})
	}
}
func TestFiveHundredMemberBatchOpensOnlyOneSourceAtATime(t *testing.T) {
	s, db, _ := assetFixture(t)
	readyUploadScope(t, s)
	ctx := context.Background()
	member, files := uploadInputs(t, `[]`)
	members := make([]UploadMember, 500)
	for i := range members {
		members[i] = member[0]
		members[i].Filename = fmt.Sprintf("generated-%03d.json", i)
	}
	var last *os.File
	opened := 0
	result, err := s.UploadGalgame(ctx, GalgameUploadRequest{Owner: "owner", Project: "story-project", Request: strings.Repeat("f", 32), Members: members, Maximum: 200 << 20, Authorize: func(context.Context) error { return nil }, Open: func(context.Context, int) (*os.File, error) {
		if last != nil {
			if _, err := last.Stat(); !errors.Is(err, os.ErrClosed) {
				return nil, fmt.Errorf("preceding input descriptor is still open")
			}
		}
		file, err := os.Open(files[0].Name())
		last = file
		opened++
		return file, err
	}})
	if err != nil || len(result) != 500 || opened != 500 {
		t.Fatal("batch capacity/descriptor lifecycle", len(result), opened, err)
	}
	if count(t, db, "SELECT count(*) FROM visual_assets WHERE galgame_project_id='story-project'") != 500 {
		t.Fatal("large batch partially committed")
	}
}
func uploadInputs(t *testing.T, bodies ...string) ([]UploadMember, []*os.File) {
	t.Helper()
	members := []UploadMember{}
	files := []*os.File{}
	for i, body := range bodies {
		filename := "generated-" + string(rune('a'+i)) + ".json"
		data := []byte(body)
		sum := sha256.Sum256(data)
		members = append(members, UploadMember{Filename: filename, MIME: "application/json", Bytes: int64(len(data)), SHA: hex.EncodeToString(sum[:])})
		path := filepath.Join(t.TempDir(), filename)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close() })
		files = append(files, file)
	}
	return members, files
}

func uploadBatch(s *Store, ctx context.Context, owner, project, request string, members []UploadMember, files []*os.File, maximum int64, tools mediatools.Tools, active func(context.Context) error) ([]GalgameFile, error) {
	return s.UploadGalgame(ctx, GalgameUploadRequest{Owner: owner, Project: project, Request: request, Members: members, Maximum: maximum, Tools: tools, Authorize: active, Open: func(_ context.Context, index int) (*os.File, error) { return os.Open(files[index].Name()) }})
}
func TestGalgameBatchUploadPublishesAtomicallyAndReplaysExactReceipt(t *testing.T) {
	s, db, _ := assetFixture(t)
	readyUploadScope(t, s)
	ctx := context.Background()
	members, files := uploadInputs(t, `{"text":"Generated 🧭"}`, `[true,1,null]`)
	request := strings.Repeat("a", 32)
	calls := 0
	active := func(context.Context) error { calls++; return nil }
	first, err := uploadBatch(s, ctx, "owner", "story-project", request, members, files, 200<<20, mediatools.Tools{}, active)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || calls != 2 || count(t, db, "SELECT count(*) FROM asset_galgame_upload_stages") != 0 || count(t, db, "SELECT count(*) FROM asset_galgame_upload_receipts") != 1 {
		t.Fatal("batch publication or receipt missing")
	}
	for i, result := range first {
		if result.Inspection == nil || result.Inspection.SHA != members[i].SHA || result.ByteSize != members[i].Bytes || result.OriginalFilename != members[i].Filename {
			t.Fatal("receipt does not bind original")
		}
		file, asset, err := s.Content(ctx, "owner", result.ID)
		if err != nil {
			t.Fatal(err)
		}
		file.Close()
		if !asset.GalgameProjectID.Valid || asset.GalgameProjectID.String != "story-project" {
			t.Fatal("uploaded file escaped project")
		}
	}
	replay, err := uploadBatch(s, ctx, "owner", "story-project", request, members, files, 200<<20, mediatools.Tools{}, active)
	if err != nil || !reflect.DeepEqual(first, replay) {
		t.Fatal("exact upload replay", err)
	}
	_, fingerprint, err := GalgameManifest(members)
	if err != nil {
		t.Fatal(err)
	}
	found, err := s.FindGalgameUpload(ctx, "owner", "story-project", request, fingerprint)
	if err != nil || !reflect.DeepEqual(first, found) {
		t.Fatal("read-only receipt lookup", err)
	}
	changed := append([]UploadMember{}, members...)
	changed[0].Filename = "changed.json"
	if _, err := uploadBatch(s, ctx, "owner", "story-project", request, changed, files, 200<<20, mediatools.Tools{}, active); err == nil {
		t.Fatal("same request accepted changed manifest")
	}
	if count(t, db, "SELECT count(*) FROM visual_assets WHERE galgame_project_id='story-project'") != 2 {
		t.Fatal("replay created duplicate originals")
	}
}
func TestGalgameFailedBatchAndRevokedAuthorityDoNotPublishPartialFiles(t *testing.T) {
	for _, mode := range []string{"invalid-second-file", "revoked-before-publication", "receipt-sql-failure"} {
		t.Run(mode, func(t *testing.T) {
			s, db, root := assetFixture(t)
			readyUploadScope(t, s)
			ctx := context.Background()
			bodies := []string{`{"valid":true}`, `{"second":true}`}
			if mode == "invalid-second-file" {
				bodies[1] = `{"invalid":}`
			}
			members, files := uploadInputs(t, bodies...)
			calls := 0
			active := func(context.Context) error {
				calls++
				if mode == "revoked-before-publication" && calls == 2 {
					return fault.New(401, "unauthorized", "Generated revocation")
				}
				return nil
			}
			if mode == "receipt-sql-failure" {
				if _, err := db.Exec("CREATE TRIGGER synthetic_receipt_failure BEFORE INSERT ON asset_galgame_upload_receipts BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
					t.Fatal(err)
				}
			}
			request := strings.Repeat("b", 32)
			if _, err := uploadBatch(s, ctx, "owner", "story-project", request, members, files, 200<<20, mediatools.Tools{}, active); err == nil {
				t.Fatal("injected failure not exercised")
			}
			if count(t, db, "SELECT count(*) FROM visual_assets WHERE galgame_project_id='story-project'") != 0 || count(t, db, "SELECT count(*) FROM asset_galgame_upload_receipts") != 0 || count(t, db, "SELECT count(*) FROM asset_galgame_upload_stages WHERE state='aborted' AND storage_keys='[]'") != 1 {
				t.Fatal("failed batch published partial data")
			}
			directory := filepath.Join(root, "accounts", "owner", "applications", "galgame-workshop", "projects", "story-project", "assets")
			entries, err := os.ReadDir(directory)
			if err != nil || len(entries) != 0 {
				t.Fatal("failed batch left written originals", len(entries), err)
			}
			_, fingerprint, _ := GalgameManifest(members)
			if _, err := s.FindGalgameUpload(ctx, "owner", "story-project", request, fingerprint); err == nil {
				t.Fatal("known abort lost its terminal state")
			}
		})
	}
}
func TestGalgameStartupResolvesInterruptedStagingAndKeepsPublishedOriginals(t *testing.T) {
	s, db, root := assetFixture(t)
	readyUploadScope(t, s)
	ctx := context.Background()
	members, files := uploadInputs(t, `{"generated":1}`)
	_, fp, _ := GalgameManifest(members)
	request := strings.Repeat("c", 32)
	stage, err := s.reserveGalgameUpload(ctx, "owner", "story-project", request, fp, 1)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "accounts", "owner", "applications", "galgame-workshop", "projects", "story-project", "assets", stage.Keys[0])
	if err := os.WriteFile(path, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverGalgameUploadsExclusive(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("uncommitted staged original survived recovery")
	}
	if err := s.RecoverGalgameUploadsExclusive(ctx); err != nil {
		t.Fatal("recovery replay", err)
	}
	if _, err := db.Exec("CREATE TRIGGER synthetic_stage_cleanup_failure BEFORE DELETE ON asset_galgame_upload_stages BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	publishedRequest := strings.Repeat("d", 32)
	if _, err := uploadBatch(s, ctx, "owner", "story-project", publishedRequest, members, files, 200<<20, mediatools.Tools{}, func(context.Context) error { return nil }); err == nil {
		t.Fatal("cleanup acknowledgement failure not exercised")
	}
	found, err := s.FindGalgameUpload(ctx, "owner", "story-project", publishedRequest, fp)
	if err != nil || len(found) != 1 {
		t.Fatal("known commit receipt lost", err)
	}
	if _, err := db.Exec("DROP TRIGGER synthetic_stage_cleanup_failure"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverGalgameUploadsExclusive(ctx); err != nil {
		t.Fatal(err)
	}
	file, _, err := s.Content(ctx, "owner", found[0].ID)
	if err != nil {
		t.Fatal("recovery deleted published original", err)
	}
	file.Close()
	if count(t, db, "SELECT count(*) FROM asset_galgame_upload_stages WHERE state='open'") != 0 {
		t.Fatal("published stage did not settle")
	}
}
func TestGalgameRecoveryRefusesToDeleteAnActiveOriginalWithoutItsReceipt(t *testing.T) {
	s, db, root := assetFixture(t)
	readyUploadScope(t, s)
	ctx := context.Background()
	members, _ := uploadInputs(t, `{"generated":1}`)
	_, fp, _ := GalgameManifest(members)
	request := strings.Repeat("e", 32)
	stage, err := s.reserveGalgameUpload(ctx, "owner", "story-project", request, fp, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO visual_assets(id,owner_user_id,galgame_project_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES('protected','owner','story-project','fixture.json','Generated',?,2,'document','application/json',0,0,'2026-01-01','2026-01-01')", stage.Keys[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverGalgameUploadsExclusive(ctx); err == nil {
		t.Fatal("inconsistent stage silently deleted active original")
	}
	path := filepath.Join(root, "accounts", "owner", "applications", "galgame-workshop", "projects", "story-project", "assets", stage.Keys[0])
	if _, err := os.Stat(path); err != nil {
		t.Fatal("active original lost", err)
	}
	if _, err := db.Exec("INSERT INTO asset_galgame_upload_receipts(owner_user_id,request_id,project_id,fingerprint,result) VALUES('owner',?,'story-project',?,'[{}]')", request, fp); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FindGalgameUpload(ctx, "owner", "story-project", request, fp); err == nil {
		t.Fatal("malformed historical receipt accepted")
	}
	if err := s.RecoverGalgameUploadsExclusive(ctx); err == nil {
		t.Fatal("malformed receipt erased recovery evidence")
	}
	var raw string
	if err := db.QueryRow("SELECT storage_keys FROM asset_galgame_upload_stages WHERE request_id=?", request).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var retained []string
	if json.Unmarshal([]byte(raw), &retained) != nil || len(retained) != 1 {
		t.Fatal("recovery evidence changed")
	}
}
