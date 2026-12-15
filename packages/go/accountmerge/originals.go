package accountmerge

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"io"
	"os"
	"path/filepath"
)

// Reflinks share blocks but keep the independent paths needed for deletion
// and per-project references. Never link mutable files across account roots.
func (p Provider) verifyOriginals(ctx context.Context, root, owner string) error {
	db, e := p.Open(ctx, root, "assets")
	if e != nil {
		return e
	}
	defer db.Close()
	store, e := assets.New(ctx, db, filepath.Join(root, "assets"))
	if e != nil {
		return e
	}
	rows, e := db.QueryContext(ctx, "SELECT id FROM visual_assets WHERE owner_user_id=? ORDER BY id", owner)
	if e != nil {
		return e
	}
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return e
	}
	seen := map[[32]byte]string{}
	for _, id := range ids {
		file, a, e := store.Content(ctx, owner, id)
		if e != nil {
			return e
		}
		path := file.Name()
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, "assets", path)
		}
		h := sha256.New()
		n, e := io.Copy(h, file)
		info, statErr := file.Stat()
		file.Close()
		if e != nil || n != a.ByteSize || statErr != nil {
			return fmt.Errorf("素材原件读取失败")
		}
		actual, e := os.Stat(path)
		if e != nil || !os.SameFile(actual, info) {
			return fmt.Errorf("素材位置不一致")
		}
		var key [32]byte
		copy(key[:], h.Sum(nil))
		if original, ok := seen[key]; ok {
			tmp, e := os.MkdirTemp(filepath.Dir(path), ".dedupe-")
			if e != nil {
				return e
			}
			copyName := filepath.Join(tmp, "original")
			if e = cloneOriginal(original, copyName); e == nil {
				e = os.Rename(copyName, path)
			}
			os.RemoveAll(tmp)
			if e != nil {
				return fmt.Errorf("当前卷无法复用重复素材，请切换支持文件克隆的存储")
			}
		} else {
			seen[key] = path
		}
	}
	return nil
}
