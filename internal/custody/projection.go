package custody

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const projectionSQL = `
CREATE TABLE custody_provider_projections (
 owner TEXT NOT NULL, application TEXT NOT NULL, asset_id TEXT NOT NULL,
 resource_kind TEXT NOT NULL, resource_id TEXT NOT NULL, resource_revision INTEGER NOT NULL CHECK(resource_revision>=0),
 mode TEXT NOT NULL CHECK(mode IN ('current','historical')),
 provider_receipt_sha256 TEXT NOT NULL,plan_sha256 TEXT NOT NULL,binding_sha256 TEXT NOT NULL,binding BLOB NOT NULL,
 PRIMARY KEY(owner,application,asset_id,resource_kind,resource_id,resource_revision,mode),
 FOREIGN KEY(owner,asset_id) REFERENCES custody_aliases(owner,asset_id) ON DELETE RESTRICT
);
`

type ProviderProjector struct {
	store              *Store
	owner, application string
	verify             ProviderReceiptVerifier
}

// VerifyProjection is stopped, read-only verification of an exact already
// committed baseline. It neither inserts a missing projection nor activates it.
func (s *Store) VerifyProjection(ctx context.Context, expected Projection) error {
	if s == nil {
		return invalid("保全投影核验端口缺失")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return os.ErrClosed
	}
	if _, _, err := expected.binding(); err != nil {
		return err
	}
	_, err := s.stableProjection(ctx, expected)
	return err
}

// Provider constructs a maintenance-only publisher tied to one authenticated
// provider/account. No public JSON constructor or ordinary upload path exists.
func (s *Store) Provider(owner, application string, verify ProviderReceiptVerifier) (*ProviderProjector, error) {
	if s == nil || !segment(owner) || !validApplication(application) || verify == nil {
		return nil, invalid("提供方、账号或可信回执核验端口缺失")
	}
	return &ProviderProjector{s, owner, application, verify}, nil
}
func (p *ProviderProjector) verifyReceipt(ctx context.Context, b Projection) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	result, e := p.verify(ctx, b)
	if e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if result.State != "committed" || (b.Mode == CurrentProjection && !result.CurrentEligible) {
		return fault.New(409, "custody_projection_unconfirmed", "提供方尚未确认该迁入引用")
	}
	return nil
}

// Project only publishes immutable provider-receipt facts. A projection is not a
// grant; content still requires fresh scope, activation and historical policy.
func (p *ProviderProjector) Project(ctx context.Context, r ProjectionRequest) (Projection, error) {
	if p == nil || p.store == nil || p.verify == nil {
		return Projection{}, invalid("可信提供方回执端口缺失")
	}
	b := Projection{Owner: p.owner, Application: p.application, ProjectionRequest: r}
	raw, sha, e := b.binding()
	if e != nil {
		return Projection{}, e
	}
	if e = p.verifyReceipt(ctx, b); e != nil {
		return Projection{}, e
	}
	s := p.store
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return Projection{}, os.ErrClosed
	}
	alias, e := s.alias(ctx, p.owner, r.AssetID)
	s.mu.RUnlock()
	if e != nil {
		return Projection{}, e
	}
	if e = rejectOpaque(ctx, s.db, p.owner, r.AssetID); e != nil {
		return Projection{}, e
	}
	if alias.Source != r.Source {
		return Projection{}, fault.New(409, "custody_projection_conflict", "提供方来源与原件别名不一致")
	}
	// No external calls under the SQL transaction or component lifetime lock.
	if e = p.verifyReceipt(ctx, b); e != nil {
		return Projection{}, e
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return Projection{}, os.ErrClosed
	}
	if s.uncertain.Load() {
		return s.stableProjection(ctx, b)
	}
	e = s.transaction(ctx, func(tx *sql.Tx) error {
		// The alias and migration hold are immutable; recheck their exact binding in
		// this transaction so removal/corruption cannot race the projection insert.
		a, e := aliasFrom(ctx, tx, p.owner, r.AssetID)
		if e != nil {
			return e
		}
		if e = rejectOpaque(ctx, tx, p.owner, r.AssetID); e != nil {
			return e
		}
		if a.Source != r.Source {
			return fault.New(409, "custody_projection_conflict", "原件来源已变化")
		}
		old, e := loadProjection(ctx, tx, b.scope())
		if e == nil {
			oldRaw, _ := json.Marshal(old)
			if !bytes.Equal(oldRaw, raw) {
				return fault.New(409, "custody_projection_conflict", "同一提供方引用已绑定另一迁入回执")
			}
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		return writeOne(ctx, tx, `INSERT INTO custody_provider_projections(owner,application,asset_id,resource_kind,resource_id,resource_revision,mode,provider_receipt_sha256,plan_sha256,binding_sha256,binding)VALUES(?,?,?,?,?,?,?,?,?,?,?)`, b.Owner, b.Application, b.AssetID, b.ResourceKind, b.ResourceID, b.ResourceRevision, string(b.Mode), b.ProviderReceiptSHA256, b.PlanSHA256, sha, raw)
	})
	if e == nil && s.afterCommit != nil {
		e = s.afterCommit()
	}
	var unknown *sqlite.CommitError
	if errors.As(e, &unknown) {
		s.uncertain.Store(true)
	}
	actual, readErr := s.stableProjection(ctx, b)
	if readErr == nil {
		return actual, e
	}
	return Projection{}, errors.Join(e, readErr)
}

type projectionReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func loadProjection(ctx context.Context, db projectionReader, scope ReadScope) (Projection, error) {
	var raw []byte
	var sha, receipt, plan string
	e := db.QueryRowContext(ctx, `SELECT CASE WHEN length(binding)<=16384 THEN binding END,binding_sha256,provider_receipt_sha256,plan_sha256 FROM custody_provider_projections WHERE owner=? AND application=? AND asset_id=? AND resource_kind=? AND resource_id=? AND resource_revision=? AND mode=?`, scope.Owner, scope.Application, scope.AssetID, scope.ResourceKind, scope.ResourceID, scope.ResourceRevision, string(scope.Mode)).Scan(&raw, &sha, &receipt, &plan)
	if e != nil {
		return Projection{}, e
	}
	var p Projection
	if json.Unmarshal(raw, &p) != nil {
		return Projection{}, fault.New(409, "custody_projection_conflict", "引用事实损坏")
	}
	canonical, actual, e := p.binding()
	if e != nil || actual != sha || !bytes.Equal(canonical, raw) || p.scope() != scope || p.ProviderReceiptSHA256 != receipt || p.PlanSHA256 != plan {
		return Projection{}, fault.New(409, "custody_projection_conflict", "引用事实绑定不符")
	}
	return p, nil
}
func (s *Store) stableProjection(ctx context.Context, want Projection) (Projection, error) {
	db, e := s.stableDB(ctx)
	if e != nil {
		return Projection{}, e
	}
	defer db.Close()
	a, e := aliasFrom(ctx, db, want.Owner, want.AssetID)
	if e != nil {
		return Projection{}, e
	}
	if a.Source != want.Source {
		return Projection{}, fault.New(409, "custody_projection_conflict", "原件来源不一致")
	}
	got, e := loadProjection(ctx, db, want.scope())
	if e != nil {
		return Projection{}, e
	}
	if got != want {
		return Projection{}, fault.New(409, "custody_projection_conflict", "同一引用的来源证据不一致")
	}
	return got, nil
}
