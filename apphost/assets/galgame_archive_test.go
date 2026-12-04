package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func galgameArchiveInput(t *testing.T, body string) (SnapshotArchiveDescription, *os.File) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "original.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	sum := sha256.Sum256([]byte(body))
	return SnapshotArchiveDescription{ArchiveDescription: ArchiveDescription{Filename: "Generated.json", MIME: "application/json", Bytes: int64(len(body)), SHA: hex.EncodeToString(sum[:])}, DisplayName: "合成素材"}, f
}
func galgameArchiveKey() ArchiveKey {
	return ArchiveKey{BatchID: strings.ReplaceAll(uuid.NewString(), "-", ""), SourceSHA: strings.Repeat("a", 64)}
}

func TestGalgameArchiveStreamsPrivatelyThenPublishesExactInitialStoryPins(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	key := galgameArchiveKey()
	d, input := galgameArchiveInput(t, `{"generated":"中文"}`)
	auth := func(context.Context) error { return nil }
	a, err := s.StageGalgameArchive(ctx, "owner", key, 0, d, input, auth)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Describe(ctx, "owner", a.ID); err == nil {
		t.Fatal("private staging visible")
	}
	replay, err := s.StageGalgameArchive(ctx, "owner", key, 0, d, input, auth)
	if err != nil || replay.StorageKey != a.StorageKey || replay.ID != a.ID {
		t.Fatal("staging replay duplicated", err)
	}
	different := d
	different.DisplayName = "Different"
	if _, err := s.StageGalgameArchive(ctx, "owner", key, 0, different, input, auth); err == nil {
		t.Fatal("descriptor changed")
	}
	fp, _ := d.Fingerprint()
	m := GalgameArchiveManifest{ProjectID: galgameArchiveProject(key), Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: fp}}, StoryOrdinals: []int{0}}
	digest, _ := m.Fingerprint()
	if _, err := s.SettleGalgameArchive(ctx, "owner", key, true, digest); err == nil {
		t.Fatal("unsealed original published")
	}
	if state, err := s.SealGalgameArchive(ctx, "owner", key, m); err != nil || state != "sealed" {
		t.Fatal(state, err)
	}
	if galgameArchiveCount(t, db, "SELECT count(*) FROM visual_assets WHERE id=?", a.ID) != 0 || galgameArchiveCount(t, db, "SELECT count(*) FROM asset_reference_sets WHERE service_id='galgame'") != 0 {
		t.Fatal("seal published project")
	}
	if _, err := s.SettleGalgameArchive(ctx, "other", key, true, digest); err == nil {
		t.Fatal("foreign owner settled")
	}
	if _, err := s.SettleGalgameArchive(ctx, "owner", key, true, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong manifest published")
	}
	if _, err := db.Exec("CREATE TRIGGER synthetic_archive_failure BEFORE INSERT ON asset_reference_pins BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleGalgameArchive(ctx, "owner", key, true, digest); err == nil {
		t.Fatal("SQL failure not exercised")
	}
	if galgameArchiveCount(t, db, "SELECT count(*) FROM visual_assets WHERE id=?", a.ID) != 0 || galgameArchiveCount(t, db, "SELECT count(*) FROM asset_reference_sets WHERE service_id='galgame'") != 0 {
		t.Fatal("partial publication escaped rollback")
	}
	db.Exec("DROP TRIGGER synthetic_archive_failure")
	if state, err := s.SettleGalgameArchive(ctx, "owner", key, true, digest); err != nil || state != "published" {
		t.Fatal(state, err)
	}
	if state, err := s.SettleGalgameArchive(ctx, "owner", key, true, digest); err != nil || state != "published" {
		t.Fatal("receipt replay", state, err)
	}
	if _, err := s.SettleGalgameArchive(ctx, "owner", key, false, ""); err == nil {
		t.Fatal("commit reversed")
	}
	content, published, err := s.Content(ctx, "owner", a.ID)
	if err != nil {
		t.Fatal(err)
	}
	content.Close()
	if published.GalgameProjectID.String != m.ProjectID || published.DisplayName != d.DisplayName {
		t.Fatal("placement lost")
	}
	if galgameArchiveCount(t, db, "SELECT count(*) FROM asset_reference_pins WHERE asset_id=?", a.ID) != 1 {
		t.Fatal("story pin missing")
	}
}

func TestGalgameArchiveRejectsChangedOriginalAndPreservesUnknownThenAbortsKnown(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	key := galgameArchiveKey()
	d, input := galgameArchiveInput(t, `{"generated":true}`)
	a, err := s.StageGalgameArchive(ctx, "owner", key, 0, d, input, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	fp, _ := d.Fingerprint()
	m := GalgameArchiveManifest{ProjectID: galgameArchiveProject(key), Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: fp}}, StoryOrdinals: []int{}}
	digest, _ := m.Fingerprint()
	if _, err := s.SealGalgameArchive(ctx, "owner", key, m); err != nil {
		t.Fatal(err)
	}
	path, err := s.path(a)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := append([]byte{}, original...)
	changed[len(changed)-1] = ' '
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleGalgameArchive(ctx, "owner", key, true, digest); err == nil {
		t.Fatal("same-size changed original published")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("unknown outcome removed staging")
	}
	if galgameArchiveCount(t, db, "SELECT count(*) FROM visual_assets WHERE id=?", a.ID) != 0 {
		t.Fatal("changed file published")
	}
	if _, err := s.SettleGalgameArchive(ctx, "owner", key, false, ""); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CleanupOnce(ctx, 20); err != nil || n < 1 {
		t.Fatal("known abort not cleaned", n, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("aborted file remained", err)
	}
	if _, err := s.StageGalgameArchive(ctx, "owner", key, 0, d, input, func(context.Context) error { return nil }); err == nil {
		t.Fatal("aborted batch reopened")
	}
}

func TestGalgameEmptySnapshotCanSealAndPublishWithoutAssets(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	key := galgameArchiveKey()
	m := GalgameArchiveManifest{ProjectID: galgameArchiveProject(key), Files: []ArchiveFileKey{}, StoryOrdinals: []int{}}
	fp, err := m.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SealGalgameArchive(ctx, "owner", key, m); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleGalgameArchive(ctx, "owner", key, true, fp); err != nil {
		t.Fatal(err)
	}
	if galgameArchiveCount(t, db, "SELECT count(*) FROM asset_reference_sets WHERE service_id='galgame' AND resource_id=?", m.ProjectID) != 1 {
		t.Fatal("empty project scope missing")
	}
}

func galgameArchiveCount(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestGalgameArchiveDigestsMatchProviderTypedDeclarations(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-galgame-archive.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Descriptors []struct {
			Value       SnapshotArchiveDescription
			Fingerprint string
		}
		Manifests []struct {
			Value       GalgameArchiveManifest
			Fingerprint string
		}
	}
	if json.Unmarshal(raw, &corpus) != nil || len(corpus.Descriptors) != 3 || len(corpus.Manifests) != 6 {
		t.Fatal("invalid provider corpus")
	}
	for _, row := range corpus.Descriptors {
		got, err := row.Value.Fingerprint()
		if err != nil || got != row.Fingerprint {
			t.Fatal("portable descriptor digest changed", got, row.Fingerprint, err)
		}
	}
	for _, row := range corpus.Manifests {
		got, err := row.Value.Fingerprint()
		if err != nil || got != row.Fingerprint {
			t.Fatal("typed manifest digest changed", got, row.Fingerprint, err)
		}
	}
}
