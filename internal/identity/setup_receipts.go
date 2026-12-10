package identity

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type setupEnvelope struct {
	RequestID, Challenge, Origin string
	Result                       protocol.SetupResult
}

func (s Setup) decode(v setupRecord) (protocol.SetupResult, error) {
	var out protocol.SetupResult
	if s.Cipher == nil {
		return out, fault.New(503, "setup_unavailable", "安装授权密钥未连接")
	}
	plain, err := s.Cipher.Decrypt(v.Cipher)
	if err != nil {
		return out, err
	}
	var envelope setupEnvelope
	if err = json.Unmarshal([]byte(plain), &envelope); err != nil {
		return out, err
	}
	out = envelope.Result
	if envelope.RequestID != v.ID || envelope.Challenge != v.Challenge || envelope.Origin != s.Origin || out.Status != "approved" || out.AccountID == "" || out.AccountID != v.Account || out.Bridge == nil || len(out.Applications) != len(v.Applications) {
		return protocol.SetupResult{}, fault.New(503, "setup_receipt_invalid", "安装授权回执归属或内容无效")
	}
	for _, a := range v.Applications {
		g, ok := out.Applications[a.ID]
		if !ok || g.Version != 1 || g.Origin != s.Origin || g.AccountID != out.AccountID || g.ApplicationOrigin != a.Origin {
			return protocol.SetupResult{}, fault.New(503, "setup_receipt_invalid", "安装应用回执不匹配")
		}
	}
	return out, setupAccountMatches(v, out.AccountID)
}
func (s Setup) verifyResult(ctx context.Context, tx *sql.Tx, result protocol.SetupResult) error {
	if result.Bridge == nil {
		return fault.New(503, "setup_receipt_invalid", "安装授权回执损坏")
	}
	if _, err := verifyInstallationBridge(ctx, tx, result.AccountID, "", result.Bridge.Token); err != nil {
		return err
	}
	for id, g := range result.Applications {
		if _, err := verifyInstallationBridge(ctx, tx, result.AccountID, id, g.Bridge.Token); err != nil {
			return err
		}
		var origin, hash string
		if err := tx.QueryRowContext(ctx, "SELECT origin,digest FROM app_client WHERE id=?", id).Scan(&origin, &hash); err != nil {
			return err
		}
		if origin != g.ApplicationOrigin || (g.Client != nil && subtle.ConstantTimeCompare([]byte(hash), []byte(digest(g.Client.Token))) != 1) {
			return fault.New(403, "setup_revoked", "安装应用配对已改变")
		}
	}
	return nil
}
func verifyInstallationBridge(ctx context.Context, tx *sql.Tx, owner, application, value string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT b.id FROM identity_go_bridges b JOIN users u ON u.id=b.account_id WHERE b.digest=? AND b.account_id=? AND b.application_id=? AND u.status='active' AND u.must_change_password=0 AND (?='' OR EXISTS(SELECT 1 FROM account_application g WHERE g.account_id=b.account_id AND g.application_id=b.application_id))`, digest(value), owner, application, application).Scan(&id)
	if err == sql.ErrNoRows {
		return "", fault.New(403, "setup_revoked", "安装授权或账号已撤销")
	}
	return id, err
}
func (s *Store) VerifyInstallation(ctx context.Context, q protocol.InstallationProof) (protocol.InstallationBinding, error) {
	var out protocol.InstallationBinding
	if len(q.BridgeToken) < 32 || len(q.BridgeToken) > 256 || q.AccountID == "" || !validOrigin(q.ApplicationOrigin) || !setupApplications[q.ApplicationID] {
		return out, fault.New(422, "validation", "安装配对证明无效")
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		id, err := verifyInstallationBridge(ctx, tx, q.AccountID, q.ApplicationID, q.BridgeToken)
		if err != nil {
			return err
		}
		var origin string
		if err = tx.QueryRowContext(ctx, "SELECT origin FROM app_client WHERE id=?", q.ApplicationID).Scan(&origin); err != nil {
			return err
		}
		if origin != q.ApplicationOrigin {
			return fault.New(403, "setup_origin_mismatch", "安装应用地址已改变")
		}
		out = protocol.InstallationBinding{ApplicationID: q.ApplicationID, AccountID: q.AccountID, ApplicationOrigin: origin, BridgeID: id}
		return nil
	})
	return out, err
}
