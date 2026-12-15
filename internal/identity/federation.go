package identity

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// FederatedLogin receives a verified OIDC identity from the in-process relying
// party. Never derive ownership from names, email, or the installation admin.
func (s *Store) FederatedLogin(ctx context.Context, issuer, subject, display, app string, prepare func(context.Context, Account) error) (Credentials, error) {
	var out Credentials
	if issuer == "" || subject == "" || len(subject) > 255 || !setupApplications[app] || prepare == nil {
		return out, errors.New("FPL 身份信息不完整")
	}
	if strings.TrimSpace(display) == "" || utf8.RuneCountInString(display) > 120 {
		display = "FPL 用户"
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		// Extension is installed only at explicit first FPL sign-in.
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS fpl_identity_links (
 issuer TEXT NOT NULL, subject TEXT NOT NULL, account_id TEXT NOT NULL UNIQUE REFERENCES users(id),
 PRIMARY KEY(issuer,subject))`); err != nil {
			return err
		}
		var id string
		err := tx.QueryRowContext(ctx, "SELECT account_id FROM fpl_identity_links WHERE issuer=? AND subject=?", issuer, subject).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			id, err = newID()
			if err != nil {
				return err
			}
			if err = insertUser(ctx, tx, id, "fpl-"+id, display, "", "user", false); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO fpl_identity_links VALUES(?,?,?)", issuer, subject, id); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO account_application VALUES(?,?)", id, app); err != nil {
				return err
			}
			a, e := account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=?", id))
			if e != nil {
				return e
			}
			if err = prepare(ctx, a); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		var granted int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM account_application WHERE account_id=? AND application_id=?", id, app).Scan(&granted); err != nil {
			return err
		}
		if granted != 1 {
			return errors.New("工坊授权已撤销")
		}
		out, err = s.issueTx(ctx, tx, id, app, 30*24*time.Hour)
		return err
	})
	if err != nil {
		return Credentials{}, err
	}
	return out, nil
}

func (s *Store) FederatedAccount(ctx context.Context, id, issuer string) bool {
	var n int
	return s.db.QueryRowContext(ctx, "SELECT count(*) FROM fpl_identity_links WHERE account_id=? AND issuer=?", id, issuer).Scan(&n) == nil && n == 1
}

// RememberDevice ties local offline access to a specific browser session.
// Local logout, grant revocation and account reset cascade to this record.
func (s *Store) RememberDevice(ctx context.Context, session, device string) error {
	if len(device) < 32 || session == "" {
		return errors.New("设备凭据不完整")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS fpl_local_devices (
 device_digest TEXT PRIMARY KEY,session_digest TEXT NOT NULL UNIQUE REFERENCES account_session(digest) ON DELETE CASCADE)`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO fpl_local_devices VALUES(?,?)", digest(device), digest(session))
		return err
	})
}

// ResumeDevice rotates both proofs. No external access token is retained.
func (s *Store) ResumeDevice(ctx context.Context, issuer, app, device, replacement string) (Credentials, error) {
	var out Credentials
	if len(device) < 32 || len(replacement) < 32 || device == replacement {
		return out, errors.New("本机登录不可用")
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var id, prior string
		err := tx.QueryRowContext(ctx, `SELECT l.account_id,s.digest FROM fpl_local_devices d
 JOIN account_session s ON d.session_digest=s.digest
 JOIN fpl_identity_links l ON l.account_id=s.account_id
 JOIN account_application g ON g.account_id=s.account_id AND g.application_id=s.audience
 WHERE d.device_digest=? AND s.audience=? AND l.issuer=?`, digest(device), app, issuer).Scan(&id, &prior)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM account_session WHERE digest=?", prior); err != nil {
			return err
		}
		out, err = s.issueTx(ctx, tx, id, app, 30*24*time.Hour)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS fpl_offline_sessions(digest TEXT PRIMARY KEY REFERENCES account_session(digest) ON DELETE CASCADE)"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO fpl_offline_sessions VALUES(?)", digest(out.Token)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO fpl_local_devices VALUES(?,?)", digest(replacement), digest(out.Token))
		return err
	})
	if err != nil {
		return Credentials{}, err
	}
	return out, nil
}

func (s *Store) LinkedAccount(ctx context.Context, issuer, subject string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT l.account_id FROM fpl_identity_links l JOIN users u ON u.id=l.account_id
 WHERE l.issuer=? AND l.subject=? AND u.status='active' AND u.must_change_password=0`, issuer, subject).Scan(&id)
	return id, err
}

func (s *Store) HasOfflineSessions(ctx context.Context) bool {
	var n int
	return s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM fpl_offline_sessions)").Scan(&n) == nil && n == 1
}
func (s *Store) EndOfflineSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM account_session WHERE digest IN (SELECT digest FROM fpl_offline_sessions)")
	return err
}
