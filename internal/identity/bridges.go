package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Bridge credentials belong to an account, independently of browser sessions
// and application plugin credentials. Only the digest is stored. application_id
// is immutable authority for imported application-bound bridges; deleting an
// application must never turn one into an unrestricted bridge.
type Bridge struct {
	ID            string `json:"id"`
	AccountID     string `json:"-"`
	Name          string `json:"name"`
	ApplicationID string `json:"-"`
}
type BridgePair struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Token string `json:"token"`
}

func (s *Store) PairBridge(ctx context.Context, session Session, name string) (BridgePair, error) {
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 120 || session.Audience != "core" {
		return BridgePair{}, fault.New(422, "validation", "连接名称无效")
	}
	var result BridgePair
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT s.account_id FROM account_session s JOIN users u ON u.id=s.account_id WHERE s.digest=? AND s.audience='core' AND s.expires>? AND u.status='active' AND u.must_change_password=0`, session.Digest, s.now().Unix()).Scan(&id)
		if err == sql.ErrNoRows || (err == nil && id != session.AccountID) {
			return fault.New(401, "unauthorized", "账号会话已失效")
		}
		if err != nil {
			return err
		}
		var raw [8]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return err
		}
		value, err := token()
		if err != nil {
			return err
		}
		result = BridgePair{ID: hex.EncodeToString(raw[:]), Name: name, Token: value}
		_, err = tx.ExecContext(ctx, `INSERT INTO identity_go_bridges(id,account_id,name,digest,created_at) VALUES(?,?,?,?,?)`, result.ID, id, name, digest(value), s.now().Unix())
		return err
	})
	if err != nil {
		return BridgePair{}, err
	}
	return result, nil
}

func (s *Store) Bridges(ctx context.Context, owner string) ([]Bridge, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,account_id,name,application_id FROM identity_go_bridges WHERE account_id=? ORDER BY created_at,id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Bridge{}
	for rows.Next() {
		var b Bridge
		if err := rows.Scan(&b.ID, &b.AccountID, &b.Name, &b.ApplicationID); err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	return result, rows.Err()
}

func (s *Store) AuthenticateBridge(ctx context.Context, value string) (Bridge, error) {
	if len(value) < 1 || len(value) > 256 {
		return Bridge{}, fault.New(401, "unauthorized", "连接凭据无效")
	}
	var b Bridge
	err := s.db.QueryRowContext(ctx, `SELECT b.id,b.account_id,b.name,b.application_id FROM identity_go_bridges b JOIN users u ON u.id=b.account_id WHERE b.digest=? AND u.status='active' AND u.must_change_password=0 AND (b.application_id='' OR EXISTS(SELECT 1 FROM account_application g JOIN app_client a ON a.id=g.application_id WHERE g.account_id=b.account_id AND g.application_id=b.application_id))`, digest(value)).Scan(&b.ID, &b.AccountID, &b.Name, &b.ApplicationID)
	if err == sql.ErrNoRows {
		return Bridge{}, fault.New(401, "unauthorized", "连接凭据已失效")
	}
	if err == nil {
		sealed, problem := s.Transferred(ctx, b.AccountID)
		if problem != nil {
			return Bridge{}, problem
		}
		if sealed {
			return Bridge{}, fault.New(401, "unauthorized", "原账号所有权已转移")
		}
	}
	return b, err
}

func (s *Store) RevokeBridge(ctx context.Context, owner, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM identity_go_bridges WHERE id=? AND account_id=?`, id, owner)
	return sqlite.RequireOne(result, err, fault.New(404, "not_found", "连接不存在"))
}

var bridgeScope = regexp.MustCompile(`^b-([0-9a-f]{16})-([a-z][a-z0-9-]{0,79})$`)

// AuthorizeBridgeScope is also used by durable workers after the socket has
// disconnected. Disconnecting a plugin does not revoke already submitted work.
func (s *Store) AuthorizeBridgeScope(ctx context.Context, owner, application string) error {
	sealed, problem := s.Transferred(ctx, owner)
	if problem != nil {
		return problem
	}
	if sealed {
		return fault.New(403, "forbidden", "原账号所有权已转移")
	}
	parts := bridgeScope.FindStringSubmatch(application)
	if parts == nil {
		return fault.New(403, "forbidden", "连接应用范围无效")
	}
	var allowed bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identity_go_bridges b JOIN users u ON u.id=b.account_id WHERE b.id=? AND b.account_id=? AND u.status='active' AND u.must_change_password=0 AND (b.application_id='' OR (b.application_id=? AND EXISTS(SELECT 1 FROM account_application g JOIN app_client a ON a.id=g.application_id WHERE g.account_id=b.account_id AND g.application_id=b.application_id))))`, parts[1], owner, parts[2]).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return fault.New(403, "forbidden", "连接授权已撤销")
	}
	return nil
}

func IsBridgeScope(application string) bool {
	return strings.HasPrefix(application, "b-") && bridgeScope.MatchString(application)
}
