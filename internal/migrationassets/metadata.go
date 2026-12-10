package migrationassets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/internal/custody"
)

var ErrMetadata = errors.New("可信 custody 旧资产元数据不可核验")

// MetadataReader reads existing committed custody aliases only. Constructing a
// reader does not attest a Store, confer blob access or assign application scope.
// Only Lookup's successful InspectAlias provides that maintenance evidence.
type MetadataReader struct{ store *custody.Store }

func NewMetadataReader(store *custody.Store) (*MetadataReader, error) {
	if store == nil {
		return nil, ErrMetadata
	}
	return &MetadataReader{store: store}, nil
}
func (MetadataReader) Format(s fmt.State, _ rune) {
	io.WriteString(s, "[private custody metadata reader]")
}
func (MetadataReader) MarshalJSON() ([]byte, error) { return nil, ErrMetadata }
func (MetadataReader) MarshalText() ([]byte, error) { return nil, ErrMetadata }

// MetadataEvidence is provenance, never a grant. SourceFingerprint is the SHA256
// of the complete canonical custody.Alias (including unchanged raw envelopes),
// not a provider receipt or account-activation proof. ContentSHA256/ByteSize are
// the custody-confirmed original binding; Lookup does not read original bytes.
type MetadataEvidence struct {
	Source                                                           custody.SourceEvidence
	SourceFingerprint, PlanSHA256, ContentSHA256, OriginalModePolicy string
	ByteSize                                                         int64
}

func (MetadataEvidence) Format(s fmt.State, _ rune) {
	io.WriteString(s, "[private custody metadata evidence]")
}
func (MetadataEvidence) MarshalJSON() ([]byte, error) { return nil, ErrMetadata }
func (MetadataEvidence) MarshalText() ([]byte, error) { return nil, ErrMetadata }

type Metadata struct{ state *metadataState }
type metadataState struct {
	reader    *MetadataReader
	owner, id string
	asset     assets.Asset
	row       []byte
	evidence  MetadataEvidence
}

func (Metadata) Format(s fmt.State, _ rune) {
	io.WriteString(s, "[private verified original asset metadata]")
}
func (Metadata) MarshalJSON() ([]byte, error) { return nil, ErrMetadata }
func (*Metadata) UnmarshalJSON([]byte) error  { return ErrMetadata }
func (Metadata) MarshalText() ([]byte, error) { return nil, ErrMetadata }

// Lookup interprets only the exact original visual_assets row in RawHistory.
// It does not accept caller JSON, open originals, create projections or activate
// a copied account. All four historical project scopes and FolderID survive.
func (r *MetadataReader) Lookup(ctx context.Context, owner, id string) (Metadata, error) {
	if ctx.Err() != nil {
		return Metadata{}, ctx.Err()
	}
	if r == nil || r.store == nil || !metadataOwner(owner) || !metadataUUID(id) {
		return Metadata{}, ErrMetadata
	}
	alias, err := r.inspect(ctx, owner, id)
	if err != nil {
		return Metadata{}, err
	}
	asset, row, evidence, err := metadataAlias(alias, owner, id)
	if err != nil {
		return Metadata{}, err
	}
	if ctx.Err() != nil {
		return Metadata{}, ctx.Err()
	}
	return Metadata{&metadataState{r, owner, id, asset, row, evidence}}, nil
}
func (r *MetadataReader) inspect(ctx context.Context, owner, id string) (alias custody.Alias, err error) {
	// custody.Store's exported zero value is not initialized. Do not let it turn
	// a failed trusted-constructor precondition into a metadata capability/panic.
	defer func() {
		if recover() != nil {
			alias = custody.Alias{}
			err = ErrMetadata
		}
	}()
	alias, err = r.store.InspectAlias(ctx, owner, id)
	if ctx.Err() != nil {
		return custody.Alias{}, ctx.Err()
	}
	if err != nil {
		return custody.Alias{}, ErrMetadata
	}
	return alias, nil
}
func (m Metadata) check(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if m.state == nil || m.state.reader == nil {
		return ErrMetadata
	}
	alias, err := m.state.reader.inspect(ctx, m.state.owner, m.state.id)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(alias)
	if err != nil || digest(raw) != m.state.evidence.SourceFingerprint {
		return ErrMetadata
	}
	return ctx.Err()
}

// WithPrivate lends independent copies only to trusted provider migration code.
// The Asset is the complete Go value (including JSON-hidden scope/storage/time
// fields), not its public JSON projection. Its row envelope is byte-for-byte
// Source RawHistory.AssetRow. Recheck after callback retains any callback error
// together with later invalidation; it cannot claim a provider write rolled back.
func (m Metadata) WithPrivate(ctx context.Context, fn func(assets.Asset, []byte, MetadataEvidence) error) error {
	if fn == nil {
		return ErrMetadata
	}
	if err := m.check(ctx); err != nil {
		return err
	}
	err := fn(m.state.asset, slices.Clone(m.state.row), m.state.evidence)
	return errors.Join(err, m.check(ctx))
}
