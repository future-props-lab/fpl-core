package identity

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Application settings retain the original audience session. They never
// borrow a Core cookie, promote a plugin pairing, or accept a payload role.
func (s *Store) freshApplicationBrowser(ctx context.Context, tx *sql.Tx, session Session, confirmed bool) error {
	if session.Audience == "" || session.Audience == "core" {
		return fault.New(403, "application_session_required", "需要原应用浏览器会话")
	}
	var kind string
	var required bool
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(k.kind,'unclassified'),u.must_change_password FROM account_session a
 JOIN users u ON u.id=a.account_id JOIN account_application g ON g.account_id=a.account_id AND g.application_id=a.audience
 LEFT JOIN identity_go_session_kind k ON k.session_digest=a.digest
 WHERE a.digest=? AND a.account_id=? AND a.audience=? AND a.expires>? AND u.status='active'`, session.Digest, session.AccountID, session.Audience, s.now().Unix()).Scan(&kind, &required)
	if err == sql.ErrNoRows {
		return fault.New(401, "unauthorized", "应用会话或授权已失效")
	}
	if err != nil {
		return err
	}
	if kind != "browser" {
		return fault.New(403, "browser_session_required", "需要原应用浏览器会话，请重新登录")
	}
	if required {
		return fault.New(403, "password_change_required", "请先修改密码")
	}
	if confirmed {
		return s.recentPasswordProof(ctx, tx, session.Digest)
	}
	return nil
}
func (s *Store) recentPasswordProof(ctx context.Context, tx *sql.Tx, digest string) error {
	var stamp int64
	err := tx.QueryRowContext(ctx, "SELECT confirmed_at FROM identity_go_reauthentication WHERE session_digest=?", digest).Scan(&stamp)
	if err == sql.ErrNoRows || err == nil && (stamp < s.now().Unix()-600 || stamp > s.now().Unix()) {
		return fault.New(403, "reauthentication_required", "请先重新验证密码")
	}
	return err
}
func (s *Store) RequireApplicationBrowser(ctx context.Context, session Session) error {
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error { return s.freshApplicationBrowser(ctx, tx, session, false) })
}

// RequireLocalAdministrator checks fresh role and, for a settings mutation,
// a password proof bound to this exact browser session. It opens no business
// stores and performs no external call while holding the identity transaction.
func (s *Store) RequireLocalAdministrator(ctx context.Context, session Session, confirmed bool) error {
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if session.Audience == "core" {
			if err := s.freshGovernanceSession(ctx, tx, session, false); err != nil {
				return err
			}
		} else if err := s.freshApplicationBrowser(ctx, tx, session, false); err != nil {
			return err
		}
		var role string
		if err := tx.QueryRowContext(ctx, "SELECT platform_role FROM users WHERE id=? AND status='active'", session.AccountID).Scan(&role); err != nil {
			return err
		}
		if role != "admin" {
			return fault.New(403, "platform_admin_required", "需要本机平台管理员权限")
		}
		if confirmed {
			return s.recentPasswordProof(ctx, tx, session.Digest)
		}
		return nil
	})
}
func (s *Store) ReauthenticateApplication(ctx context.Context, session Session, password string) error {
	if err := s.reservePasswordCheck(ctx, session, func(tx *sql.Tx) error { return s.freshApplicationBrowser(ctx, tx, session, false) }); err != nil {
		return err
	}
	var original string
	if err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=? AND status='active' AND must_change_password=0", session.AccountID).Scan(&original); err != nil {
		return fault.New(401, "unauthorized", "账号不可用")
	}
	valid := VerifyPassword(password, original)
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.freshApplicationBrowser(ctx, tx, session, false); err != nil {
			return err
		}
		var current string
		if err := tx.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=? AND status='active'", session.AccountID).Scan(&current); err != nil {
			return err
		}
		if current != original {
			return fault.New(401, "unauthorized", "密码或会话已改变")
		}
		outcome := "failure"
		if valid {
			outcome = "success"
			if _, err := tx.ExecContext(ctx, "INSERT INTO identity_go_reauthentication(session_digest,confirmed_at) VALUES(?,?) ON CONFLICT(session_digest) DO UPDATE SET confirmed_at=excluded.confirmed_at", session.Digest, s.now().Unix()); err != nil {
				return err
			}
		}
		return writeSecurityAudit(ctx, tx, auditSubjects{Actor: &session.AccountID}, "auth.reauthenticated", outcome, "", map[string]string{"application_id": session.Audience}, s.now())
	})
	if err != nil {
		return err
	}
	if !valid {
		return fault.New(401, "invalid_credentials", "密码无效")
	}
	return nil
}
