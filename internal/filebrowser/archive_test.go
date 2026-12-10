package filebrowser

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
	"os"
	"strings"
	"testing"
)

func archiveFixture() protocol.LibraryExportPlan {
	body := "native body"
	hash := sha256.Sum256([]byte(body))
	return protocol.LibraryExportPlan{Members: []protocol.LibraryExportMember{
		{ID: "folder", Path: "素材/", Revision: 1},
		{ID: "owned", Path: "素材/renamed.txt", Revision: 2, Original: &protocol.Resource{ID: "owned", Name: "original.txt", ByteSize: int64(len(body)), SHA256: hex.EncodeToString(hash[:])}},
	}}
}
func TestArchiveUsesPortableNamesAndChecksCompleteOriginalBytes(t *testing.T) {
	plan := archiveFixture()
	file, err := BuildArchive(context.Background(), plan, func(_ context.Context, source protocol.Resource, out io.Writer) error {
		if source.Name != "original.txt" {
			t.Fatal("display name replaced receipt", source)
		}
		_, err := io.WriteString(out, "native body")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	info, _ := file.Stat()
	if info.Mode().Perm()&0077 != 0 {
		t.Fatal("temporary archive is public")
	}
	reader, err := zip.NewReader(file, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	if len(reader.File) != 2 || reader.File[0].Name != "素材/" || reader.File[1].Name != "素材/renamed.txt" {
		t.Fatal(reader.File)
	}
	body, err := reader.File[1].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	raw, _ := io.ReadAll(body)
	if string(raw) != "native body" {
		t.Fatal("wrong archive body")
	}
}
func TestArchiveRejectsMissingCorruptExtraOrCanceledBytesAndUnsafePlans(t *testing.T) {
	for _, body := range []string{"native bod", "native body extra", "wrong bytes"} {
		file, err := BuildArchive(context.Background(), archiveFixture(), func(_ context.Context, _ protocol.Resource, out io.Writer) error {
			_, err := io.WriteString(out, body)
			return err
		})
		if err == nil || file != nil {
			t.Fatal("unverified ZIP returned", body, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	file, err := BuildArchive(ctx, archiveFixture(), func(_ context.Context, _ protocol.Resource, out io.Writer) error {
		cancel()
		_, err := io.WriteString(out, "native body")
		return err
	})
	if !errors.Is(err, context.Canceled) || file != nil {
		t.Fatal("canceled ZIP returned", err)
	}
	for _, name := range []string{".", "../escape", "/absolute", "a/../escape", "a\\escape", "a\x00bad"} {
		plan := archiveFixture()
		plan.Members[1].Path = name
		if _, err := BuildArchive(context.Background(), plan, func(context.Context, protocol.Resource, io.Writer) error {
			t.Fatal("invalid path reached content port")
			return nil
		}); err == nil {
			t.Fatal("unsafe path accepted", name)
		}
	}
	plan := archiveFixture()
	plan.Members[1].Path = "素材"
	if _, err := BuildArchive(context.Background(), plan, func(context.Context, protocol.Resource, io.Writer) error { return nil }); err == nil {
		t.Fatal("directory/file collision accepted")
	}
	plan = archiveFixture()
	plan.Members[1].Original.SHA256 = strings.Repeat("x", 64)
	if _, err := BuildArchive(context.Background(), plan, func(context.Context, protocol.Resource, io.Writer) error { return nil }); err == nil {
		t.Fatal("invalid digest accepted")
	}
}
