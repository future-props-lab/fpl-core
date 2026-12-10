package custody

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
)

type ScopedReader struct {
	store              *Store
	owner, application string
	authorize          ScopeAuthorizer
	activation         ActivationChecker
	policy             ReadPolicy
}

// Reader fixes authenticated peer/account scope. Both independent fresh gates
// are mandatory. Registration, account source and product availability are
// checked by the injected authenticated-peer/authorization boundaries.
func (s *Store) Reader(owner, application string, authorize ScopeAuthorizer, activation ActivationChecker, policy ReadPolicy) (*ScopedReader, error) {
	if s == nil || !segment(owner) || !validApplication(application) || authorize == nil || activation == nil {
		return nil, fault.New(403, "custody_read_denied", "账号、应用或读取授权端口缺失")
	}
	return &ScopedReader{s, owner, application, authorize, activation, policy}, nil
}
func (r *ScopedReader) fresh(ctx context.Context, p Projection) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := r.authorize(ctx, p.scope()); e != nil {
		return e
	}
	if e := r.activation(ctx, p); e != nil {
		return e
	}
	if p.Mode == HistoricalProjection {
		if r.policy.Historical == nil {
			return fault.New(403, "custody_history_denied", "历史原件需要显式读取策略")
		}
		if e := r.policy.Historical(ctx, p); e != nil {
			return e
		}
	}
	return ctx.Err()
}
func (s *Store) readProjection(ctx context.Context, scope ReadScope, content bool) (p Projection, a Alias, file *os.File, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return p, a, nil, os.ErrClosed
	}
	// Independent read-only state is essential after a lost COMMIT: a writer's
	// private connection must never authorize an uncommitted projection/alias.
	db, e := s.stableDB(ctx)
	if e != nil {
		return p, a, nil, e
	}
	defer db.Close()
	p, e = loadProjection(ctx, db, scope)
	if errors.Is(e, sql.ErrNoRows) {
		e = fault.New(404, "not_found", "本应用没有该已核迁入引用")
	}
	if e != nil {
		return Projection{}, Alias{}, nil, e
	}
	if e = rejectOpaque(ctx, db, scope.Owner, scope.AssetID); e != nil {
		return Projection{}, Alias{}, nil, e
	}
	a, e = aliasFrom(ctx, db, scope.Owner, scope.AssetID)
	if e != nil {
		return Projection{}, Alias{}, nil, e
	}
	if a.Source != p.Source {
		return Projection{}, Alias{}, nil, fault.New(409, "custody_projection_conflict", "原件来源与提供方引用不一致")
	}
	if !content {
		return p, a, nil, nil
	}
	var id string
	var size int64
	e = db.QueryRowContext(ctx, "SELECT asset_id,byte_size FROM custody_blobs WHERE owner=? AND sha256=?", scope.Owner, a.Blob.SHA256).Scan(&id, &size)
	if e != nil {
		return Projection{}, Alias{}, nil, e
	}
	if size != a.Blob.ByteSize {
		return Projection{}, Alias{}, nil, fault.New(409, "custody_blob_conflict", "原件长度绑定不一致")
	}
	original, e := assets.NewWithMigrations(ctx, db, filepath.Join(s.root, "objects"), Registry())
	if e != nil {
		return Projection{}, Alias{}, nil, e
	}
	f, physical, e := original.Content(ctx, scope.Owner, id)
	if e != nil {
		return Projection{}, Alias{}, nil, e
	}
	if physical.OwnerID != scope.Owner || physical.ByteSize != size || physical.ProjectID.Valid || physical.GalgameProjectID.Valid || physical.VideoProjectID.Valid || physical.MotionProjectID.Valid || physical.FolderID.Valid {
		f.Close()
		return Projection{}, Alias{}, nil, fault.New(409, "custody_blob_conflict", "原件范围已变化")
	}
	return p, a, f, nil
}

// Open performs a full streaming hash and FD/ctime check before every returned
// descriptor. There is deliberately no authorization or integrity cache in v1;
// repeated Range/SDK opens therefore rehash the original, including large files.
// The caller owns the returned FD and must close it. No bytes are returned on a
// missing projection, revoked scope, inactive account or failed historical policy.
func (r *ScopedReader) Open(ctx context.Context, request ReadRequest) (file *os.File, metadata OriginalMetadata, resultErr error) {
	if r == nil || r.store == nil || r.authorize == nil || r.activation == nil {
		return nil, metadata, fault.New(403, "custody_read_denied", "原件读取授权端口缺失")
	}
	if !validAssetID(request.AssetID) || !validResource(request.ResourceKind, request.ResourceID, request.ResourceRevision) || (request.Mode != CurrentProjection && request.Mode != HistoricalProjection) {
		return nil, metadata, invalid("原件读取范围无效")
	}
	scope := ReadScope{r.owner, r.application, request.AssetID, request.ResourceKind, request.ResourceID, request.ResourceRevision, request.Mode}
	if e := r.authorize(ctx, scope); e != nil {
		return nil, metadata, e
	}
	if e := ctx.Err(); e != nil {
		return nil, metadata, e
	}
	p, a, _, e := r.store.readProjection(ctx, scope, false)
	if e != nil {
		return nil, metadata, e
	}
	if e = r.fresh(ctx, p); e != nil {
		return nil, metadata, e
	}
	actual, alias, f, e := r.store.readProjection(ctx, scope, true)
	if e != nil {
		return nil, metadata, e
	}
	defer func() {
		if resultErr != nil {
			f.Close()
			file = nil
			metadata = OriginalMetadata{}
		}
	}()
	if actual != p || alias.Source != a.Source || alias.Blob != a.Blob {
		return nil, metadata, fault.New(409, "custody_projection_conflict", "读取期间引用发生变化")
	}
	version, e := f.Stat()
	if e != nil {
		return nil, metadata, e
	}
	if e = r.store.verifyProjectedOriginal(ctx, f, a); e != nil {
		return nil, metadata, e
	}
	final, finalAlias, _, e := r.store.readProjection(ctx, scope, false)
	if e != nil {
		return nil, metadata, e
	}
	if final != p || finalAlias.Source != a.Source || finalAlias.Blob != a.Blob {
		return nil, metadata, fault.New(409, "custody_projection_conflict", "读取后引用发生变化")
	}
	if e = r.fresh(ctx, p); e != nil {
		return nil, metadata, e
	}
	verifyProjection, verifyAlias, verifyFile, e := r.store.readProjection(ctx, scope, true)
	if e != nil {
		return nil, metadata, e
	}
	current, statErr := f.Stat()
	other, otherErr := verifyFile.Stat()
	closeErr := verifyFile.Close()
	if verifyProjection != p || verifyAlias.Source != a.Source || verifyAlias.Blob != a.Blob || statErr != nil || otherErr != nil || closeErr != nil || !os.SameFile(version, current) || !os.SameFile(current, other) || version.Size() != current.Size() || version.Mode() != current.Mode() || !version.ModTime().Equal(current.ModTime()) || !sameChangeTime(version, current) {
		return nil, metadata, fault.New(422, "asset_integrity", "原件在最后授权检查期间变化")
	}
	if e = ctx.Err(); e != nil {
		return nil, metadata, e
	}
	// A validated historical alias uses the canonical MIME from its own proof,
	// never the historical MIME of another alias sharing the physical bytes.
	mime := a.MIME
	db, e := r.store.stableDB(ctx)
	if e != nil {
		return nil, metadata, e
	}
	v, validationErr := originalValidation(ctx, db, a)
	closeErr = db.Close()
	if validationErr == nil {
		mime = v.MIME
	} else if !errors.Is(validationErr, sql.ErrNoRows) {
		return nil, metadata, errors.Join(validationErr, closeErr)
	}
	if closeErr != nil {
		return nil, metadata, closeErr
	}
	return f, OriginalMetadata{AssetID: a.ID, Filename: a.Filename, MIME: mime, SHA256: a.Blob.SHA256, ByteSize: a.Blob.ByteSize, Projection: p}, nil
}

// The extra original policy is usable only after its actual immutable proof
// was independently loaded. Every read still validates all bytes and FD state.
func (s *Store) verifyProjectedOriginal(ctx context.Context, f *os.File, a Alias) error {
	db, err := s.stableDB(ctx)
	if err != nil {
		return err
	}
	v, proofErr := originalValidation(ctx, db, a)
	if err = db.Close(); err != nil {
		return err
	}
	r := ImportRequest{Filename: a.Filename, MIME: a.MIME, SHA256: a.Blob.SHA256, ByteSize: a.Blob.ByteSize, MaxBytes: a.Blob.ByteSize}
	if proofErr == nil && v.Policy == "preserved-safe-svg-v1" {
		if _, err = mediafile.ValidatePreservedOriginalReader(ctx, a.Filename, a.MIME, readerAt{ctx, f}, a.Blob.ByteSize, a.Blob.ByteSize); err != nil {
			return err
		}
		return verifySourceBytes(ctx, f, r)
	}
	if proofErr != nil && !errors.Is(proofErr, sql.ErrNoRows) {
		return proofErr
	}
	return verifySource(ctx, f, r)
}
