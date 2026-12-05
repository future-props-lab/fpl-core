package identity

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type FirstAdminRequest struct {
	Token       string `json:"token"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}
type firstAdminProof struct {
	Schema  int    `json:"schema_version"`
	Account string `json:"account_id"`
	Token   string `json:"token"`
}

// initializeFirstAdmin is called only by explicit creation of a new identity
// store. Upgrading or opening an established store never creates a new proof.
func (s *Store) initializeFirstAdmin(ctx context.Context, root, account string) error {
	value, err := token()
	if err != nil {
		return err
	}
	next, err := newID()
	if err != nil {
		return err
	}
	if _, err = s.db.ExecContext(ctx, "INSERT INTO identity_go_first_admin(id,account_id,new_account_id,token_hash) VALUES(1,?,?,?)", account, next, digest(value)); err != nil {
		return err
	}
	return privatefile.JSON(filepath.Join(root, "go-first-admin.json"), firstAdminProof{Schema: 1, Account: account, Token: value})
}
func (s *Store) firstAdminPending(ctx context.Context, tx *sql.Tx) (Account, string, bool, error) {
	var owner, hash string
	var completed sql.NullInt64
	err := tx.QueryRowContext(ctx, "SELECT account_id,token_hash,completed_at FROM identity_go_first_admin WHERE id=1").Scan(&owner, &hash, &completed)
	if err == sql.ErrNoRows {
		return Account{}, "", false, nil
	}
	if err != nil {
		return Account{}, "", false, err
	}
	if completed.Valid {
		return Account{}, "", false, nil
	}
	var a Account
	var users int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&users); err != nil {
		return a, "", false, err
	}
	if users == 0 {
		return a, "", false, fault.New(409, "bootstrap_unavailable", "原初始化账号缺失，请显式恢复")
	}
	if users > 1 {
		return a, "", false, fault.New(409, "bootstrap_existing_identity", "已有账号，不能重新引导首管理员")
	}
	// Any usable identity authority or imported snapshot makes this an existing
	// installation. A new proof must never adopt those users, grants or data.
	for _, table := range []string{"account_session", "app_client", "account_application", "app_login", "management_api_keys", "registration_invite_codes", "identity_go_bridges", "identity_go_setup_requests", "identity_go_snapshot_imports"} {
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			return a, "", false, err
		}
		if n != 0 {
			return a, "", false, fault.New(409, "bootstrap_existing_identity", "实例已有身份或业务授权，不能重新创建管理员")
		}
	}
	a, err = account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=? AND status='active' AND go_local_owner=1", owner))
	if err != nil {
		return a, "", false, fault.New(409, "bootstrap_unavailable", "首账号状态与新实例不匹配，请显式恢复")
	}
	if a.Role != "admin" || a.Username != "local-owner" || a.Revision != 0 {
		return a, "", false, fault.New(409, "bootstrap_existing_identity", "初始化账号已改变，不能重新引导管理员")
	}
	return a, hash, true, nil
}
func (s *Store) NeedsFirstAdmin(ctx context.Context) (bool, error) {
	var pending bool
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error { _, _, p, err := s.firstAdminPending(ctx, tx); pending = p; return err })
	var public *fault.Error
	if errors.As(err, &public) && public.Code == "bootstrap_existing_identity" {
		return false, nil
	}
	return pending, err
}

// FirstAdminProof is a local provider CLI port. It reads the original private
// file only after verifying the fresh store and its matching digest. No HTTP
// endpoint returns this proof, and a missing file never receives a substitute.
func (s *Store) FirstAdminProof(ctx context.Context, root string) (string, bool, error) {
	var proof string
	pending := false
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		owner, hash, p, err := s.firstAdminPending(ctx, tx)
		if err != nil || !p {
			return err
		}
		pending = true
		raw, err := privatefile.Read(filepath.Join(root, "go-first-admin.json"), 4096)
		if err != nil {
			return fmt.Errorf("原始首账号证明不可用，没有生成替代管理员")
		}
		var v firstAdminProof
		if json.Unmarshal(raw, &v) != nil || v.Schema != 1 || v.Account != owner.ID || subtle.ConstantTimeCompare([]byte(digest(v.Token)), []byte(hash)) != 1 {
			return fmt.Errorf("原始首账号证明与实例不匹配")
		}
		proof = v.Token
		return nil
	})
	return proof, pending, err
}

// BootstrapFirstAdmin hashes the new password outside the write transaction.
// The pending proof and unused authority are checked again before profile
// provisioning and atomic identity/session/audit publication.
func (s *Store) BootstrapFirstAdmin(ctx context.Context, q FirstAdminRequest, ip string, unused func(context.Context, Account) error, prepare func(context.Context, Account) error) (Credentials, error) {
	var out Credentials
	if len(q.Token) < 32 || len(q.Token) > 128 {
		return out, fault.New(401, "bootstrap_proof_required", "需要原始首账号证明")
	}
	name := strings.TrimSpace(q.DisplayName)
	if name == "" {
		name = q.Username
	}
	if !usernamePattern.MatchString(q.Username) || strings.EqualFold(q.Username, "local-owner") || utf8.RuneCountInString(name) > 120 {
		return out, fault.New(422, "validation", "首账号信息无效")
	}
	validate := func(tx *sql.Tx) (Account, error) {
		a, hash, p, err := s.firstAdminPending(ctx, tx)
		if err != nil {
			return a, err
		}
		if !p {
			return a, fault.New(409, "bootstrap_complete", "首账号已建立或此实例不允许首次引导")
		}
		if subtle.ConstantTimeCompare([]byte(digest(q.Token)), []byte(hash)) != 1 {
			return a, fault.New(401, "bootstrap_proof_required", "首账号证明无效")
		}
		return a, nil
	}
	var original Account
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error { var err error; original, err = validate(tx); return err })
	if err != nil {
		return out, err
	}
	if unused != nil {
		if err = unused(ctx, original); err != nil {
			return out, fault.New(409, "bootstrap_existing_data", "原初始化账号已有业务状态，不能自动收养")
		}
	}
	encoded, err := HashPassword(q.Password)
	if err != nil {
		return out, passwordError(err)
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		a, err := validate(tx)
		if err != nil {
			return err
		}
		now := s.now()
		bootstrapID := a.ID
		var next string
		if err = tx.QueryRowContext(ctx, "SELECT new_account_id FROM identity_go_first_admin WHERE id=1").Scan(&next); err != nil {
			return err
		}
		if err = insertUser(ctx, tx, next, q.Username, name, encoded, "admin", false); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE users SET last_login_at=?,updated_at=? WHERE id=?", identityStamp(now), identityStamp(now), next); err != nil {
			return err
		}
		a, err = account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=?", next))
		if err != nil {
			return err
		}
		if prepare != nil {
			if err = prepare(ctx, a); err != nil {
				return err
			}
		}
		out, err = s.issueTx(ctx, tx, a.ID, "core", 24*time.Hour)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO identity_go_reauthentication(session_digest,confirmed_at) VALUES(?,?)", digest(out.Token), now.Unix()); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE identity_go_first_admin SET account_id=?,completed_at=? WHERE id=1", a.ID, now.Unix()); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM users WHERE id=? AND go_local_owner=1", bootstrapID); err != nil {
			return err
		}
		return writeSecurityAudit(ctx, tx, auditSubjects{Actor: &a.ID, Owner: &a.ID}, "account.first_admin_created", "success", ip, map[string]string{}, now)
	})
	if err != nil {
		return Credentials{}, err
	}
	return out, nil
}
