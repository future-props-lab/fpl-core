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

func archiveSVG() ([]byte, ArchiveDescription) {
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><rect width="20" height="20" fill="#000000"/></svg>`)
	sum := sha256.Sum256(raw)
	return raw, ArchiveDescription{Filename: "synthetic.svg", MIME: "image/svg+xml", Bytes: int64(len(raw)), SHA: hex.EncodeToString(sum[:])}
}
func TestArchiveOriginalsStayPrivateUntilDurableSourcePublication(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	key := ArchiveKey{BatchID: strings.Repeat("a", 32), SourceSHA: strings.Repeat("b", 64)}
	raw, description := archiveSVG()
	staged, err := s.StagePresentationArchive(ctx, "owner", key, 0, description, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Describe(ctx, "owner", staged.ID); err == nil {
		t.Fatal("staging metadata leaked into library")
	}
	replay, err := s.StagePresentationArchive(ctx, "owner", key, 0, description, raw)
	if err != nil || replay.ID != staged.ID || replay.StorageKey != staged.StorageKey {
		t.Fatal("staging replay created another original", err)
	}
	different := description
	different.Filename = "different.svg"
	if _, err := s.StagePresentationArchive(ctx, "owner", key, 0, different, raw); err == nil {
		t.Fatal("ordinal reused for different descriptor")
	}
	fingerprint, _ := description.Fingerprint()
	manifest := PresentationManifest{ProjectID: uuid.NewString(), Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: fingerprint}}, Assets: []string{"audio", staged.ID}}
	digest, _ := manifest.Fingerprint()
	if _, err := s.SettlePresentationArchive(ctx, "owner", key, true, digest); err == nil {
		t.Fatal("unsealed archive published")
	}
	if state, err := s.SealPresentationArchive(ctx, "owner", key, manifest); err != nil || state != "sealed" {
		t.Fatal(state, err)
	}
	if err := s.DeleteLibraryFile(ctx, "owner", "audio", 0); err == nil {
		t.Fatal("existing original was deletable while source outcome unknown")
	}
	if _, err := s.SettlePresentationArchive(ctx, "other-owner", key, true, digest); err == nil {
		t.Fatal("cross-owner settlement accepted")
	}
	if _, err := s.SettlePresentationArchive(ctx, "owner", key, true, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong manifest published")
	}
	if state, err := s.SettlePresentationArchive(ctx, "owner", key, true, digest); err != nil || state != "published" {
		t.Fatal(state, err)
	}
	if state, err := s.SettlePresentationArchive(ctx, "owner", key, true, digest); err != nil || state != "published" {
		t.Fatal("publication replay", state, err)
	}
	if _, err := s.SettlePresentationArchive(ctx, "owner", key, false, ""); err == nil {
		t.Fatal("source commit was reversed")
	}
	if _, err := s.Describe(ctx, "owner", staged.ID); err != nil {
		t.Fatal("published original missing", err)
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_pins") != 2 {
		t.Fatal("published projection incomplete")
	}
	if err := s.DeleteLibraryFile(ctx, "owner", staged.ID, 0); err == nil {
		t.Fatal("published reference pin lost")
	}
}
func TestKnownArchiveAbortReleasesOnlyItsProjectionAndJournalsExactOriginal(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	key := ArchiveKey{BatchID: strings.Repeat("c", 32), SourceSHA: strings.Repeat("d", 64)}
	raw, description := archiveSVG()
	staged, err := s.StagePresentationArchive(ctx, "owner", key, 0, description, raw)
	if err != nil {
		t.Fatal(err)
	}
	source, err := s.path(staged)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, _ := description.Fingerprint()
	manifest := PresentationManifest{ProjectID: uuid.NewString(), Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: fingerprint}}, Assets: []string{staged.ID, "audio"}}
	if _, err := s.SealPresentationArchive(ctx, "owner", key, manifest); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettlePresentationArchive(ctx, "owner", key, false, ""); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_sets") != 0 || count(t, db, "SELECT count(*) FROM asset_file_deletions") != 1 {
		t.Fatal("abort failed to release projection or record cleanup")
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatal("original removed before durable cleanup", err)
	}
	if _, err := s.CleanupOnce(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("aborted exact original retained", err)
	}
	if _, err := s.Describe(ctx, "owner", "audio"); err != nil {
		t.Fatal("unrelated existing original was deleted", err)
	}
	if _, err := s.SettlePresentationArchive(ctx, "owner", key, false, ""); err != nil {
		t.Fatal("abort replay", err)
	}
	if _, err := s.StagePresentationArchive(ctx, "owner", key, 0, description, raw); err == nil {
		t.Fatal("aborted batch accepted new upload")
	}
}
