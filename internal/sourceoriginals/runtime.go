package sourceoriginals

import (
	"context"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/migrationassets"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// Runtime is assembled only after the owning coordinator has verified the
// stopped provider acknowledgement and its complete source activation binding.
// Missing projections are never reconstructed from this document.
type Runtime struct {
	custody      *custody.Store
	provider     publication.Provider
	expected     map[string]custody.Projection
	check        func(context.Context) error
	MaximumBytes int64
	ownsStore    bool
}

func OpenRuntime(ctx context.Context, root string, provider publication.Provider, maxBytes int64, check func(context.Context) error) (result *Runtime, resultErr error) {
	if check == nil || maxBytes <= 0 || provider.Version != 1 || provider.State != "verified_stopped" || !knownSourceApplication(provider.Application) || provider.AccountID == "" || len(provider.Originals) == 0 || len(provider.Originals) > 100_000 {
		return nil, fault.New(409, "source_original_unconfirmed", "迁入原件运行证明未确认")
	}
	if err := check(ctx); err != nil {
		return nil, err
	}
	store, err := custody.Open(ctx, root)
	if err != nil {
		return nil, err
	}
	result, resultErr = openRuntimeWithStore(ctx, store, provider, maxBytes, check)
	if resultErr != nil {
		store.Close()
		return nil, resultErr
	}
	result.ownsStore = true
	return result, nil
}

// OpenAttachedRuntime borrows the one held custody store for additional verified
// applications. Each runtime still owns its own exact projection/authority map.
func OpenAttachedRuntime(ctx context.Context, base *Runtime, provider publication.Provider, maxBytes int64, check func(context.Context) error) (*Runtime, error) {
	if base == nil || base.custody == nil || base.check == nil {
		return nil, fault.New(409, "source_original_unconfirmed", "原件运行租约缺失")
	}
	if err := base.check(ctx); err != nil {
		return nil, err
	}
	return openRuntimeWithStore(ctx, base.custody, provider, maxBytes, check)
}
func openRuntimeWithStore(ctx context.Context, store *custody.Store, provider publication.Provider, maxBytes int64, check func(context.Context) error) (*Runtime, error) {
	if check == nil || maxBytes <= 0 || provider.Version != 1 || provider.State != "verified_stopped" || !knownSourceApplication(provider.Application) || provider.AccountID == "" || len(provider.Originals) > 100000 {
		return nil, fault.New(409, "source_original_unconfirmed", "迁入原件范围未确认")
	}
	if err := check(ctx); err != nil {
		return nil, err
	}
	reader, err := migrationassets.NewMetadataReader(store)
	if err != nil {
		return nil, err
	}
	runtime := &Runtime{custody: store, provider: provider, expected: map[string]custody.Projection{}, check: check, MaximumBytes: maxBytes}
	for _, p := range provider.Originals {
		if p.Owner != provider.AccountID || p.Application != provider.Application || p.ManifestSHA256 != provider.Source.ManifestSHA256 || runtime.expected[p.AssetID].AssetID != "" {
			return nil, fault.New(409, "source_original_unconfirmed", "迁入原件范围未确认")
		}
		m, err := reader.Lookup(ctx, p.Owner, p.AssetID)
		if err != nil {
			return nil, err
		}
		err = m.WithPrivate(ctx, func(a assets.Asset, _ []byte, e migrationassets.MetadataEvidence) error {
			if a.ID != p.AssetID || e.Source.Revision != provider.Source.Revision || e.Source.ManifestSHA256 != provider.Source.ManifestSHA256 || e.Source.IdentitySHA256 != provider.Source.IdentitySHA256 || e.Source.AssetsSHA256 != provider.Source.AssetsSHA256 || e.Source.AssetRowSHA256 != p.SourceAssetRowSHA256 || e.PlanSHA256 != p.PlanSHA256 || e.SourceFingerprint != p.SourceFingerprint || e.ContentSHA256 != p.ContentSHA256 || e.ByteSize != p.ByteSize {
				return fault.New(409, "source_original_unconfirmed", "迁入原件基线与保全元数据不符")
			}
			expected := custody.Projection{Owner: p.Owner, Application: p.Application, ProjectionRequest: custody.ProjectionRequest{AssetID: p.AssetID, ResourceKind: protocol.SourceOriginalKind, ResourceID: p.AssetID, ResourceRevision: 0, ProviderReceiptSHA256: p.ProviderReceiptSHA256, PlanSHA256: p.PlanSHA256, Source: e.Source, Mode: custody.HistoricalProjection}}
			if err := store.VerifyProjection(ctx, expected); err != nil {
				return err
			}
			runtime.expected[p.AssetID] = expected
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if err = check(ctx); err != nil {
		return nil, err
	}
	return runtime, nil
}
func (r *Runtime) Close() error {
	if r == nil || r.custody == nil || !r.ownsStore {
		return nil
	}
	return r.custody.Close()
}
func (r *Runtime) Service() Service {
	if r == nil {
		return Service{}
	}
	return Service{MaxBytes: r.MaximumBytes, OpenReader: func(ctx context.Context, scope Scope) (*custody.ScopedReader, error) {
		if scope.AccountID != r.provider.AccountID || scope.Application != r.provider.Application || scope.Authorize == nil {
			return nil, fault.New(403, "source_original_scope_denied", "此应用账号不在已核迁入范围")
		}
		fresh := func(ctx context.Context) error { return errors.Join(r.check(ctx), scope.Authorize(ctx)) }
		if err := fresh(ctx); err != nil {
			return nil, err
		}
		return r.custody.Reader(scope.AccountID, scope.Application, func(ctx context.Context, s custody.ReadScope) error {
			p, ok := r.expected[s.AssetID]
			if !ok || s.Owner != p.Owner || s.Application != p.Application || s.ResourceKind != p.ResourceKind || s.ResourceID != p.ResourceID || s.ResourceRevision != p.ResourceRevision || s.Mode != p.Mode {
				return fault.New(403, "source_original_scope_denied", "此原件不在提供方已核基线")
			}
			return fresh(ctx)
		}, func(ctx context.Context, p custody.Projection) error {
			expected, ok := r.expected[p.AssetID]
			if !ok || p != expected {
				return fault.New(409, "source_original_unconfirmed", "保全原件基线已变化")
			}
			return fresh(ctx)
		}, custody.ReadPolicy{Historical: func(ctx context.Context, p custody.Projection) error {
			if p.Mode != custody.HistoricalProjection || r.expected[p.AssetID] != p {
				return fault.New(403, "source_original_scope_denied", "历史原件范围不符")
			}
			return fresh(ctx)
		}})
	}}
}

func knownSourceApplication(application string) bool {
	switch application {
	case "dsh-visual-workshop", "dsh-video-editor", "dsh-presentation-workshop", "dsh-thought-workshop":
		return true
	}
	return false
}
