package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Setup owns short-lived, proof-bound deployment receipts. Approval publishes
// every app grant, bridge and encrypted result in one identity transaction.
type Setup struct {
	Store  *Store
	Cipher *secrets.Cipher
	Origin string
}

var setupID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var setupChallenge = regexp.MustCompile(`^[a-f0-9]{64}$`)
var setupApplications = map[string]bool{"dsh-visual-workshop": true, "dsh-video-editor": true, "dsh-presentation-workshop": true, "dsh-thought-workshop": true, "dsh-galgame-workshop": true, "dsh-audio-annotation": true}

func validateSetupRequest(q protocol.SetupRequest) error {
	if strings.TrimSpace(q.Profile) == "" || utf8.RuneCountInString(q.Profile) > 120 || !setupChallenge.MatchString(q.Challenge) || len(q.Applications) > 6 {
		return fault.New(422, "validation", "安装授权请求无效")
	}
	if q.ExpectedAccount != nil && (*q.ExpectedAccount == "" || len(*q.ExpectedAccount) > 100) {
		return fault.New(422, "validation", "预期账号无效")
	}
	seen := map[string]bool{}
	for _, a := range q.Applications {
		if !setupApplications[a.ID] || seen[a.ID] || !validOrigin(a.Origin) {
			return fault.New(422, "validation", "安装应用重复、不支持或地址无效")
		}
		seen[a.ID] = true
		port, _ := strconv.Atoi(a.Origin[strings.LastIndex(a.Origin, ":")+1:])
		if port < 1024 {
			return fault.New(422, "validation", "安装应用必须使用明确的本机非特权端口")
		}
		if a.ExpectedAccount != nil && (*a.ExpectedAccount == "" || len(*a.ExpectedAccount) > 100) {
			return fault.New(422, "validation", "应用预期账号无效")
		}
	}
	return nil
}
func (s Setup) Begin(ctx context.Context, q protocol.SetupRequest) (protocol.SetupCreated, error) {
	var out protocol.SetupCreated
	if err := validateSetupRequest(q); err != nil {
		return out, err
	}
	if s.Cipher == nil || !validOrigin(s.Origin) {
		return out, fault.New(503, "setup_unavailable", "安装授权组件未连接")
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return out, err
	}
	out = protocol.SetupCreated{ID: hex.EncodeToString(raw), Expires: s.Store.now().Unix() + 300}
	out.URL = s.Origin + "/setup/authorize?request_id=" + out.ID
	apps, err := json.Marshal(q.Applications)
	if err != nil {
		return out, err
	}
	if q.Applications == nil {
		apps = []byte("[]")
	}
	err = sqlite.Transaction(ctx, s.Store.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM identity_go_setup_requests WHERE expires<=?", s.Store.now().Unix()); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identity_go_setup_requests").Scan(&n); err != nil {
			return err
		}
		if n >= 32 {
			return fault.New(429, "setup_busy", "安装授权请求过多，请稍后重试")
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO identity_go_setup_requests(id,profile,challenge,applications,expected_account,expires) VALUES(?,?,?,?,?,?)", out.ID, q.Profile, q.Challenge, string(apps), q.ExpectedAccount, out.Expires)
		return err
	})
	return out, err
}

type setupRecord struct {
	protocol.SetupSummary
	Challenge, Expected, Account, Cipher string
}

func (s Setup) read(ctx context.Context, tx *sql.Tx, id string) (setupRecord, error) {
	var v setupRecord
	if !setupID.MatchString(id) {
		return v, fault.New(404, "not_found", "安装授权不存在")
	}
	var apps string
	err := tx.QueryRowContext(ctx, "SELECT id,profile,challenge,applications,COALESCE(expected_account,''),expires,COALESCE(account_id,''),COALESCE(result_cipher,'') FROM identity_go_setup_requests WHERE id=? AND expires>?", id, s.Store.now().Unix()).Scan(&v.ID, &v.Profile, &v.Challenge, &apps, &v.Expected, &v.Expires, &v.Account, &v.Cipher)
	if err == sql.ErrNoRows {
		return v, fault.New(410, "setup_expired", "安装授权已过期，请重新发起")
	}
	if err != nil {
		return v, err
	}
	if err = json.Unmarshal([]byte(apps), &v.Applications); err != nil {
		return v, err
	}
	v.Status = "pending"
	if v.Cipher != "" {
		v.Status = "approved"
	}
	return v, nil
}
func (s Setup) Summary(ctx context.Context, session Session, id string) (protocol.SetupSummary, error) {
	var out protocol.SetupSummary
	err := sqlite.Transaction(ctx, s.Store.db, func(tx *sql.Tx) error {
		if err := s.Store.freshGovernanceSession(ctx, tx, session, false); err != nil {
			return err
		}
		v, err := s.read(ctx, tx, id)
		if err != nil {
			return err
		}
		if v.Account != "" && v.Account != session.AccountID {
			return fault.New(403, "forbidden", "安装请求属于其他账号")
		}
		out = v.SetupSummary
		return nil
	})
	return out, err
}
func setupAccountMatches(v setupRecord, account string) error {
	if (v.Expected != "" && v.Expected != account) || (v.Account != "" && v.Account != account) {
		return fault.New(403, "account_mismatch", "安装已绑定其他账号，不会转移私人数据")
	}
	for _, a := range v.Applications {
		if a.ExpectedAccount != nil && *a.ExpectedAccount != account {
			return fault.New(403, "account_mismatch", "应用安装已绑定其他账号")
		}
	}
	return nil
}
func setupBridge(ctx context.Context, tx *sql.Tx, owner, name, application string, stamp int64) (protocol.InstallationBridge, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return protocol.InstallationBridge{}, err
	}
	value, err := token()
	if err != nil {
		return protocol.InstallationBridge{}, err
	}
	out := protocol.InstallationBridge{ID: hex.EncodeToString(raw), Name: name, Token: value}
	_, err = tx.ExecContext(ctx, "INSERT INTO identity_go_bridges(id,account_id,name,digest,application_id,created_at) VALUES(?,?,?,?,?,?)", out.ID, owner, name, digest(value), application, stamp)
	return out, err
}
func (s Setup) Approve(ctx context.Context, session Session, id string) (protocol.SetupSummary, error) {
	var out protocol.SetupSummary
	if s.Cipher == nil {
		return out, fault.New(503, "setup_unavailable", "安装授权密钥未连接")
	}
	err := sqlite.Transaction(ctx, s.Store.db, func(tx *sql.Tx) error {
		if err := s.Store.freshGovernanceSession(ctx, tx, session, false); err != nil {
			return err
		}
		v, err := s.read(ctx, tx, id)
		if err != nil {
			return err
		}
		if err = setupAccountMatches(v, session.AccountID); err != nil {
			return err
		}
		if v.Cipher != "" {
			result, err := s.decode(v)
			if err != nil {
				return err
			}
			if err = s.verifyResult(ctx, tx, result); err != nil {
				return err
			}
			out = v.SetupSummary
			return nil
		}
		var role string
		if err = tx.QueryRowContext(ctx, "SELECT platform_role FROM users WHERE id=?", session.AccountID).Scan(&role); err != nil {
			return err
		}
		result := protocol.SetupResult{Status: "approved", AccountID: session.AccountID, Applications: map[string]protocol.InstallationGrant{}}
		for _, a := range v.Applications {
			var app Application
			err = tx.QueryRowContext(ctx, "SELECT id,origin,callback FROM app_client WHERE id=?", a.ID).Scan(&app.ID, &app.Origin, &app.Callback)
			var credential *protocol.InstallationClient
			if err == sql.ErrNoRows {
				if role != "admin" {
					return fault.New(403, "platform_admin_required", "首次登记应用需要管理员授权")
				}
				value, err := token()
				if err != nil {
					return err
				}
				app = Application{ID: a.ID, Origin: a.Origin, Callback: "/apps/auth/callback"}
				if _, err = tx.ExecContext(ctx, "INSERT INTO app_client VALUES(?,?,?,?)", app.ID, digest(value), app.Origin, app.Callback); err != nil {
					return err
				}
				credential = &protocol.InstallationClient{ID: app.ID, Origin: app.Origin, Callback: app.Callback, Token: value}
				sealed, err := s.Cipher.Encrypt(value)
				if err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "INSERT INTO identity_go_setup_app_secrets(application_id,digest,cipher) VALUES(?,?,?)", app.ID, digest(value), sealed); err != nil {
					return err
				}
			} else if err != nil {
				return err
			} else if app.Origin != a.Origin {
				return fault.New(409, "revision_conflict", "应用已登记其他地址，请显式修复配对")
			}
			if credential == nil {
				// New Go setup credentials can be recovered after a Host crash.
				// A historical digest has no recoverable plaintext: preserve it and
				// let an existing provider reuse its own private identity instead.
				var hash, sealed string
				err := tx.QueryRowContext(ctx, "SELECT s.digest,s.cipher FROM identity_go_setup_app_secrets s JOIN app_client c ON c.id=s.application_id AND c.digest=s.digest WHERE s.application_id=?", app.ID).Scan(&hash, &sealed)
				if err == nil {
					value, err := s.Cipher.Decrypt(sealed)
					if err != nil {
						return err
					}
					if subtle.ConstantTimeCompare([]byte(digest(value)), []byte(hash)) != 1 {
						return fault.New(503, "setup_receipt_invalid", "安装应用凭据损坏")
					}
					credential = &protocol.InstallationClient{ID: app.ID, Origin: app.Origin, Callback: app.Callback, Token: value}
				} else if err != sql.ErrNoRows {
					return err
				}
			}
			if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO account_application VALUES(?,?)", session.AccountID, a.ID); err != nil {
				return err
			}
			bridge, err := setupBridge(ctx, tx, session.AccountID, a.ID, a.ID, s.Store.now().Unix())
			if err != nil {
				return err
			}
			result.Applications[a.ID] = protocol.InstallationGrant{Version: 1, Origin: s.Origin, AccountID: session.AccountID, ApplicationOrigin: a.Origin, Client: credential, Bridge: bridge}
		}
		bridge, err := setupBridge(ctx, tx, session.AccountID, "DSH · "+v.Profile, "", s.Store.now().Unix())
		if err != nil {
			return err
		}
		result.Bridge = &bridge
		plain, err := json.Marshal(setupEnvelope{RequestID: v.ID, Challenge: v.Challenge, Origin: s.Origin, Result: result})
		if err != nil {
			return err
		}
		sealed, err := s.Cipher.Encrypt(string(plain))
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE identity_go_setup_requests SET account_id=?,result_cipher=? WHERE id=?", session.AccountID, sealed, id); err != nil {
			return err
		}
		if err = writeSecurityAudit(ctx, tx, auditSubjects{Actor: &session.AccountID}, "setup.approved", "success", "", map[string]string{"request_id": id}, s.Store.now()); err != nil {
			return err
		}
		out = v.SetupSummary
		out.Status = "approved"
		return nil
	})
	return out, err
}

func (s Setup) Exchange(ctx context.Context, id, verifier string) (protocol.SetupResult, error) {
	var out protocol.SetupResult
	if len(verifier) < 40 || len(verifier) > 128 {
		return out, fault.New(401, "unauthorized", "安装领取证明无效")
	}
	err := sqlite.Transaction(ctx, s.Store.db, func(tx *sql.Tx) error {
		v, err := s.read(ctx, tx, id)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(v.Challenge), []byte(digest(verifier))) != 1 {
			return fault.New(401, "unauthorized", "安装领取证明无效")
		}
		if v.Cipher == "" {
			out.Status = "pending"
			return nil
		}
		out, err = s.decode(v)
		if err != nil {
			return err
		}
		return s.verifyResult(ctx, tx, out)
	})
	if err != nil {
		return protocol.SetupResult{}, err
	}
	return out, nil
}
