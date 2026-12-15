package identity

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

type APIKey struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Prefix    string   `json:"key_prefix"`
	Available bool     `json:"secret_available"`
	Scopes    []string `json:"scopes"`
	Expires   string   `json:"expires_at"`
	LastUsed  *string  `json:"last_used_at"`
	Revoked   *string  `json:"revoked_at"`
	Revision  int64    `json:"revision"`
	Created   string   `json:"created_at"`
}
type KeyAuthority struct {
	Account Account
	KeyID   string
	Scopes  []string
}
type Keys struct {
	Store  *Store
	Cipher *secrets.Cipher
}
type apiKeyRecord struct {
	APIKey
	Owner, Hash string
	Encoded     sql.NullString
	Updated     string
}

const apiKeyColumns = "id,user_id,name,key_hash,key_prefix,scopes,CAST(expires_at AS TEXT),CAST(last_used_at AS TEXT),CAST(revoked_at AS TEXT),revision,CAST(created_at AS TEXT),CAST(updated_at AS TEXT),secret_ciphertext"

func identityTime(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fault.New(422, "invalid_credential_time", "凭据时间记录无效")
}
func identityStamp(value time.Time) string { return value.UTC().Format("2006-01-02T15:04:05.000000Z") }
func scanAPIKey(row scanner) (apiKeyRecord, error) {
	var record apiKeyRecord
	var scopes string
	var last, revoked sql.NullString
	err := row.Scan(&record.ID, &record.Owner, &record.Name, &record.Hash, &record.Prefix, &scopes, &record.Expires, &last, &revoked, &record.Revision, &record.Created, &record.Updated, &record.Encoded)
	if err == sql.ErrNoRows {
		return record, fault.New(404, "api_key_not_found", "管理密钥不存在")
	}
	if err != nil {
		return record, err
	}
	if json.Unmarshal([]byte(scopes), &record.Scopes) != nil || record.Scopes == nil {
		return record, fault.New(422, "invalid_api_key_scopes", "管理密钥权限记录无效")
	}
	expires, err := identityTime(record.Expires)
	if err != nil {
		return record, err
	}
	record.Expires = identityStamp(expires)
	created, err := identityTime(record.Created)
	if err != nil {
		return record, err
	}
	record.Created = identityStamp(created)
	if last.Valid {
		value, err := identityTime(last.String)
		if err != nil {
			return record, err
		}
		text := identityStamp(value)
		record.LastUsed = &text
	}
	if revoked.Valid {
		value, err := identityTime(revoked.String)
		if err != nil {
			return record, err
		}
		text := identityStamp(value)
		record.Revoked = &text
	}
	// The source DTO reports whether an original secret is retained. Expiry
	// and revocation are separate checks when authenticating or revealing it.
	record.Available = record.Encoded.Valid && record.Encoded.String != ""
	return record, nil
}
func keyByOwner(ctx context.Context, tx *sql.Tx, owner, id string) (apiKeyRecord, error) {
	return scanAPIKey(tx.QueryRowContext(ctx, "SELECT "+apiKeyColumns+" FROM management_api_keys WHERE user_id=? AND id=?", owner, id))
}
func keyAudit(ctx context.Context, tx *sql.Tx, owner, event, ip string, metadata any, now time.Time) error {
	return securityAudit(ctx, tx, owner, event, "success", ip, metadata, now)
}
func securityAudit(ctx context.Context, tx *sql.Tx, owner, event, outcome, ip string, metadata any, now time.Time) error {
	return writeSecurityAudit(ctx, tx, auditSubjects{Actor: &owner, Owner: &owner}, event, outcome, ip, metadata, now)
}

type auditSubjects struct{ Actor, Target, Owner *string }

func writeSecurityAudit(ctx context.Context, tx *sql.Tx, subjects auditSubjects, event, outcome, ip string, metadata any, now time.Time) error {
	id, err := newID()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO security_audit_events(id,actor_user_id,target_user_id,owner_user_id,event_type,outcome,client_ip,user_agent,metadata_json,created_at) VALUES(?,?,?,?,?,?,?,'',?,?)", id, subjects.Actor, subjects.Target, subjects.Owner, event, outcome, ip, string(raw), identityStamp(now))
	return err
}

func (k Keys) List(ctx context.Context, session Session) (result []APIKey, err error) {
	result = []APIKey{}
	err = sqlite.Transaction(ctx, k.Store.db, func(tx *sql.Tx) error {
		if err := k.Store.freshGovernanceSession(ctx, tx, session, false); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+apiKeyColumns+" FROM management_api_keys WHERE user_id=? ORDER BY created_at DESC,id", session.AccountID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			record, err := scanAPIKey(rows)
			if err != nil {
				return err
			}
			result = append(result, record.APIKey)
		}
		return rows.Err()
	})
	return result, err
}
func (k Keys) Create(ctx context.Context, session Session, name string, scopes []string, days int, ip string) (result APIKey, plain string, err error) {
	if k.Cipher == nil {
		return result, "", fault.New(503, "credentials_unavailable", "管理密钥加密组件不可用")
	}
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 64 || textutil.Trim(name) == "" || days < 1 || days > 365 || len(scopes) == 0 {
		return result, "", fault.New(422, "invalid_api_key", "管理密钥名称、权限或有效期无效")
	}
	canonical := []string{}
	for _, scope := range scopes {
		if scope != "studio:read" && scope != "studio:write" {
			return result, "", fault.New(422, "invalid_api_key_scopes", "管理密钥权限无效")
		}
		if !slices.Contains(canonical, scope) {
			canonical = append(canonical, scope)
		}
	}
	if slices.Contains(canonical, "studio:write") && !slices.Contains(canonical, "studio:read") {
		canonical = append(canonical, "studio:read")
	}
	slices.Sort(canonical)
	random, err := token()
	if err != nil {
		return result, "", err
	}
	plain = "fpm_" + random
	encoded, err := k.Cipher.Encrypt(plain)
	if err != nil {
		return result, "", err
	}
	id, err := newID()
	if err != nil {
		return result, "", err
	}
	now := k.Store.now()
	raw, _ := json.Marshal(canonical)
	err = sqlite.Transaction(ctx, k.Store.db, func(tx *sql.Tx) error {
		if err := k.Store.freshGovernanceSession(ctx, tx, session, false); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO management_api_keys(id,user_id,name,key_hash,key_prefix,scopes,expires_at,last_used_at,revoked_at,revision,created_at,updated_at,secret_ciphertext) VALUES(?,?,?,?,?,?,?,NULL,NULL,0,?,?,?)", id, session.AccountID, textutil.Trim(name), digest(plain), plain[:12], string(raw), identityStamp(now.Add(time.Duration(days)*24*time.Hour)), identityStamp(now), identityStamp(now), encoded); err != nil {
			return err
		}
		if err := keyAudit(ctx, tx, session.AccountID, "management_api_key.created", ip, map[string]any{"key_id": id, "scopes": canonical}, now); err != nil {
			return err
		}
		record, err := keyByOwner(ctx, tx, session.AccountID, id)
		result = record.APIKey
		return err
	})
	if err != nil {
		return APIKey{}, "", err
	}
	return result, plain, nil
}
func (k Keys) Reveal(ctx context.Context, session Session, id, ip string) (plain string, err error) {
	if k.Cipher == nil {
		return "", fault.New(503, "credentials_unavailable", "管理密钥加密组件不可用")
	}
	err = sqlite.Transaction(ctx, k.Store.db, func(tx *sql.Tx) error {
		if err := k.Store.freshGovernanceSession(ctx, tx, session, false); err != nil {
			return err
		}
		record, err := keyByOwner(ctx, tx, session.AccountID, id)
		if err != nil {
			return err
		}
		expires, err := identityTime(record.Expires)
		if err != nil || !record.Available || record.Revoked != nil || !expires.After(k.Store.now()) {
			return fault.New(409, "api_key_secret_unavailable", "管理密钥原文不可用")
		}
		for _, scope := range record.Scopes {
			if scope != "studio:read" && scope != "studio:write" && scope != "studio:private_read" {
				return fault.New(403, "invalid_api_key_scopes", "管理密钥权限无效")
			}
		}
		if err := k.Store.freshGovernanceSession(ctx, tx, session, true); err != nil {
			return err
		}
		plain, err = k.Cipher.Decrypt(record.Encoded.String)
		if err != nil || digest(plain) != record.Hash {
			return fault.New(409, "api_key_secret_unavailable", "管理密钥原文不可用")
		}
		return keyAudit(ctx, tx, session.AccountID, "management_api_key.secret_revealed", ip, map[string]string{"key_id": id}, k.Store.now())
	})
	if err != nil {
		return "", err
	}
	return plain, nil
}

func (k Keys) Change(ctx context.Context, session Session, id, action string, expected int64, days int, ip string) (result APIKey, err error) {
	if expected < 0 || (action != "revoke" && action != "renew" && action != "delete") || (action == "renew" && (days < 1 || days > 365)) {
		return result, fault.New(422, "invalid_api_key", "管理密钥操作或版本无效")
	}
	err = sqlite.Transaction(ctx, k.Store.db, func(tx *sql.Tx) error {
		if err := k.Store.freshGovernanceSession(ctx, tx, session, false); err != nil {
			return err
		}
		record, err := keyByOwner(ctx, tx, session.AccountID, id)
		if err != nil {
			return err
		}
		if record.Revision != expected {
			return fault.Revision(expected, record.Revision, record.APIKey)
		}
		now := k.Store.now()
		event := "management_api_key.revoked"
		metadata := map[string]string{"key_id": id}
		if action == "renew" {
			if record.Revoked != nil {
				return fault.New(409, "api_key_revoked", "管理密钥已撤销")
			}
			for _, scope := range record.Scopes {
				if scope != "studio:read" && scope != "studio:write" && scope != "studio:private_read" {
					return fault.New(403, "invalid_api_key_scopes", "管理密钥权限无效")
				}
			}
			expires, err := identityTime(record.Expires)
			if err != nil {
				return err
			}
			if expires.Before(now) {
				expires = now
			}
			if _, err := tx.ExecContext(ctx, "UPDATE management_api_keys SET expires_at=?,revision=revision+1,updated_at=? WHERE user_id=? AND id=? AND revision=?", identityStamp(expires.Add(time.Duration(days)*24*time.Hour)), identityStamp(now), session.AccountID, id, expected); err != nil {
				return err
			}
			event = "management_api_key.renewed"
			metadata["expires_at_from"] = record.Expires
			metadata["expires_at_to"] = identityStamp(expires.Add(time.Duration(days) * 24 * time.Hour))
		} else if action == "delete" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM management_api_keys WHERE user_id=? AND id=? AND revision=?", session.AccountID, id, expected); err != nil {
				return err
			}
			event = "management_api_key.deleted"
		} else {
			if _, err := tx.ExecContext(ctx, "UPDATE management_api_keys SET revoked_at=?,secret_ciphertext=NULL,revision=revision+1,updated_at=? WHERE user_id=? AND id=? AND revision=?", identityStamp(now), identityStamp(now), session.AccountID, id, expected); err != nil {
				return err
			}
		}
		if err := keyAudit(ctx, tx, session.AccountID, event, ip, metadata, now); err != nil {
			return err
		}
		if action == "delete" {
			return nil
		}
		updated, err := keyByOwner(ctx, tx, session.AccountID, id)
		result = updated.APIKey
		return err
	})
	return result, err
}

func (k Keys) Authenticate(ctx context.Context, plain string, writing bool) (result KeyAuthority, err error) {
	if !strings.HasPrefix(plain, "fpm_") || len(plain) > 256 {
		return result, fault.New(401, "unauthorized", "管理密钥不可用")
	}
	err = sqlite.Transaction(ctx, k.Store.db, func(tx *sql.Tx) error {
		record, err := scanAPIKey(tx.QueryRowContext(ctx, "SELECT "+apiKeyColumns+" FROM management_api_keys WHERE key_hash=?", digest(plain)))
		if err != nil {
			return fault.New(401, "unauthorized", "管理密钥不可用")
		}
		result, err = k.authority(ctx, tx, record, writing, true)
		return err
	})
	return result, err
}

// AuthorizeTask rechecks the original key before dispatching queued work. No
// bearer token or encrypted secret needs to be persisted in the task.
func (k Keys) AuthorizeTask(ctx context.Context, owner, id string) error {
	return sqlite.Transaction(ctx, k.Store.db, func(tx *sql.Tx) error {
		record, err := keyByOwner(ctx, tx, owner, id)
		if err != nil {
			return fault.New(401, "unauthorized", "任务原授权凭据不可用")
		}
		_, err = k.authority(ctx, tx, record, true, false)
		return err
	})
}

func (k Keys) authority(ctx context.Context, tx *sql.Tx, record apiKeyRecord, writing, touch bool) (KeyAuthority, error) {
	sealed, problem := transferredAccount(ctx, tx, record.Owner)
	if problem != nil {
		return KeyAuthority{}, problem
	}
	if sealed {
		return KeyAuthority{}, fault.New(401, "unauthorized", "原账号所有权已转移")
	}
	expires, err := identityTime(record.Expires)
	if err != nil || record.Revoked != nil || !expires.After(k.Store.now()) {
		return KeyAuthority{}, fault.New(401, "unauthorized", "管理密钥不可用")
	}
	a, err := account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=? AND status='active'", record.Owner))
	if err != nil || a.MustChangePassword || (a.Role != "admin" && a.Role != "user") {
		return KeyAuthority{}, fault.New(401, "unauthorized", "管理密钥不可用")
	}
	scopes := []string{}
	for _, scope := range record.Scopes {
		if scope != "studio:read" && scope != "studio:write" && scope != "studio:private_read" {
			continue
		}
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	if slices.Contains(scopes, "studio:write") && !slices.Contains(scopes, "studio:read") {
		scopes = append(scopes, "studio:read")
	}
	if !slices.Contains(scopes, "studio:read") || (writing && !slices.Contains(scopes, "studio:write")) {
		return KeyAuthority{}, fault.New(403, "forbidden", "管理密钥权限不足")
	}
	if !slices.Contains(scopes, "studio:private_read") {
		scopes = append(scopes, "studio:private_read")
	}
	slices.Sort(scopes)
	if touch && record.LastUsed == nil {
		_, err = tx.ExecContext(ctx, "UPDATE management_api_keys SET last_used_at=? WHERE id=?", identityStamp(k.Store.now()), record.ID)
	} else if touch {
		used, e := identityTime(*record.LastUsed)
		if e != nil {
			return KeyAuthority{}, e
		}
		if !used.After(k.Store.now().Add(-5 * time.Minute)) {
			_, err = tx.ExecContext(ctx, "UPDATE management_api_keys SET last_used_at=? WHERE id=?", identityStamp(k.Store.now()), record.ID)
		}
	}
	if err != nil {
		return KeyAuthority{}, err
	}
	return KeyAuthority{Account: a, KeyID: record.ID, Scopes: scopes}, nil
}
