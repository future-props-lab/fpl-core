package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func originalSource(t *testing.T, body []byte) (*os.File, string) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "source-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	if _, err = file.Write(body); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	return file, hex.EncodeToString(sum[:])
}
func originalRequest(hash string, size int64) OriginalRequest {
	return OriginalRequest{Owner: "owner", RequestID: "same-request", Filename: "原件.txt", MIME: "text/plain", SHA256: hash, ByteSize: size, MaxBytes: 1 << 20, Placement: Asset{VideoProjectID: sql.NullString{String: "project", Valid: true}}}
}
func originalRecordInsert(t *testing.T, db *sql.DB, record Asset) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO visual_assets(id,owner_user_id,project_id,galgame_project_id,video_editor_project_id,motion_compositor_project_id,folder_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, record.ID, record.OwnerID, record.ProjectID, record.GalgameProjectID, record.VideoProjectID, record.MotionProjectID, record.FolderID, record.OriginalFilename, record.DisplayName, record.StorageKey, record.StorageVersion, record.Kind, record.MIMEType, record.ByteSize, record.Revision, record.CreatedAt, record.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
}
func originalPaths(t *testing.T, p *PreparedOriginal) (string, string) {
	t.Helper()
	path, err := p.store.candidate(p.Record())
	if err != nil {
		t.Fatal(err)
	}
	return path, filepath.Join(p.store.root, originalStageDirectory, p.markerName)
}
func requireOriginalExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatal("expected retained original/evidence", path, err)
	}
}

func TestOriginalStageLeavesSQLToProviderPreservesOffsetAndCommitsPublishedBytes(t *testing.T) {
	store, db, _ := assetFixture(t)
	ctx := context.Background()
	body := []byte("中文原件 retained unchanged")
	source, hash := originalSource(t, body)
	if _, err := source.Seek(5, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	before := count(t, db, "SELECT count(*) FROM visual_assets")
	prepared, err := store.PrepareOriginal(ctx, originalRequest(hash, int64(len(body))), source)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	if offset, _ := source.Seek(0, io.SeekCurrent); offset != 5 {
		t.Fatal("source offset changed", offset)
	}
	record := prepared.Record()
	if record.ID == "" || record.StorageKey == "" || record.StorageVersion != 2 || record.OwnerID != "owner" || !record.VideoProjectID.Valid || record.VideoProjectID.String != "project" || record.ByteSize != int64(len(body)) {
		t.Fatal(record)
	}
	if count(t, db, "SELECT count(*) FROM visual_assets") != before {
		t.Fatal("preparation wrote a business row")
	}
	path, marker := originalPaths(t, prepared)
	requireOriginalExists(t, path)
	requireOriginalExists(t, marker)
	markerInfo, err := os.Stat(marker)
	if err != nil || markerInfo.Mode().Perm() != 0600 {
		t.Fatal("marker not private", err)
	}
	if err = prepared.Committed(ctx); err == nil {
		t.Fatal("missing SQL publication acknowledged")
	}
	originalRecordInsert(t, db, record)
	if err = prepared.DiscardKnownRollback(ctx); err == nil {
		t.Fatal("published original deleted as rollback")
	}
	if err = prepared.Committed(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("committed stage marker not settled", err)
	}
	file, fact, err := store.Content(ctx, "owner", record.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil || string(data) != string(body) || fact.StorageKey != record.StorageKey {
		t.Fatal("published bytes differ", err)
	}
	if err = prepared.Committed(ctx); err != nil {
		t.Fatal("committed retry", err)
	}
	if err = prepared.Close(); err != nil {
		t.Fatal(err)
	}
	requireOriginalExists(t, path)
}
func TestOriginalStageConcurrentLeasesNeverShareOrDeleteAnotherWinner(t *testing.T) {
	store, db, _ := assetFixture(t)
	ctx := context.Background()
	body := []byte("one logical request, independent leases")
	source, hash := originalSource(t, body)
	request := originalRequest(hash, int64(len(body)))
	prepared := make(chan *PreparedOriginal, 8)
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			stage, err := store.PrepareOriginal(ctx, request, source)
			if err != nil {
				t.Error(err)
				return
			}
			prepared <- stage
		})
	}
	workers.Wait()
	close(prepared)
	stages := []*PreparedOriginal{}
	ids, keys := map[string]bool{}, map[string]bool{}
	for stage := range prepared {
		stages = append(stages, stage)
		defer stage.Close()
		record := stage.Record()
		if ids[record.ID] || keys[record.StorageKey] {
			t.Fatal("preparations share physical ownership")
		}
		ids[record.ID] = true
		keys[record.StorageKey] = true
	}
	if len(stages) != 8 {
		t.Fatal("lease count", len(stages))
	}
	winner := stages[0]
	originalRecordInsert(t, db, winner.Record())
	if err := winner.Committed(ctx); err != nil {
		t.Fatal(err)
	}
	winnerPath, _ := originalPaths(t, winner)
	for _, loser := range stages[1:] {
		path, marker := originalPaths(t, loser)
		if err := loser.DiscardKnownRollback(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("loser original retained after confirmed rollback", err)
		}
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("loser marker retained", err)
		}
		if err := loser.DiscardKnownRollback(ctx); err != nil {
			t.Fatal("rollback retry", err)
		}
		requireOriginalExists(t, winnerPath)
	}
	data, err := os.ReadFile(winnerPath)
	if err != nil || string(data) != string(body) {
		t.Fatal("loser cleanup harmed winner", err)
	}
}
func TestOriginalStageDBUnavailableCloseAndMismatchedPublicationRetainEvidence(t *testing.T) {
	for _, mode := range []string{"database-unavailable", "close-only", "wrong-size", "wrong-scope", "wrong-mime"} {
		t.Run(mode, func(t *testing.T) {
			store, db, _ := assetFixture(t)
			ctx := context.Background()
			body := []byte("keep original on uncertain publication")
			source, hash := originalSource(t, body)
			stage, err := store.PrepareOriginal(ctx, originalRequest(hash, int64(len(body))), source)
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			path, marker := originalPaths(t, stage)
			switch mode {
			case "database-unavailable":
				db.Close()
				if err = stage.DiscardKnownRollback(ctx); err == nil {
					t.Fatal("unavailable DB permitted deletion")
				}
				if err = stage.Committed(ctx); err == nil {
					t.Fatal("unavailable DB confirmed publication")
				}
			case "close-only":
				if err = stage.Close(); err != nil {
					t.Fatal(err)
				}
				if err = stage.DiscardKnownRollback(ctx); err == nil {
					t.Fatal("closed ownership deleted bytes")
				}
			default:
				record := stage.Record()
				if mode == "wrong-size" {
					record.ByteSize++
				}
				if mode == "wrong-scope" {
					record.VideoProjectID.String = "other"
				}
				if mode == "wrong-mime" {
					record.MIMEType = "application/json"
				}
				originalRecordInsert(t, db, record)
				if err = stage.Committed(ctx); err == nil {
					t.Fatal("mismatched row confirmed")
				}
				if err = stage.DiscardKnownRollback(ctx); err == nil {
					t.Fatal("existing mismatched publication deleted")
				}
			}
			requireOriginalExists(t, path)
			requireOriginalExists(t, marker)
		})
	}
}
func TestOriginalStageHashSourceSizeAndPlacementValidationNeverPublish(t *testing.T) {
	for _, mode := range []string{"wrong-hash", "wrong-size", "bad-magic", "two-projects", "foreign-placement-owner", "overflow", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			store, db, root := assetFixture(t)
			body := []byte("unchanged input")
			source, hash := originalSource(t, body)
			request := originalRequest(hash, int64(len(body)))
			ctx := context.Background()
			switch mode {
			case "wrong-hash":
				request.SHA256 = strings.Repeat("0", 64)
			case "wrong-size":
				request.ByteSize++
			case "bad-magic":
				request.Filename = "not-an-image.png"
				request.MIME = "image/png"
			case "two-projects":
				request.Placement.ProjectID = sql.NullString{String: "other", Valid: true}
			case "foreign-placement-owner":
				request.Placement.OwnerID = "foreign"
			case "overflow":
				request.ByteSize = 1<<63 - 1
				request.MaxBytes = request.ByteSize
			case "canceled":
				canceled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = canceled
			}
			before := count(t, db, "SELECT count(*) FROM visual_assets")
			stage, err := store.PrepareOriginal(ctx, request, source)
			if err == nil || stage != nil {
				if stage != nil {
					stage.Close()
				}
				t.Fatal("invalid input prepared", mode, err)
			}
			if count(t, db, "SELECT count(*) FROM visual_assets") != before {
				t.Fatal("invalid preparation wrote SQL")
			}
			markerFiles, readErr := os.ReadDir(filepath.Join(root, originalStageDirectory))
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatal(readErr)
			}
			if len(markerFiles) != 0 {
				t.Fatal("known prepublication rejection retained a false prepared marker", markerFiles)
			}
		})
	}
}

type originalHookContext struct {
	context.Context
	root string
	once sync.Once
	hook func()
}

func (c *originalHookContext) Err() error {
	if err := c.Context.Err(); err != nil {
		return err
	}
	entries, _ := os.ReadDir(filepath.Join(c.root, originalStageDirectory))
	if len(entries) > 0 {
		c.once.Do(c.hook)
	}
	return c.Context.Err()
}
func TestOriginalStageRejectsSourceChangesEvenWhenBytesAndMtimeAreRestored(t *testing.T) {
	for _, restore := range []bool{false, true} {
		t.Run(map[bool]string{false: "changed-bytes", true: "restored-bytes-and-mtime"}[restore], func(t *testing.T) {
			store, _, root := assetFixture(t)
			body := []byte("original immutable source")
			source, hash := originalSource(t, body)
			before, _ := source.Stat()
			changed := false
			ctx := &originalHookContext{Context: context.Background(), root: root, hook: func() {
				changed = true
				if _, err := source.WriteAt([]byte("X"), 0); err != nil {
					t.Error(err)
				}
				if restore {
					source.WriteAt(body[:1], 0)
					if err := os.Chtimes(source.Name(), before.ModTime(), before.ModTime()); err != nil {
						t.Error(err)
					}
				}
			}}
			if stage, err := store.PrepareOriginal(ctx, originalRequest(hash, int64(len(body))), source); err == nil || stage != nil {
				if stage != nil {
					stage.Close()
				}
				t.Fatal("source version change accepted", err)
			}
			if !changed {
				t.Fatal("source-change injection did not run after preparation marker")
			}
		})
	}
}
func TestOriginalStageAncestorSwapNeverRedirectsWritesOrRollback(t *testing.T) {
	store, db, root := assetFixture(t)
	ctx := context.Background()
	body := []byte("held original")
	source, hash := originalSource(t, body)
	request := originalRequest(hash, int64(len(body)))
	stage, err := store.PrepareOriginal(ctx, request, source)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	path, marker := originalPaths(t, stage)
	directory := filepath.Dir(path)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(outside, 0700)
	os.WriteFile(filepath.Join(outside, stage.Record().StorageKey), []byte("unrelated"), 0600)
	if err = os.Rename(directory, directory+"-held"); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, directory); err != nil {
		t.Fatal(err)
	}
	originalRecordInsert(t, db, stage.Record())
	if err = stage.Committed(ctx); err == nil {
		t.Fatal("changed canonical ancestry confirmed")
	}
	if _, err = db.Exec(`DELETE FROM visual_assets WHERE id=?`, stage.Record().ID); err != nil {
		t.Fatal(err)
	}
	if err = stage.DiscardKnownRollback(ctx); err != nil {
		t.Fatal(err)
	}
	external, err := os.ReadFile(filepath.Join(outside, stage.Record().StorageKey))
	if err != nil || string(external) != "unrelated" {
		t.Fatal("rollback followed swapped path", err)
	}
	if _, err = os.Stat(filepath.Join(directory+"-held", stage.Record().StorageKey)); !os.IsNotExist(err) {
		t.Fatal("anchored original not cleaned", err)
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("marker not cleaned", err)
	}
	_ = root
}
func TestOriginalStageStreamingAboveOrdinaryUploadLimitPreservesSourceOffset(t *testing.T) {
	store, db, _ := assetFixture(t)
	ctx := context.Background()
	source, err := os.CreateTemp(t.TempDir(), "large-wave-")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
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
	if _, err = source.Write(header); err != nil {
		t.Fatal(err)
	}
	if err = source.Truncate(size); err != nil {
		t.Fatal(err)
	}
	digest := sha256.New()
	if _, err = io.CopyBuffer(digest, io.NewSectionReader(source, 0, size), make([]byte, 64<<10)); err != nil {
		t.Fatal(err)
	}
	source.Seek(137, io.SeekStart)
	request := originalRequest(hex.EncodeToString(digest.Sum(nil)), size)
	request.Filename = "long-original.wav"
	request.MIME = "audio/wav"
	request.MaxBytes = size
	stage, err := store.PrepareOriginal(ctx, request, source)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	if offset, _ := source.Seek(0, io.SeekCurrent); offset != 137 {
		t.Fatal("large source offset changed", offset)
	}
	if stage.Record().ByteSize != size {
		t.Fatal(stage.Record().ByteSize)
	}
	originalRecordInsert(t, db, stage.Record())
	if err = stage.Committed(ctx); err != nil {
		t.Fatal(err)
	}
	file, _, err := store.Content(ctx, "owner", stage.Record().ID)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var tail [16]byte
	if n, err := file.ReadAt(tail[:], size-16); err != nil || n != len(tail) {
		t.Fatal("large original segment missing", n, err)
	}
	if tail != [16]byte{} {
		t.Fatal("large original tail changed")
	}
}
