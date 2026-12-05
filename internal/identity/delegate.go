package identity

import (
	"context"
	"database/sql"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// DelegateApplication creates an independent application session after explicit
// local plugin approval. The original session, account and grant are checked in
// the same transaction as issuance, so a concurrent revocation cannot escape it.
func (s *Store) DelegateApplication(ctx context.Context, application, source string) (Credentials, error) {
	if application == "core" || source == "" || len(source) > 256 {
		return Credentials{}, fault.New(401, "unauthorized", "需要本应用的有效会话")
	}
	var result Credentials
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var id, kind string
		err := tx.QueryRowContext(ctx, `SELECT s.account_id,COALESCE(k.kind,'unclassified') FROM account_session s
			JOIN account_application g ON g.account_id=s.account_id AND g.application_id=s.audience
			JOIN users u ON u.id=s.account_id
			LEFT JOIN identity_go_session_kind k ON k.session_digest=s.digest
			WHERE s.digest=? AND s.audience=? AND s.expires>? AND u.status='active' AND u.must_change_password=0`, digest(source), application, s.now().Unix()).Scan(&id, &kind)
		if err == sql.ErrNoRows {
			return fault.New(401, "unauthorized", "应用会话或授权已失效")
		}
		if err != nil {
			return err
		}
		if kind != "browser" {
			return fault.New(403, "browser_session_required", "请在应用浏览器重新登录后授权插件")
		}
		result, err = s.issueTx(ctx, tx, id, application, 30*24*time.Hour)
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE identity_go_session_kind SET kind='plugin' WHERE session_digest=?", digest(result.Token))
		}
		return err
	})
	return result, err
}
