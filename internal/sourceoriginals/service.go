// Package sourceoriginals exposes only the fixed historical import baseline.
// Its factory owns provider receipts, canonical-to-source owner mappings and
// activation/component gates. No missing-file fallback or projection is made.
package sourceoriginals

import (
	"context"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type Scope struct {
	AccountID, Application string
	Authorize              func(context.Context) error
}

// Opener must construct a custody reader bound to verified provider receipts
// and the actual activation authority, never to HTTP-selected owner/path data.
type Opener func(context.Context, Scope) (*custody.ScopedReader, error)

type Service struct {
	OpenReader Opener
	MaxBytes   int64
	// OpenIndependent is assembled only from a verified, sealed handover. It
	// retains the same fresh account/application authorization as custody reads.
	OpenIndependent func(context.Context, Scope, string) (Original, error)
}

type Original struct {
	File       *os.File
	Metadata   protocol.SourceOriginal
	Revalidate func(context.Context) error
}

func (s Service) Open(ctx context.Context, scope Scope, assetID string) (Original, error) {
	if scope.AccountID == "" || scope.Application == "" || scope.Authorize == nil {
		return Original{}, fault.New(403, "forbidden", "需要当前应用账号授权")
	}
	if err := scope.Authorize(ctx); err != nil {
		return Original{}, err
	}
	if s.OpenIndependent != nil {
		return s.OpenIndependent(ctx, scope, assetID)
	}
	if s.OpenReader == nil || s.MaxBytes <= 0 {
		return Original{}, fault.New(503, "source_original_unavailable", "迁入原件读取尚未装配")
	}
	reader, err := s.OpenReader(ctx, scope)
	if err != nil {
		return Original{}, err
	}
	if reader == nil {
		return Original{}, fault.New(503, "source_original_unavailable", "迁入原件读取尚未装配")
	}
	request := custody.ReadRequest{AssetID: assetID, ResourceKind: protocol.SourceOriginalKind, ResourceID: assetID, ResourceRevision: 0, Mode: custody.HistoricalProjection}
	f, m, err := reader.Open(ctx, request)
	if err != nil {
		return Original{}, err
	}
	metadata := protocol.SourceOriginal{Schema: 1, AssetID: m.AssetID, ApplicationID: m.Projection.Application, Filename: m.Filename, MIME: m.MIME, ByteSize: m.ByteSize, SHA256: m.SHA256, ResourceKind: m.Projection.ResourceKind, ResourceRevision: m.Projection.ResourceRevision, Mode: string(m.Projection.Mode)}
	info, statErr := f.Stat()
	if statErr != nil || metadata.Validate(scope.Application, assetID, s.MaxBytes) != nil || m.Projection.ResourceID != assetID || m.Projection.Owner == "" || info.Size() != metadata.ByteSize {
		f.Close()
		return Original{}, fault.New(409, "source_original_conflict", "迁入原件绑定已变化")
	}
	if err = scope.Authorize(ctx); err != nil {
		f.Close()
		return Original{}, err
	}
	return Original{File: f, Metadata: metadata, Revalidate: func(ctx context.Context) error {
		if err := scope.Authorize(ctx); err != nil {
			return err
		}
		current, currentMeta, err := reader.Open(ctx, request)
		if err != nil {
			return err
		}
		defer current.Close()
		currentInfo, err := current.Stat()
		if err != nil {
			return err
		}
		heldInfo, err := f.Stat()
		if err != nil {
			return err
		}
		if currentMeta != m || !mediarender.SameOriginalVersion(info, currentInfo) || !mediarender.SameOriginalVersion(info, heldInfo) {
			return fault.New(409, "source_original_conflict", "迁入原件版本已变化")
		}
		return scope.Authorize(ctx)
	}}, nil
}
