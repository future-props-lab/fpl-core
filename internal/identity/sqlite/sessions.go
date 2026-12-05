// Package sqlite implements identity persistence on the current SQLite schema.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"github.com/future-props-lab/fpl-core/internal/identity/sessionrecord"
)

type Sessions struct{ DB *sql.DB }

func (s Sessions) Active(ctx context.Context, key, audience string, now int64) (sessionrecord.Session, bool, error) {
	r := sessionrecord.Session{Digest: key}
	err := s.DB.QueryRowContext(ctx, "SELECT s.account_id,s.csrf,s.expires,s.audience,a.platform_role,a.revision,a.must_change_password,COALESCE(k.kind,'unclassified') FROM account_session s JOIN users a ON a.id=s.account_id LEFT JOIN identity_go_session_kind k ON k.session_digest=s.digest WHERE s.digest=? AND s.audience=? AND s.expires>? AND a.status='active'", key, audience, now).Scan(&r.AccountID, &r.CSRF, &r.Expires, &r.Audience, &r.Role, &r.Revision, &r.MustChangePassword, &r.Kind)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

func (s Sessions) Delete(ctx context.Context, key string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM account_session WHERE digest=?", key)
	return err
}
