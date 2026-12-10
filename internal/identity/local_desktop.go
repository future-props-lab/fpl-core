package identity

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"fmt"
	"io"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// LocalDesktopApplication is private machine provisioning, not a browser
// request or user-selected account. The stopped provider binds this record to
// its instance and verified imported identity before calling ConfigureLocal.
// No account, password or source identity is created by this operation.
type LocalDesktopApplication struct {
	AccountID, CoreOrigin string
	Application           Application
	ClientToken           string
	Bridge                protocol.InstallationBridge
}

func (LocalDesktopApplication) Format(f fmt.State, _ rune) {
	io.WriteString(f, "[private local desktop application]")
}
func localDesktopConflict() error {
	return fault.New(409, "local_desktop_binding_conflict", "本地进入的原账号或应用绑定不一致")
}

func (v LocalDesktopApplication) valid() bool {
	return v.AccountID != "" && validOrigin(v.CoreOrigin) && setupApplications[v.Application.ID] &&
		validOrigin(v.Application.Origin) && v.Application.Callback == "/apps/auth/callback" &&
		len(v.ClientToken) >= 32 && len(v.ClientToken) <= 256 && v.Bridge.ID != "" &&
		len(v.Bridge.Token) >= 32 && len(v.Bridge.Token) <= 256
}

// ConfigureLocal is explicit offline provisioning under the caller's lifecycle
// lock. Same-input retry checks existing facts; it cannot restore a revoked
// grant, replace a service credential, adopt another app or issue a user session.
func (s *Store) ConfigureLocal(ctx context.Context, v LocalDesktopApplication) (protocol.InstallationGrant, error) {
	if !v.valid() {
		return protocol.InstallationGrant{}, localDesktopConflict()
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		a, err := account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=? AND status='active'", v.AccountID))
		if err != nil || a.MustChangePassword || a.Legacy {
			return localDesktopConflict()
		}
		var prior, origin, callback string
		err = tx.QueryRowContext(ctx, "SELECT digest,origin,callback FROM app_client WHERE id=?", v.Application.ID).Scan(&prior, &origin, &callback)
		if err == nil {
			if subtle.ConstantTimeCompare([]byte(prior), []byte(digest(v.ClientToken))) != 1 || origin != v.Application.Origin || callback != v.Application.Callback {
				return localDesktopConflict()
			}
			id, err := verifyInstallationBridge(ctx, tx, v.AccountID, v.Application.ID, v.Bridge.Token)
			if err != nil || id != v.Bridge.ID {
				return localDesktopConflict()
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO app_client VALUES(?,?,?,?)", v.Application.ID, digest(v.ClientToken), v.Application.Origin, v.Application.Callback); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO account_application VALUES(?,?)", v.AccountID, v.Application.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO identity_go_bridges(id,account_id,name,digest,application_id,created_at) VALUES(?,?,?,?,?,?)", v.Bridge.ID, v.AccountID, "本机桌面 · "+v.Application.ID, digest(v.Bridge.Token), v.Application.ID, s.now().Unix()); err != nil {
			return err
		}
		return writeSecurityAudit(ctx, tx, auditSubjects{Actor: &v.AccountID}, "desktop.configured", "success", "local-maintenance", map[string]string{"application_id": v.Application.ID}, s.now())
	})
	if err != nil {
		return protocol.InstallationGrant{}, err
	}
	client := &protocol.InstallationClient{ID: v.Application.ID, Origin: v.Application.Origin, Callback: v.Application.Callback, Token: v.ClientToken}
	return protocol.InstallationGrant{Version: 1, Origin: v.CoreOrigin, AccountID: v.AccountID, ApplicationOrigin: v.Application.Origin, Client: client, Bridge: v.Bridge}, nil
}

// LocalDesktopSession requires both the fixed app service and its private
// installation proof. The composition root supplies the bound account; HTTP
// cannot select it. Runtime activation must be checked by the caller first.
func (s *Store) LocalDesktopSession(ctx context.Context, bound LocalDesktopApplication, application, clientToken, bridgeToken string) (Credentials, error) {
	if !bound.valid() || application != bound.Application.ID ||
		subtle.ConstantTimeCompare([]byte(digest(clientToken)), []byte(digest(bound.ClientToken))) != 1 ||
		subtle.ConstantTimeCompare([]byte(digest(bridgeToken)), []byte(digest(bound.Bridge.Token))) != 1 {
		return Credentials{}, fault.New(403, "local_desktop_denied", "需要本机应用启动证明")
	}
	var result Credentials
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var origin, credential string
		if err := tx.QueryRowContext(ctx, "SELECT origin,digest FROM app_client WHERE id=?", application).Scan(&origin, &credential); err != nil {
			return localDesktopConflict()
		}
		if origin != bound.Application.Origin || subtle.ConstantTimeCompare([]byte(credential), []byte(digest(clientToken))) != 1 {
			return localDesktopConflict()
		}
		id, err := verifyInstallationBridge(ctx, tx, bound.AccountID, application, bridgeToken)
		if err != nil || id != bound.Bridge.ID {
			return localDesktopConflict()
		}
		result, err = s.issueTx(ctx, tx, bound.AccountID, application, 30*24*time.Hour)
		if err != nil {
			return err
		}
		return writeSecurityAudit(ctx, tx, auditSubjects{Actor: &bound.AccountID}, "desktop.login", "success", "local-desktop", map[string]string{"application_id": application}, s.now())
	})
	if err != nil {
		return Credentials{}, err
	}
	return result, nil
}
