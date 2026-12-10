package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type ContentIdentity struct {
	AssetID       string   `json:"asset_id"`
	ContentKey    string   `json:"content_key"`
	EquivalentIDs []string `json:"equivalent_ids"`
}
type ContentIdentities struct {
	Items          []ContentIdentity `json:"items"`
	UnavailableIDs []string          `json:"unavailable_ids"`
}

func contentIdentityColumns(scope ProjectScope) (string, error) {
	columns := []string{"project_id", "galgame_project_id", "video_editor_project_id", "motion_compositor_project_id"}
	own := ""
	switch scope {
	case VisualProject:
		own = "project_id"
	case VideoProject:
		own = "video_editor_project_id"
	case GalgameProject:
		own = "galgame_project_id"
	case MotionProject:
		own = "motion_compositor_project_id"
	default:
		return "", fault.New(503, "content_identity_unavailable", "素材内容范围尚未配置")
	}
	conditions := []string{}
	for _, column := range columns {
		if column != own {
			conditions = append(conditions, column+" IS NULL")
		}
	}
	return strings.Join(conditions, " AND "), nil
}
func contentIdentityKey(owner, kind string, size int64, digest string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%s", owner, kind, size, digest)))
	return hex.EncodeToString(sum[:])
}

// identityOriginal hashes a held original outside SQL transactions. It never
// trusts a filename, stored fingerprint or old pin in place of current bytes.
func (s *Store) identityOriginal(ctx context.Context, owner string, expected Asset, fresh func(context.Context) error) (string, bool, error) {
	if err := fresh(ctx); err != nil {
		return "", false, err
	}
	file, current, err := s.Content(ctx, owner, expected.ID)
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		_, dbErr := s.Describe(ctx, owner, expected.ID)
		var public *fault.Error
		if dbErr != nil && !errors.As(dbErr, &public) {
			return "", false, dbErr
		}
		return "", false, nil
	}
	defer file.Close()
	if current != expected {
		return "", false, nil
	}
	before, err := file.Stat()
	if err != nil {
		return "", false, nil
	}
	hash := sha256.New()
	n, err := io.CopyBuffer(hash, io.NewSectionReader(originalStageReaderAt{ctx: ctx, file: file}, 0, expected.ByteSize), make([]byte, 1<<20))
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if err != nil || n != expected.ByteSize {
		return "", false, nil
	}
	if err = fresh(ctx); err != nil {
		return "", false, err
	}
	after, err := file.Stat()
	if err != nil || !sameOriginalVersion(before, after) {
		return "", false, nil
	}
	again, latest, err := s.Content(ctx, owner, expected.ID)
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		_, dbErr := s.Describe(ctx, owner, expected.ID)
		var public *fault.Error
		if dbErr != nil && !errors.As(dbErr, &public) {
			return "", false, dbErr
		}
		return "", false, nil
	}
	defer again.Close()
	version, err := again.Stat()
	if err != nil || latest != expected || !sameOriginalVersion(before, version) {
		return "", false, nil
	}
	return contentIdentityKey(owner, expected.Kind, expected.ByteSize, hex.EncodeToString(hash.Sum(nil))), true, nil
}

// ContentIdentities retains Source exact-content read semantics without its
// persistent cache: same owner/kind/full bytes, with explicit provider scope.
func (s *Store) ContentIdentities(ctx context.Context, owner string, ids []string, scope ProjectScope, fresh func(context.Context) error) (ContentIdentities, error) {
	out := ContentIdentities{Items: []ContentIdentity{}, UnavailableIDs: []string{}}
	if len(ids) < 1 || len(ids) > 200 {
		return out, fault.New(422, "validation_error", "需要1到200个素材编号")
	}
	if fresh == nil || s == nil {
		return out, fault.New(503, "content_identity_unavailable", "素材内容读取尚未连接")
	}
	if err := fresh(ctx); err != nil {
		return out, err
	}
	condition, err := contentIdentityColumns(scope)
	if err != nil {
		return out, err
	}
	seen := map[string]bool{}
	seeds := []Asset{}
	sizes := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		a, e := s.Describe(ctx, owner, id)
		if e != nil {
			return out, e
		}
		seeds = append(seeds, a)
		sizes[a.ByteSize] = true
	}
	marks := []string{}
	args := []any{owner}
	for size := range sizes {
		marks = append(marks, "?")
		args = append(args, size)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+assetColumns+` FROM visual_assets WHERE owner_user_id=? AND `+condition+` AND media_kind IN ('image','video','audio') AND byte_size IN (`+strings.Join(marks, ",")+`) ORDER BY id`, args...)
	if err != nil {
		return out, err
	}
	candidates := []Asset{}
	for rows.Next() {
		a, e := scanAsset(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		candidates = append(candidates, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	keys := map[string]string{}
	groups := map[string][]string{}
	for _, a := range candidates {
		key, available, e := s.identityOriginal(ctx, owner, a, fresh)
		if e != nil {
			return ContentIdentities{}, e
		}
		if available {
			keys[a.ID] = key
			groups[key] = append(groups[key], a.ID)
		}
	}
	for _, seed := range seeds {
		key, ok := keys[seed.ID]
		if !ok {
			out.UnavailableIDs = append(out.UnavailableIDs, seed.ID)
			continue
		}
		group := groups[key]
		sort.Strings(group)
		out.Items = append(out.Items, ContentIdentity{seed.ID, key, append([]string(nil), group...)})
	}
	if err = fresh(ctx); err != nil {
		return ContentIdentities{}, err
	}
	return out, nil
}
