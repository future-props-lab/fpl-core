package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

type Invitations struct {
	Store  *Store
	Cipher *secrets.Cipher
}
type Invitation struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hint     string `json:"code_hint"`
	Enabled  bool   `json:"enabled"`
	Status   string `json:"status"`
	MaxUses  int    `json:"max_uses"`
	Used     int    `json:"used_count"`
	Days     int    `json:"validity_days"`
	Expires  string `json:"expires_at"`
	Revision int64  `json:"revision"`
	Created  string `json:"created_at"`
}
type Page[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
	Page  int   `json:"page"`
	Size  int   `json:"page_size"`
}
type invitationRecord struct {
	Invitation
	Hash, Encoded string
	Deleted       sql.NullString
}

const invitationColumns = "id,name,code_hint,enabled,max_uses,used_count,validity_days,CAST(expires_at AS TEXT),revision,CAST(created_at AS TEXT),code_hash,secret_ciphertext,CAST(deleted_at AS TEXT)"

func scanInvitation(row scanner, now time.Time) (record invitationRecord, err error) {
	err = row.Scan(&record.ID, &record.Name, &record.Hint, &record.Enabled, &record.MaxUses, &record.Used, &record.Days, &record.Expires, &record.Revision, &record.Created, &record.Hash, &record.Encoded, &record.Deleted)
	if err == sql.ErrNoRows {
		return record, fault.New(404, "registration_invite_not_found", "邀请码不存在")
	}
	if err != nil {
		return record, err
	}
	expires, err := identityTime(record.Expires)
	if err != nil {
		return record, err
	}
	created, err := identityTime(record.Created)
	if err != nil {
		return record, err
	}
	record.Expires = identityStamp(expires)
	record.Created = identityStamp(created)
	switch {
	case record.Deleted.Valid:
		record.Status = "deleted"
	case !record.Enabled:
		record.Status = "disabled"
	case !expires.After(now):
		record.Status = "expired"
	case record.Used >= record.MaxUses:
		record.Status = "exhausted"
	default:
		record.Status = "active"
	}
	return record, nil
}
func inviteByID(ctx context.Context, tx *sql.Tx, id string, now time.Time) (invitationRecord, error) {
	return scanInvitation(tx.QueryRowContext(ctx, "SELECT "+invitationColumns+" FROM registration_invite_codes WHERE id=?", id), now)
}
func (s *Store) freshAdmin(ctx context.Context, tx *sql.Tx, session Session, confirmed bool) error {
	if err := s.freshGovernanceSession(ctx, tx, session, confirmed); err != nil {
		return err
	}
	var role string
	if err := tx.QueryRowContext(ctx, "SELECT platform_role FROM users WHERE id=?", session.AccountID).Scan(&role); err != nil {
		return err
	}
	if role != "admin" {
		return fault.New(403, "forbidden", "需要管理员权限")
	}
	return nil
}
func pageOffset(page, size int) (int64, error) {
	if page < 1 || size < 1 || size > 100 || int64(page)-1 > math.MaxInt64/int64(size) {
		return 0, fault.New(422, "validation", "分页参数无效")
	}
	return (int64(page) - 1) * int64(size), nil
}
func (i Invitations) List(ctx context.Context, session Session, query, status string, page, size int) (result Page[Invitation], err error) {
	offset, err := pageOffset(page, size)
	if err != nil {
		return result, err
	}
	if utf8.RuneCountInString(query) > 200 {
		return result, fault.New(422, "validation", "搜索文本过长")
	}
	switch status {
	case "", "active", "disabled", "expired", "exhausted", "deleted":
	default:
		return result, fault.New(422, "validation", "邀请码状态无效")
	}
	result = Page[Invitation]{Items: []Invitation{}, Page: page, Size: size}
	err = sqlite.Transaction(ctx, i.Store.db, func(tx *sql.Tx) error {
		if err := i.Store.freshAdmin(ctx, tx, session, false); err != nil {
			return err
		}
		statement := "SELECT " + invitationColumns + " FROM registration_invite_codes WHERE 1=1"
		args := []any{}
		if q := textutil.Trim(query); q != "" {
			statement += " AND lower(name) LIKE lower(?)"
			args = append(args, "%"+q+"%")
		}
		if status == "" {
			statement += " AND deleted_at IS NULL"
		}
		statement += " ORDER BY created_at DESC,id"
		rows, err := tx.QueryContext(ctx, statement, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		// Evaluate timestamps in Go. Source SQLite naive timestamps and newly
		// written UTC timestamps must compare by time, never lexicographically.
		now := i.Store.now()
		for rows.Next() {
			record, err := scanInvitation(rows, now)
			if err != nil {
				return err
			}
			if status != "" && record.Status != status {
				continue
			}
			if result.Total >= offset && len(result.Items) < size {
				result.Items = append(result.Items, record.Invitation)
			}
			result.Total++
		}
		return rows.Err()
	})
	return result, err
}
func (i Invitations) Create(ctx context.Context, session Session, name string, maxUses, days int, ip string) (result Invitation, secret string, err error) {
	if i.Cipher == nil {
		return result, "", fault.New(503, "credentials_unavailable", "邀请码加密组件不可用")
	}
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 120 || textutil.Trim(name) == "" || maxUses < 1 || maxUses > 10000 || days < 1 || days > 365 {
		return result, "", fault.New(422, "invalid_invite_name", "邀请码名称、次数或有效期无效")
	}
	random := make([]byte, 24)
	if _, err = rand.Read(random); err != nil {
		return result, "", err
	}
	secret = "fpri_" + base64.RawURLEncoding.EncodeToString(random)
	encoded, err := i.Cipher.Encrypt(secret)
	if err != nil {
		return result, "", err
	}
	id, err := newID()
	if err != nil {
		return result, "", err
	}
	now := i.Store.now()
	err = sqlite.Transaction(ctx, i.Store.db, func(tx *sql.Tx) error {
		if err := i.Store.freshAdmin(ctx, tx, session, false); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO registration_invite_codes(id,name,code_hash,code_hint,secret_ciphertext,enabled,max_uses,used_count,validity_days,expires_at,deleted_at,revision,created_at,updated_at) VALUES(?,?,?,?,?,1,?,0,?,?,NULL,0,?,?)", id, textutil.Trim(name), digest(secret), secret[:8]+"…"+secret[len(secret)-4:], encoded, maxUses, days, identityStamp(now.Add(time.Duration(days)*24*time.Hour)), identityStamp(now), identityStamp(now))
		if err != nil {
			return err
		}
		if err := writeSecurityAudit(ctx, tx, auditSubjects{Actor: &session.AccountID}, "registration_invite.created", "success", ip, map[string]string{"invite_id": id}, now); err != nil {
			return err
		}
		record, err := inviteByID(ctx, tx, id, now)
		result = record.Invitation
		return err
	})
	if err != nil {
		return Invitation{}, "", err
	}
	return result, secret, nil
}

type InvitationChange struct {
	Expected int64
	Action   string
	Days     int
	Enabled  *bool
	MaxUses  *int
}

func (i Invitations) Change(ctx context.Context, session Session, id string, change InvitationChange, ip string) (result Invitation, err error) {
	if change.Expected < 0 {
		return result, fault.New(422, "validation", "邀请码修订版本无效")
	}
	switch change.Action {
	case "updated":
		if change.MaxUses != nil && (*change.MaxUses < 1 || *change.MaxUses > 10000) {
			return result, fault.New(422, "validation", "邀请码使用次数无效")
		}
	case "extend", "reset_expiry", "delete":
		if change.Days < 1 || change.Days > 365 {
			return result, fault.New(422, "validation", "邀请码有效期无效")
		}
	default:
		return result, fault.New(422, "validation", "邀请码操作无效")
	}
	err = sqlite.Transaction(ctx, i.Store.db, func(tx *sql.Tx) error {
		if err := i.Store.freshAdmin(ctx, tx, session, false); err != nil {
			return err
		}
		now := i.Store.now()
		record, err := inviteByID(ctx, tx, id, now)
		if err != nil {
			return err
		}
		if record.Deleted.Valid {
			return fault.New(404, "registration_invite_not_found", "邀请码不存在")
		}
		if record.Revision != change.Expected {
			return fault.Revision(change.Expected, record.Revision, record.Invitation)
		}
		fields := []string{"revision=revision+1", "updated_at=?"}
		args := []any{identityStamp(now)}
		switch change.Action {
		case "updated":
			if change.Enabled != nil {
				fields = append(fields, "enabled=?")
				args = append(args, *change.Enabled)
			}
			if change.MaxUses != nil {
				if *change.MaxUses < record.Used {
					return fault.New(409, "invite_quota_below_usage", "邀请码配额不能低于已用次数")
				}
				fields = append(fields, "max_uses=?")
				args = append(args, *change.MaxUses)
			}
		case "delete":
			fields = append(fields, "deleted_at=?", "enabled=0")
			args = append(args, identityStamp(now))
		default:
			expires, _ := identityTime(record.Expires)
			if change.Action == "reset_expiry" {
				expires = now
				change.Days = record.Days
			} else if expires.Before(now) {
				expires = now
			}
			fields = append(fields, "expires_at=?")
			args = append(args, identityStamp(expires.Add(time.Duration(change.Days)*24*time.Hour)))
		}
		args = append(args, id, change.Expected)
		changed, err := tx.ExecContext(ctx, "UPDATE registration_invite_codes SET "+strings.Join(fields, ",")+" WHERE id=? AND revision=?", args...)
		if err != nil {
			return err
		}
		count, err := changed.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fault.New(409, "revision_conflict", "邀请码已变更")
		}
		if err := writeSecurityAudit(ctx, tx, auditSubjects{Actor: &session.AccountID}, "registration_invite."+change.Action, "success", ip, map[string]string{"invite_id": id}, now); err != nil {
			return err
		}
		updated, err := inviteByID(ctx, tx, id, now)
		result = updated.Invitation
		return err
	})
	return result, err
}
func (i Invitations) Reveal(ctx context.Context, session Session, id, ip string) (secret string, err error) {
	if i.Cipher == nil {
		return "", fault.New(503, "credentials_unavailable", "邀请码加密组件不可用")
	}
	err = sqlite.Transaction(ctx, i.Store.db, func(tx *sql.Tx) error {
		if err := i.Store.freshAdmin(ctx, tx, session, true); err != nil {
			return err
		}
		record, err := inviteByID(ctx, tx, id, i.Store.now())
		if err != nil {
			return err
		}
		if record.Deleted.Valid {
			return fault.New(404, "registration_invite_not_found", "邀请码不存在")
		}
		secret, err = i.Cipher.Decrypt(record.Encoded)
		if err != nil || digest(secret) != record.Hash {
			return fault.New(409, "invitation_secret_unavailable", "邀请码原文不可用")
		}
		return writeSecurityAudit(ctx, tx, auditSubjects{Actor: &session.AccountID}, "registration_invite.secret_revealed", "success", ip, map[string]string{"invite_id": id}, i.Store.now())
	})
	if err != nil {
		return "", err
	}
	return secret, nil
}

type Redemption struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Created     string `json:"created_at"`
}

func (i Invitations) Redemptions(ctx context.Context, session Session, id string, page, size int) (result Page[Redemption], err error) {
	offset, err := pageOffset(page, size)
	if err != nil {
		return result, err
	}
	result = Page[Redemption]{Items: []Redemption{}, Page: page, Size: size}
	err = sqlite.Transaction(ctx, i.Store.db, func(tx *sql.Tx) error {
		if err := i.Store.freshAdmin(ctx, tx, session, false); err != nil {
			return err
		}
		if _, err := inviteByID(ctx, tx, id, i.Store.now()); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM registration_redemptions WHERE invite_id=?", id).Scan(&result.Total); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT r.id,u.username,u.display_name,CAST(r.created_at AS TEXT) FROM registration_redemptions r JOIN users u ON u.id=r.user_id WHERE r.invite_id=? ORDER BY r.created_at DESC,r.id LIMIT ? OFFSET ?", id, size, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item Redemption
			if err := rows.Scan(&item.ID, &item.Username, &item.DisplayName, &item.Created); err != nil {
				return err
			}
			stamp, err := identityTime(item.Created)
			if err != nil {
				return err
			}
			item.Created = identityStamp(stamp)
			result.Items = append(result.Items, item)
		}
		return rows.Err()
	})
	return result, err
}
