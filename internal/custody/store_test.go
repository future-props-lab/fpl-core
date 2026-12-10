package custody

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

var background = context.Background()

func fixture(t *testing.T) (*Store, string) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "custody")
	s, err := Initialize(background, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, root
}
func source(t *testing.T, body []byte) *os.File {
	t.Helper()
	f, e := os.CreateTemp(t.TempDir(), "source-")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.Write(body); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
func request(body []byte) ImportRequest {
	placement := []byte("{\n \"project_id\": \"old-project\", \"unknown\": 9007199254740993\n}")
	history := []byte{0xff, 0, 'h', 'i', 's', 't'}
	return ImportRequest{Owner: "owner", RequestID: uuid.NewString(), AssetID: uuid.NewString(), Filename: "原件.txt", MIME: "text/plain", SHA256: digest(body), ByteSize: int64(len(body)), MaxBytes: 1 << 20, Disposition: Unassigned, RawPlacement: placement, RawHistory: history, Source: SourceEvidence{Revision: strings.Repeat("a", 40), ManifestSHA256: digest([]byte("manifest")), IdentitySHA256: digest([]byte("identity")), AssetsSHA256: digest([]byte("assets")), AssetRowSHA256: digest([]byte("row")), PlacementSHA256: digest(placement), HistorySHA256: digest(history)}}
}
func countRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func mustExec(t *testing.T, s *Store, q string) {
	t.Helper()
	if _, err := s.db.Exec(q); err != nil {
		t.Fatal(err)
	}
}
func TestImmutableAliasReuseOwnerIsolationAndNoScopes(t *testing.T) {
	s, root := fixture(t)
	body := []byte("中文 original\n")
	f := source(t, body)
	f.Seek(3, io.SeekStart)
	r := request(body)
	receipt, err := s.Import(background, r, f)
	if err != nil || receipt.State != "committed" {
		t.Fatal(receipt, err)
	}
	if pos, _ := f.Seek(0, io.SeekCurrent); pos != 3 {
		t.Fatal("source offset changed")
	}
	alias, err := s.InspectAlias(background, r.Owner, r.AssetID)
	if err != nil || !bytes.Equal(alias.RawPlacement, r.RawPlacement) || !bytes.Equal(alias.RawHistory, r.RawHistory) || alias.ID != r.AssetID || alias.Disposition != Unassigned {
		t.Fatal(alias, err)
	}
	alias.RawHistory[0] = 0
	again, _ := s.InspectAlias(background, r.Owner, r.AssetID)
	if !bytes.Equal(again.RawHistory, r.RawHistory) {
		t.Fatal("mutable result contaminated store")
	}
	r2 := r
	r2.RequestID = uuid.NewString()
	r2.AssetID = uuid.NewString()
	r2.Disposition = Deferred
	if _, err = s.Import(background, r2, f); err != nil {
		t.Fatal(err)
	}
	if countRows(t, s, "visual_assets") != 1 || countRows(t, s, "custody_blobs") != 1 || countRows(t, s, "custody_holds") != 2 {
		t.Fatal("same-owner SHA not physically shared")
	}
	r3 := r2
	r3.Owner = "foreign"
	r3.AssetID = uuid.NewString()
	r3.RequestID = uuid.NewString()
	if _, err = s.Import(background, r3, f); err != nil {
		t.Fatal(err)
	}
	if countRows(t, s, "visual_assets") != 2 {
		t.Fatal("cross-owner physical file shared")
	}
	if _, err = s.InspectAlias(background, "foreign", r.AssetID); err == nil {
		t.Fatal("foreign alias visible")
	}
	var scoped int
	if err = s.db.QueryRow(`SELECT count(*) FROM visual_assets WHERE project_id IS NOT NULL OR galgame_project_id IS NOT NULL OR video_editor_project_id IS NOT NULL OR motion_compositor_project_id IS NOT NULL OR folder_id IS NOT NULL`).Scan(&scoped); err != nil || scoped != 0 {
		t.Fatal("historical placement granted scope", scoped, err)
	}
	f.Close()
	repeat, err := s.Import(background, r, f)
	if err != nil || repeat != receipt {
		t.Fatal("duplicate read closed descriptor", repeat, err)
	}
	changed := r
	changed.Filename = "changed.txt"
	if _, err = s.Import(background, changed, nil); err == nil {
		t.Fatal("request rebound")
	}
	s.Close()
	s, err = Open(background, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.Import(background, r, nil); err != nil || got != receipt {
		t.Fatal("restart repeat", got, err)
	}
}
func TestConcurrentSameHashAliasesHaveOnePhysicalOriginal(t *testing.T) {
	s, _ := fixture(t)
	body := []byte("same\n")
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		r := request(body)
		f := source(t, body)
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, e := s.Import(background, r, f)
			if e == nil && got.State != "committed" {
				e = fmt.Errorf("unexpected state %s", got.State)
			}
			errs <- e
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	if countRows(t, s, "visual_assets") != 1 || countRows(t, s, "custody_aliases") != n {
		t.Fatal("duplicate bytes or lost aliases")
	}
}
func TestUnknownCommitRetainsEvidenceAndNeverRestages(t *testing.T) {
	s, root := fixture(t)
	body := []byte("unknown\n")
	r := request(body)
	f := source(t, body)
	mustExec(t, s, `CREATE TABLE failure_parent(id INTEGER PRIMARY KEY); CREATE TABLE failure_child(id INTEGER REFERENCES failure_parent(id) DEFERRABLE INITIALLY DEFERRED); CREATE TRIGGER fail_commit AFTER INSERT ON custody_aliases BEGIN INSERT INTO failure_child VALUES(42); END;`)
	got, err := s.Import(background, r, f)
	var unknown *sqlite.CommitError
	if !errors.As(err, &unknown) || got.State != "prepared" {
		t.Fatal("commit unknown became false completion", got, err)
	}
	f.Close()
	repeat, err := s.Import(background, r, f)
	if err != nil || repeat.State != "prepared" {
		t.Fatal("unknown replayed", repeat, err)
	}
	if _, err = s.InspectAlias(background, r.Owner, r.AssetID); err == nil {
		t.Fatal("uncommitted alias exposed")
	}
	s.Close()
	s, err = Open(background, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	repeat, err = s.Import(background, r, nil)
	if err != nil || repeat.State != "prepared" {
		t.Fatal("restart replay", repeat, err)
	}
	if countRows(t, s, "visual_assets") != 0 {
		t.Fatal("unconfirmed transaction exposed")
	}
	other := request(body)
	if _, err = s.Import(background, other, nil); err == nil {
		t.Fatal("pending same SHA copied again")
	}
	var stageID, key string
	if err = s.db.QueryRow("SELECT stage_asset_id,stage_storage_key FROM custody_imports WHERE request_id=?", r.RequestID).Scan(&stageID, &key); err != nil || stageID == "" || key == "" {
		t.Fatal("stage evidence absent", err)
	}
	paths := 0
	filepath.WalkDir(filepath.Join(root, "objects"), func(path string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() && d.Name() == key {
			paths++
		}
		return e
	})
	if paths != 1 {
		t.Fatal("unknown original lost", paths)
	}
}
func TestLostAcknowledgementRetainsRealCompletedReceipt(t *testing.T) {
	s, _ := fixture(t)
	body := []byte("confirmed original\n")
	r := request(body)
	s.afterCommit = func() error { return &sqlite.CommitError{Cause: errors.New("synthetic acknowledgement loss")} }
	got, err := s.Import(background, r, source(t, body))
	var unknown *sqlite.CommitError
	if !errors.As(err, &unknown) || got.State != "committed" {
		t.Fatal(got, err)
	}
	again, err := s.Import(background, r, nil)
	if err != nil || again != got {
		t.Fatal(again, err)
	}
	if countRows(t, s, "visual_assets") != 1 {
		t.Fatal("side effect replayed")
	}
	changed := r
	changed.Disposition = Historical
	if _, err = s.Import(background, changed, nil); err == nil {
		t.Fatal("uncertain writer rebound source")
	}
}
func TestKnownRollbackIgnoreAndAbortPreservePriorWinner(t *testing.T) {
	for _, action := range []string{"IGNORE", "ABORT, 'synthetic rollback'"} {
		t.Run(action, func(t *testing.T) {
			s, _ := fixture(t)
			winner := []byte("winner\n")
			if _, err := s.Import(background, request(winner), source(t, winner)); err != nil {
				t.Fatal(err)
			}
			mustExec(t, s, "CREATE TRIGGER reject_alias BEFORE INSERT ON custody_aliases BEGIN SELECT RAISE("+action+"); END;")
			body := []byte("loser\n")
			r := request(body)
			got, err := s.Import(background, r, source(t, body))
			if err == nil || got.State != "rolled_back" {
				t.Fatal("ignored write acknowledged", got, err)
			}
			if countRows(t, s, "visual_assets") != 1 || countRows(t, s, "custody_blobs") != 1 || countRows(t, s, "custody_aliases") != 1 {
				t.Fatal("rollback lost atomicity")
			}
			if _, err = s.Import(background, r, nil); err != nil {
				t.Fatal("known rollback retried bytes", err)
			}
		})
	}
}
func TestBadDescriptorHashSizeAndCancellationNeverPublishes(t *testing.T) {
	for _, which := range []string{"nil", "closed", "hash", "size", "cancel"} {
		t.Run(which, func(t *testing.T) {
			s, _ := fixture(t)
			body := []byte("input\n")
			r := request(body)
			f := source(t, body)
			ctx := background
			switch which {
			case "nil":
				f = nil
			case "closed":
				f.Close()
			case "hash":
				r.SHA256 = digest([]byte("wrong"))
			case "size":
				r.ByteSize++
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if _, err := s.Import(ctx, r, f); err == nil {
				t.Fatal("invalid source published")
			}
			if countRows(t, s, "visual_assets") != 0 || countRows(t, s, "custody_aliases") != 0 {
				t.Fatal("bad source wrote business fact")
			}
		})
	}
}
func TestDatabaseFailureAfterPreparationKeepsBytes(t *testing.T) {
	s, root := fixture(t)
	body := []byte("db unavailable\n")
	r := request(body)
	s.beforePublish = func() { s.db.Close() }
	got, err := s.Import(background, r, source(t, body))
	if err == nil || got.State != "prepared" {
		t.Fatal(got, err)
	}
	s.Close()
	s, err = Open(background, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err = s.Import(background, r, nil); err != nil || got.State != "prepared" {
		t.Fatal(got, err)
	}
	files, err := os.ReadDir(filepath.Join(root, "objects", ".go-original-stages-v1"))
	if err != nil || len(files) != 1 {
		t.Fatal("stage evidence deleted on DB failure", len(files), err)
	}
}
func TestOpenRejectsAdoptionMissingStorageAndDrift(t *testing.T) {
	s, root := fixture(t)
	s.Close()
	if _, err := Initialize(background, root); err == nil {
		t.Fatal("adopted root")
	}
	mustDB, err := sqlite.Open(background, filepath.Join(root, "custody.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mustDB.Exec("DROP TABLE custody_holds"); err != nil {
		t.Fatal(err)
	}
	mustDB.Close()
	if _, err = Open(background, root); err == nil {
		t.Fatal("drift accepted")
	}
	if _, err = os.Stat(filepath.Join(root, "custody.sqlite3")); err != nil {
		t.Fatal("bad Open rewrote store", err)
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(parent, "empty")
	os.Mkdir(empty, 0700)
	if _, err = Initialize(background, empty); err == nil {
		t.Fatal("empty root adopted")
	}
	missing := filepath.Join(parent, "missing")
	if _, err = Open(background, missing); err == nil {
		t.Fatal("missing root created")
	}
	if _, err = os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Open created root", err)
	}
}
func TestOriginalOverUploadLimitStreamsAndPreservesOffset(t *testing.T) {
	if testing.Short() {
		t.Skip("large original streaming")
	}
	s, _ := fixture(t)
	size := int64(257<<20) + 44
	header := make([]byte, 44)
	copy(header, "RIFF")
	binary.LittleEndian.PutUint32(header[4:], uint32(size-8))
	copy(header[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(header[16:], 16)
	binary.LittleEndian.PutUint16(header[20:], 1)
	binary.LittleEndian.PutUint16(header[22:], 1)
	binary.LittleEndian.PutUint32(header[24:], 8000)
	binary.LittleEndian.PutUint32(header[28:], 16000)
	binary.LittleEndian.PutUint16(header[32:], 2)
	binary.LittleEndian.PutUint16(header[34:], 16)
	copy(header[36:], "data")
	binary.LittleEndian.PutUint32(header[40:], uint32(size-44))
	f := source(t, header)
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	h := shaFile(t, f, size)
	r := request(header)
	r.Filename = "large.wav"
	r.MIME = "audio/wav"
	r.ByteSize = size
	r.MaxBytes = size
	r.SHA256 = h
	f.Seek(137, io.SeekStart)
	got, err := s.Import(background, r, f)
	if err != nil || got.State != "committed" || got.Blob.ByteSize != size {
		t.Fatal(got, err)
	}
	if pos, _ := f.Seek(0, io.SeekCurrent); pos != 137 {
		t.Fatal("offset changed", pos)
	}
	// The scoped baseline port also streams originals above ordinary upload limits.
	p := published(t, s, r, visualApp)
	opened, metadata, err := scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{}).Open(background, readRequest(p))
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	if metadata.ByteSize != size || metadata.SHA256 != h || shaFile(t, opened, size) != h {
		t.Fatal("large scoped original changed")
	}
	if offset, _ := opened.Seek(0, io.SeekCurrent); offset != 0 {
		t.Fatal("validation consumed returned descriptor offset")
	}
	if countRows(t, s, "custody_holds") != 1 || countRows(t, s, "visual_assets") != 1 {
		t.Fatal("scoped read copied or released original")
	}
}

func shaFile(t *testing.T, f *os.File, size int64) string {
	t.Helper()
	h := sha256.New()
	if n, err := io.CopyBuffer(h, io.NewSectionReader(f, 0, size), make([]byte, 64<<10)); err != nil || n != size {
		t.Fatal(n, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestConcurrentSameRequestHasOneReceiptAndStage(t *testing.T) {
	s, _ := fixture(t)
	body := []byte("one request\n")
	r := request(body)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		f := source(t, body)
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.Import(background, r, f); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ImportStatus(background, r.Owner, r.RequestID)
	if err != nil || got.State != "committed" || countRows(t, s, "custody_imports") != 1 || countRows(t, s, "visual_assets") != 1 {
		t.Fatal(got, err)
	}
}
func TestFinalReceiptIgnoreRollsBackAllFacts(t *testing.T) {
	s, _ := fixture(t)
	mustExec(t, s, `CREATE TRIGGER ignore_completion BEFORE UPDATE ON custody_imports WHEN NEW.state='committed' BEGIN SELECT RAISE(IGNORE); END;`)
	body := []byte("no false acknowledgement\n")
	r := request(body)
	got, err := s.Import(background, r, source(t, body))
	if err == nil || got.State != "rolled_back" {
		t.Fatal(got, err)
	}
	for _, table := range []string{"visual_assets", "custody_blobs", "custody_aliases", "custody_holds"} {
		if countRows(t, s, table) != 0 {
			t.Fatal("non-atomic ignored mutation", table)
		}
	}
}
func TestOpenRejectsSymlinkAndMissingComponentWithoutAdoption(t *testing.T) {
	s, root := fixture(t)
	s.Close()
	link := filepath.Join(filepath.Dir(root), "linked")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(background, link); err == nil {
		t.Fatal("symlink root adopted")
	}
	db := filepath.Join(root, "custody.sqlite3")
	if err := os.Rename(db, db+".retained"); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(background, root); err == nil {
		t.Fatal("missing db created")
	}
	if _, err := os.Stat(db); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Open manufactured database", err)
	}
}
func TestSourceVersionAndEvidenceTamperingFailClosed(t *testing.T) {
	s, _ := fixture(t)
	body := []byte("untouched\n")
	r := request(body)
	f := source(t, body)
	before, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt([]byte("X"), 0); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(f.Name(), before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, _ := f.Stat()
	if sameChangeTime(before, after) {
		t.Fatal("restoring mtime hid FD version change")
	}
	if err = verifySource(background, f, r); err == nil {
		t.Fatal("changed source accepted")
	}
	original := source(t, body)
	if _, err = s.Import(background, r, original); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, `UPDATE visual_assets SET project_id='must-not-be-granted'`)
	if _, err = s.ImportStatus(background, r.Owner, r.RequestID); err == nil {
		t.Fatal("scope mutation accepted as original custody")
	}
}

// Custody evidence cannot be accidentally supplied as the ordinary Assets
// registry/retention port: old aliases are not its physical internal identities.
func TestHistoricalCustodyDoesNotMintCurrentPinsAndPhysicalDeletionIsRestricted(t *testing.T) {
	s, _ := fixture(t)
	body := []byte("immutable shared bytes\n")
	var canonical string
	for _, disposition := range []Disposition{Quarantined, Historical, Deferred, Unassigned, Owned} {
		r := request(body)
		r.Disposition = disposition
		if _, err := s.Import(background, r, source(t, body)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.originals.Describe(background, r.Owner, r.AssetID); err == nil {
			t.Fatal("old alias exposed as public library asset", disposition)
		}
		change := assets.ReferenceChange{RequestID: uuid.NewString(), Kind: "note", ResourceID: uuid.NewString(), Expected: -1, Assets: []string{r.AssetID}}
		if _, err := s.originals.PrepareLibraryReferences(background, r.Owner, "thought", change); err == nil {
			t.Fatal("history became live retention", disposition)
		}
	}
	if countRows(t, s, "asset_reference_pins") != 0 || countRows(t, s, "asset_prepared_pins") != 0 || countRows(t, s, "asset_reference_intents") != 0 {
		t.Fatal("custody granted current/prepared reference authority")
	}
	if err := s.db.QueryRow("SELECT asset_id FROM custody_blobs").Scan(&canonical); err != nil {
		t.Fatal(err)
	}
	if err := s.originals.DeleteLibraryFile(background, "owner", canonical, 0); err == nil {
		t.Fatal("generic cleanup deleted held shared original")
	}
	if countRows(t, s, "asset_file_deletions") != 0 || countRows(t, s, "visual_assets") != 1 || countRows(t, s, "custody_holds") != 5 {
		t.Fatal("failed deletion leaked cleanup intent or lost custody hold")
	}
	f, _, err := s.originals.Content(background, "owner", canonical)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	actual, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(actual, body) {
		t.Fatal("held original changed", err)
	}
}
