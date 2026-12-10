package assets

import (
	"context"
	"github.com/google/uuid"
	"strings"
	"testing"
)

func TestVideoArchiveUsesOwnPlacementAndPublishesOnlySealedDecision(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	key := ArchiveKey{BatchID: strings.ReplaceAll(uuid.NewString(), "-", ""), SourceSHA: strings.Repeat("a", 64)}
	d, input := galgameArchiveInput(t, `{"video":"中文"}`)
	fresh := func(context.Context) error { return nil }
	original, err := s.StageVideoArchive(ctx, "owner", key, 0, d, input, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Describe(ctx, "owner", original.ID); err == nil {
		t.Fatal("stage became visible")
	}
	fp, _ := d.Fingerprint()
	m := VideoArchiveManifest{ProjectID: videoArchiveProject(key), Files: []ArchiveFileKey{{Ordinal: 0, DescriptorSHA: fp}}}
	digest, _ := m.Fingerprint()
	if _, err = s.SettleVideoArchive(ctx, "owner", key, true, digest); err == nil {
		t.Fatal("unsealed import published")
	}
	if _, err = s.SealVideoArchive(ctx, "owner", key, m); err != nil {
		t.Fatal(err)
	}
	db.Exec(`CREATE TRIGGER reject_video_archive BEFORE INSERT ON visual_assets BEGIN SELECT RAISE(IGNORE); END`)
	// Publication must check every affected row; an ignored asset is not success.
	if _, err = s.SettleVideoArchive(ctx, "owner", key, true, digest); err == nil {
		t.Fatal("ignored publication accepted")
	}
	db.Exec(`DROP TRIGGER reject_video_archive`)
	if _, err = s.SettleVideoArchive(ctx, "owner", key, true, digest); err != nil {
		t.Fatal(err)
	}
	a, err := s.Describe(ctx, "owner", original.ID)
	if err != nil || !a.VideoProjectID.Valid || a.VideoProjectID.String != m.ProjectID || a.GalgameProjectID.Valid {
		t.Fatal(a, err)
	}
	if _, err = s.SettleVideoArchive(ctx, "other", key, true, digest); err == nil {
		t.Fatal("foreign settlement")
	}
	if _, err = s.SettleVideoArchive(ctx, "owner", key, true, digest); err != nil {
		t.Fatal("replay", err)
	}
}
