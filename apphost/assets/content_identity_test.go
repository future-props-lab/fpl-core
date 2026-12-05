package assets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"os"
	"strconv"
	"strings"
	"testing"
)

func identityPNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return append(data.Bytes(), bytes.Repeat([]byte("synthetic-original-trailing-bytes"), 40000)...)
}
func identityUpload(t *testing.T, s *Store, owner, name string, data []byte) File {
	t.Helper()
	f, e := s.UploadLibrary(context.Background(), owner, Upload{RequestID: name, Filename: name + ".png", MIME: "image/png", Data: data, MaxBytes: 4 << 20})
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func identityFresh(context.Context) error { return nil }
func TestContentIdentitiesRequireWholeOriginalOwnerKindAndExplicitScope(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	data := identityPNG(t)
	if len(data) <= 1<<20 {
		t.Fatal("not multi-block")
	}
	a := identityUpload(t, s, "owner", "one", data)
	b := identityUpload(t, s, "owner", "different-name", data)
	other := identityUpload(t, s, "other-owner", "foreign", data)
	changed := append([]byte(nil), data...)
	changed[len(changed)-1] ^= 1
	c := identityUpload(t, s, "owner", "different-tail", changed)
	out, e := s.ContentIdentities(ctx, "owner", []string{b.ID, a.ID, b.ID, c.ID}, VisualProject, identityFresh)
	if e != nil || len(out.Items) != 3 || len(out.UnavailableIDs) != 0 {
		t.Fatal(e, out)
	}
	if out.Items[0].AssetID != b.ID || out.Items[1].AssetID != a.ID || len(out.Items[0].EquivalentIDs) != 2 || out.Items[0].ContentKey == out.Items[2].ContentKey {
		t.Fatal("identity order/whole hash", out)
	}
	sum := sha256.Sum256(data)
	expected := sha256.Sum256([]byte("owner:image:" + fmtSize(len(data)) + ":" + hex.EncodeToString(sum[:])))
	if out.Items[0].ContentKey != hex.EncodeToString(expected[:]) {
		t.Fatal("Source key changed", out)
	}
	if _, e = s.ContentIdentities(ctx, "owner", []string{other.ID}, VisualProject, identityFresh); e == nil {
		t.Fatal("foreign seed accepted")
	}
	if _, e = s.ContentIdentities(ctx, "owner", []string{a.ID}, 0, identityFresh); e == nil {
		t.Fatal("implicit project scope")
	}
	// A different provider's original never joins the selected application's group.
	if _, e = db.Exec(`UPDATE visual_assets SET video_editor_project_id='other-project' WHERE id=?`, b.ID); e != nil {
		t.Fatal(e)
	}
	out, e = s.ContentIdentities(ctx, "owner", []string{a.ID, b.ID}, VisualProject, identityFresh)
	if e != nil || len(out.Items) != 1 || len(out.Items[0].EquivalentIDs) != 1 || len(out.UnavailableIDs) != 1 || out.UnavailableIDs[0] != b.ID {
		t.Fatal("scope leaked", e, out)
	}
}
func fmtSize(n int) string { return strconv.Itoa(n) }
func TestContentIdentitiesMissingMutatedOriginalAndLateRevocation(t *testing.T) {
	for _, mode := range []string{"missing", "metadata", "same-size-mtime-restored", "symlink", "revoked", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			s, db, _ := assetFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			data := identityPNG(t)
			a := identityUpload(t, s, "owner", "asset", data)
			record, _ := s.Describe(ctx, "owner", a.ID)
			path, _ := s.path(record)
			before, _ := os.Stat(path)
			calls := 0
			fresh := func(context.Context) error {
				calls++
				if calls == 3 {
					switch mode {
					case "metadata":
						_, e := db.Exec(`UPDATE visual_assets SET revision=revision+1 WHERE id=?`, a.ID)
						return e
					case "same-size-mtime-restored":
						copy := append([]byte(nil), data...)
						copy[len(copy)-1] ^= 1
						if e := os.WriteFile(path, copy, 0600); e != nil {
							return e
						}
						return os.Chtimes(path, before.ModTime(), before.ModTime())
					case "revoked":
						return errors.New("authorization revoked")
					case "cancelled":
						cancel()
						return ctx.Err()
					}
				}
				return nil
			}
			if mode == "missing" {
				os.Remove(path)
			}
			if mode == "symlink" {
				os.Rename(path, path+"-retained")
				os.Symlink(path+"-retained", path)
			}
			out, e := s.ContentIdentities(ctx, "owner", []string{a.ID}, VisualProject, fresh)
			if mode == "revoked" || mode == "cancelled" {
				if e == nil {
					t.Fatal("authority loss leaked identity", out)
				}
				return
			}
			if e != nil || len(out.Items) != 0 || len(out.UnavailableIDs) != 1 || out.UnavailableIDs[0] != a.ID {
				t.Fatal("uncertain content treated exact", e, out)
			}
		})
	}
}
func TestContentIdentityKeyRetainsUnicodeAndLargeIntegerSourceFormat(t *testing.T) {
	const owner = "账号-中文"
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	// Exact Source content_key AST result, source SHA256
	// 8c859ec34c3ce60a787770d7af3db4594fec8a3329289d6a04e2393e206359c1.
	if contentIdentityKey(owner, "video", 9007199254740993, digest) != "530e7fb0ae57f0d94cb4434ce8cccc257d626b774ab05482ecbdd712b9f83208" {
		t.Fatal("Source utf8/integer formatting")
	}
	if _, e := (&Store{}).ContentIdentities(context.Background(), "owner", []string{}, VisualProject, identityFresh); e == nil {
		t.Fatal("empty source input")
	}
	if _, e := (&Store{}).ContentIdentities(context.Background(), "owner", strings.Split(strings.Repeat("a,", 200)+"a", ","), VisualProject, identityFresh); e == nil {
		t.Fatal("over 200 input")
	}
}
