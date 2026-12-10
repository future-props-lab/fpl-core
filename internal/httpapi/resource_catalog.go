package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/resourcecatalog"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

var resourceCatalogs sync.Map

func resourceLibrary() *resourcecatalog.Library {
	root := os.Getenv("FPL_RESOURCE_LIBRARY_ROOT")
	v, _ := resourceCatalogs.LoadOrStore(root, resourcecatalog.New(root))
	return v.(*resourcecatalog.Library)
}
func resourceCatalogRPC(ctx context.Context, t *tenants.Tenant, r rpcRequest) (any, error) {
	q, e := rpcParams[struct {
		Source   string `json:"source_id"`
		Revision string `json:"revision"`
		Key      string `json:"resource_key"`
		Path     string `json:"path"`
		URL      string `json:"url"`
		Ref      string `json:"ref"`
		Name     string `json:"name"`
	}](r.Params)
	if e != nil {
		return nil, e
	}
	cfg, e := t.Store.Config(ctx, "resource-library:sources", json.RawMessage(`[ {"id":"official","name":"FPL 官方资源","url":"https://github.com/EmiyaredA/fpl-resources","ref":""} ]`))
	if e != nil {
		return nil, e
	}
	var sources []resourcecatalog.Source
	if json.Unmarshal(cfg.Value, &sources) != nil || sources == nil {
		return nil, fault.New(409, "resource_source_invalid", "原资源来源配置不可读，未重置为空目录")
	}
	switch r.Method {
	case "resource-library.sources":
		return map[string]any{"items": sources}, nil
	case "resource-library.add-source":
		sum := hashResourceSource(q.URL + "\x00" + q.Ref)
		s := resourcecatalog.Source{ID: sum[:24], Name: q.Name, URL: q.URL, Ref: q.Ref}
		if s.Name == "" {
			s.Name = strings.TrimSuffix(strings.TrimPrefix(q.URL, "https://github.com/"), ".git")
		}
		for _, old := range sources {
			if old.URL == s.URL && old.Ref == s.Ref {
				return old, nil
			}
		}
		if len(sources) >= 50 {
			return nil, fault.New(422, "resource_source_limit", "资源来源数量达到限制")
		}
		if _, e = resourceLibrary().Catalog(ctx, s, "", true); e != nil {
			return nil, e
		}
		sources = append(sources, s)
		raw, _ := json.Marshal(sources)
		_, e = t.Store.SaveConfig(ctx, "resource-library:sources", raw, cfg.Revision)
		return s, e
	case "resource-library.remove-source":
		next := []resourcecatalog.Source{}
		found := false
		for _, s := range sources {
			if s.ID == q.Source {
				found = true
			} else {
				next = append(next, s)
			}
		}
		if !found {
			return nil, fault.New(404, "not_found", "资源来源不存在")
		}
		raw, _ := json.Marshal(next)
		_, e = t.Store.SaveConfig(ctx, "resource-library:sources", raw, cfg.Revision)
		return map[string]bool{"removed": true}, e
	}
	var source *resourcecatalog.Source
	for i := range sources {
		if sources[i].ID == q.Source {
			source = &sources[i]
			break
		}
	}
	if source == nil {
		return nil, fault.New(404, "not_found", "资源来源不存在")
	}
	switch r.Method {
	case "resource-library.catalog", "resource-library.refresh":
		return resourceLibrary().Catalog(ctx, *source, q.Revision, r.Method == "resource-library.refresh")
	case "resource-library.detail":
		return resourceLibrary().Detail(ctx, *source, q.Revision, q.Key)
	case "resource-library.file":
		raw, e := resourceLibrary().File(ctx, *source, q.Revision, q.Key, q.Path)
		if e != nil {
			return nil, e
		}
		return map[string]string{"data_base64": base64.StdEncoding.EncodeToString(raw)}, nil
	}
	return nil, fault.New(403, "forbidden", "资源库操作未开放")
}

func hashResourceSource(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}

func (b Business) authorizeResourceCatalog(ctx context.Context, account, method string) error {
	if !strings.HasPrefix(method, "resource-library.") {
		return nil
	}
	a, e := b.Identity.Store.Account(ctx, account)
	if e != nil {
		return e
	}
	permission := "content.read"
	switch method {
	case "resource-library.add-source", "resource-library.remove-source", "resource-library.refresh":
		permission = "configuration.manage"
	}
	for _, p := range protocol.PermissionKeys(a.Role) {
		if p == permission {
			return nil
		}
	}
	return fault.New(403, "forbidden", "当前账号没有此资源库操作权限")
}
