package accountmerge

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/modelconfig"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"strings"
)

func profilePath(core, id string) string {
	return filepath.Join(core, "accounts", fmt.Sprintf("%x", sha256.Sum256([]byte(id))))
}
func catalogAt(ctx context.Context, dir string) (catalog.Catalog, error) {
	cipher, e := secrets.Load(filepath.Join(dir, "access"))
	if e != nil {
		return catalog.Catalog{}, e
	}
	store, e := taskstore.Open(ctx, filepath.Join(dir, "state"))
	return catalog.Catalog{Store: store, Cipher: cipher}, e
}
func mergeCatalog(ctx context.Context, a, b, app string, r *Report) error {
	src, e := catalogAt(ctx, a)
	if e != nil {
		return e
	}
	defer src.Store.Close()
	doc, e := src.Export(ctx)
	if e != nil {
		return e
	}

	dst, e := catalogAt(ctx, b)
	if e != nil {
		return e
	}
	defer dst.Store.Close()
	srcFiles, e := resources.Open(filepath.Join(a, "state"), src.Store)
	if e != nil {
		return e
	}
	dstFiles, e := resources.Open(filepath.Join(b, "state"), dst.Store)
	if e != nil {
		return e
	}
	r.Tasks, e = dst.Store.MergeHistory(ctx, src.Store, app, func(id string) error {
		f, v, e := srcFiles.Content(ctx, id)
		if e != nil {
			return e
		}
		defer f.Close()
		copied, e := dstFiles.Put(ctx, f, v.Name, v.MIMEType, v.ApplicationID, v.ID)
		if e != nil {
			return e
		}
		if v.SHA256 != copied.SHA256 || v.ByteSize != copied.ByteSize {
			return fmt.Errorf("资源摘要不匹配")
		}
		return nil
	})
	if e != nil {
		return e
	}
	if len(doc.Providers)+len(doc.Suppliers) == 0 {
		return nil
	}
	current, revision, e := dst.Saved(ctx)
	if e != nil {
		return e
	}
	used := map[string]bool{}
	for _, p := range current.Providers {
		used[strings.ToLower(p.Name)] = true
	}
	for _, s := range current.Suppliers {
		used[strings.ToLower(s.Name)] = true
	}
	reserve := func(name string) string {
		v := name
		for i := 1; used[strings.ToLower(v)]; i++ {
			v = fmt.Sprintf("%s（迁入 %d）", name, i)
		}
		used[strings.ToLower(v)] = true
		if v != name {
			r.Renames = append(r.Renames, name+" → "+v)
		}
		return v
	}
	for i := range doc.Suppliers {
		doc.Suppliers[i].Name = reserve(doc.Suppliers[i].Name)
	}
	for i := range doc.Providers {
		doc.Providers[i].Name = reserve(doc.Providers[i].Name)
	}
	doc.Defaults = map[string]string{}
	_, e = dst.Import(ctx, modelconfig.ImportRequest{Expected: &revision, Mode: "merge", Document: doc})
	r.Providers = len(doc.Providers)
	return e
}
func mergeProfiles(ctx context.Context, core, source, target, app string, r *Report) error {
	a, b := profilePath(core, source), profilePath(core, target)
	// Opaque task connections and external integrations require a typed export.
	// Reject the whole staging copy instead of losing references or credentials.
	for _, check := range []struct{ path, query string }{

		{"integrations/integrations.sqlite3", "SELECT (SELECT count(*) FROM integration_external_connections)+(SELECT count(*) FROM integration_skills)+(SELECT count(*) FROM integration_tool_apis)+(SELECT count(*) FROM integration_mcp_servers)"},
	} {
		db, e := sqlite.Open(ctx, filepath.Join(a, check.path), true)
		if e != nil {
			return e
		}
		var n int
		e = db.QueryRowContext(ctx, check.query).Scan(&n)
		db.Close()
		if e != nil {
			return e
		}
		if n != 0 {
			return fmt.Errorf("存在尚不支持迁移的任务、资源或集成，保留原目录")
		}
	}
	if e := mergeCatalog(ctx, a, b, app, r); e != nil {
		return e
	}
	n, e := assistant.TransferConversations(ctx, filepath.Join(a, "amadeus"), filepath.Join(b, "amadeus"), source, target)
	if e != nil {
		return e
	}
	r.Conversations = n
	// The original tree stays intact in the rollback copy. A new owner must
	// never inherit source credentials or runtime state.
	if e = os.RemoveAll(a); e != nil {
		return e
	}
	if e = os.Mkdir(a, 0700); e != nil {
		return e
	}
	return tenants.InitializeProfile(ctx, a, source)
}

func resolve(ctx context.Context, s *identity.Store, core, app string, who principal) (string, error) {
	m, e := tenants.New(core)
	if e != nil {
		return "", e
	}
	defer m.Close()
	v, e := s.FederatedLogin(ctx, issuer, who.subject, who.name, app, m.Prepare)
	if e != nil {
		return "", e
	}
	if e = s.Revoke(ctx, v.Token); e != nil {
		return "", e
	}
	return v.Account.ID, nil
}
