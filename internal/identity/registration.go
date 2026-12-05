package identity

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"golang.org/x/text/cases"
)

type AccountRegistration struct {
	Username    string  `json:"username"`
	DisplayName string  `json:"display_name"`
	Email       *string `json:"email"`
	Password    string  `json:"password"`
	Invitation  string  `json:"invite_code"`
}

// RedeemInvitation redeems the source-owned invitation and publishes the account and
// its first session atomically. prepare must not call Store inside this TX.
func (s *Store) RedeemInvitation(ctx context.Context, body AccountRegistration, ip string, prepare func(context.Context, Account) error) (result Credentials, err error) {
	return s.redeemInvitation(ctx, body, ip, prepare, true)
}

func (s *Store) redeemInvitation(ctx context.Context, body AccountRegistration, ip string, prepare func(context.Context, Account) error, issueSession bool) (result Credentials, err error) {
	if err := s.reserveRegistration(ctx, ip); err != nil {
		return result, err
	}
	username := textutil.Trim(body.Username)
	if utf8.RuneCountInString(body.Username) > 64 || !usernamePattern.MatchString(username) || utf8.RuneCountInString(body.DisplayName) > 120 || utf8.RuneCountInString(body.Invitation) < 1 || utf8.RuneCountInString(body.Invitation) > 200 {
		return result, fault.New(422, "registration_invalid", "注册信息无效")
	}
	name := textutil.Trim(body.DisplayName)
	if name == "" {
		name = username
	}
	var email, normalizedEmail any
	if body.Email != nil {
		if utf8.RuneCountInString(*body.Email) > 254 {
			return result, fault.New(422, "invalid_email", "邮箱无效")
		}
		value := textutil.Trim(*body.Email)
		if value != "" {
			if !strings.Contains(value, "@") {
				return result, fault.New(422, "invalid_email", "邮箱无效")
			}
			email = value
			normalizedEmail = cases.Fold().String(value)
		}
	}
	encoded, err := HashPassword(body.Password)
	if err != nil {
		return result, passwordError(err)
	}
	id, err := newID()
	if err != nil {
		return result, err
	}
	redemptionID, err := newID()
	if err != nil {
		return result, err
	}
	var value, csrf string
	if issueSession {
		value, err = token()
		if err != nil {
			return result, err
		}
		csrf, err = token()
		if err != nil {
			return result, err
		}
	}
	now := s.now()
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		invite, err := scanInvitation(tx.QueryRowContext(ctx, "SELECT "+invitationColumns+" FROM registration_invite_codes WHERE code_hash=?", digest(textutil.Trim(body.Invitation))), now)
		if err != nil {
			// A missing code and an inactive code expose the same public error.
			if problem, ok := err.(*fault.Error); ok && problem.Status == 404 {
				return fault.New(409, "registration_invite_unavailable", "邀请码不可用")
			}
			return err
		}
		if invite.Status != "active" {
			return fault.New(409, "registration_invite_unavailable", "邀请码不可用")
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE username_normalized=?", strings.ToLower(username)).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return fault.New(409, "username_conflict", "用户名已存在")
		}
		if normalizedEmail != nil {
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE email_normalized=?", normalizedEmail).Scan(&count); err != nil {
				return err
			}
			if count != 0 {
				return fault.New(409, "account_conflict", "邮箱已被使用")
			}
		}
		if err := insertUser(ctx, tx, id, username, name, encoded, "user", false); err != nil {
			return err
		}
		var loginAt any
		if issueSession {
			loginAt = identityStamp(now)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE users SET email=?,email_normalized=?,created_at=?,updated_at=?,last_login_at=? WHERE id=?", email, normalizedEmail, identityStamp(now), identityStamp(now), loginAt, id); err != nil {
			return err
		}
		a, err := account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=?", id))
		if err != nil {
			return err
		}
		if prepare != nil {
			if err := prepare(ctx, a); err != nil {
				return err
			}
		}
		changed, err := tx.ExecContext(ctx, "UPDATE registration_invite_codes SET used_count=used_count+1,revision=revision+1,updated_at=? WHERE id=? AND revision=? AND used_count<max_uses", identityStamp(now), invite.ID, invite.Revision)
		if err != nil {
			return err
		}
		countChanged, err := changed.RowsAffected()
		if err != nil {
			return err
		}
		if countChanged != 1 {
			return fault.New(409, "registration_invite_unavailable", "邀请码不可用")
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO registration_redemptions(id,invite_id,user_id,created_at) VALUES(?,?,?,?)", redemptionID, invite.ID, id, identityStamp(now)); err != nil {
			return err
		}
		if err := writeSecurityAudit(ctx, tx, auditSubjects{Target: &id, Owner: &id}, "account.created", "success", ip, map[string]string{}, now); err != nil {
			return err
		}
		if err := keyAudit(ctx, tx, id, "registration_invite.redeemed", ip, map[string]string{"invite_id": invite.ID}, now); err != nil {
			return err
		}
		if issueSession {
			if err := insertBrowserSession(ctx, tx, value, id, csrf, "core", now.Add(24*time.Hour).Unix()); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO identity_go_reauthentication(session_digest,confirmed_at) VALUES(?,?)", digest(value), now.Unix()); err != nil {
				return err
			}
			if err := keyAudit(ctx, tx, id, "auth.login", ip, map[string]string{}, now); err != nil {
				return err
			}
		} else {
			value = ""
			csrf = ""
		}
		result = Credentials{Token: value, CSRF: csrf, Account: a}
		return nil
	})
	if err != nil {
		return Credentials{}, err
	}
	return result, nil
}

func (s *Store) reserveRegistration(ctx context.Context, ip string) error {
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		bucket := digest("register:" + ip)
		var attempts, expires int64
		err := tx.QueryRowContext(ctx, "SELECT failures,expires FROM login_attempt WHERE bucket=?", bucket).Scan(&attempts, &expires)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		now := s.now().Unix()
		if expires > now && attempts >= 10 {
			return fault.New(429, "registration_rate_limited", "注册尝试过多，请稍后重试")
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO login_attempt VALUES(?,1,?) ON CONFLICT(bucket) DO UPDATE SET failures=CASE WHEN expires<=? THEN 1 ELSE failures+1 END,expires=CASE WHEN expires<=? THEN excluded.expires ELSE expires END", bucket, now+300, now, now)
		return err
	})
}
