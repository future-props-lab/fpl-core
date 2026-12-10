package assetapi

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"time"
	"unicode"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sourcevalue"
)

func thumbnailInvalid() error {
	return fault.New(422, "validation_error", "缩略图尺寸或页码无效")
}
func lastQuery(q url.Values, key string) string {
	values := q[key]
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

// ThumbnailSize follows Source's decimal-string BeforeValidator on the four
// literal UI sizes. Signs, spaces and float spellings are not literal sizes.
func ThumbnailSize(q url.Values) (int, error) {
	if !q.Has("size") {
		return 320, nil
	}
	text := lastQuery(q, "size")
	if text == "" || len([]rune(text)) > 4300 {
		return 0, thumbnailInvalid()
	}
	value := 0
	for _, r := range text {
		digit := -1
		if r >= '0' && r <= '9' {
			digit = int(r - '0')
		} else {
			for _, group := range unicode.Digit.R16 {
				if uint32(r) >= uint32(group.Lo) && uint32(r) <= uint32(group.Hi) && (uint32(r)-uint32(group.Lo))%uint32(group.Stride) == 0 {
					digit = int((uint32(r)-uint32(group.Lo))/uint32(group.Stride)) % 10
					break
				}
			}
			if digit < 0 {
				for _, group := range unicode.Digit.R32 {
					if uint32(r) >= group.Lo && uint32(r) <= group.Hi && (uint32(r)-group.Lo)%group.Stride == 0 {
						digit = int((uint32(r)-group.Lo)/group.Stride) % 10
						break
					}
				}
			}
		}
		if digit < 0 {
			return 0, thumbnailInvalid()
		}
		value = value*10 + digit
		if value > 1280 {
			return 0, thumbnailInvalid()
		}
	}
	if (mediarender.Variant{Size: value, Page: 1}).Validate() != nil {
		return 0, thumbnailInvalid()
	}
	return value, nil
}
func ThumbnailVariant(q url.Values) (mediarender.Variant, error) {
	size, err := ThumbnailSize(q)
	if err != nil {
		return mediarender.Variant{}, err
	}
	page := int64(1)
	if q.Has("page") {
		normalized, ok := sourcevalue.Integer(lastQuery(q, "page"))
		if !ok {
			return mediarender.Variant{}, thumbnailInvalid()
		}
		page, err = normalized.Int64()
		if err != nil || page < 1 {
			return mediarender.Variant{}, thumbnailInvalid()
		}
	}
	variant := mediarender.Variant{Size: size, Page: int(page)}
	return variant, variant.Validate()
}

// RevalidateOriginal checks current identity, the complete asset row and the
// currently selected canonical path/FD. It grants no authority from a cache key.
// The original FD stays borrowed and is never closed or sought by this helper.
func RevalidateOriginal(ctx context.Context, p apphost.Principal, store *assets.Store, file *os.File, asset assets.Asset, expected os.FileInfo) error {
	if err := p.Refresh(ctx); err != nil {
		return err
	}
	current, currentAsset, err := store.Content(ctx, p.OwnerID, asset.ID)
	if err != nil {
		return err
	}
	defer current.Close()
	before, err := file.Stat()
	if err != nil {
		return err
	}
	now, err := current.Stat()
	if err != nil {
		return err
	}
	if currentAsset != asset || !mediarender.SameOriginalVersion(expected, before) || !mediarender.SameOriginalVersion(expected, now) {
		return fault.New(422, "asset_integrity", "原件当前版本或路径已变化")
	}
	return p.Refresh(ctx)
}

// WriteThumbnail writes only a fully derived and freshly authorized result.
// Callers must revalidate before invoking this even for HEAD/If-None-Match.
func WriteThumbnail(w http.ResponseWriter, r *http.Request, name string, revision int64, result mediarender.Result) {
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", result.MIME)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
	w.Header().Set("X-Fpl-File-Revision", fmt.Sprint(revision))
	w.Header().Set("X-Fpl-File-Kind", "image")
	w.Header().Set("ETag", `"`+result.CacheKey+`"`)
	if result.MIME == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(result.Content))
}
func (a Content) thumbnail(w http.ResponseWriter, r *http.Request) error {
	account, err := owner(r, false)
	if err != nil {
		return err
	}
	p, err := apphost.Current(r.Context())
	if err != nil {
		return err
	}
	variant, err := ThumbnailVariant(r.URL.Query())
	if err != nil {
		return err
	}
	file, asset, err := a.Store.Content(r.Context(), account, r.PathValue("asset"))
	if err != nil {
		return err
	}
	defer file.Close()
	version, err := file.Stat()
	if err != nil {
		return err
	}
	renderer := a.Renderer
	if renderer == nil {
		renderer = mediarender.New(nil)
	}
	revalidate := func(ctx context.Context) error { return RevalidateOriginal(ctx, p, a.Store, file, asset, version) }
	result, err := renderer.Thumbnail(r.Context(), mediarender.Source{File: file, Owner: account, AssetID: asset.ID, Kind: asset.Kind, MIME: asset.MIMEType, Revision: asset.Revision, ByteSize: asset.ByteSize, Revalidate: revalidate}, variant)
	if err != nil {
		return err
	}
	if err := revalidate(r.Context()); err != nil {
		return err
	}
	WriteThumbnail(w, r, asset.OriginalFilename, asset.Revision, result)
	return nil
}
