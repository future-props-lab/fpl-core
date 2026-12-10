package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

func visualSegmentInput(t *testing.T) (protocol.SegmentHandoff, protocol.SegmentManifest, *os.File) {
	t.Helper()
	body := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 0, 'i', 's', 'o', 'm', 'm', 'p', '4', '2'}
	sum := sha256.Sum256(body)
	name := filepath.Join(t.TempDir(), "piece.mp4")
	if e := os.WriteFile(name, body, 0600); e != nil {
		t.Fatal(e)
	}
	f, e := os.Open(name)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	title := "copied target"
	target := protocol.SegmentTarget{Project: uuid.NewString(), NewTitle: &title}
	m := protocol.SegmentManifest{Target: &target, Labels: []string{"first", "second"}, Files: []protocol.SegmentDescription{{Filename: "first.mp4", MIME: "video/mp4", Bytes: int64(len(body)), SHA: hex.EncodeToString(sum[:])}, {Filename: "second.mp4", MIME: "video/mp4", Bytes: int64(len(body)), SHA: hex.EncodeToString(sum[:])}}}
	digest, e := m.Digest()
	if e != nil {
		t.Fatal(e)
	}
	return protocol.SegmentHandoff{SourceProject: "source", Task: uuid.NewString(), ManifestSHA: digest, Target: target}, m, f
}
func TestVisualSegmentGroupIsInvisibleUntilWholePublicationAndSurvivesStoreReopen(t *testing.T) {
	ctx := context.Background()
	s, db, root := assetFixture(t)
	s.policies["visual"] = selectedProjectPolicy{}
	scope, m, f := visualSegmentInput(t)
	fresh := func(context.Context) error { return nil }
	first, e := s.StageVisualSegmentFile(ctx, "owner", scope, m, 0, f, fresh)
	if e != nil || first.State != "staging" || len(first.Items) != 1 {
		t.Fatal(first, e)
	}
	if _, e = s.Describe(ctx, "owner", first.Items[0].Asset.ID); e == nil {
		t.Fatal("partial batch visible")
	}
	if _, e = s.SettleVisualSegmentBatch(ctx, "owner", scope, true, fresh); e == nil {
		t.Fatal("partial group published")
	}
	last, e := s.StageVisualSegmentFile(ctx, "owner", scope, m, 1, f, fresh)
	if e != nil || last.State != "sealed" || len(last.Items) != 2 {
		t.Fatal(last, e)
	}
	reopened, e := New(ctx, db, root)
	if e != nil {
		t.Fatal(e)
	}
	reopened.policies["visual"] = selectedProjectPolicy{}
	view, e := reopened.InspectVisualSegmentBatch(ctx, "owner", scope, fresh)
	if e != nil || view.State != "sealed" {
		t.Fatal(view, e)
	}
	published, e := reopened.SettleVisualSegmentBatch(ctx, "owner", scope, true, fresh)
	if e != nil || published.State != "published" {
		t.Fatal(published, e)
	}
	for _, item := range published.Items {
		content, a, e := reopened.Content(ctx, "owner", item.Asset.ID)
		if e != nil {
			t.Fatal(e)
		}
		content.Close()
		if a.Kind != "video" || a.ByteSize != 24 {
			t.Fatal(a)
		}
	}
	if count(t, db, `SELECT count(*) FROM asset_visual_project_links`) != 2 || count(t, db, `SELECT count(*) FROM asset_reference_pins`) != 2 {
		t.Fatal("target links/pins missing")
	}
	again, e := reopened.SettleVisualSegmentBatch(ctx, "owner", scope, true, fresh)
	if e != nil || len(again.Items) != 2 || again.Items[0].Asset.ID != published.Items[0].Asset.ID {
		t.Fatal(again, e)
	}
	if _, e = reopened.SettleVisualSegmentBatch(ctx, "owner", scope, false, fresh); e == nil {
		t.Fatal("published group aborted")
	}
	if _, e = reopened.InspectVisualSegmentBatch(ctx, "foreign", scope, fresh); e == nil {
		t.Fatal("another account read the group")
	}
	changed := scope
	changed.SourceProject = "changed"
	if _, e = reopened.InspectVisualSegmentBatch(ctx, "owner", changed, fresh); e == nil {
		t.Fatal("scope rebound")
	}
}
func TestVisualSegmentAbortRetainsDurableOutcomeWithoutPublishingAnyOriginal(t *testing.T) {
	s, db, _ := assetFixture(t)
	s.policies["visual"] = selectedProjectPolicy{}
	scope, m, f := visualSegmentInput(t)
	fresh := func(context.Context) error { return nil }
	before := count(t, db, `SELECT count(*) FROM visual_assets`)
	first, e := s.StageVisualSegmentFile(context.Background(), "owner", scope, m, 0, f, fresh)
	if e != nil {
		t.Fatal(e)
	}
	out, e := s.SettleVisualSegmentBatch(context.Background(), "owner", scope, false, fresh)
	if e != nil || out.State != "aborted" {
		t.Fatal(out, e)
	}
	if count(t, db, `SELECT count(*) FROM visual_assets`) != before {
		t.Fatal("partial originals leaked")
	}
	if _, e = s.Describe(context.Background(), "owner", first.Items[0].Asset.ID); e == nil {
		t.Fatal("aborted original published")
	}
	if _, e = s.StageVisualSegmentFile(context.Background(), "owner", scope, m, 1, f, fresh); e == nil {
		t.Fatal("aborted group restarted")
	}
}
