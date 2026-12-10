package identity

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// BrowserActor preserves original browser provenance for scoped assistant
// operations. It does not extend the generic peer issuer to Core sessions.
func (s *Store) BrowserActor(ctx context.Context, audience string, actor protocol.Actor) (Account, error) {
	if err := actor.Validate(); err != nil {
		return Account{}, err
	}
	if actor.AuthKind != "session" {
		return Account{}, fault.New(403, "browser_session_required", "项目引用核验需要浏览器会话")
	}
	a, err := s.Account(ctx, actor.UserID)
	if err != nil {
		return a, err
	}
	if a.Role != actor.PlatformRole || a.MustChangePassword {
		return a, fault.New(403, "forbidden", "浏览器身份已失效")
	}
	var n int
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM account_session s JOIN identity_go_session_kind k ON k.session_digest=s.digest WHERE s.digest=? AND s.account_id=? AND s.audience=? AND s.expires>? AND k.kind='browser'", *actor.SessionID, actor.UserID, audience, s.now().Unix()).Scan(&n)
	if err != nil {
		return a, err
	}
	if n != 1 {
		return a, fault.New(401, "unauthorized", "浏览器会话已失效")
	}
	if audience != "core" {
		ok, e := s.HasGrant(ctx, actor.UserID, audience)
		if e != nil {
			return a, e
		}
		if !ok {
			return a, fault.New(403, "forbidden", "原应用授权已撤销")
		}
	}
	return a, nil
}
