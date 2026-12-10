package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// JobAuthorization is the immutable identity part of an app-owned job intent.
// The session credential is kept separately in private storage, never in DTOs.
// Capturing a snapshot does not extend a session or grant new authority.
type JobAuthorization struct {
	AccountID string `json:"account_id"`
	OwnerID   string `json:"owner_id"`
	Role      string `json:"role"`
	SessionID string `json:"session_id"`
}

func (p Principal) JobAuthorization() (JobAuthorization, error) {
	if p.Actor.AuthKind != "session" || p.Actor.SessionID == nil || *p.Actor.SessionID == "" || p.Account.ID == "" || p.OwnerID == "" || (p.Account.Role != "admin" && p.Account.Role != "user") {
		return JobAuthorization{}, fault.New(401, "unauthorized", "任务需要有效的 Core 应用会话")
	}
	return JobAuthorization{p.Account.ID, p.OwnerID, p.Account.Role, *p.Actor.SessionID}, nil
}

// Refresh rechecks the original session, account role and explicit owner mapping
// immediately before a background job issues work or publishes its result.
func (a JobAuthorization) Refresh(ctx context.Context, authority Authority, token string) error {
	if a.AccountID == "" || a.OwnerID == "" || a.SessionID == "" || token == "" || (a.Role != "admin" && a.Role != "user") {
		return fault.New(401, "unauthorized", "任务授权记录无效，未重新授权")
	}
	principal := Principal{Account: protocol.Account{ID: a.AccountID, Role: a.Role}, OwnerID: a.OwnerID, Token: token, Actor: protocol.Actor{AuthKind: "session", SessionID: &a.SessionID}, authority: authority}
	return principal.Refresh(ctx)
}
