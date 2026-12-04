// Package identity owns Core accounts and revocable, audience-bound application identities.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/sqlite"
)

//go:embed migrations.json
var migrationBytes []byte

//go:embed source-schema.json
var sourceMigrationBytes []byte

//go:embed users-v4.sql
var usersCompatibilitySQL string

//go:embed invitations-v7.sql
var invitationsCompatibilitySQL string

// SourceMigrations is the exact frozen provider registry. It is verified by
// maintenance tooling without importing a Python backend or reading user rows.
func SourceMigrations() []sqlite.Migration {
	var result []sqlite.Migration
	if err := json.Unmarshal(sourceMigrationBytes, &result); err != nil {
		panic(err)
	}
	return result
}

func Migrations() []sqlite.Migration {
	var result []sqlite.Migration
	if err := json.Unmarshal(migrationBytes, &result); err != nil {
		panic(err)
	}
	var sql strings.Builder
	for _, migration := range SourceMigrations() {
		sql.WriteString(migration.SQL)
		sql.WriteByte('\n')
	}
	sql.WriteString(usersCompatibilitySQL)
	result = append(result, sqlite.Migration{ID: "identity-source-compat-v4", SQL: sql.String()})
	result = append(result, sqlite.Migration{ID: "identity-source-import-v5", SQL: `CREATE TABLE identity_go_snapshot_imports(source_sha256 TEXT PRIMARY KEY,receipt JSON NOT NULL,created_at TEXT NOT NULL);`})
	result = append(result, sqlite.Migration{ID: "identity-reauthentication-v6", SQL: `CREATE TABLE identity_go_reauthentication(session_digest TEXT PRIMARY KEY REFERENCES account_session(digest) ON DELETE CASCADE,confirmed_at INTEGER NOT NULL);`})
	result = append(result, sqlite.Migration{ID: "identity-invitations-v7", SQL: invitationsCompatibilitySQL})
	result = append(result, sqlite.Migration{ID: "identity-bridges-v8", SQL: `CREATE TABLE identity_go_bridges(id TEXT PRIMARY KEY,account_id TEXT NOT NULL REFERENCES users(id),name TEXT NOT NULL,digest TEXT NOT NULL UNIQUE,application_id TEXT NOT NULL DEFAULT '',created_at INTEGER NOT NULL); CREATE INDEX identity_go_bridges_owner ON identity_go_bridges(account_id);`})
	result = append(result, sqlite.Migration{ID: "identity-session-provenance-v9", SQL: `CREATE TABLE identity_go_session_kind(session_digest TEXT PRIMARY KEY REFERENCES account_session(digest) ON DELETE CASCADE,kind TEXT NOT NULL CHECK(kind IN ('browser','plugin','unclassified'))); INSERT INTO identity_go_session_kind SELECT digest,CASE WHEN audience='core' THEN 'browser' ELSE 'unclassified' END FROM account_session;`})
	result = append(result, sqlite.Migration{ID: "identity-setup-authorizations-v10", SQL: `CREATE TABLE identity_go_setup_requests(id TEXT PRIMARY KEY,profile TEXT NOT NULL,challenge TEXT NOT NULL,applications JSON NOT NULL,expected_account TEXT,expires INTEGER NOT NULL,account_id TEXT REFERENCES users(id),result_cipher TEXT); CREATE TABLE identity_go_setup_app_secrets(application_id TEXT PRIMARY KEY REFERENCES app_client(id) ON DELETE CASCADE,digest TEXT NOT NULL,cipher TEXT NOT NULL);`})
	result = append(result, sqlite.Migration{ID: "identity-first-admin-v11", SQL: `CREATE TABLE identity_go_first_admin(id INTEGER PRIMARY KEY CHECK(id=1),account_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,new_account_id TEXT NOT NULL,token_hash TEXT NOT NULL,completed_at INTEGER);`})
	return result
}

type Account = protocol.Account

type Session struct {
	Kind               string `json:"kind"`
	AccountID          string `json:"account_id"`
	CSRF               string `json:"csrf"`
	Expires            int64  `json:"expires"`
	Audience           string `json:"audience"`
	Role               string `json:"role"`
	Revision           int64  `json:"revision"`
	MustChangePassword bool   `json:"must_change_password"`
	Digest             string `json:"-"`
}
type Credentials struct {
	Token   string  `json:"token"`
	CSRF    string  `json:"csrf"`
	Account Account `json:"account"`
}
type Store struct {
	db  *sql.DB
	now func() time.Time
}

func Open(ctx context.Context, root string) (*Store, error) {
	db, err := sqlite.Open(ctx, filepath.Join(root, "identity.db"), false)
	if err != nil {
		return nil, err
	}
	if err := sqlite.Check(ctx, db, "core-identity", Migrations()); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, now: time.Now}, nil
}

// Initialize is an explicit CLI operation. Server startup only calls Open.
func Initialize(ctx context.Context, root string) (*Store, error) {
	db, err := sqlite.Create(ctx, filepath.Join(root, "identity.db"))
	if err != nil {
		return nil, err
	}
	if err := sqlite.Apply(ctx, db, "core-identity", Migrations()); err != nil {
		db.Close()
		return nil, err
	}
	id, err := newID()
	if err != nil {
		db.Close()
		return nil, err
	}
	if err := insertUser(ctx, db, id, "local-owner", "本机所有者", "", "admin", true); err != nil {
		db.Close()
		return nil, err
	}
	store := &Store{db: db, now: time.Now}
	if err := store.initializeFirstAdmin(ctx, root, id); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}
func (s *Store) Close() error { return s.db.Close() }

// Upgrade requires the caller's exclusive lifetime lock and an explicit
// maintenance action. Ordinary Open only checks the registered schema.
func Upgrade(ctx context.Context, root string) error {
	db, err := sqlite.Open(ctx, filepath.Join(root, "identity.db"), false)
	if err != nil {
		return err
	}
	defer db.Close()
	return sqlite.Apply(ctx, db, "core-identity", Migrations())
}
func digest(value string) string    { v := sha256.Sum256([]byte(value)); return hex.EncodeToString(v[:]) }
func SessionID(value string) string { return digest(value) }
func (s *Store) Revoke(ctx context.Context, value string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM account_session WHERE digest=?", digest(value))
	return err
}
func token() (string, error) {
	v := make([]byte, 32)
	_, err := rand.Read(v)
	return base64.RawURLEncoding.EncodeToString(v), err
}
func newID() (string, error) {
	v := make([]byte, 16)
	if _, err := rand.Read(v); err != nil {
		return "", err
	}
	v[6] = (v[6] & 15) | 64
	v[8] = (v[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", v[:4], v[4:6], v[6:8], v[8:10], v[10:]), nil
}

type scanner interface{ Scan(...any) error }

func account(row scanner) (Account, error) {
	var a Account
	err := row.Scan(&a.ID, &a.Username, &a.DisplayName, &a.Role, &a.Active, &a.Revision, &a.Legacy, &a.MustChangePassword, &a.Email, &a.AvatarPath, &a.AvatarMIME, &a.AvatarSHA, &a.Status, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}

const publicColumns = "id,username,display_name,platform_role,(status='active'),revision,go_local_owner,must_change_password,email,avatar_relative_path,avatar_content_type,avatar_content_sha256,status,CAST(created_at AS TEXT),CAST(updated_at AS TEXT)"

type userWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func insertUser(ctx context.Context, q userWriter, id, username, name, password, role string, local bool) error {
	stamp := time.Now().UTC().Format("2006-01-02 15:04:05.000000")
	_, err := q.ExecContext(ctx, `INSERT INTO users(id,username,username_normalized,display_name,email,email_normalized,avatar_relative_path,avatar_content_type,avatar_content_sha256,password_hash,status,is_platform_admin,platform_role,must_change_password,revision,last_login_at,created_at,updated_at,go_local_owner) VALUES(?,?,?,?,NULL,NULL,'','','',?,'active',?,?,0,0,NULL,?,?,?)`, id, username, strings.ToLower(username), strings.TrimSpace(name), password, role == "admin", role, stamp, stamp, local)
	return err
}

func (s *Store) Account(ctx context.Context, id string) (Account, error) {
	a, err := account(s.db.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=? AND status='active'", id))
	if err == sql.ErrNoRows {
		return a, fault.New(401, "unauthorized", "账号不可用")
	}
	return a, err
}
func (s *Store) Accounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+publicColumns+" FROM users ORDER BY username")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Account{}
	for rows.Next() {
		a, err := account(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}
func (s *Store) LocalOwner(ctx context.Context) (Account, error) {
	return account(s.db.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE go_local_owner=1 AND status='active'"))
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{3,64}$`)

func (s *Store) Create(ctx context.Context, username, name, password, role, invitation string) (Account, error) {
	return s.CreatePrepared(ctx, username, name, password, role, invitation, nil)
}

// CreatePrepared provisions account-owned storage before committing the identity.
// prepare must not call this Store while its transaction is held.
func (s *Store) CreatePrepared(ctx context.Context, username, name, password, role, invitation string, prepare func(context.Context, Account) error) (Account, error) {
	if invitation != "" {
		if role != "user" {
			return Account{}, fault.New(403, "forbidden", "邀请只能创建普通账号")
		}
		credentials, err := s.redeemInvitation(ctx, AccountRegistration{Username: username, DisplayName: name, Password: password, Invitation: invitation}, "internal-compat", prepare, false)
		return credentials.Account, err
	}
	if !usernamePattern.MatchString(username) || utf8.RuneCountInString(strings.TrimSpace(name)) < 1 || utf8.RuneCountInString(strings.TrimSpace(name)) > 120 || (role != "admin" && role != "user") {
		return Account{}, fault.New(422, "validation", "账号信息无效")
	}
	encoded, err := HashPassword(password)
	if err != nil {
		return Account{}, passwordError(err)
	}
	id, err := newID()
	if err != nil {
		return Account{}, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE username_normalized=?", strings.ToLower(username)).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return fault.New(409, "revision_conflict", "用户名已存在")
		}
		if err := insertUser(ctx, tx, id, username, name, encoded, role, false); err != nil {
			return err
		}
		if prepare != nil {
			a, err := account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=?", id))
			if err != nil {
				return err
			}
			return prepare(ctx, a)
		}
		return nil
	})
	if err != nil {
		return Account{}, err
	}
	return s.Account(ctx, id)
}

func (s *Store) Issue(ctx context.Context, id, audience string, ttl time.Duration) (Credentials, error) {
	var result Credentials
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error { var err error; result, err = s.issueTx(ctx, tx, id, audience, ttl); return err })
	if err != nil {
		return Credentials{}, err
	}
	return result, nil
}
func (s *Store) issueTx(ctx context.Context, tx *sql.Tx, id, audience string, ttl time.Duration) (Credentials, error) {
	a, err := account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=? AND status='active'", id))
	if err == sql.ErrNoRows {
		return Credentials{}, fault.New(401, "unauthorized", "账号不可用")
	}
	if err != nil {
		return Credentials{}, err
	}
	if audience != "core" && a.MustChangePassword {
		return Credentials{}, fault.New(403, "password_change_required", "请先修改密码")
	}
	t, err := token()
	if err != nil {
		return Credentials{}, err
	}
	csrf, err := token()
	if err != nil {
		return Credentials{}, err
	}
	if err := insertBrowserSession(ctx, tx, t, id, csrf, audience, s.now().Add(ttl).Unix()); err != nil {
		return Credentials{}, err
	}
	return Credentials{Token: t, CSRF: csrf, Account: a}, nil
}

// Every browser issuance path must publish its provenance atomically with the
// session. In particular, SSO exchange and invitation redemption do not call
// Issue, because their one-use receipts belong to this same transaction.
func insertBrowserSession(ctx context.Context, tx *sql.Tx, value, account, csrf, audience string, expires int64) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO account_session VALUES(?,?,?,?,?)", digest(value), account, csrf, expires, audience); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO identity_go_session_kind(session_digest,kind) VALUES(?,'browser')", digest(value))
	return err
}

func (s *Store) Session(ctx context.Context, value, audience string) (Session, error) {
	var r Session
	r.Digest = digest(value)
	if value == "" || len(value) > 256 {
		return r, fault.New(401, "unauthorized", "请先登录")
	}
	err := s.db.QueryRowContext(ctx, "SELECT s.account_id,s.csrf,s.expires,s.audience,a.platform_role,a.revision,a.must_change_password,COALESCE(k.kind,'unclassified') FROM account_session s JOIN users a ON a.id=s.account_id LEFT JOIN identity_go_session_kind k ON k.session_digest=s.digest WHERE s.digest=? AND s.audience=? AND s.expires>? AND a.status='active'", digest(value), audience, s.now().Unix()).Scan(&r.AccountID, &r.CSRF, &r.Expires, &r.Audience, &r.Role, &r.Revision, &r.MustChangePassword, &r.Kind)
	if err == sql.ErrNoRows {
		return r, fault.New(401, "unauthorized", "请先登录")
	}
	if err == nil && audience != "core" && r.MustChangePassword {
		return r, fault.New(403, "password_change_required", "请先修改密码")
	}
	return r, err
}

func (s *Store) Login(ctx context.Context, username, password, bucket string) (Credentials, error) {
	return s.LoginFrom(ctx, username, password, bucket, "")
}

// LoginFrom commits password verification, the session, recent-password proof,
// last-login timestamp and audit together. A concurrent reset either runs first,
// so the old password fails, or runs next and revokes the newly issued session.
func (s *Store) LoginFrom(ctx context.Context, username, password, bucket, ip string) (Credentials, error) {
	var id string
	valid := false
	var result Credentials
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var failures, expires int64
		err := tx.QueryRowContext(ctx, "SELECT failures,expires FROM login_attempt WHERE bucket=?", digest(bucket)).Scan(&failures, &expires)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if expires > s.now().Unix() && failures >= 10 {
			return fault.New(403, "forbidden", "登录尝试过多，请稍后重试")
		}
		var encoded sql.NullString
		var active bool
		err = tx.QueryRowContext(ctx, "SELECT id,password_hash,(status='active') FROM users WHERE username_normalized=?", strings.ToLower(username)).Scan(&id, &encoded, &active)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		checked := VerifyPassword(password, encoded.String)
		valid = err == nil && active && checked
		if !valid {
			_, err := tx.ExecContext(ctx, "INSERT INTO login_attempt VALUES(?,1,?) ON CONFLICT(bucket) DO UPDATE SET failures=CASE WHEN expires<=? THEN 1 ELSE failures+1 END,expires=excluded.expires", digest(bucket), s.now().Unix()+300, s.now().Unix())
			if err != nil {
				return err
			}
			subjects := auditSubjects{}
			if id != "" {
				subjects.Actor = &id
				subjects.Owner = &id
			}
			return writeSecurityAudit(ctx, tx, subjects, "auth.login", "failure", ip, map[string]string{}, s.now())
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM login_attempt WHERE bucket=?", digest(bucket)); err != nil {
			return err
		}
		result, err = s.issueTx(ctx, tx, id, "core", 24*time.Hour)
		if err != nil {
			return err
		}
		now := s.now()
		if _, err := tx.ExecContext(ctx, "INSERT INTO identity_go_reauthentication(session_digest,confirmed_at) VALUES(?,?)", digest(result.Token), now.Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE users SET last_login_at=? WHERE id=?", identityStamp(now), id); err != nil {
			return err
		}
		return keyAudit(ctx, tx, id, "auth.login", ip, map[string]string{}, now)
	})
	if err != nil {
		return Credentials{}, err
	}
	if !valid {
		return Credentials{}, fault.New(401, "unauthorized", "账号或密码无效")
	}
	return result, nil
}

func (s *Store) RevokeAll(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM account_session WHERE account_id=?", id)
	return err
}

func (s *Store) Update(ctx context.Context, id string, active bool, expected int64) error {
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var legacy bool
		err := tx.QueryRowContext(ctx, "SELECT go_local_owner FROM users WHERE id=?", id).Scan(&legacy)
		if err == sql.ErrNoRows {
			return fault.New(404, "not_found", "账号不存在")
		}
		if err != nil {
			return err
		}
		if legacy {
			return fault.New(403, "forbidden", "本机恢复账号不能禁用")
		}
		if !active {
			var role, status string
			if err := tx.QueryRowContext(ctx, "SELECT platform_role,status FROM users WHERE id=?", id).Scan(&role, &status); err != nil {
				return err
			}
			if role == "admin" && status == "active" {
				var count int
				if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE platform_role='admin' AND status='active'").Scan(&count); err != nil {
					return err
				}
				if count <= 1 {
					return fault.New(409, "last_administrator", "不能禁用最后一个可用管理员")
				}
			}
		}
		status := "disabled"
		if active {
			status = "active"
		}
		r, err := tx.ExecContext(ctx, "UPDATE users SET status=?,revision=revision+1,updated_at=? WHERE id=? AND revision=?", status, s.now().UTC().Format("2006-01-02 15:04:05.000000"), id, expected)
		if err != nil {
			return err
		}
		n, _ := r.RowsAffected()
		if n != 1 {
			return fault.New(409, "revision_conflict", "账号已更新")
		}
		if !active {
			if _, err := tx.ExecContext(ctx, "DELETE FROM account_session WHERE account_id=?", id); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "UPDATE auth_sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", s.now().UTC().Format("2006-01-02 15:04:05.000000"), id)
		}
		return err
	})
}

func (s *Store) ResetPassword(ctx context.Context, id, password string) error {
	encoded, err := HashPassword(password)
	if err != nil {
		return passwordError(err)
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		r, err := tx.ExecContext(ctx, "UPDATE users SET password_hash=?,must_change_password=0,revision=revision+1,updated_at=? WHERE id=?", encoded, s.now().UTC().Format("2006-01-02 15:04:05.000000"), id)
		if err != nil {
			return err
		}
		n, _ := r.RowsAffected()
		if n != 1 {
			return fault.New(404, "not_found", "账号不存在")
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM account_session WHERE account_id=?", id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE auth_sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", s.now().UTC().Format("2006-01-02 15:04:05.000000"), id)
		return err
	})
}
