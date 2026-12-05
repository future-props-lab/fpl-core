package identity

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func (s *Store) ChangePassword(ctx context.Context, id, current, replacement string) error {
	var original string
	if err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=? AND status='active'", id).Scan(&original); err != nil {
		return fault.New(401, "unauthorized", "账号不可用")
	}
	if !VerifyPassword(current, original) {
		return fault.New(401, "unauthorized", "当前密码无效")
	}
	encoded, err := HashPassword(replacement)
	if err != nil {
		return passwordError(err)
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		stamp := s.now().UTC().Format("2006-01-02 15:04:05.000000")
		result, err := tx.ExecContext(ctx, "UPDATE users SET password_hash=?,must_change_password=0,revision=revision+1,updated_at=? WHERE id=? AND status='active' AND password_hash=?", encoded, stamp, id, original)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fault.New(409, "revision_conflict", "账号凭据已变化，请重新登录")
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM account_session WHERE account_id=?", id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE auth_sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", stamp, id)
		return err
	})
}
