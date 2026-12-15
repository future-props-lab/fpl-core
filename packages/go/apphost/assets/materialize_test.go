package assets

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestMaterializeOriginalChecksDigestAndKeepsIdentity(t *testing.T) {
	s, db, _ := assetFixture(t)
	if _, err := db.Exec("UPDATE visual_assets SET storage_version=3,byte_size=5 WHERE id='audio'"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.MaterializeOriginal(ctx, "owner", "audio", strings.NewReader("wrong"), fmt.Sprintf("%x", sha256.Sum256([]byte("hello")))); err == nil {
		t.Fatal("bad digest accepted")
	}
	if err := s.MaterializeOriginal(ctx, "owner", "audio", strings.NewReader("hello"), fmt.Sprintf("%x", sha256.Sum256([]byte("hello")))); err != nil {
		t.Fatal(err)
	}
	f, a, err := s.Content(ctx, "owner", "audio")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, _ := io.ReadAll(f)
	if a.ID != "audio" || a.StorageVersion != 2 || string(data) != "hello" {
		t.Fatal("materialization lost original")
	}
}
