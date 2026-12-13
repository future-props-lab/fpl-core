package workshop

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourceassets"
)

const sourceOriginalMaxBytes int64 = 64 << 30

// OpenLibrary opens the owning application's Assets with its fixed receipt
// format and policies. Only imported rows need an existing private cache.
// The original user and refresh callback are resolved on each read.
func OpenLibrary(ctx context.Context, runtime apphost.Runtime, bindings sourceassets.SourceOriginalBindings,
	policies ...assets.PolicyDeclaration,
) (*assets.Store, error) {
	if bindings.DB == nil || bindings.Service == "" || runtime.Core == nil || bindings.Application != runtime.Core.ApplicationID() {
		return nil, fmt.Errorf("迁入原件的应用范围未确认")
	}
	files, err := assets.New(ctx, bindings.DB, filepath.Join(runtime.Root, "assets"), policies...)
	if err != nil {
		return nil, err
	}
	imported, err := files.HasImportedOriginals(ctx)
	if err != nil {
		return nil, err
	}
	if !imported {
		return files, nil
	}
	resolver, err := sourceassets.New(sourceassets.Config{
		Bindings: bindings, Core: runtime.Core,
		CacheRoot: filepath.Join(runtime.Root, "source-original-cache"), MaxBytes: sourceOriginalMaxBytes,
		Subject: func(ctx context.Context) (sourceassets.Subject, error) {
			p, err := apphost.Current(ctx)
			if err != nil {
				return sourceassets.Subject{}, err
			}
			return sourceassets.Subject{AccountID: p.Account.ID, LegacyOwner: p.OwnerID, Application: bindings.Application, UserSession: p.Token, Fresh: p.Refresh}, nil
		},
	})
	if err != nil {
		return nil, err
	}
	return files.WithImportedOriginals(resolver)
}
