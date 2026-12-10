// Core's stopped maintenance port for original-file
// projections. It copies no files and does not grant application activation.
// Providers consume short-lived verified callbacks, never Core private tables.
package migrationassets

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

var ErrUnverified = errors.New("保全原件维护绑定未确认")

type Source struct{ Revision, ManifestSHA256, IdentitySHA256, AssetsSHA256 string }
type Config struct {
	CustodyRoot  string
	Source       Source
	MaximumBytes int64
}
type Store struct {
	store  *custody.Store
	reader *MetadataReader
	config Config
}

func (Store) Format(s fmt.State, _ rune)   { io.WriteString(s, "[private original maintenance]") }
func (Store) MarshalJSON() ([]byte, error) { return nil, ErrUnverified }
func validHash(s string, n int) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == n && hex.EncodeToString(b) == s
}
func Open(ctx context.Context, c Config) (*Store, error) {
	if !validHash(c.Source.Revision, 20) || !validHash(c.Source.ManifestSHA256, 32) || !validHash(c.Source.IdentitySHA256, 32) || !validHash(c.Source.AssetsSHA256, 32) || c.MaximumBytes <= 0 {
		return nil, ErrUnverified
	}
	s, err := custody.Open(ctx, c.CustodyRoot)
	if err != nil {
		return nil, err
	}
	reader, err := NewMetadataReader(s)
	if err != nil {
		s.Close()
		return nil, err
	}
	return &Store{s, reader, c}, nil
}
func (s *Store) Close() error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.Close()
}

// VisitMetadata lets the owning provider select its primary historical assets.
// This does not validate/open bytes or project any other application's files.
// Each callback is provisional until the full visit returns successfully.
func (s *Store) VisitMetadata(ctx context.Context, owner string, fn func(assets.Asset) error) error {
	if s == nil || s.reader == nil || fn == nil {
		return ErrUnverified
	}
	ids, err := s.store.AliasIDs(ctx, owner)
	if err != nil {
		return err
	}
	for _, id := range ids {
		m, err := s.reader.Lookup(ctx, owner, id)
		if err != nil {
			return err
		}
		if err = m.WithPrivate(ctx, func(a assets.Asset, _ []byte, p MetadataEvidence) error {
			if err := s.checkSource(p.Source); err != nil {
				return err
			}
			return fn(a)
		}); err != nil {
			return err
		}
	}
	return ctx.Err()
}
func (s *Store) checkSource(v custody.SourceEvidence) error {
	if s == nil || s.store == nil || s.reader == nil || s.config.Source != (Source{v.Revision, v.ManifestSHA256, v.IdentitySHA256, v.AssetsSHA256}) {
		return ErrUnverified
	}
	return nil
}

type Provenance struct {
	ManifestSHA256, SourceAssetRowSHA256, SourceFingerprint, PlanSHA256, ContentSHA256 string
	ByteSize                                                                           int64
	MIME, Kind                                                                         string
}

// Evidence is valid only during WithOriginal. Metadata and typed source bytes
// returned by its methods are isolated copies and confer no execution scope.
type Evidence struct {
	asset      assets.Asset
	row        []byte
	provenance Provenance
	check      func(context.Context) error
}

func (e Evidence) Format(s fmt.State, _ rune) { io.WriteString(s, "[private verified original]") }
func (Evidence) MarshalJSON() ([]byte, error) { return nil, ErrUnverified }
func (e Evidence) Check(ctx context.Context) error {
	if e.check == nil {
		return ErrUnverified
	}
	return e.check(ctx)
}
func (e Evidence) Asset() assets.Asset    { return e.asset }
func (e Evidence) SourceRow() []byte      { return slices.Clone(e.row) }
func (e Evidence) Provenance() Provenance { return e.provenance }

// WithOriginal validates canonical presentation against the actual preserved
// bytes before lending the owning provider the exact original metadata. Raw
// unsupported files remain preserved; validation failure publishes no projection.
func (s *Store) WithOriginal(ctx context.Context, owner, id string, fn func(Evidence) error) error {
	if s == nil || s.reader == nil || fn == nil {
		return ErrUnverified
	}
	m, err := s.reader.Lookup(ctx, owner, id)
	if err != nil {
		return err
	}
	return m.WithPrivate(ctx, func(a assets.Asset, row []byte, p MetadataEvidence) error {
		if err := s.checkSource(p.Source); err != nil {
			return err
		}
		v, err := s.store.ValidatePreservedOriginal(ctx, owner, id, s.config.MaximumBytes, func(ctx context.Context, alias custody.Alias) error {
			if alias.Owner != owner || alias.ID != id || alias.Source != p.Source || alias.Blob.SHA256 != p.ContentSHA256 || alias.Blob.ByteSize != p.ByteSize {
				return ErrUnverified
			}
			return s.checkSource(alias.Source)
		})
		if err != nil {
			return err
		}
		if v.AliasSHA256 != p.SourceFingerprint || v.SHA256 != p.ContentSHA256 || v.ByteSize != a.ByteSize {
			return ErrUnverified
		}
		var active atomic.Bool
		active.Store(true)
		defer active.Store(false)
		e := Evidence{asset: a, row: slices.Clone(row), provenance: Provenance{p.Source.ManifestSHA256, p.Source.AssetRowSHA256, p.SourceFingerprint, p.PlanSHA256, p.ContentSHA256, p.ByteSize, v.MIME, v.Kind}}
		e.check = func(ctx context.Context) error {
			if !active.Load() {
				return ErrUnverified
			}
			return m.WithPrivate(ctx, func(current assets.Asset, currentRow []byte, currentProof MetadataEvidence) error {
				if current != a || !slices.Equal(currentRow, row) || currentProof != p {
					return ErrUnverified
				}
				return s.checkSource(currentProof.Source)
			})
		}
		if err = e.Check(ctx); err != nil {
			return err
		}
		err = fn(e)
		return errors.Join(err, e.Check(ctx))
	})
}

type Projection struct {
	Owner, Application, AssetID, ProviderReceiptSHA256, PlanSHA256         string
	ManifestSHA256, SourceAssetRowSHA256, SourceFingerprint, ContentSHA256 string
	ByteSize                                                               int64
}

// Project records one independently committed provider receipt. The caller's
// verifier must query its own actual immutable receipt and scope, not accept a
// DTO or source UUID as proof. This records retention only, never activation.
func (s *Store) Project(ctx context.Context, owner, application, id, receiptSHA string, verify func(context.Context, Projection) error) error {
	if s == nil || s.reader == nil || verify == nil || !validHash(receiptSHA, 32) {
		return ErrUnverified
	}
	m, err := s.reader.Lookup(ctx, owner, id)
	if err != nil {
		return err
	}
	return m.WithPrivate(ctx, func(a assets.Asset, _ []byte, p MetadataEvidence) error {
		if err := s.checkSource(p.Source); err != nil {
			return err
		}
		check := func(ctx context.Context, b custody.Projection) (custody.ProviderReceiptState, error) {
			expected := custody.ProjectionRequest{AssetID: id, ResourceKind: protocol.SourceOriginalKind, ResourceID: id, ResourceRevision: 0, ProviderReceiptSHA256: receiptSHA, PlanSHA256: p.PlanSHA256, Source: p.Source, Mode: custody.HistoricalProjection}
			if b.Owner != owner || b.Application != application || b.ProjectionRequest != expected {
				return custody.ProviderReceiptState{}, ErrUnverified
			}
			err := verify(ctx, Projection{owner, application, id, receiptSHA, p.PlanSHA256, p.Source.ManifestSHA256, p.Source.AssetRowSHA256, p.SourceFingerprint, p.ContentSHA256, p.ByteSize})
			return custody.ProviderReceiptState{State: "committed", CurrentEligible: false}, err
		}
		projector, err := s.store.Provider(owner, application, check)
		if err != nil {
			return err
		}
		_, err = projector.Project(ctx, custody.ProjectionRequest{AssetID: a.ID, ResourceKind: protocol.SourceOriginalKind, ResourceID: a.ID, ResourceRevision: 0, ProviderReceiptSHA256: receiptSHA, PlanSHA256: p.PlanSHA256, Source: p.Source, Mode: custody.HistoricalProjection})
		return err
	})
}

// VerifyProjection checks a provider publication against the actual immutable
// custody row, without publishing a missing fact or granting content access.
func (s *Store) VerifyProjection(ctx context.Context, p Projection) error {
	if s == nil || s.reader == nil || !validHash(p.ProviderReceiptSHA256, 32) {
		return ErrUnverified
	}
	m, err := s.reader.Lookup(ctx, p.Owner, p.AssetID)
	if err != nil {
		return err
	}
	return m.WithPrivate(ctx, func(a assets.Asset, _ []byte, e MetadataEvidence) error {
		expected := Projection{p.Owner, p.Application, a.ID, p.ProviderReceiptSHA256, e.PlanSHA256, e.Source.ManifestSHA256, e.Source.AssetRowSHA256, e.SourceFingerprint, e.ContentSHA256, e.ByteSize}
		if p != expected {
			return ErrUnverified
		}
		if err := s.checkSource(e.Source); err != nil {
			return err
		}
		return s.store.VerifyProjection(ctx, custody.Projection{Owner: p.Owner, Application: p.Application, ProjectionRequest: custody.ProjectionRequest{AssetID: p.AssetID, ResourceKind: protocol.SourceOriginalKind, ResourceID: p.AssetID, ResourceRevision: 0, ProviderReceiptSHA256: p.ProviderReceiptSHA256, PlanSHA256: p.PlanSHA256, Source: e.Source, Mode: custody.HistoricalProjection}})
	})
}
