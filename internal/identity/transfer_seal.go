package identity

import (
	"context"
	"database/sql"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type transferReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) Transferred(ctx context.Context, account string) (bool, error) {
	return transferredAccount(ctx, s.db, account)
}
func transferredAccount(ctx context.Context, q transferReader, account string) (bool, error) {
	var present int
	if err := q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='fpl_transferred_accounts'").Scan(&present); err != nil {
		return false, err
	}
	if present == 0 {
		return false, nil
	}
	var n int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM fpl_transferred_accounts WHERE source=?", account).Scan(&n)
	return n != 0, err
}

func (s *Store) SealTransferredAccount(ctx context.Context, source, target, app, proof, operation string, sourceHistorical ...bool) error {
	if source == target || source == "" || target == "" || len(proof) != 64 || operation == "" {
		return errors.New("invalid account transfer")
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS fpl_transferred_accounts(
 source TEXT PRIMARY KEY REFERENCES users(id),target TEXT NOT NULL REFERENCES users(id),
 application TEXT NOT NULL,proof TEXT NOT NULL,operation TEXT NOT NULL,historical INTEGER NOT NULL DEFAULT 1);
 CREATE TRIGGER IF NOT EXISTS fpl_transferred_session BEFORE INSERT ON account_session
 WHEN EXISTS(SELECT 1 FROM fpl_transferred_accounts WHERE source=NEW.account_id)
 BEGIN SELECT RAISE(ABORT,'account ownership transferred'); END;`); err != nil {
		return err
	}
	var hasHistorical int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('fpl_transferred_accounts') WHERE name='historical'").Scan(&hasHistorical); err != nil {
		return err
	}
	if hasHistorical == 0 {
		if _, err := s.db.ExecContext(ctx, "ALTER TABLE fpl_transferred_accounts ADD COLUMN historical INTEGER NOT NULL DEFAULT 1"); err != nil {
			return err
		}
	}
	historical := 1
	if len(sourceHistorical) > 0 && !sourceHistorical[0] {
		historical = 0
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var role, status string
		if err := tx.QueryRowContext(ctx, "SELECT platform_role,status FROM users WHERE id=?", target).Scan(&role, &status); err != nil {
			return err
		}
		if role != "user" || status != "active" {
			return errors.New("transfer requires an active ordinary target")
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO fpl_transferred_accounts(source,target,application,proof,operation,historical) VALUES(?,?,?,?,?,?)", source, target, app, proof, operation, historical); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM account_session WHERE account_id IN (?,?)", source, target)
		return err
	})
}

func (s *Store) VerifyTransferredSource(ctx context.Context, source, app, proof, issuer string) (bool, error) {
	sealed, err := s.Transferred(ctx, source)
	if err != nil || !sealed {
		return false, err
	}
	var historicalColumn int
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('fpl_transferred_accounts') WHERE name='historical'").Scan(&historicalColumn); err != nil {
		return false, err
	}
	expression := "1"
	if historicalColumn != 0 {
		expression = "t.historical"
	}
	expectedHistorical := 1
	if proof == "" {
		expectedHistorical = 0
	}
	var n int
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM fpl_transferred_accounts t
 JOIN fpl_identity_links l ON l.account_id=t.target JOIN users u ON u.id=t.target
 WHERE t.source=? AND t.application=? AND (`+expression+`)=? AND (?=0 OR t.proof=?) AND l.issuer=? AND u.status='active' AND u.platform_role='user'`, source, app, expectedHistorical, expectedHistorical, proof, issuer).Scan(&n)
	return n == 1, err
}
