package identity

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type Application struct {
	ID       string `json:"id"`
	Origin   string `json:"origin"`
	Callback string `json:"callback"`
}
type Registration struct {
	Application
	Token     string `json:"token"`
	AccountID string `json:"account_id,omitempty"`
}

var applicationPattern = regexp.MustCompile(`^[a-z0-9-]{3,80}$`)

func (s *Store) Application(ctx context.Context, id string) (Application, error) {
	var app Application
	err := s.db.QueryRowContext(ctx, "SELECT id,origin,callback FROM app_client WHERE id=?", id).Scan(&app.ID, &app.Origin, &app.Callback)
	if err == sql.ErrNoRows {
		return app, fault.New(401, "unauthorized", "应用配对无效")
	}
	return app, err
}

func (s *Store) ActiveActor(ctx context.Context, source string, actor protocol.Actor) (Account, error) {
	if err := actor.Validate(); err != nil {
		return Account{}, err
	}
	profile, err := s.Account(ctx, actor.UserID)
	if err != nil {
		return profile, err
	}
	granted, err := s.HasGrant(ctx, actor.UserID, source)
	if err != nil {
		return profile, err
	}
	if !granted || profile.Role != actor.PlatformRole {
		return profile, fault.New(403, "forbidden", "应用账号授权已失效")
	}
	if actor.AuthKind == "session" {
		var count int
		err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM account_session WHERE digest=? AND account_id=? AND audience=? AND expires>?", *actor.SessionID, actor.UserID, source, s.now().Unix()).Scan(&count)
		if err != nil {
			return profile, err
		}
		if count != 1 {
			return profile, fault.New(401, "unauthorized", "应用会话已失效")
		}
	} else if actor.APIKeyID == nil || *actor.APIKeyID != "dsh-plugin-v1" {
		return profile, fault.New(403, "forbidden", "需要受限应用身份")
	}
	return profile, nil
}

func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	p, err := strconv.Atoi(u.Port())
	return err == nil && p > 0 && p <= 65535 && origin == "http://127.0.0.1:"+strconv.Itoa(p)
}
func (s *Store) Register(ctx context.Context, app Application, supplied string) (Registration, error) {
	if !applicationPattern.MatchString(app.ID) || !validOrigin(app.Origin) || !strings.HasPrefix(app.Callback, "/apps/") || path.Clean(app.Callback) != app.Callback || strings.ContainsAny(app.Callback, "?#\\") {
		return Registration{}, fault.New(422, "validation", "应用回调地址无效")
	}
	t := supplied
	var err error
	if t == "" {
		t, err = token()
		if err != nil {
			return Registration{}, err
		}
	}
	if len(t) < 32 || len(t) > 256 {
		return Registration{}, fault.New(422, "validation", "应用凭据无效")
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var prior, origin, callback string
		err := tx.QueryRowContext(ctx, "SELECT digest,origin,callback FROM app_client WHERE id=?", app.ID).Scan(&prior, &origin, &callback)
		if err == nil {
			if supplied != "" && subtle.ConstantTimeCompare([]byte(prior), []byte(digest(t))) == 1 && origin == app.Origin && callback == app.Callback {
				return nil
			}
			return fault.New(409, "revision_conflict", "应用已登记，请显式撤销后重新配对")
		}
		if err != sql.ErrNoRows {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO app_client VALUES(?,?,?,?)", app.ID, digest(t), app.Origin, app.Callback)
		return err
	})
	return Registration{Application: app, Token: t}, err
}

func (s *Store) Client(ctx context.Context, id, credential string) (Application, error) {
	var app Application
	var secret string
	err := s.db.QueryRowContext(ctx, "SELECT id,digest,origin,callback FROM app_client WHERE id=?", id).Scan(&app.ID, &secret, &app.Origin, &app.Callback)
	if err == sql.ErrNoRows || (err == nil && subtle.ConstantTimeCompare([]byte(secret), []byte(digest(credential))) != 1) {
		return app, fault.New(401, "unauthorized", "应用配对无效")
	}
	return app, err
}

func (s *Store) Grant(ctx context.Context, accountID, applicationID string) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR IGNORE INTO account_application VALUES(?,?)", accountID, applicationID)
	return err
}
func (s *Store) HasGrant(ctx context.Context, accountID, applicationID string) (bool, error) {
	sealed, err := s.Transferred(ctx, accountID)
	if err != nil || sealed {
		return false, err
	}
	var n int
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM account_application g JOIN users a ON a.id=g.account_id WHERE g.account_id=? AND g.application_id=? AND a.status='active' AND a.must_change_password=0", accountID, applicationID).Scan(&n)
	return n == 1, err
}

func (s *Store) Code(ctx context.Context, accountID, applicationID string) (string, Application, error) {
	a, err := s.Account(ctx, accountID)
	if err != nil {
		return "", Application{}, err
	}
	if a.MustChangePassword {
		return "", Application{}, fault.New(403, "password_change_required", "请先修改密码")
	}
	var app Application
	err = s.db.QueryRowContext(ctx, "SELECT id,origin,callback FROM app_client WHERE id=?", applicationID).Scan(&app.ID, &app.Origin, &app.Callback)
	if err == sql.ErrNoRows {
		return "", app, fault.New(401, "unauthorized", "应用配对无效")
	}
	if err != nil {
		return "", app, err
	}
	value, err := token()
	if err != nil {
		return "", app, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO account_application VALUES(?,?)", accountID, applicationID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO app_login VALUES(?,?,?,?)", digest(value), accountID, applicationID, s.now().Unix()+60)
		return err
	})
	return value, app, err
}

func (s *Store) Exchange(ctx context.Context, applicationID, credential, code string) (Credentials, error) {
	if _, err := s.Client(ctx, applicationID, credential); err != nil {
		return Credentials{}, err
	}
	t, err := token()
	if err != nil {
		return Credentials{}, err
	}
	csrf, err := token()
	if err != nil {
		return Credentials{}, err
	}
	var a Account
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, "DELETE FROM app_login WHERE digest=? AND application_id=? AND expires>=? RETURNING account_id", digest(code), applicationID, s.now().Unix()).Scan(&id)
		if err == sql.ErrNoRows {
			return fault.New(401, "unauthorized", "应用登录链接已失效")
		}
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM account_application WHERE account_id=? AND application_id=?", id, applicationID).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return fault.New(403, "forbidden", "应用授权已撤销")
		}
		a, err = account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=? AND status='active'", id))
		if err == sql.ErrNoRows {
			return fault.New(401, "unauthorized", "账号不可用")
		}
		if err != nil {
			return err
		}
		if a.MustChangePassword {
			return fault.New(403, "password_change_required", "请先修改密码")
		}
		return insertBrowserSession(ctx, tx, t, id, csrf, applicationID, s.now().Add(24*time.Hour).Unix())
	})
	return Credentials{Token: t, CSRF: csrf, Account: a}, err
}

func (s *Store) Applications(ctx context.Context, id string) ([]Application, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT c.id,c.origin,c.callback FROM app_client c JOIN account_application a ON c.id=a.application_id WHERE a.account_id=? ORDER BY c.id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Application{}
	for rows.Next() {
		var a Application
		if err := rows.Scan(&a.ID, &a.Origin, &a.Callback); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

func (s *Store) RevokeApplication(ctx context.Context, id, applicationID string) error {
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		for _, statement := range []string{"DELETE FROM account_application WHERE account_id=? AND application_id=?", "DELETE FROM account_session WHERE account_id=? AND audience=?", "DELETE FROM app_login WHERE account_id=? AND application_id=?"} {
			if _, err := tx.ExecContext(ctx, statement, id, applicationID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) RemoveApplication(ctx context.Context, id string) error {
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		for _, statement := range []string{"DELETE FROM account_application WHERE application_id=?", "DELETE FROM account_session WHERE audience=?", "DELETE FROM app_login WHERE application_id=?", "DELETE FROM identity_bridge_binding WHERE application_id=?", "DELETE FROM app_client WHERE id=?"} {
			if _, err := tx.ExecContext(ctx, statement, id); err != nil {
				return err
			}
		}
		return nil
	})
}
