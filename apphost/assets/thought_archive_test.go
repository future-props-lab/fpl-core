package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func thoughtOriginal() ([]byte, ThoughtArchiveDescription) {
	raw := []byte("Synthetic original bytes")
	sum := sha256.Sum256(raw)
	return raw, ThoughtArchiveDescription{Kind: "attachment", Filename: "original.txt", MIME: "text/plain", Bytes: int64(len(raw)), SHA: hex.EncodeToString(sum[:])}
}
func TestThoughtArchivePublicationKeepsAllResourceProjectionsAndReplaysExactly(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	key := ArchiveKey{BatchID: strings.Repeat("1", 32), SourceSHA: strings.Repeat("2", 64)}
	raw, description := thoughtOriginal()
	staged, err := s.StageThoughtArchive(ctx, "owner", key, 0, description, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Describe(ctx, "owner", staged.ID); err == nil {
		t.Fatal("private staged file visible")
	}
	replay, err := s.StageThoughtArchive(ctx, "owner", key, 0, description, raw)
	if err != nil || replay.ID != staged.ID || replay.StorageKey != staged.StorageKey {
		t.Fatal("duplicate original", err)
	}
	fingerprint, _ := description.Fingerprint()
	manifest := ThoughtArchiveManifest{Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: fingerprint}}, Projections: []ThoughtArchiveProjection{{Kind: "knowledge-base", ID: uuid.NewString(), Revision: 0, Assets: []string{}}, {Kind: "note", ID: uuid.NewString(), Revision: 7, Assets: []string{staged.ID}}, {Kind: "template", ID: uuid.NewString(), Revision: 0, Assets: []string{staged.ID}}}}
	digest, err := manifest.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleThoughtArchive(ctx, "owner", key, true, digest); err == nil {
		t.Fatal("unsealed publication")
	}
	if state, err := s.SealThoughtArchive(ctx, "owner", key, manifest); err != nil || state != "sealed" {
		t.Fatal(state, err)
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_sets") != 0 {
		t.Fatal("source unknown projections published")
	}
	if _, err := s.SettleThoughtArchive(ctx, "other", key, true, digest); err == nil {
		t.Fatal("cross-account settlement")
	}
	if _, err := s.SettleThoughtArchive(ctx, "owner", key, true, strings.Repeat("f", 64)); err == nil {
		t.Fatal("wrong manifest settlement")
	}
	if state, err := s.SettleThoughtArchive(ctx, "owner", key, true, digest); err != nil || state != "published" {
		t.Fatal(state, err)
	}
	if state, err := s.SettleThoughtArchive(ctx, "owner", key, true, digest); err != nil || state != "published" {
		t.Fatal("terminal receipt replay", err)
	}
	if _, err := s.SettleThoughtArchive(ctx, "owner", key, false, ""); err == nil {
		t.Fatal("published outcome reversed")
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_sets") != 3 || count(t, db, "SELECT count(*) FROM asset_reference_pins") != 2 {
		t.Fatal("resource closure incomplete")
	}
	var revision int64
	if err := db.QueryRow("SELECT resource_revision FROM asset_reference_sets WHERE resource_kind='note'").Scan(&revision); err != nil || revision != 7 {
		t.Fatal("history revision changed", err)
	}
	if err := s.DeleteLibraryFile(ctx, "owner", staged.ID, 0); err == nil {
		t.Fatal("historical original unpinned")
	}
	file, published, err := s.Content(ctx, "owner", staged.ID)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if published.ByteSize != description.Bytes {
		t.Fatal("original size changed")
	}
}

func TestThoughtArchiveFailureRollsBackPublicationAndKnownAbortCleansOnlyItsFile(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	raw, description := thoughtOriginal()
	key := ArchiveKey{BatchID: strings.Repeat("3", 32), SourceSHA: strings.Repeat("4", 64)}
	staged, err := s.StageThoughtArchive(ctx, "owner", key, 0, description, raw)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, _ := description.Fingerprint()
	note := uuid.NewString()
	manifest := ThoughtArchiveManifest{Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: fingerprint}}, Projections: []ThoughtArchiveProjection{{Kind: "note", ID: note, Revision: 2, Assets: []string{staged.ID}}}}
	if _, err := s.SealThoughtArchive(ctx, "owner", key, manifest); err != nil {
		t.Fatal(err)
	}
	digest, _ := manifest.Fingerprint()
	if _, err := db.Exec("CREATE TRIGGER injected_projection_failure BEFORE INSERT ON asset_reference_sets BEGIN SELECT RAISE(ABORT,'synthetic failure'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleThoughtArchive(ctx, "owner", key, true, digest); err == nil {
		t.Fatal("injected source publication succeeded")
	}
	if _, err := s.Describe(ctx, "owner", staged.ID); err == nil {
		t.Fatal("half-published metadata exposed")
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_sets") != 0 || count(t, db, "SELECT count(*) FROM asset_reference_pins") != 0 {
		t.Fatal("failed publication retained partial pins")
	}
	if _, err := db.Exec("DROP TRIGGER injected_projection_failure"); err != nil {
		t.Fatal(err)
	}
	if state, err := s.SettleThoughtArchive(ctx, "owner", key, true, digest); err != nil || state != "published" {
		t.Fatal("known committed source could not resume settlement", state, err)
	}
	if _, err := s.Describe(ctx, "owner", staged.ID); err != nil {
		t.Fatal("known source original lost", err)
	}
	// A separate source batch has a known abort and may clean its own staged
	// original. A publication failure never converts the committed batch above
	// into an abort or removes its original.
	committed := staged.ID
	key.BatchID = strings.Repeat("b", 32)
	staged, err = s.StageThoughtArchive(ctx, "owner", key, 0, description, raw)
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.path(staged)
	if err != nil {
		t.Fatal(err)
	}
	if state, err := s.SettleThoughtArchive(ctx, "owner", key, false, ""); err != nil || state != "aborted" {
		t.Fatal(state, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("file removed before durable cleanup")
	}
	if _, err := s.CleanupOnce(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("aborted exact file retained")
	}
	if _, err := s.Describe(ctx, "owner", "audio"); err != nil {
		t.Fatal("unrelated original removed", err)
	}
	if _, err := s.Describe(ctx, "owner", committed); err != nil {
		t.Fatal("committed original cleaned by another abort", err)
	}
	if _, err := s.StageThoughtArchive(ctx, "owner", key, 0, description, raw); err == nil {
		t.Fatal("aborted stage resumed")
	}
	if _, err := s.SettleThoughtArchive(ctx, "owner", key, true, digest); err == nil {
		t.Fatal("known abort reversed")
	}
}

func TestThoughtArchiveFingerprintsMatchArchivedPublicProtocol(t *testing.T) {
	// Generated from the provider's public ThoughtUploadDescription and
	// ArchiveManifest declarations, with synthetic content and identifiers.
	description := ThoughtArchiveDescription{Kind: "attachment", Filename: "原件.txt", MIME: "text/plain", Bytes: 20, SHA: strings.Repeat("a", 64)}
	hash, err := description.Fingerprint()
	if err != nil || hash != "ae235c1bef1678834e96545947402bbb1a85c31ef92791bb67ffbdc9e6175624" {
		t.Fatal("descriptor wire digest changed", hash, err)
	}
	hash, err = (ThoughtArchiveManifest{}).Fingerprint()
	if err != nil || hash != "9a58bc3dcf8027a13238da0e4cf31f558a337d34ab86b8e3e70053923bbba7c8" {
		t.Fatal("empty manifest wire digest changed", hash, err)
	}
	manifest := ThoughtArchiveManifest{Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: strings.Repeat("a", 64)}}, Projections: []ThoughtArchiveProjection{{Kind: "note", ID: "11111111-1111-4111-8111-111111111111", Revision: 9, Assets: []string{"b", "a"}}}}
	hash, err = manifest.Fingerprint()
	if err != nil || hash != "58d2870cb3dc536b2defd1706d6d0eda21442892383f8355f3963281c09afb85" {
		t.Fatal("manifest wire digest changed", hash, err)
	}
	if manifest.Projections[0].Assets[0] != "b" {
		t.Fatal("fingerprinting mutated caller input")
	}
}

func TestThoughtArchiveEmptyAndConflictBoundaries(t *testing.T) {
	s, _, _ := assetFixture(t)
	ctx := context.Background()
	raw, description := thoughtOriginal()
	key := ArchiveKey{BatchID: strings.Repeat("5", 32), SourceSHA: strings.Repeat("6", 64)}
	manifest := ThoughtArchiveManifest{Projections: []ThoughtArchiveProjection{{Kind: "note", ID: uuid.NewString(), Revision: 0}}}
	if _, err := s.SealThoughtArchive(ctx, "owner", key, manifest); err != nil {
		t.Fatal("empty file backup cannot seal", err)
	}
	digest, _ := manifest.Fingerprint()
	if _, err := s.SettleThoughtArchive(ctx, "owner", key, true, digest); err != nil {
		t.Fatal("empty file backup cannot publish", err)
	}
	if _, err := s.StageThoughtArchive(ctx, "owner", key, 0, description, raw); err == nil {
		t.Fatal("sealed inventory changed")
	}
	key.BatchID = strings.Repeat("7", 32)
	staged, err := s.StageThoughtArchive(ctx, "owner", key, 0, description, raw)
	if err != nil {
		t.Fatal(err)
	}
	wrong := key
	wrong.SourceSHA = strings.Repeat("8", 64)
	if _, err := s.StageThoughtArchive(ctx, "owner", wrong, 0, description, raw); err == nil {
		t.Fatal("source digest changed")
	}
	changed := description
	changed.Filename = "different.txt"
	if _, err := s.StageThoughtArchive(ctx, "owner", key, 0, changed, raw); err == nil {
		t.Fatal("descriptor changed")
	}
	fingerprint, _ := description.Fingerprint()
	for _, m := range []ThoughtArchiveManifest{
		{Files: []ArchiveFileKey{{Ordinal: 1, DescriptorSHA: fingerprint}}},
		{Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: fingerprint}}, Projections: []ThoughtArchiveProjection{{Kind: "note", ID: uuid.NewString(), Assets: []string{"audio"}}}},
		{Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: fingerprint}}, Projections: []ThoughtArchiveProjection{{Kind: "publication", ID: uuid.NewString(), Assets: []string{staged.ID}}}},
	} {
		if _, err := s.SealThoughtArchive(ctx, "owner", key, m); err == nil {
			t.Fatal("foreign or incomplete projection sealed")
		}
	}
}

func TestArchiveSnapshotsCannotSubstituteAnAssetIdentityInCachedReceipts(t *testing.T) {
	for _, thought := range []bool{false, true} {
		s, db, _ := assetFixture(t)
		ctx := context.Background()
		key := ArchiveKey{BatchID: strings.Repeat("9", 32), SourceSHA: strings.Repeat("a", 64)}
		table := "asset_presentation_archive_files"
		stage := func() (Asset, error) {
			raw, description := archiveSVG()
			return s.StagePresentationArchive(ctx, "owner", key, 0, description, raw)
		}
		if thought {
			table = "asset_thought_archive_files"
			stage = func() (Asset, error) {
				raw, description := thoughtOriginal()
				return s.StageThoughtArchive(ctx, "owner", key, 0, description, raw)
			}
		}
		original, err := stage()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE "+table+" SET metadata_snapshot=json_set(metadata_snapshot,'$.result.id',?) WHERE asset_id=?", uuid.NewString(), original.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := stage(); err == nil {
			t.Fatal("cached archive receipt substituted another identity")
		}
		// Neither old random IDs nor new stable IDs are reconstructed from an
		// uncertain result; the stored receipt is kept for explicit diagnosis.
	}
}
