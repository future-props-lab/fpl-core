package identity

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/sqlite"
)

func (s *Store) Reauthenticate(ctx context.Context, session Session, password string) error {
	return s.ReauthenticateFrom(ctx, session, password, "")
}

func (s *Store) ReauthenticateFrom(ctx context.Context, session Session, password, ip string) error {
	if err := s.reserveReauthentication(ctx, session); err != nil {
		return err
	}
	var original string
	if err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=? AND status='active' AND must_change_password=0", session.AccountID).Scan(&original); err != nil {
		return fault.New(401, "unauthorized", "账号不可用")
	}
	if !VerifyPassword(password, original) {
		if err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			if err := s.freshGovernanceSession(ctx, tx, session, false); err != nil {
				return err
			}
			return writeSecurityAudit(ctx, tx, auditSubjects{Actor: &session.AccountID}, "auth.reauthenticated", "failure", ip, map[string]string{}, s.now())
		}); err != nil {
			return err
		}
		return fault.New(401, "invalid_credentials", "密码无效")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var active int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM account_session s JOIN users u ON u.id=s.account_id WHERE s.digest=? AND s.account_id=? AND s.audience='core' AND s.expires>? AND u.status='active' AND u.password_hash=? AND u.must_change_password=0", session.Digest, session.AccountID, s.now().Unix(), original).Scan(&active); err != nil {
			return err
		}
		if active != 1 {
			return fault.New(401, "unauthorized", "会话已失效")
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO identity_go_reauthentication(session_digest,confirmed_at) VALUES(?,?) ON CONFLICT(session_digest) DO UPDATE SET confirmed_at=excluded.confirmed_at", session.Digest, s.now().Unix()); err != nil {
			return err
		}
		return writeSecurityAudit(ctx, tx, auditSubjects{Actor: &session.AccountID}, "auth.reauthenticated", "success", ip, map[string]string{}, s.now())
	})
}

// Reserve before hashing, so concurrent requests cannot bypass the limit.
func (s *Store) reserveReauthentication(ctx context.Context, session Session) error {
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.freshGovernanceSession(ctx, tx, session, false); err != nil {
			return err
		}
		bucket := digest("reauth:" + session.AccountID)
		var attempts, expires int64
		err := tx.QueryRowContext(ctx, "SELECT failures,expires FROM login_attempt WHERE bucket=?", bucket).Scan(&attempts, &expires)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		now := s.now().Unix()
		if expires > now && attempts >= 5 {
			return fault.New(429, "login_rate_limited", "验证尝试过多，请稍后重试")
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO login_attempt VALUES(?,1,?) ON CONFLICT(bucket) DO UPDATE SET failures=CASE WHEN expires<=? THEN 1 ELSE failures+1 END,expires=CASE WHEN expires<=? THEN excluded.expires ELSE expires END", bucket, now+300, now, now)
		return err
	})
}
func (s *Store) freshGovernanceSession(ctx context.Context, tx *sql.Tx, session Session, reauthenticated bool) error {
	var required bool
	err := tx.QueryRowContext(ctx, "SELECT u.must_change_password FROM account_session s JOIN users u ON u.id=s.account_id WHERE s.digest=? AND s.account_id=? AND s.audience='core' AND s.expires>? AND u.status='active'", session.Digest, session.AccountID, s.now().Unix()).Scan(&required)
	if err == sql.ErrNoRows {
		return fault.New(401, "unauthorized", "会话已失效")
	}
	if err != nil {
		return err
	}
	if required {
		return fault.New(403, "password_change_required", "请先修改密码")
	}
	if reauthenticated {
		var confirmed int64
		err := tx.QueryRowContext(ctx, "SELECT confirmed_at FROM identity_go_reauthentication WHERE session_digest=?", session.Digest).Scan(&confirmed)
		if err == sql.ErrNoRows || (err == nil && (confirmed < s.now().Unix()-600 || confirmed > s.now().Unix())) {
			return fault.New(403, "reauthentication_required", "请先重新验证密码")
		}
		if err != nil {
			return err
		}
	}
	return nil
}
