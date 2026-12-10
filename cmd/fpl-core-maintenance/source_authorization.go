package main

import (
	"context"
	"fmt"
	"net"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/internal/httpapi"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
)

// serveSourceAuthorization is a foreground, stopped-import assembly tool.
// It holds the provider lifecycle lock and opens identity only: no tenants,
// execution managers, bridge, recovery worker or daemon readiness is published.
// Normal serve/start remain blocked by the unchanged full-import gate.
func serveSourceAuthorization(ctx context.Context, root string, port int, webRoot string) error {
	stored, err := ownedRoot(root)
	if err != nil {
		return err
	}
	root = stored.Path
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	sourceSHA, err := tenants.SourceAuthorizationDigest(root)
	if err != nil {
		return err
	}
	accounts, err := identity.Open(ctx, filepath.Join(root, "identity"))
	if err != nil {
		return err
	}
	defer accounts.Close()
	check := func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := ownedRoot(root)
		if err != nil || current.Record != stored.Record || current.Path != root {
			return fault.New(409, "source_import_invalid", "迁入实例绑定已变化")
		}
		actual, err := tenants.SourceAuthorizationDigest(root)
		if err != nil || actual != sourceSHA {
			return fault.New(409, "source_import_invalid", "迁入准备屏障已变化")
		}
		imports, err := accounts.SourceImportDigests(ctx)
		if err != nil || len(imports) != 1 || imports[0] != sourceSHA {
			return fault.New(409, "source_import_invalid", "原身份回执与迁入屏障不一致")
		}
		return nil
	}
	if err := check(ctx); err != nil {
		return err
	}
	cipher, err := secrets.Load(filepath.Join(root, "identity", "credentials"))
	if err != nil {
		return err
	}
	if _, err := accounts.VerifyCredentials(ctx, cipher); err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	api := httpapi.Identity{Store: accounts, Origin: origin,
		Setup: &identity.Setup{Store: accounts, Cipher: cipher, Origin: origin}}
	assembly := httpapi.SourceAuthorization{Identity: api, CheckPreparing: check}
	if webRoot != "" {
		assembly.Web, err = apphost.WebHandler(webRoot)
		if err != nil {
			return err
		}
	}
	fmt.Println("Core 迁入安装授权（业务未开放）:", origin)
	return lifecycle.Serve(ctx, listener, httpapi.Boundary(origin, assembly.Handler()))
}
